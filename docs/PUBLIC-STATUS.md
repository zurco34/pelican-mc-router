# Public Minecraft status

The optional `/status` page is disabled on a fresh install and after upgrading.
An operator can publish it from **Public status** in the management sidebar.
Choose a display name and one existing route hostname for each server, then
enable the page and save. Use hostnames intended for public players. Player
counts and Minecraft versions have independent visibility switches.
Publication extracts a Minecraft version token from the status response.
The application omits arbitrary version banners sent by Minecraft servers.

The page uses cached control-plane monitoring. Unknown represents unavailable
or stale observations. Observed uptime comes from consecutive monitoring
samples and does not establish end-to-end reachability through the proxy. The
page hides a selection if its chosen address leaves that server's desired routes.
It uses the saved display name and shows only the selected connection hostname,
availability and enabled fields. Internal addresses, ports, identifiers and
diagnostic findings are absent from the public response.

When configuring public ingress, allow the exact `/status` path. Its style and
theme script are embedded in the response. Keep the management, API and operational paths
behind their existing restrictions. The controller requests no-store responses
so disabling publication applies immediately to subsequent requests. Verify the
view in a signed-out browser before sharing the address.

Migration 0017 adds the publication settings table. The normal offline SQLite
backup includes these settings. When rolling back, restore the prior image and
database together and remove any public ingress for this route.
