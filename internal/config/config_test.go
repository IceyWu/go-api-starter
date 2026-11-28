package config

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestLoadAppliesProfileAndEnvironmentOverrides(t *testing.T) {
	t.Setenv("CONFIG_FILE", "../../config/config.yaml")
	t.Setenv("APP_ENV", "development")
	t.Setenv("GO_API_SERVER__PORT", "9123")
	t.Setenv("GO_API_DATABASE__PORT", "3307")
	t.Setenv("GO_API_DATABASE__CONNECT_TIMEOUT", "7")
	t.Setenv("GO_API_DATABASE__READ_TIMEOUT", "21")
	t.Setenv("GO_API_DATABASE__WRITE_TIMEOUT", "22")
	t.Setenv("GO_API_REDIS__ENABLED", "true")
	t.Setenv("GO_API_SKIP_AUTH__PATHS", "/api/v1/test/callback,/api/v1/test/hooks/*/complete")

	t.Setenv("GO_API_MCP__ENABLED", "true")
	t.Setenv("GO_API_MCP__TOOLS", "get_my_profile, list_users")

	cfg := Load()

	if want := []string{"get_my_profile", "list_users"}; !cfg.MCP.Enabled || !reflect.DeepEqual(cfg.MCP.Tools, want) {
		t.Fatalf("expected MCP overrides, got %#v", cfg.MCP)
	}
	if cfg.App.Env != "development" {
		t.Fatalf("expected development profile, got %q", cfg.App.Env)
	}
	if cfg.Server.Port != "9123" {
		t.Fatalf("expected environment override for server.port, got %q", cfg.Server.Port)
	}
	if cfg.Database.Port != 3307 {
		t.Fatalf("expected environment override for database.port, got %d", cfg.Database.Port)
	}
	if !cfg.Redis.Enabled {
		t.Fatal("expected environment override for redis.enabled")
	}
	if cfg.Database.ConnectTimeout != 7 || cfg.Database.ReadTimeout != 21 || cfg.Database.WriteTimeout != 22 {
		t.Fatal("database timeout overrides were not applied")
	}
	if want := []string{"/api/v1/test/callback", "/api/v1/test/hooks/*/complete"}; !reflect.DeepEqual(cfg.SkipAuth.Paths, want) {
		t.Fatalf("expected comma-separated skip auth paths, got %#v", cfg.SkipAuth.Paths)
	}
}

func TestEnvironmentFilesUseSameKeysAndOrder(t *testing.T) {
	var expected []string
	for _, name := range []string{".env.example", ".env.dev", ".env.prod"} {
		contents, err := os.ReadFile("../../" + name)
		if os.IsNotExist(err) && name != ".env.example" {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		keys := []string{}
		seen := map[string]bool{}
		hasComment := false
		for _, line := range strings.Split(string(contents), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			if strings.HasPrefix(line, "#") {
				hasComment = true
				continue
			}
			if !hasComment {
				t.Fatalf("%s is missing environment variable comments", name)
			}
			key, _, ok := strings.Cut(line, "=")
			if !ok {
				t.Fatalf("%s contains an invalid environment assignment", name)
			}
			if seen[key] {
				t.Fatalf("%s contains duplicate key %q", name, key)
			}
			seen[key] = true
			keys = append(keys, key)
		}
		if expected == nil {
			expected = keys
			continue
		}
		if !reflect.DeepEqual(keys, expected) {
			t.Fatalf("%s keys/order differ from .env.example", name)
		}
	}
}

func TestProductionValidationRejectsInsecureDefaults(t *testing.T) {
	cfg := &Config{
		App: AppConfig{
			Env:                 "production",
			JWTSecret:           "your-secret-key-change-in-production",
			DocsUser:            "admin",
			DocsPassword:        "admin123",
			AdminPassword:       "123456",
			DefaultUserPassword: "123456",
		},
		Server:   ServerConfig{Port: "8080"},
		Database: DatabaseConfig{Driver: "mysql"},
		CORS:     CORSConfig{},
		Transcoding: TranscodingConfig{
			Enabled:       false,
			MPSRegion:     "",
			MPSPipelineID: "",
		},
	}

	errs := cfg.Validate()
	if !errs.HasErrors() {
		t.Fatal("expected insecure production defaults to be rejected")
	}
	for _, field := range []string{"app.jwt_secret", "app.docs_password", "app.admin_password", "app.default_user_password"} {
		found := false
		for _, err := range errs {
			if err.Field == field {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected validation error for %s, got %v", field, errs)
		}
	}
}

func TestProductionValidationAcceptsSecureOverrides(t *testing.T) {
	cfg := &Config{
		App: AppConfig{
			Env:                 "production",
			JWTSecret:           "secure-jwt-secret-that-is-at-least-32-chars",
			DocsUser:            "docs-admin",
			DocsPassword:        "secure-docs-password",
			AdminPassword:       "secure-admin-password",
			DefaultUserPassword: "secure-default-password",
		},
		Server:   ServerConfig{Port: "8080"},
		Database: DatabaseConfig{Driver: "mysql", Host: "db.example.com", Password: "secure-db-password"},
		CORS:     CORSConfig{AllowOrigins: []string{"*"}},
		Transcoding: TranscodingConfig{
			Enabled:       false,
			MPSRegion:     "",
			MPSPipelineID: "",
		},
	}

	if errs := cfg.Validate(); errs.HasErrors() {
		t.Fatalf("expected secure production configuration without MPS to pass, got %v", errs)
	}
}

func TestProductionValidationAllowsWildcardCORS(t *testing.T) {
	cfg := &Config{
		App: AppConfig{
			Env:                 "production",
			JWTSecret:           "secure-jwt-secret-that-is-at-least-32-chars",
			DocsUser:            "docs-admin",
			DocsPassword:        "secure-docs-password",
			AdminPassword:       "secure-admin-password",
			DefaultUserPassword: "secure-default-password",
		},
		Server:   ServerConfig{Port: "8080"},
		Database: DatabaseConfig{Driver: "mysql", Host: "db.example.com", Password: "secure-db-password"},
		CORS:     CORSConfig{AllowOrigins: []string{"*"}},
	}
	if errs := cfg.Validate(); errs.HasErrors() {
		t.Fatalf("expected wildcard CORS configuration to pass, got %v", errs)
	}
	cfg.CORS.AllowOrigins = nil
	if errs := cfg.Validate(); errs.HasErrors() {
		t.Fatalf("expected omitted CORS origins to use the unrestricted default, got %v", errs)
	}
}

func TestProductionValidationRequiresMPSWhenEnabled(t *testing.T) {
	cfg := &Config{
		App: AppConfig{
			Env:                 "production",
			JWTSecret:           "secure-jwt-secret-that-is-at-least-32-chars",
			DocsUser:            "docs-admin",
			DocsPassword:        "secure-docs-password",
			AdminPassword:       "secure-admin-password",
			DefaultUserPassword: "secure-default-password",
		},
		Server:   ServerConfig{Port: "8080"},
		Database: DatabaseConfig{Driver: "sqlite"},
		CORS:     CORSConfig{AllowOrigins: []string{"https://app.example.com"}},
		Transcoding: TranscodingConfig{
			Enabled:       true,
			MPSRegion:     "",
			MPSPipelineID: "pipeline-id",
		},
	}

	errs := cfg.Validate()
	for _, err := range errs {
		if err.Field == "transcoding.mps_region" {
			return
		}
	}
	t.Fatalf("expected MPS region validation error, got %v", errs)
}
