# Security

Use the latest release. Back up the database before upgrading and [test recovery](docs/recovery.md).

## Reporting a vulnerability

Contact the repository owner privately. When available, use [Report a vulnerability](https://github.com/devuo/opendx/security/advisories/new). For a private installation, contact the operator through your organization’s security channel.

Include the affected version, deployment mode, expected behavior, observed impact and steps to reproduce with synthetic data. Omit credentials, session cookies, database files, real Slack messages and survey answers. Keep disclosure details out of public issues.

## Trust boundaries

- Run one server per Slack workspace. Protect the database, backups and private metrics listener.
- Database operators can read individual Responses. Application views, CSV and MCP suppress aggregates with fewer than three applicable Responses. Comments identify their authors.
- Limit Admin access and obtain permission before sending Slack messages on another Person’s behalf.
- If credentials leak, revoke and replace the affected credentials. Rotating the session secret invalidates existing sessions.
