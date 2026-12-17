CREATE TABLE dns_pending_operations (
    scope TEXT NOT NULL REFERENCES dns_scopes(id),
    name TEXT NOT NULL,
    kind TEXT NOT NULL,
    action TEXT NOT NULL CHECK (action IN ('create','update','delete','legacy')),
    before_record TEXT NOT NULL DEFAULT '',
    after_record TEXT NOT NULL DEFAULT '',
    provider_id TEXT NOT NULL DEFAULT '',
    acknowledged INTEGER NOT NULL DEFAULT 0,
    fingerprint TEXT NOT NULL DEFAULT '',
    PRIMARY KEY(scope,name,kind)
);

-- Earlier candidate builds marked an entire scope while waiting for readback.
-- Preserve evidence for tracked records without holding up unsubmitted names.
INSERT INTO dns_pending_operations (scope,name,kind,action,provider_id,acknowledged,fingerprint)
    SELECT o.scope,o.name,o.kind,'legacy',o.provider_id,o.provider_id<>'',o.fingerprint
    FROM dns_owned_records o JOIN dns_scopes s ON s.id=o.scope WHERE s.state='verification_pending';

ALTER TABLE dns_activity ADD COLUMN provider TEXT NOT NULL DEFAULT '';
ALTER TABLE dns_activity ADD COLUMN hostname TEXT NOT NULL DEFAULT '';
ALTER TABLE dns_activity ADD COLUMN record_type TEXT NOT NULL DEFAULT '';
ALTER TABLE dns_activity ADD COLUMN operation TEXT NOT NULL DEFAULT '';
ALTER TABLE dns_activity ADD COLUMN before_value TEXT NOT NULL DEFAULT '';
ALTER TABLE dns_activity ADD COLUMN after_value TEXT NOT NULL DEFAULT '';
