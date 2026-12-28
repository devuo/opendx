# Run one Fly Machine with SQLite

OpenDX stores SQLite on a volume mounted at `/data`. The same process schedules Notifications, Nudges and Slack syncs. A second Machine would run its own scheduler against a separate database, risking duplicate Notifications and split Responses.

## Consequences

- The [Fly template](../../fly.toml.example) disables automatic stops but leaves the Machine count uncapped. Deploy with `--ha=false`. After each deploy, verify that exactly one Machine exists and its volume is attached.
- The [immediate strategy](https://docs.fly.io/reference/configuration) interrupts service and skips waiting for health checks. Verify `/healthz` after deployment.
- A [Fly Volume](https://docs.fly.io/volumes/overview) lives on one host. Keep encrypted off-volume backups and [test recovery](../recovery.md). Volume snapshots provide an extra recovery option.
- Moving to Postgres or multiple Machines would require a distributed lock or leader election for the scheduler.
