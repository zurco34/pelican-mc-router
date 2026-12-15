CREATE TABLE management_configuration (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    revision INTEGER NOT NULL CHECK (revision > 0),
    options TEXT,
    state TEXT NOT NULL CHECK (state IN ('unchanged','pending','applied','failed')),
    changed_at TEXT NOT NULL
);
INSERT INTO management_configuration VALUES (1,1,NULL,'unchanged','0001-01-01T00:00:00Z');
CREATE TABLE configuration_history (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    occurred_at TEXT NOT NULL,
    revision INTEGER NOT NULL,
    state TEXT NOT NULL CHECK (state IN ('pending','applied','failed'))
);
