package handler

import (
	"errors"
	"net/http"
	"time"

	"go-api-starter/internal/platform/logger"
	"go-api-starter/internal/platform/response"
	"go-api-starter/internal/repository"
	"go-api-starter/internal/service"
	"go-api-starter/internal/transport"
)

type MCPManagementHandler struct {
	tokens       *service.MCPTokenService
	enabled      bool
	endpointPath string
	tools        []string
}

func NewMCPManagementHandler(tokens *service.MCPTokenService, enabled bool, endpointPath string, tools []string) *MCPManagementHandler {
	exposedTools := []string{}
	if enabled {
		exposedTools = append(exposedTools, tools...)
	}
	return &MCPManagementHandler{tokens: tokens, enabled: enabled, endpointPath: endpointPath, tools: exposedTools}
}

type mcpTokenMetadata struct {
	UID       string     `json:"uid"`
	Name      string     `json:"name"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt time.Time  `json:"expires_at"`
	RevokedAt *time.Time `json:"revoked_at"`
}

func tokenMetadata(token repository.MCPToken) mcpTokenMetadata {
	result := mcpTokenMetadata{
		UID: token.UID, Name: token.Name,
		CreatedAt: time.Unix(token.CreatedAtUnix, 0).UTC(),
		ExpiresAt: time.Unix(token.ExpiresAtUnix, 0).UTC(),
	}
	if token.RevokedAtUnix.Valid {
		revoked := time.Unix(token.RevokedAtUnix.Int64, 0).UTC()
		result.RevokedAt = &revoked
	}
	return result
}

func (h *MCPManagementHandler) Overview(c *transport.Context, userUID string) {
	tokens, err := h.tokens.List(c.Request.Context(), userUID)
	if err != nil {
		logger.Log.Error("MCP token list failed", "error", err)
		response.InternalError(c, "MCP token list unavailable")
		return
	}
	items := make([]mcpTokenMetadata, 0, len(tokens))
	for _, token := range tokens {
		items = append(items, tokenMetadata(token))
	}
	response.Success(c, struct {
		Enabled      bool               `json:"enabled"`
		EndpointPath string             `json:"endpoint_path"`
		Tools        []string           `json:"tools"`
		Tokens       []mcpTokenMetadata `json:"tokens"`
	}{h.enabled, h.endpointPath, h.tools, items})
}

func (h *MCPManagementHandler) Issue(c *transport.Context, userUID string) {
	if !h.enabled {
		response.Conflict(c, "MCP is disabled")
		return
	}
	var input struct {
		Name    string `json:"name"`
		TTLDays int    `json:"ttl_days"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || input.TTLDays < 1 || input.TTLDays > 90 {
		response.BadRequest(c, "ttl_days must be an integer between 1 and 90")
		return
	}
	token, secret, err := h.tokens.Issue(c.Request.Context(), userUID, input.Name, time.Duration(input.TTLDays)*24*time.Hour)
	switch {
	case errors.Is(err, service.ErrInvalidMCPTokenName):
		response.BadRequest(c, err.Error())
	case errors.Is(err, service.ErrMCPAccountUnavailable):
		response.Forbidden(c, "MCP account unavailable")
	case err != nil:
		logger.Log.Error("MCP token issue failed", "error", err)
		response.InternalError(c, "MCP token issuance unavailable")
	default:
		response.Created(c, struct {
			Token  mcpTokenMetadata `json:"token"`
			Secret string           `json:"secret"`
		}{tokenMetadata(token), secret})
	}
}

func (h *MCPManagementHandler) Revoke(c *transport.Context, userUID string) {
	err := h.tokens.RevokeForUser(c.Request.Context(), userUID, c.Param("uid"))
	switch {
	case errors.Is(err, service.ErrInvalidMCPTokenUID):
		response.BadRequest(c, err.Error())
	case err != nil:
		logger.Log.Error("MCP token revoke failed", "error", err)
		response.Error(c, http.StatusInternalServerError, "MCP token revocation unavailable")
	default:
		response.NoContent(c)
	}
}
