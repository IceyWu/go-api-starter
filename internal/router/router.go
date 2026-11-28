package router

import (
	"context"
	"errors"
	"github.com/danielgtaylor/huma/v2"
	humachi "github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/jmoiron/sqlx"
	"net/http"
	"net/http/pprof"
	"strings"
	"time"

	"go-api-starter/internal/transport"
	"golang.org/x/time/rate"

	"go-api-starter/docs"
	"go-api-starter/internal/config"
	"go-api-starter/internal/container"
	"go-api-starter/internal/handler"
	"go-api-starter/internal/mcp"
	"go-api-starter/internal/middleware"
	"go-api-starter/internal/platform/llmstxt"
	"go-api-starter/internal/platform/metrics"
	"go-api-starter/internal/repository"
	"go-api-starter/internal/service"
)

// Setup configures and returns the router, permission middleware, and DI container.
func Setup(db *sqlx.DB) (*transport.Engine, *middleware.PermissionMiddleware, *container.Container) {
	return SetupWithConfig(db, config.GetConfig())
}

// SetupWithConfig builds an isolated application with the supplied configuration.
func SetupWithConfig(db *sqlx.DB, cfg *config.Config) (*transport.Engine, *middleware.PermissionMiddleware, *container.Container) {
	r, permMw, c, err := SetupChecked(db, cfg)
	if err != nil {
		panic(err)
	}
	return r, permMw, c
}

// SetupChecked reports startup configuration errors to the caller.
func SetupChecked(db *sqlx.DB, cfg *config.Config) (*transport.Engine, *middleware.PermissionMiddleware, *container.Container, error) {
	if cfg == nil {
		return nil, nil, nil, errors.New("router: configuration is required")
	}
	r := transport.New()
	humaConfig := huma.DefaultConfig("go-api-starter", "2.0.0")
	// The public OpenAPI document is the complete checked-in contract below.
	// Keep Huma's generated diagnostic document separate to avoid exposing a
	// partial spec while legacy operations are being migrated to typed Huma ops.
	humaConfig.OpenAPIPath = "/huma-openapi"
	humaAPI := humachi.New(r.Chi(), humaConfig)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "system-ping",
		Method:      http.MethodGet,
		Path:        "/api/v1/system/ping",
		Summary:     "System ping",
		Description: "检查 API 服务是否正常运行",
		Tags:        []string{"System"},
	}, func(context.Context, *struct{}) (*struct {
		Body struct {
			Status string `json:"status"`
		}
	}, error) {
		return &struct {
			Body struct {
				Status string `json:"status"`
			}
		}{Body: struct {
			Status string `json:"status"`
		}{Status: "ok"}}, nil
	})
	httpMetrics := metrics.New()

	c := container.NewContainer(db, cfg)

	// Core middleware
	r.Use(middleware.RequestID())
	r.Use(middleware.BodyLimit(10 << 20)) // 10MB default body limit
	r.Use(middleware.SecurityHeaders())
	r.Use(middleware.Logger())
	r.Use(httpMetrics.Middleware())

	// Compression and CORS are implemented by the internal transport adapter.
	r.Use(transport.Gzip())
	// Recovery and error responses must finish before the compressed writer closes.
	r.Use(middleware.Recovery())
	r.Use(middleware.ErrorHandler())
	allowHeaders := append([]string(nil), cfg.CORS.AllowHeaders...)
	if cfg.SkipAuth.HeaderName != "" && cfg.SkipAuth.Secret != "" {
		allowHeaders = append(allowHeaders, cfg.SkipAuth.HeaderName)
	}
	r.Use(transport.CORS(cfg.CORS.AllowOrigins, cfg.CORS.AllowMethods, allowHeaders))
	// Chi only dispatches middleware after a method matches. Register a catch-all
	// OPTIONS route so browser preflight requests receive CORS headers instead of
	// a 405 before the CORS middleware can run.
	r.OPTIONS("/*", transport.CORS(cfg.CORS.AllowOrigins, cfg.CORS.AllowMethods, allowHeaders))

	// Rate limiting
	if cfg.Redis.Enabled {
		redisRateLimiter := middleware.NewMultiLevelRateLimiter(c.CacheBackend()).
			SetGlobalLimit(cfg.RateLimit.GlobalPerMinute, time.Minute).
			SetUserLimit(cfg.RateLimit.UserPerMinute, time.Minute).
			SetEndpointLimit("/api/v1/auth/login", cfg.RateLimit.LoginPerMinute, time.Minute)
		r.Use(redisRateLimiter.RateLimit())
	} else {
		rateLimiter := middleware.NewRateLimiter(rate.Limit(cfg.RateLimit.FallbackRPS), cfg.RateLimit.FallbackBurst)
		r.Use(rateLimiter.RateLimit())
	}

	// pprof in development
	if cfg != nil && cfg.App.Env == "development" {
		r.GET("/debug/pprof/", transport.WrapH(http.HandlerFunc(pprof.Index)))
		r.GET("/debug/pprof/cmdline", transport.WrapH(http.HandlerFunc(pprof.Cmdline)))
		r.GET("/debug/pprof/profile", transport.WrapH(http.HandlerFunc(pprof.Profile)))
		r.GET("/debug/pprof/symbol", transport.WrapH(http.HandlerFunc(pprof.Symbol)))
		r.GET("/debug/pprof/trace", transport.WrapH(http.HandlerFunc(pprof.Trace)))
	}

	// Build shared middleware
	authMw := middleware.NewAuthMiddleware(c.JWTSecret(), c.AuthService(), c.UserRepository(), cfg.SkipAuth.HeaderName, cfg.SkipAuth.Secret, cfg.SkipAuth.Paths)
	permMw := middleware.NewPermissionMiddleware(c.PermissionService())

	// Global base path group (configurable with GO_API_SERVER__BASE_PATH).
	base := r.Group(cfg.Server.BasePath)

	// Health check routes (no auth)
	base.GET("/health", c.HealthHandler().Health)
	base.GET("/health/ready", c.HealthHandler().Ready)
	base.GET("/metrics", transport.WrapH(httpMetrics.Handler()))

	// Static files (logo, favicon)
	base.StaticFile("/logo.svg", "./public/logo.svg")
	base.StaticFile("/favicon.ico", "./public/favicon.ico")

	tokens := service.NewMCPTokenService(repository.NewMCPTokenRepository(db))
	roles := repository.NewUserRoleRepository(db)
	if cfg.MCP.Enabled {
		mcpHandler, err := mcp.NewHandler(cfg.App.Name, cfg.MCP.Tools, tokens, c.UserService(), roles.ActivePermissionCodes)
		if err != nil {
			return nil, nil, nil, err
		}
		wrapped := transport.WrapH(mcpHandler)
		base.GET("/mcp", wrapped)
		base.POST("/mcp", wrapped)
		base.DELETE("/mcp", wrapped)
	}

	// API routes
	api := base.Group("/api/v1")

	// Register module routes
	registerAuthRoutes(api, c, authMw)
	registerUserRoutes(api, c, authMw, permMw)
	registerFileRoutes(api, c, authMw)
	registerPermissionRoutes(api, c, authMw, permMw)
	registerVerificationRoutes(api, c)
	registerMCPManagementRoutes(api, cfg, tokens, roles, authMw, permMw)

	// WebSocket route
	registerWsRoutes(base, c)

	// Documentation routes (protected by Basic Auth)
	docsAuth := transport.BasicAuth(transport.Accounts{
		cfg.App.DocsUser: cfg.App.DocsPassword,
	})
	openAPIDoc := func(c *transport.Context) {
		scheme := "http"
		if c.Request.TLS != nil || strings.EqualFold(strings.TrimSpace(strings.Split(c.GetHeader("X-Forwarded-Proto"), ",")[0]), "https") {
			scheme = "https"
		}
		c.Data(200, "application/json; charset=utf-8", []byte(docs.ReadDocForRequest(c.Request.Host, cfg.Server.BasePath, scheme)))
	}
	base.GET("/openapi.json", openAPIDoc)
	// Backward-compatible alias for existing clients.
	base.GET("/swagger/doc.json", docsAuth, openAPIDoc)
	base.GET("/docs", docsAuth, handler.DocsHandler)

	// LLMs.txt routes (public, for AI consumption)
	llmsHandler := llmstxt.NewHandler(docs.ReadDoc(), llmstxt.Config{
		BaseURL: "", // 空值表示使用请求时的 Host 动态生成
	})
	llmsHandler.RegisterRoutes(base)

	return r, permMw, c, nil
}
