package router

import (
	"path"
	"slices"

	"go-api-starter/internal/config"
	"go-api-starter/internal/handler"
	"go-api-starter/internal/middleware"
	"go-api-starter/internal/model"
	"go-api-starter/internal/platform/logger"
	"go-api-starter/internal/platform/response"
	"go-api-starter/internal/repository"
	"go-api-starter/internal/service"
	"go-api-starter/internal/transport"
)

func registerMCPManagementRoutes(api *transport.RouterGroup, cfg *config.Config, tokens *service.MCPTokenService, roles *repository.UserRoleRepository, auth *middleware.AuthMiddleware, permissions *middleware.PermissionMiddleware) {
	permissions.RegisterPermission(model.PermissionMCPManage)
	h := handler.NewMCPManagementHandler(tokens, cfg.MCP.Enabled, path.Join("/", cfg.Server.BasePath, "mcp"), cfg.MCP.Tools)
	mcp := api.Group("/mcp")
	mcp.Use(func(c *transport.Context) {
		c.Header("Cache-Control", "private, no-store")
		c.Next()
	}, auth.RequireAccessToken())

	authorize := func(next func(*transport.Context, string)) transport.HandlerFunc {
		return func(c *transport.Context) {
			value, _ := c.Get("userUID")
			userUID, ok := value.(string)
			if !ok || userUID == "" {
				response.Unauthorized(c, "MCP account unavailable")
				return
			}
			codes, err := roles.ActivePermissionCodes(c.Request.Context(), userUID)
			if err != nil {
				logger.Log.Error("MCP management permission lookup failed", "error", err)
				response.InternalError(c, "MCP permissions unavailable")
				return
			}
			if !slices.Contains(codes, model.PermissionMCPManage) {
				response.Forbidden(c, "MCP management permission required")
				return
			}
			next(c, userUID)
		}
	}
	mcp.GET("", authorize(h.Overview))
	mcp.POST("/tokens", authorize(h.Issue))
	mcp.DELETE("/tokens/:uid", authorize(h.Revoke))
}
