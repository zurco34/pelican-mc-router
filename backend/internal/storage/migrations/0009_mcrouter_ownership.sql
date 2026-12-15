CREATE TABLE mcrouter_owned_routes (
    backend_scope TEXT NOT NULL,
    hostname TEXT NOT NULL,
    previous_target TEXT NOT NULL,
    target TEXT NOT NULL,
    PRIMARY KEY (backend_scope, hostname)
);
