ALTER TABLE route_policies ADD COLUMN server_configuration TEXT;

CREATE TABLE route_policy_revisions (
    server_uuid TEXT PRIMARY KEY NOT NULL,
    revision INTEGER NOT NULL CHECK (revision > 0)
);

CREATE TRIGGER remember_deleted_route_policy_revision
AFTER DELETE ON route_policies
BEGIN
    INSERT INTO route_policy_revisions (server_uuid, revision)
    VALUES (OLD.server_uuid, OLD.revision)
    ON CONFLICT (server_uuid) DO UPDATE SET revision = MAX(revision, OLD.revision);
END;

CREATE TRIGGER continue_route_policy_revision
AFTER INSERT ON route_policies
WHEN EXISTS (SELECT 1 FROM route_policy_revisions WHERE server_uuid = NEW.server_uuid)
BEGIN
    UPDATE route_policies
    SET revision = (SELECT revision + 1 FROM route_policy_revisions WHERE server_uuid = NEW.server_uuid)
    WHERE server_uuid = NEW.server_uuid;
END;
