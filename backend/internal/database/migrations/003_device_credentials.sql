CREATE TABLE device_credentials (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    device_id TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    token_hash BLOB NOT NULL UNIQUE CHECK(length(token_hash) = 32),
    created_at TEXT NOT NULL,
    revoked_at TEXT
);

CREATE INDEX idx_device_credentials_device_id ON device_credentials(device_id);
