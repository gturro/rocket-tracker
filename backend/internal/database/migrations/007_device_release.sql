CREATE TABLE device_releases (
    id TEXT PRIMARY KEY NOT NULL,
    device_id TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    owner_user_id TEXT NOT NULL REFERENCES users(id),
    created_at TEXT NOT NULL,
    completed_at TEXT
);
CREATE UNIQUE INDEX idx_pending_device_release ON device_releases(device_id) WHERE completed_at IS NULL;

DELETE FROM device_ownership
WHERE EXISTS (
    SELECT 1 FROM enrollments e
    WHERE e.stable_device_id=device_ownership.device_id
      AND e.owner_user_id=device_ownership.owner_user_id
      AND e.state IN ('claimed','credentials_pending')
)
AND NOT EXISTS (
    SELECT 1 FROM enrollments e
    WHERE e.stable_device_id=device_ownership.device_id AND e.state='active'
);
