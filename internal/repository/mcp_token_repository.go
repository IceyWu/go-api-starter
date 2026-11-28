package repository

import (
	"context"
	"database/sql"
	"time"

	"github.com/jmoiron/sqlx"
)

// MCPToken is the metadata an operator can list without accessing token hashes.
type MCPToken struct {
	UID           string        `db:"uid"`
	Name          string        `db:"name"`
	CreatedAtUnix int64         `db:"created_at_unix"`
	ExpiresAtUnix int64         `db:"expires_at_unix"`
	RevokedAtUnix sql.NullInt64 `db:"revoked_at_unix"`
}

type MCPTokenIdentity struct {
	TokenUID string `db:"token_uid"`
	UserUID  string `db:"user_uid"`
}

type MCPTokenRepository struct {
	db *sqlx.DB
}

func NewMCPTokenRepository(db *sqlx.DB) *MCPTokenRepository {
	return &MCPTokenRepository{db: db}
}

func (r *MCPTokenRepository) Create(ctx context.Context, userUID string, token MCPToken, hash string) (bool, error) {
	result, err := r.db.ExecContext(ctx, `
		INSERT INTO mcp_tokens (uid, user_uid, name, token_hash, created_at_unix, expires_at_unix)
		SELECT ?, uid, ?, ?, ?, ? FROM users WHERE uid = ? AND freezed = FALSE`,
		token.UID, token.Name, hash, token.CreatedAtUnix, token.ExpiresAtUnix, userUID)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected == 1, err
}

func (r *MCPTokenRepository) ListByUser(ctx context.Context, userUID string) ([]MCPToken, error) {
	var tokens []MCPToken
	err := r.db.SelectContext(ctx, &tokens, `
		SELECT uid, name, created_at_unix, expires_at_unix, revoked_at_unix
		FROM mcp_tokens WHERE user_uid = ? ORDER BY created_at_unix DESC, uid`, userUID)
	return tokens, err
}

func (r *MCPTokenRepository) Revoke(ctx context.Context, uid string, now time.Time) (bool, error) {
	result, err := r.db.ExecContext(ctx,
		`UPDATE mcp_tokens SET revoked_at_unix = ? WHERE uid = ? AND revoked_at_unix IS NULL`, now.Unix(), uid)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected == 1, err
}

func (r *MCPTokenRepository) RevokeForUser(ctx context.Context, userUID, uid string, now time.Time) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE mcp_tokens SET revoked_at_unix = ? WHERE uid = ? AND user_uid = ? AND revoked_at_unix IS NULL`,
		now.Unix(), uid, userUID)
	return err
}

func (r *MCPTokenRepository) FindActiveIdentity(ctx context.Context, hash string, now time.Time) (MCPTokenIdentity, error) {
	var identity MCPTokenIdentity
	err := r.db.GetContext(ctx, &identity, `
		SELECT t.uid AS token_uid, u.uid AS user_uid
		FROM mcp_tokens t JOIN users u ON u.uid = t.user_uid
		WHERE t.token_hash = ? AND t.revoked_at_unix IS NULL AND t.expires_at_unix > ? AND u.freezed = FALSE`,
		hash, now.Unix())
	return identity, err
}
