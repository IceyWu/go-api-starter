CREATE TABLE mcp_tokens (
    uid VARCHAR(22) PRIMARY KEY,
    user_uid VARCHAR(255) NOT NULL,
    name VARCHAR(100) NOT NULL,
    token_hash CHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL UNIQUE,
    created_at_unix BIGINT NOT NULL,
    expires_at_unix BIGINT NOT NULL,
    revoked_at_unix BIGINT,
    INDEX mcp_tokens_user_uid_idx (user_uid),
    CONSTRAINT mcp_tokens_user_uid_fk FOREIGN KEY (user_uid) REFERENCES users (uid) ON DELETE CASCADE
);
