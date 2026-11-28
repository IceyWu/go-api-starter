// Package mcp exposes explicitly registered application operations as MCP tools.
package mcp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"go-api-starter/internal/platform/logger"
	"go-api-starter/internal/repository"
	"go-api-starter/internal/service"
)

type identityKey struct{}

type toolDefinition struct {
	name       string
	permission string
	register   func(*sdk.Server)
}

func defineTool[In, Out any](tool *sdk.Tool, permission string, run func(context.Context, repository.MCPTokenIdentity, In) (Out, error)) toolDefinition {
	return toolDefinition{
		name:       tool.Name,
		permission: permission,
		register: func(server *sdk.Server) {
			sdk.AddTool(server, tool, func(ctx context.Context, _ *sdk.CallToolRequest, input In) (*sdk.CallToolResult, Out, error) {
				identity, _ := ctx.Value(identityKey{}).(repository.MCPTokenIdentity)
				output, err := run(ctx, identity, input)
				if err != nil {
					logger.Log.Error("MCP tool failed", "tool", tool.Name, "token_uid", identity.TokenUID, "error", err)
					return nil, output, errors.New("tool execution failed")
				}
				return nil, output, nil
			})
		},
	}
}

type permissionReader func(context.Context, string) ([]string, error)

// NewHandler builds an authenticated, stateless remote MCP endpoint.
func NewHandler(name string, enabledNames []string, tokens *service.MCPTokenService, users service.UserServiceInterface, permissions permissionReader) (http.Handler, error) {
	catalog := make(map[string]toolDefinition)
	for _, tool := range userTools(users) {
		if _, duplicate := catalog[tool.name]; duplicate {
			return nil, fmt.Errorf("tool %q is registered more than once", tool.name)
		}
		catalog[tool.name] = tool
	}
	if len(enabledNames) == 0 {
		return nil, errors.New("mcp.tools must contain at least one tool when MCP is enabled")
	}
	enabled := make(map[string]toolDefinition, len(enabledNames))
	for _, name := range enabledNames {
		tool, ok := catalog[name]
		if !ok {
			return nil, fmt.Errorf("mcp.tools contains unknown tool %q", name)
		}
		if _, duplicate := enabled[name]; duplicate {
			return nil, fmt.Errorf("mcp.tools contains duplicate tool %q", name)
		}
		enabled[name] = tool
	}

	server := sdk.NewServer(&sdk.Implementation{Name: name, Version: "1.0.0"}, &sdk.ServerOptions{PageSize: len(enabled)})
	for _, tool := range enabled {
		tool.register(server)
	}
	server.AddReceivingMiddleware(toolAuthorization(enabled, permissions))

	handler := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, &sdk.StreamableHTTPOptions{
		Stateless: true, JSONResponse: true, MaxRequestBodyBytes: 1 << 20, PropagateRequestCancellation: true,
	})
	return requireToken(tokens, http.NewCrossOriginProtection().Handler(handler)), nil
}

func requireToken(tokens *service.MCPTokenService, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		scheme, token, found := strings.Cut(r.Header.Get("Authorization"), " ")
		if !found || !strings.EqualFold(scheme, "Bearer") {
			token = ""
		}
		identity, err := tokens.Authenticate(r.Context(), token)
		if errors.Is(err, service.ErrInvalidMCPToken) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="mcp"`)
			http.Error(w, "MCP bearer token required or invalid", http.StatusUnauthorized)
			return
		}
		if err != nil {
			logger.Log.Error("MCP token lookup failed", "error", err)
			http.Error(w, "MCP authentication unavailable", http.StatusServiceUnavailable)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), identityKey{}, identity)))
	})
}

func toolAuthorization(enabled map[string]toolDefinition, permissions permissionReader) sdk.Middleware {
	return func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
			identity, authenticated := ctx.Value(identityKey{}).(repository.MCPTokenIdentity)
			if !authenticated {
				return nil, errors.New("MCP authentication required")
			}

			switch request := req.(type) {
			case *sdk.ListToolsRequest:
				result, err := next(ctx, method, req)
				if err != nil {
					return nil, err
				}
				codes, err := permissions(ctx, identity.UserUID)
				if err != nil {
					logger.Log.Error("MCP permission lookup failed", "token_uid", identity.TokenUID, "error", err)
					return nil, errors.New("tool permissions unavailable")
				}
				list := result.(*sdk.ListToolsResult)
				list.Cacheable = sdk.Cacheable{CacheScope: "private"}
				list.Tools = slices.DeleteFunc(list.Tools, func(tool *sdk.Tool) bool {
					return !hasPermission(enabled[tool.Name], codes)
				})
				return list, nil
			case *sdk.CallToolRequest:
				if request.Params == nil {
					return next(ctx, method, req)
				}
				name := request.Params.Name
				tool, ok := enabled[name]
				if !ok {
					return next(ctx, method, req)
				}
				if tool.permission != "" {
					codes, err := permissions(ctx, identity.UserUID)
					if err != nil {
						logger.Log.Error("MCP permission lookup failed", "token_uid", identity.TokenUID, "error", err)
						return toolError("tool permissions unavailable"), nil
					}
					if !hasPermission(tool, codes) {
						logger.Log.Warn("MCP tool denied", "tool", name, "token_uid", identity.TokenUID)
						return toolError("permission denied"), nil
					}
				}
				result, err := next(ctx, method, req)
				logger.Log.Info("MCP tool call", "tool", name, "token_uid", identity.TokenUID)
				return result, err
			default:
				return next(ctx, method, req)
			}
		}
	}
}

func hasPermission(tool toolDefinition, codes []string) bool {
	return tool.permission == "" || slices.Contains(codes, tool.permission)
}

func toolError(message string) *sdk.CallToolResult {
	return &sdk.CallToolResult{IsError: true, Content: []sdk.Content{&sdk.TextContent{Text: message}}}
}
