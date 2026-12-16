ALTER TABLE pending_setup RENAME TO pending_setup_legacy;

CREATE TABLE pending_setup (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    pelican_url TEXT NOT NULL CHECK (length(pelican_url) > 0),
    pelican_secret_name TEXT NOT NULL DEFAULT '',
    router_domain TEXT NOT NULL CHECK (length(router_domain) > 0),
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    generation TEXT NOT NULL DEFAULT '',
    pelican_ciphertext TEXT NOT NULL DEFAULT '',
    CHECK ((length(pelican_secret_name) > 0) <> (length(pelican_ciphertext) > 0))
);

INSERT INTO pending_setup (id, pelican_url, pelican_secret_name, router_domain, updated_at, generation)
SELECT id, pelican_url, pelican_secret_name, router_domain, updated_at, generation
FROM pending_setup_legacy;

DROP TABLE pending_setup_legacy;
