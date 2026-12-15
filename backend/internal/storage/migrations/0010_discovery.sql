CREATE TABLE discovery_configuration (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    revision INTEGER NOT NULL CHECK (revision > 0),
    configuration TEXT NOT NULL
);
INSERT INTO discovery_configuration VALUES (1, 1, '{"egg_ids":[],"node_fallbacks":{}}');

CREATE TABLE discovery_snapshot (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    scope TEXT NOT NULL,
    snapshot TEXT NOT NULL
);
