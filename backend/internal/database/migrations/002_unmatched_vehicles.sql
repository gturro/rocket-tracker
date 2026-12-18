CREATE TABLE unmatched_vehicles (
    provider_id INTEGER NOT NULL REFERENCES providers(id),
    vehicle_name TEXT NOT NULL,
    first_seen_at TEXT NOT NULL,
    last_seen_at TEXT NOT NULL,
    PRIMARY KEY (provider_id, vehicle_name)
);
