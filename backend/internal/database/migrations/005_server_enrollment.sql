CREATE TABLE users (
    id TEXT PRIMARY KEY NOT NULL,
    email TEXT NOT NULL UNIQUE COLLATE NOCASE,
    password_hash TEXT NOT NULL,
    role TEXT NOT NULL DEFAULT 'customer' CHECK(role IN ('customer', 'admin')),
    disabled_at TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE customer_sessions (
    id TEXT PRIMARY KEY NOT NULL,
    token_hash BLOB NOT NULL UNIQUE CHECK(length(token_hash) = 32),
    csrf_hash BLOB NOT NULL UNIQUE CHECK(length(csrf_hash) = 32),
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at TEXT NOT NULL,
    created_at TEXT NOT NULL,
    revoked_at TEXT
);
CREATE INDEX idx_customer_sessions_user_id ON customer_sessions(user_id);

CREATE TABLE invitations (
    id TEXT PRIMARY KEY NOT NULL,
    email TEXT NOT NULL COLLATE NOCASE,
    verifier_hash BLOB NOT NULL UNIQUE CHECK(length(verifier_hash) = 32),
    created_by TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    used_at TEXT,
    revoked_at TEXT,
    delivery_status TEXT NOT NULL DEFAULT 'pending'
        CHECK(delivery_status IN ('pending','sent','failed')),
    created_at TEXT NOT NULL
);
CREATE INDEX idx_invitations_email ON invitations(email);

CREATE TABLE factory_devices (
    factory_id TEXT PRIMARY KEY NOT NULL,
    public_key BLOB NOT NULL CHECK(length(public_key) = 32),
    stable_device_id TEXT NOT NULL UNIQUE REFERENCES devices(id) ON DELETE RESTRICT,
    revoked_at TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE device_ownership (
    device_id TEXT PRIMARY KEY NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    owner_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    claimed_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX idx_device_ownership_owner ON device_ownership(owner_user_id);

CREATE TABLE enrollment_challenges (
    id TEXT PRIMARY KEY NOT NULL,
    factory_id TEXT NOT NULL REFERENCES factory_devices(factory_id) ON DELETE CASCADE,
    nonce_hash BLOB NOT NULL UNIQUE CHECK(length(nonce_hash) = 32),
    expires_at TEXT NOT NULL,
    consumed_at TEXT,
    created_at TEXT NOT NULL
);

CREATE TABLE enrollments (
    id TEXT PRIMARY KEY NOT NULL,
    factory_id TEXT NOT NULL REFERENCES factory_devices(factory_id),
    verifier_hash BLOB NOT NULL CHECK(length(verifier_hash) = 32),
    code_hash BLOB NOT NULL UNIQUE CHECK(length(code_hash) = 32),
    code_ciphertext BLOB NOT NULL,
    code_nonce BLOB NOT NULL,
    stable_device_id TEXT NOT NULL REFERENCES devices(id),
    owner_user_id TEXT REFERENCES users(id),
    state TEXT NOT NULL DEFAULT 'pending'
        CHECK(state IN ('pending','claimed','credentials_pending','active','expired','revoked','failed')),
    expires_at TEXT NOT NULL,
    claimed_at TEXT,
    credential_id INTEGER REFERENCES device_credentials(id),
    escrow_ciphertext BLOB,
    escrow_nonce BLOB,
    ack_token_hash BLOB CHECK(ack_token_hash IS NULL OR length(ack_token_hash) = 32),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE(factory_id, verifier_hash)
);
CREATE INDEX idx_enrollments_state ON enrollments(state, expires_at);
CREATE INDEX idx_enrollments_owner ON enrollments(owner_user_id);

CREATE TABLE broker_credentials (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    device_id TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    username TEXT NOT NULL UNIQUE,
    password_hash BLOB NOT NULL CHECK(length(password_hash) = 32),
    state TEXT NOT NULL CHECK(state IN ('pending','active','revoked')),
    created_at TEXT NOT NULL,
    revoked_at TEXT
);
CREATE INDEX idx_broker_credentials_device ON broker_credentials(device_id, state);

CREATE TABLE enrollment_audit (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    actor_type TEXT NOT NULL,
    actor_id TEXT,
    factory_id TEXT,
    device_id TEXT,
    event TEXT NOT NULL,
    details TEXT,
    created_at TEXT NOT NULL
);
