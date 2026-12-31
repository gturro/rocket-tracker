CREATE TABLE device_releases_new (
    id TEXT PRIMARY KEY NOT NULL,
    device_id TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    owner_user_id TEXT REFERENCES users(id),
    created_at TEXT NOT NULL,
    completed_at TEXT
);
INSERT INTO device_releases_new(id,device_id,owner_user_id,created_at,completed_at)
    SELECT id,device_id,owner_user_id,created_at,completed_at FROM device_releases;
DROP TABLE device_releases;
ALTER TABLE device_releases_new RENAME TO device_releases;
CREATE UNIQUE INDEX idx_pending_device_release ON device_releases(device_id) WHERE completed_at IS NULL;
