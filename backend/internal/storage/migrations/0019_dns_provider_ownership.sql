CREATE TABLE dns_accounts (
    id TEXT PRIMARY KEY,
    provider TEXT NOT NULL,
    label TEXT NOT NULL,
    credential TEXT NOT NULL DEFAULT '',
    enabled INTEGER NOT NULL DEFAULT 1,
    revision INTEGER NOT NULL DEFAULT 0,
    checked_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE dns_scopes (
    id TEXT PRIMARY KEY,
    account TEXT NOT NULL REFERENCES dns_accounts(id),
    zone_name TEXT NOT NULL DEFAULT '',
    revision INTEGER NOT NULL DEFAULT 0,
    document TEXT NOT NULL,
    ownership_marker TEXT NOT NULL,
    state TEXT NOT NULL DEFAULT 'disabled',
    checked_at INTEGER NOT NULL DEFAULT 0
);

CREATE UNIQUE INDEX dns_scope_zone ON dns_scopes(zone_name) WHERE zone_name <> '';

INSERT INTO dns_accounts (id,provider,label,credential)
    SELECT 'default','cloudflare','Cloudflare',credential FROM dns_configuration WHERE singleton=1;
INSERT INTO dns_scopes (id,account,zone_name,revision,document,ownership_marker,state,checked_at)
    SELECT 'default','default',lower(rtrim(json_extract(document,'$.zone_name'),'.')),revision,document,
           ownership_marker,state,checked_at FROM dns_configuration WHERE singleton=1;

ALTER TABLE dns_owned_records RENAME TO dns_owned_records_legacy;

CREATE TABLE dns_owned_records (
    scope TEXT NOT NULL REFERENCES dns_scopes(id),
    name TEXT NOT NULL,
    kind TEXT NOT NULL,
    provider_id TEXT NOT NULL,
    fingerprint TEXT NOT NULL DEFAULT '',
    PRIMARY KEY(scope,name,kind)
);

INSERT INTO dns_owned_records (scope,name,kind,provider_id)
    SELECT 'default',name,kind,provider_id FROM dns_owned_records_legacy;

DROP TABLE dns_owned_records_legacy;
DROP TABLE dns_configuration;

CREATE TABLE dns_activity (
    sequence INTEGER PRIMARY KEY,
    scope TEXT NOT NULL,
    outcome TEXT NOT NULL,
    happened_at INTEGER NOT NULL
);
