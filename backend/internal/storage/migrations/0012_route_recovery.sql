CREATE TABLE route_recovery (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    started_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
