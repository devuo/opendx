# One Fly Machine with SQLite on a volume; no horizontal scaling

OpenDX runs as exactly one Fly Machine, with its SQLite database on a mounted volume at `/data`. Notifications, Nudges and the Slack sync run on a scheduler inside that same process. A second Machine would run an independent scheduler and use a separate database. This could duplicate Notifications and split Responses.

## Consequences

- The [Fly template](../../fly.toml.example) disables automatic stops. It sets no Machine count limit. Deploy with `--ha=false` and verify exactly one Machine and its attached volume after each deploy.
- The [immediate strategy](https://docs.fly.io/reference/configuration) interrupts service and skips waiting for health checks. Verify `/healthz` after deployment.
- A [Fly Volume](https://docs.fly.io/volumes/overview) lives on a single host. Keep encrypted off-volume backups and [test recovery](../recovery.md). Volume snapshots provide an additional recovery option.
- Moving to Postgres or multiple Machines would also mean adding a distributed lock or leader election for the scheduler.
