CREATE TABLE monitoring_buckets (
    server_id TEXT NOT NULL,
    bucket INTEGER NOT NULL,
    online INTEGER NOT NULL DEFAULT 0,
    offline INTEGER NOT NULL DEFAULT 0,
    unknown INTEGER NOT NULL DEFAULT 0,
    players_sum INTEGER NOT NULL DEFAULT 0,
    players_samples INTEGER NOT NULL DEFAULT 0,
    latency_sum INTEGER NOT NULL DEFAULT 0,
    latency_samples INTEGER NOT NULL DEFAULT 0,
    outage_seconds INTEGER NOT NULL DEFAULT 0,
    routing_failures INTEGER NOT NULL DEFAULT 0,
    discovery_failures INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (server_id, bucket)
) WITHOUT ROWID;

CREATE INDEX monitoring_buckets_retention ON monitoring_buckets (bucket, server_id);

CREATE TABLE monitoring_latest (
    server_id TEXT PRIMARY KEY,
    target_fingerprint TEXT NOT NULL,
    checked_at INTEGER NOT NULL,
    state TEXT NOT NULL CHECK (state IN ('online', 'offline', 'unknown')),
    state_since INTEGER NOT NULL,
    last_success INTEGER NOT NULL,
    last_failure INTEGER NOT NULL
);
