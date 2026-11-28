CREATE TABLE mcp_tokens (
    uid TEXT PRIMARY KEY NOT NULL,
    user_uid TEXT NOT NULL,
    name TEXT NOT NULL,
    token_hash TEXT NOT NULL UNIQUE,
    created_at_unix INTEGER NOT NULL,
    expires_at_unix INTEGER NOT NULL,
    revoked_at_unix INTEGER,
    FOREIGN KEY (user_uid) REFERENCES users (uid) ON DELETE CASCADE
);
CREATE INDEX mcp_tokens_user_uid_idx ON mcp_tokens (user_uid);
