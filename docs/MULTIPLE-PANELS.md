# Multiple Pelican panels

Complete the initial setup for the primary panel. Open **Pelican Panels** to
test or add up to four additional connections. Each connection has its own
Application API key, Minecraft base domain, allowed egg IDs and node fallback
rules. Use the panel list to inspect its latest discovery result and last
complete scan. The overview reports whether the combined route reconciliation
succeeded.

Deployment requirements for additional panels:

- Mount the [credential keyring](DEPLOYMENT.md#guided-installation-with-browser-credentials) separately from the database.
- Allow each panel endpoint in the deployment panel CIDR and DNS suffix policy.
- Allow the Minecraft destinations for those panels in the manual destination
  policy. The controller reapplies this policy to discovered secondary allocations
  and resolves allowed names to pinned addresses before writing routes.
- Use an Application API key with read access to nodes, eggs, servers and
  the allocations of servers' assigned nodes. Enter a replacement key to rotate
  credentials or change a connection URL. The test action saves nothing.

The primary panel keeps its existing settings, identifiers and route ownership
after migration 0018. For secondary panels, the inventory's server ID is scoped
to the connection's stable ID and upstream UUID. Inventory filters and link
targets use these IDs. Override and alias handling works across all panels, and
the planner checks generated names and aliases globally before applying routes.
Manual registrations can stand independently or link to a scoped server.

Enabled panels scan in parallel with a 25-second budget per connection. An
incomplete scan retains the failed panel's last-known facts and marks them
stale. Other panels can still reconcile confirmed changes. A startup with an
incomplete panel scan and no compatible recovery snapshot waits for complete
discovery before changing backend routes. Individual connection status describes
discovery. The existing routing diagnostics show proxy configuration evidence.

Disable a panel to withdraw its managed routes. Unlink dependent manual
registrations before removing a disabled panel. Removal retires its ID, so
re-adding the same URL gets a new identity and does not pick up old scoped
overrides. Use the existing Settings export for primary configuration and server
policies. Preserve the full SQLite backup and the separate keyring to recover
additional panels and their scoped identities.
