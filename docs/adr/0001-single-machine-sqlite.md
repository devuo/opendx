# One Fly Machine with SQLite on a volume; no horizontal scaling

opendx runs as exactly one Fly Machine, with its SQLite database on a mounted volume at `/data`. Notifications, Nudges and the Slack sync run on a scheduler inside that same process. A single-tenant survey tool has tiny write volume, and one process with an embedded database keeps deployment to "one app, one volume, a few secrets" for anyone forking it. Adding a second Machine would split the database and send every Notification twice, so the Fly template pins the app to one always-on Machine and the docs say so.

## Consequences

- Deploys use the `immediate` strategy and cause a few seconds of downtime.
- Backups rely on Fly volume snapshots, plus optional Litestream to Tigris.
- Moving to Postgres or multiple Machines would also mean adding a distributed lock or leader election for the scheduler.
