CREATE TABLE dns_configuration (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    revision INTEGER NOT NULL DEFAULT 0,
    document TEXT NOT NULL,
    credential TEXT NOT NULL,
    ownership_marker TEXT NOT NULL,
    state TEXT NOT NULL DEFAULT 'disabled',
    checked_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE dns_owned_records (
    zone TEXT NOT NULL,
    name TEXT NOT NULL,
    kind TEXT NOT NULL,
    provider_id TEXT NOT NULL,
    PRIMARY KEY(zone,name,kind)
);
