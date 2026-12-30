ALTER TABLE broker_credentials ADD COLUMN sync_generation INTEGER NOT NULL DEFAULT 0;
ALTER TABLE broker_credentials ADD COLUMN synced_generation INTEGER NOT NULL DEFAULT 0;
ALTER TABLE broker_credentials ADD COLUMN sync_attempts INTEGER NOT NULL DEFAULT 0;
ALTER TABLE broker_credentials ADD COLUMN sync_next_attempt_at TEXT NOT NULL DEFAULT '';
ALTER TABLE broker_credentials ADD COLUMN sync_error TEXT;
ALTER TABLE broker_credentials ADD COLUMN sync_lease_until TEXT;

CREATE INDEX idx_broker_credentials_sync
    ON broker_credentials(sync_generation, synced_generation, sync_next_attempt_at);
