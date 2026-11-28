package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"go-api-starter/internal/model"
	"go-api-starter/internal/repository"
)

const mcpTokenPrefix = "mcp_"
const mcpTokenBytes = 32

var ErrInvalidMCPToken = errors.New("invalid MCP token")
var ErrInvalidMCPTokenName = errors.New("name must contain 1 to 100 characters")
var ErrMCPAccountUnavailable = errors.New("user does not exist or is frozen")
var ErrInvalidMCPTokenUID = errors.New("a valid token UID is required")

type MCPTokenService struct {
	tokens *repository.MCPTokenRepository
}

func NewMCPTokenService(tokens *repository.MCPTokenRepository) *MCPTokenService {
	return &MCPTokenService{tokens: tokens}
}

func (s *MCPTokenService) Issue(ctx context.Context, userUID, name string, ttl time.Duration) (repository.MCPToken, string, error) {
	var token repository.MCPToken
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 100 {
		return token, "", ErrInvalidMCPTokenName
	}
	if !validPublicUID(userUID) {
		return token, "", errors.New("a valid user UID is required")
	}
	if ttl < time.Second {
		return token, "", errors.New("TTL must be at least one second")
	}

	now := time.Now().UTC()
	token = repository.MCPToken{
		UID: model.GenerateUID(), Name: name,
		CreatedAtUnix: now.Unix(), ExpiresAtUnix: now.Add(ttl).Unix(),
	}
	raw := make([]byte, mcpTokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return repository.MCPToken{}, "", fmt.Errorf("generate MCP token: %w", err)
	}
	secret := mcpTokenPrefix + base64.RawURLEncoding.EncodeToString(raw)
	created, err := s.tokens.Create(ctx, userUID, token, hashMCPToken(secret))
	if err != nil {
		return repository.MCPToken{}, "", fmt.Errorf("store MCP token: %w", err)
	}
	if !created {
		return repository.MCPToken{}, "", ErrMCPAccountUnavailable
	}
	return token, secret, nil
}

func (s *MCPTokenService) List(ctx context.Context, userUID string) ([]repository.MCPToken, error) {
	if !validPublicUID(userUID) {
		return nil, errors.New("a valid user UID is required")
	}
	return s.tokens.ListByUser(ctx, userUID)
}

func (s *MCPTokenService) Revoke(ctx context.Context, tokenUID string) (bool, error) {
	if !validPublicUID(tokenUID) {
		return false, ErrInvalidMCPTokenUID
	}
	return s.tokens.Revoke(ctx, tokenUID, time.Now())
}

func (s *MCPTokenService) RevokeForUser(ctx context.Context, userUID, tokenUID string) error {
	if !validPublicUID(tokenUID) {
		return ErrInvalidMCPTokenUID
	}
	return s.tokens.RevokeForUser(ctx, userUID, tokenUID, time.Now())
}

func (s *MCPTokenService) Authenticate(ctx context.Context, secret string) (repository.MCPTokenIdentity, error) {
	encoded, ok := strings.CutPrefix(secret, mcpTokenPrefix)
	if !ok || len(encoded) != base64.RawURLEncoding.EncodedLen(mcpTokenBytes) {
		return repository.MCPTokenIdentity{}, ErrInvalidMCPToken
	}
	if _, err := base64.RawURLEncoding.Strict().DecodeString(encoded); err != nil {
		return repository.MCPTokenIdentity{}, ErrInvalidMCPToken
	}

	identity, err := s.tokens.FindActiveIdentity(ctx, hashMCPToken(secret), time.Now())
	if errors.Is(err, sql.ErrNoRows) {
		return repository.MCPTokenIdentity{}, ErrInvalidMCPToken
	}
	return identity, err
}

func hashMCPToken(secret string) string {
	hash := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(hash[:])
}

func validPublicUID(uid string) bool {
	if len(uid) != base64.RawURLEncoding.EncodedLen(16) {
		return false
	}
	_, err := base64.RawURLEncoding.Strict().DecodeString(uid)
	return err == nil
}
