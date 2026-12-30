CREATE TABLE factory_devices_p256 (
    factory_id TEXT PRIMARY KEY NOT NULL,
    public_key BLOB NOT NULL CHECK(length(public_key) = 65),
    stable_device_id TEXT NOT NULL UNIQUE REFERENCES devices(id) ON DELETE RESTRICT,
    revoked_at TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

-- Existing Ed25519 records cannot be converted to P-256; fail instead of deleting them.
INSERT INTO factory_devices_p256
    SELECT factory_id, public_key, stable_device_id, revoked_at, created_at, updated_at
    FROM factory_devices;
DROP TABLE factory_devices;
ALTER TABLE factory_devices_p256 RENAME TO factory_devices;
