# Dashboard design system

The application serves one HTML document per page. The header contains a
navigation toggle, application readiness and a native appearance selector.
The sidebar groups the three management views and shows build identity.
Use the same shell for empty, missing and degraded states.

## Visual language

| Role | Light | Dark |
| --- | --- | --- |
| Background | `#f3f5f8` | `#0c1015` |
| Sidebar | `#ffffff` | `#131920` |
| Surface | `#ffffff` | `#151c25` |
| Border | `#dce2e9` | `#2b3543` |
| Primary text | `#172033` | `#e6edf3` |
| Secondary text | `#526276` | `#a0aec0` |
| Link and focus | `#087348` | `#53d6a1` |
| Primary action | `#08794e` | `#24b47e` |

Use the variables in [dashboard.css](../backend/internal/http/static/dashboard.css).
Keep system typography, tabular figures for counts and monospaced destinations.
Use the local SVG icon set with text or an accessible name. Pair colored
states with explicit words. “Ready” describes the controller, “Planned”
describes a desired mapping and “Suspended” comes from Pelican.

## Reuse and accessibility

- Define named templates in [templates](../backend/internal/http/templates).
  Reuse the time, status, copy, freshness and icon components. Pass data
  through ordinary escaped template values.
- Prefer native links, buttons, labels and selects. Preserve the skip link,
  visible keyboard focus, current page and sort direction announcements.
  Clipboard and reconciliation feedback uses a status region.
- At 1000 CSS pixels and below, table rows stack with visible field labels
  and separate sort controls. At 760 pixels and below, navigation opens
  above the page. Escape closes it from inside the navigation.
- Use an em dash for unavailable counts. Reserve zero for known counts.
  Show the last successful discovery time in UTC and flag possible staleness.
- The small initialization script runs before styles. The existing
  `pelican-mc-router-theme` key accepts `light`, `dark` and `system`. With System,
  missing, invalid or unreadable storage the CSS media query follows the OS.
  Blocked writes still permit a page-local selection. Keep storage free of
  topology, credentials and search terms.

## Browser previews

These Chromium captures use synthetic inventory from the [browser tests](TESTING.md).

| View | Preview |
| --- | --- |
| Overview | [Light](screenshots/overview-light.png) · [Dark](screenshots/overview-dark.png) |
| Minecraft Servers | [Light](screenshots/servers-light.png) · [Dark](screenshots/servers-dark.png) · [Mobile](screenshots/servers-mobile.png) |
| Server details | [Dark](screenshots/details-dark.png) |
| Desired routes | [Dark](screenshots/routes-dark.png) |


The Discovery view reuses the management shell and stacked mobile tables.
It shows a bounded explanation for each classification or unresolved row,
with observation timestamps and stale labels. Configuration forms use
revisioned saves and a separate explicit refresh action. The manual editor
also supports a linked Pelican UUID. [Discovery previews](DISCOVERY.md#screenshots)
show the actual rendered view.

## Diagnostics evidence

Diagnostics uses the shared shell and appearance modes. A server row combines
its name and availability, with separate Java status, route configuration, DNS/SRV
and timestamp columns. Unknown remains explicit when a check is blocked or stale.
Only operator views include Test connection. Filtering is local; requests and
errors update a live region with textContent. Mobile rows reuse the responsive
table presentation. The report always names the control-plane probe boundary.

## Complete management flows

Settings, Activity, About and Setup share the embedded shell, theme restoration and focus styles. Forms distinguish preview, pending, applied and failed outcomes. Confirmations precede full configuration application. Viewer pages omit mutation controls. Imports load a candidate for review; exports explicitly exclude secrets. Live feedback uses textContent and status regions. Mobile forms use a single column and history tables reuse responsive rows.

## v2.0.0 screenshots

Current [Chromium screenshots](screenshots/v2.0.0/) cover Overview (light/dark),
Servers (light/dark/mobile), Details, Routes, the server editor (light/dark),
Discovery (light/dark), Diagnostics (light/dark), Settings (light/dark), Activity,
About and empty mounted-token setup. These show real production handlers with
synthetic data and explicit `2.0.0-fixture` metadata. They are not generated
mockups and do not assert reachability beyond the fixture evidence displayed.
Historical milestone screenshots remain available for comparison.
