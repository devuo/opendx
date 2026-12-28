# Security

Use the latest release. Before upgrading, back up the database and [test recovery](docs/recovery.md).

## Reporting a vulnerability

Contact the repository owner privately. Use [Report a vulnerability](https://github.com/devuo/opendx/security/advisories/new) when available. For a private installation, contact the operator through your organization’s security channel.

Include the version, deployment mode, expected behavior, observed impact and steps to reproduce with synthetic data. Omit credentials, session cookies, database files, real Slack messages and survey answers. Keep disclosure details out of public issues.

## Trust boundaries

- Run one server per Slack workspace. Protect the database, backups and private metrics listener.
- Database operators can read individual Responses. The web app, CSV exports and MCP suppress aggregates with fewer than three applicable Responses. Comments identify their authors.
- Limit Admin access. Get the sender’s permission before sending Slack messages on their behalf.
- Revoke and replace leaked credentials. Rotating the session secret invalidates existing sessions.
