-- The primary panel remains in the existing settings record so its existing
-- UUID-based policies and backend ownership never need to be rewritten.
CREATE TABLE pelican_panels (
    id TEXT PRIMARY KEY CHECK(length(id)=32),
    name TEXT NOT NULL,
    url TEXT NOT NULL UNIQUE,
    base_domain TEXT NOT NULL,
    enabled INTEGER NOT NULL CHECK(enabled IN (0,1)),
    revision INTEGER NOT NULL CHECK(revision>0),
    discovery TEXT NOT NULL,
    credential TEXT NOT NULL
);
