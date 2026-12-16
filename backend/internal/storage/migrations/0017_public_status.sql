CREATE TABLE public_status_configuration (
    singleton INTEGER PRIMARY KEY CHECK(singleton=1),
    revision INTEGER NOT NULL CHECK(revision>0),
    configuration TEXT NOT NULL
);
