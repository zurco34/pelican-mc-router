# Security policy

Report suspected vulnerabilities privately through the repository's GitHub
security reporting form when available. If the form is unavailable, ask the
maintainer for a private channel. Include the application version, the affected
component and the security impact. Use a disposable fixture for verification.
Keep credentials and private addresses out of reports and public issues.
[GitHub security](https://github.com/zurco34/pelican-mc-router/security)

See the supported versions and deployment boundaries in the [support
policy](docs/DEPLOYMENT-SUPPORT-POLICY.md). A development candidate is suitable
for isolated evaluation. Security changes are evaluated against the repository
tests and the current Go vulnerability database.

Keep the management UI and API behind verified OIDC. Keep bootstrap tokens,
encryption keyrings and private routing APIs under deployment control. Protect
the SQLite volume and backups, including older copies made before credentials
were moved to encrypted or mounted storage. If public status is enabled, expose
only its exact path at public ingress.

Review the [threat model](docs/THREAT-MODEL.md) for control boundaries and known
risks. See [deployment](docs/DEPLOYMENT.md) for key rotation and recovery.


DNS provider security boundaries and ownership limits are documented in
[DNS management](docs/DNS-MANAGEMENT.md#ownership-drift-and-interrupted-operations)
and the [threat model](docs/THREAT-MODEL.md#notifications-dns-and-public-status).
Keep DNS tokens narrowly scoped and prefer read-only permissions for
providers that expose read-only integration.
