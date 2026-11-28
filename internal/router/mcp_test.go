package router

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"go-api-starter/internal/config"
	"go-api-starter/internal/model"
	"go-api-starter/internal/platform/database"
	"go-api-starter/internal/repository"
	"go-api-starter/internal/service"
)

func TestMCPRemoteToolsAndTokenLifecycle(t *testing.T) {
	db := mcpTestDB(t)
	cfg := mcpTestConfig()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)

	users := repository.NewUserRepository(db)
	username, email := "Alice", "alice@example.test"
	alice := &model.User{UID: model.GenerateUID(), LPID: "LP_ALICE", Username: &username, Email: &email}
	bob := &model.User{UID: model.GenerateUID(), LPID: "LP_BOB"}
	require.NoError(t, users.Create(ctx, alice))
	require.NoError(t, users.Create(ctx, bob))

	store := repository.NewMCPTokenRepository(db)
	tokens := service.NewMCPTokenService(store)
	token, secret, err := tokens.Issue(ctx, alice.UID, "desktop", time.Hour)
	require.NoError(t, err)
	var stored string
	require.NoError(t, db.Get(&stored, "SELECT token_hash FROM mcp_tokens WHERE uid = ?", token.UID))
	require.Len(t, stored, 64)
	require.NotEqual(t, secret, stored)

	cfg.MCP = config.MCPConfig{Enabled: true, Tools: []string{"get_my_profile", "list_users"}}
	engine, _, _ := SetupWithConfig(db, cfg)
	server := httptest.NewServer(engine)
	t.Cleanup(server.Close)
	endpoint := server.URL + "/service/mcp"

	missing := httptest.NewRequest(http.MethodPost, endpoint, nil)
	missing.Header.Set("X-Skip-Auth", "test-bypass")
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, missing)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
	require.Contains(t, rec.Header().Get("WWW-Authenticate"), "Bearer")
	require.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))

	client := sdk.NewClient(&sdk.Implementation{Name: "test-client", Version: "1"}, nil)
	session, err := client.Connect(ctx, &sdk.StreamableClientTransport{
		Endpoint: endpoint, HTTPClient: &http.Client{Transport: bearerTransport{secret}},
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })

	tools, err := session.ListTools(ctx, nil)
	require.NoError(t, err)
	require.Len(t, tools.Tools, 1)
	require.Equal(t, "get_my_profile", tools.Tools[0].Name)

	profile, err := session.CallTool(ctx, &sdk.CallToolParams{Name: "get_my_profile"})
	require.NoError(t, err)
	require.False(t, profile.IsError, "%+v", profile.Content)
	require.Equal(t, map[string]any{"uid": alice.UID, "username": "Alice"}, profile.StructuredContent)

	denied, err := session.CallTool(ctx, &sdk.CallToolParams{Name: "list_users"})
	require.NoError(t, err)
	require.True(t, denied.IsError)

	_, err = db.Exec(`
		INSERT INTO permission_spaces (id, name, created_at, updated_at) VALUES (1, 'users', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP);
		INSERT INTO permissions (id, code, name, space_id, position, value, created_at, updated_at)
			VALUES (1, 'user.read', 'Read users', 1, 0, 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP);
		INSERT INTO roles (id, name, created_at, updated_at) VALUES (1, 'member', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP);
		INSERT INTO role_permissions (role_id, permission_id, space_id, value, created_at, updated_at)
			VALUES (1, 1, 1, 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP);
	`)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO user_roles (user_id, role_id, created_at, updated_at)
		VALUES (?, 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`, alice.ID)
	require.NoError(t, err)

	tools, err = session.ListTools(ctx, nil)
	require.NoError(t, err)
	require.Len(t, tools.Tools, 2)
	require.Equal(t, "list_users", tools.Tools[1].Name)

	list, err := session.CallTool(ctx, &sdk.CallToolParams{Name: "list_users", Arguments: map[string]any{"page_size": 1}})
	require.NoError(t, err)
	require.False(t, list.IsError)
	assertPageSize(t, list, 1)

	list, err = session.CallTool(ctx, &sdk.CallToolParams{Name: "list_users"})
	require.NoError(t, err)
	require.False(t, list.IsError)
	assertPageSize(t, list, 10)

	invalid, err := session.CallTool(ctx, &sdk.CallToolParams{Name: "list_users", Arguments: map[string]any{"page_size": -1}})
	require.True(t, err != nil || invalid.IsError, "the unbounded REST page size must be rejected")

	_, err = db.Exec("UPDATE roles SET is_active = FALSE WHERE id = 1")
	require.NoError(t, err)
	denied, err = session.CallTool(ctx, &sdk.CallToolParams{Name: "list_users"})
	require.NoError(t, err)
	require.True(t, denied.IsError)
	tools, err = session.ListTools(ctx, nil)
	require.NoError(t, err)
	require.Len(t, tools.Tools, 1)

	assertStatus := func(handler http.Handler, token, path string, want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		require.Equal(t, want, res.Code, res.Body.String())
	}

	_, err = db.Exec("UPDATE users SET freezed = TRUE WHERE id = ?", alice.ID)
	require.NoError(t, err)
	assertStatus(engine, secret, endpoint, http.StatusUnauthorized)
	_, err = db.Exec("UPDATE users SET freezed = FALSE WHERE id = ?", alice.ID)
	require.NoError(t, err)

	expired, expiredSecret, err := tokens.Issue(ctx, alice.UID, "expired", time.Hour)
	require.NoError(t, err)
	_, err = db.Exec("UPDATE mcp_tokens SET expires_at_unix = 1 WHERE uid = ?", expired.UID)
	require.NoError(t, err)
	assertStatus(engine, expiredSecret, endpoint, http.StatusUnauthorized)

	items, err := tokens.List(ctx, alice.UID)
	require.NoError(t, err)
	require.Len(t, items, 2)
	revoked, err := tokens.Revoke(ctx, token.UID)
	require.NoError(t, err)
	require.True(t, revoked)
	revoked, err = tokens.Revoke(ctx, token.UID)
	require.NoError(t, err)
	require.False(t, revoked)
	assertStatus(engine, secret, endpoint, http.StatusUnauthorized)
}

func TestMCPAllowlistAndDefault(t *testing.T) {
	db := mcpTestDB(t)
	cfg := mcpTestConfig()
	ctx := context.Background()
	users := repository.NewUserRepository(db)
	user := &model.User{UID: model.GenerateUID(), LPID: "LP_TOOL_TEST"}
	require.NoError(t, users.Create(ctx, user))
	tokens := service.NewMCPTokenService(repository.NewMCPTokenRepository(db))
	_, secret, err := tokens.Issue(ctx, user.UID, "test", time.Hour)
	require.NoError(t, err)
	engine, _, _ := SetupWithConfig(db, cfg)
	req := httptest.NewRequest(http.MethodPost, "/service/mcp", nil)
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	require.Contains(t, []int{http.StatusNotFound, http.StatusMethodNotAllowed}, rec.Code)

	for _, tools := range [][]string{nil, {"unknown"}, {"get_my_profile", "get_my_profile"}} {
		cfg.MCP = config.MCPConfig{Enabled: true, Tools: tools}
		_, _, _, err := SetupChecked(db, cfg)
		require.ErrorContains(t, err, "mcp.tools")
	}

	cfg.MCP = config.MCPConfig{Enabled: true, Tools: []string{"get_my_profile"}}
	engine, _, _ = SetupWithConfig(db, cfg)
	server := httptest.NewServer(engine)
	t.Cleanup(server.Close)
	client := sdk.NewClient(&sdk.Implementation{Name: "test-client", Version: "1"}, nil)
	session, err := client.Connect(ctx, &sdk.StreamableClientTransport{
		Endpoint: server.URL + "/service/mcp", HTTPClient: &http.Client{Transport: bearerTransport{secret}},
	}, &sdk.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })
	tools, err := session.ListTools(ctx, nil)
	require.NoError(t, err)
	require.Len(t, tools.Tools, 1)
	result, err := session.CallTool(ctx, &sdk.CallToolParams{Name: "list_users"})
	require.True(t, err != nil || result.IsError, "the disabled tool must be inaccessible")

	rest := httptest.NewRequest(http.MethodGet, "/service/api/v1/users/me", nil)
	rest.Header.Set("Authorization", "Bearer "+secret)
	rec = httptest.NewRecorder()
	engine.ServeHTTP(rec, rest)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
}

func assertPageSize(t *testing.T, result *sdk.CallToolResult, expected int) {
	t.Helper()
	page, ok := result.StructuredContent.(map[string]any)
	require.True(t, ok)
	require.Equal(t, fmt.Sprint(expected), fmt.Sprint(page["page_size"]))
}

func mcpTestDB(t *testing.T) *sqlx.DB {
	t.Helper()
	db, err := database.InitFromConfig(config.DatabaseConfig{Driver: "sqlite", Path: ":memory:", MaxOpenConns: 1})
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	schema, err := os.ReadFile("../../db/schema.sql")
	require.NoError(t, err)
	_, err = db.Exec(string(schema))
	require.NoError(t, err)
	return db
}

func mcpTestConfig() *config.Config {
	return &config.Config{
		App:      config.AppConfig{Env: "development", Name: "test", JWTSecret: "test"},
		Server:   config.ServerConfig{BasePath: "/service"},
		Database: config.DatabaseConfig{Driver: "sqlite"},
		SkipAuth: config.SkipAuthConfig{
			HeaderName: "X-Skip-Auth", Secret: "test-bypass", Paths: []string{"/service/mcp"},
		},
		RateLimit: config.RateLimitConfig{FallbackRPS: 1000, FallbackBurst: 1000},
	}
}

type bearerTransport struct{ secret string }

func (t bearerTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	request = request.Clone(request.Context())
	request.Header.Set("Authorization", "Bearer "+t.secret)
	return http.DefaultTransport.RoundTrip(request)
}
