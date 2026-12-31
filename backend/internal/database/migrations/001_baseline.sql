CREATE TABLE providers (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL UNIQUE,
    domain TEXT,
    launches_url TEXT,
    events_url TEXT,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE launch_statuses (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL UNIQUE
);

CREATE TABLE rocket_types (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    priority TEXT NOT NULL,
    characteristics TEXT NOT NULL,
    trajectory TEXT NOT NULL,
    events TEXT NOT NULL
);

CREATE TABLE rockets(
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL,
    rocket_type TEXT NOT NULL REFERENCES rocket_types(id),
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE (name, rocket_type)
);

CREATE TABLE rocket_aliases (
    provider_id INTEGER NOT NULL REFERENCES providers(id),
    alias TEXT NOT NULL,
    rocket_id INTEGER NOT NULL REFERENCES rockets(id),
    PRIMARY KEY (provider_id, alias)
);

CREATE INDEX idx_rocket_aliases_rocket_id ON rocket_aliases(rocket_id);

CREATE TABLE launches (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    mission_name TEXT,
    rocket_id INTEGER REFERENCES rockets(id),
    status INTEGER NOT NULL REFERENCES launch_statuses(id),
    location TEXT,
    net TEXT,
    window_start DATETIME,
    window_end DATETIME,
    has_custom_events BOOLEAN NOT NULL DEFAULT FALSE,
    has_custom_trajectory BOOLEAN NOT NULL DEFAULT FALSE,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- Custom launch telemetry
CREATE TABLE launch_telemetry (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    launch_id TEXT NOT NULL REFERENCES launches(id),
    data TEXT NOT NULL
);

-- Custom launch events
CREATE TABLE launch_events (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    launch_id TEXT NOT NULL REFERENCES launches(id),
    data TEXT NOT NULL
);

CREATE INDEX idx_launches_status ON launches(status);
CREATE INDEX idx_launches_next ON launches(net, id)
    WHERE net IS NOT NULL AND status NOT IN (4, 5);


CREATE TABLE outcomes (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    launch_id TEXT NOT NULL REFERENCES launches(id),
    result TEXT NOT NULL,
    details TEXT,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    source_timestamp TEXT,
    provider_id INTEGER REFERENCES providers(id)
);

CREATE INDEX idx_outcomes_launch_id ON outcomes(launch_id, id DESC);

CREATE TABLE devices (
    id TEXT PRIMARY KEY NOT NULL,
    display_name TEXT,
    last_heartbeat_received_at DATETIME,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE provider_sync_state (
    provider_id INTEGER PRIMARY KEY REFERENCES providers(id),
    last_success_at TEXT,
    last_attempt_at TEXT,
    last_error TEXT
);

CREATE TABLE outbox (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    topic TEXT NOT NULL,
    payload TEXT NOT NULL,
    created_at TEXT NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    published_at TEXT
);

CREATE INDEX idx_outbox_pending ON outbox(id) WHERE published_at IS NULL;