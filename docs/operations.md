# Operating OpenDX

Start with the **Time since last scheduler pass** panel. A rising line means
the scheduler has yet to finish its current pass. If Slack errors are rising
too, check delivery status in the Admin Overview before considering a resend.

## Connect metrics

OpenDX exposes Prometheus text at `/metrics` on its separate metrics listener
(`OPENDX_METRICS_ADDR`, default `127.0.0.1:9091`, `:9091` on Fly). Restrict this listener to your
private monitoring network. Keep it off public HTTP services and proxies.
Grant dashboard and data source access to operators only. Even aggregate
activity can reveal when an organization is answering a Snapshot.

Fly scrapes the metrics port configured in the [Fly template](../fly.toml.example). Select a Prometheus data source
that can read those metrics. Check that the `app` label identifies the desired
deployment. An operator-managed Prometheus can instead scrape the private
listener directly. For a local process on the **same host** as Prometheus,
merge these entries into the existing Prometheus configuration.

```yaml
scrape_configs:
  - job_name: opendx
    scrape_interval: 30s
    static_configs:
      - targets: ["127.0.0.1:9091"]
        labels:
          app: opendx-local
rule_files:
  - opendx.rules.yml
```

Replace the loopback target for a remote private listener. Give production
and QA different `app` labels and keep one target per app. Do not scrape
the same process twice into the same data source. With a managed collector,
confirm which target labels are available before copying rules. The rules
assume `job="opendx"` and a target health series named `up`. Adapt the selector
or use the provider's scrape health checks if these differ.

## Import the dashboard

In Grafana, choose **Dashboards → New → Import**, upload
[opendx.json](grafana/opendx.json), map the Prometheus data source and select
one **App**. Match the data source scrape interval to the collector.
Allow a few scrapes for rates and percentiles. An empty App list usually
means the `app` label or the scheduler metric is missing.

- **Scheduler** shows time since a pass finished, measured from startup
  until the first completion, and the delay before the last tick started.
  Tick delay can stay flat when work stalls. Completion indicates progress
  even if a Slack operation failed. The simulator uses its stepped clock.
- **HTTP** shows requests by status and p95 latency across routes, including
  health checks. A quiet deployment may have too few requests for stable p95.
- **Directory freshness** (`opendx_directory_sync_age_seconds`) counts seconds since the last successful scheduled refresh. It starts at +Inf in production and stays at zero in offline mode. People sync on restart and hourly. Failed refreshes retry each minute.
- **Slack** counts calls and errors by API method. The confirmed message
  panel counts a combined DM once, under its first Notification kind.
  Local runs with no bot token count the in-memory outbox. Check the Admin
  Overview for persisted invitation and results status after a restart.
- **Completed Responses** estimates the hourly increase across the app.
  Use the Snapshot page for exact Participation. Prometheus extrapolates
  counter increases at the boundaries of each window, so counts can be
  fractional. The dashboard has no breakdown by Person or Team.

## Enable and test alerts

Copy [opendx.rules.yml](prometheus/opendx.rules.yml) next to the Prometheus
configuration. CI runs `make alerts` with the pinned Prometheus 3.5.0 image. For other versions, also validate with the same version of `promtool` as your server.
From the repository root, run the following checks before reloading rules.

```sh
(cd docs/prometheus && promtool check rules opendx.rules.yml && promtool test rules opendx.test.yml)
go test ./internal/app -run '^Test(OperationsQueries|SchedulerPassAge)'
```

The [synthetic cases](prometheus/opendx.test.yml) cover error bursts, a
blocked scheduler, an unavailable target and a healthy deployment. The Go
tests run a local OpenDX with fake Slack and compare queries with exported
samples. After reloading, check that the four rules appear in Prometheus,
then configure your Alertmanager route. Fly scraping alone does not install
these rules or send alerts. A hosted dashboard can use equivalent managed
alerts if you cannot load Prometheus rule files.

| Alert | Starting threshold | First response |
| --- | --- | --- |
| OpenDXScrapeUnavailable | Target unreachable or the entire job absent for 3 minutes | Check the Machine, private listener and scrape configuration. Check `/healthz` separately. A removed target can be invisible if other apps remain in the job. |
| OpenDXDirectoryStale | Last scheduled People sync older than 65 minutes for 5 minutes | Check the bot token, permissions and Slack connectivity. A failed refresh delays opening a Snapshot. |
| OpenDXSchedulerStalled | Last pass older than 180 seconds for 2 minutes | Compare Slack throughput with the size of the pending batch. Check sync, database and scheduler errors. Adjust the threshold for large workspaces. |
| OpenDXSlackErrors | At least 3 estimated errors per method in 10 minutes for 1 minute | Check rate limits and app permissions. Inspect confirmed, pending, failed and unconfirmed counts. |
| OpenDXHTTPServerErrors | At least 5 estimated 5xx responses in 5 minutes for 1 minute | Check recent deployments, database availability and disk capacity. Inspect error logs without collecting survey payloads. |

After HTTP 429, each Slack client tracks `Retry-After` separately for each
Web API method. It accepts seconds or an HTTP date and defaults to 60 seconds
for a missing or invalid header. Until the deadline, calls to that method
return immediately without sending a request or incrementing Slack API
counters. The scheduler can retry pending deliveries on a later pass.
Restarting preserves pending deliveries but loses these in-memory deadlines,
so the next request may be early.

A failed DM opening leaves the invitation pending. Closing the Snapshot
expires pending invitations. A lost reply can mean Slack already accepted
the message, so do not clear attempted flags or replay unconfirmed DMs.
Keep the single Machine running and investigate before restarting.

## Evaluate a pilot

Take an initial reading of both historical checks. Aim for **zero new
violations**. These gauges reflect retained history and survive restarts.
The scheduler reads closed history once on startup, then checks newly
closed Snapshots and the current Open Snapshot. It updates the gauges
after lifecycle delivery passes. Scraping the metrics listener does not
query the database. A stalled pass can leave the previous reading in place.

| Panel | Interpretation |
| --- | --- |
| Pilot checks across recorded history | `opendx_snapshots_below_minimum` counts Open and Closed Snapshots with fewer than three frozen Respondents. Paused Drafts are excluded. `opendx_confirmed_late_kickoffs` counts confirmed invitations with an attempt timestamp strictly later than the recorded close. Comparisons use instants across time zones. Attempts with missing timestamps or unknown outcomes cannot establish a violation. The attempt timestamp records when OpenDX claimed a post. Slack receipt and display times are unknown. |
| Latest Snapshot invitations | Sum all five `opendx_latest_invitations` states to get planned invitations. Compare confirmed with planned. Pending includes failed attempts to open a DM. Failed means Slack explicitly refused the post. Unconfirmed includes historical attempts without a recorded outcome. Expired invitations were pending at close. |
| Final Participation | `opendx_last_closed_participation_ratio` uses completed Responses and the Respondents frozen at opening. It is unavailable before the first close and for a population below the Minimum group size. |
| Snapshot link sign-ins reaching the page | Compare `opendx_link_signins_total` at stage `landed` with `started`, separately for `survey` and `results`. A start is a redirect to Slack with a supported destination. A landing is a successful GET of that page after sign-in. A cancelled flow, unavailable Snapshot or unfollowed redirect contributes no landing. |

The browser carries a signed marker scoped to that page for up to one minute
after the callback. Its first matching GET clears it. It contains the
destination and expiry with no account or session ID. The exported counter
labels contain only the destination type and stage. Ordinary sign-ins,
existing sessions and MCP consent are excluded. A pasted link is
indistinguishable from the same link opened in a DM. The panel compares
events in a rolling hour, so a sign-in straddling a window boundary can
temporarily push the ratio above 100%. Multiple visits by one person count separately.
Rehearse locally with
`go test ./internal/app -run '^TestPilot'`.

At the readout, ask the Team which Driver it would prioritize and what it
will try. Keep that discussion outside telemetry.

## Audit retention

The audit log retains the actor, action and selected operational fields for the lifetime of the database. Sensitive form values and tool arguments are omitted from new entries. Upgrading preserves historical entries. Restrict access to the database and backups accordingly.
