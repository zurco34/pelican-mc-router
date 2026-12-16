CREATE TABLE notification_channels (
    channel TEXT PRIMARY KEY CHECK (channel IN ('discord', 'http')),
    configuration TEXT NOT NULL,
    ciphertext TEXT NOT NULL,
    revision INTEGER NOT NULL CHECK (revision > 0)
);
CREATE TABLE notification_states (
    subject TEXT PRIMARY KEY,
    state TEXT NOT NULL,
    changed_at INTEGER NOT NULL
);
CREATE INDEX notification_states_age ON notification_states(changed_at);
CREATE TABLE notification_queue (
    channel TEXT NOT NULL REFERENCES notification_channels(channel),
    event TEXT NOT NULL,
    count INTEGER NOT NULL CHECK (count >= 0),
    due INTEGER NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY(channel,event)
);
CREATE TABLE notification_history (
    id INTEGER PRIMARY KEY,
    channel TEXT NOT NULL,
    event TEXT NOT NULL,
    count INTEGER NOT NULL,
    at INTEGER NOT NULL,
    outcome TEXT NOT NULL
);
