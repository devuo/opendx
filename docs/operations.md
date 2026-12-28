# Operating OpenDX

Start with **Time since last scheduler pass**. A sustained rise suggests a stalled pass. If Slack errors also rise, check delivery status in the Admin Overview before considering a resend.

## Connect metrics

OpenDX serves Prometheus text at `/metrics` on `OPENDX_METRICS_ADDR`. The default is `127.0.0.1:9091` locally and `:9091` on Fly. Keep this listener on a private monitoring network, outside public HTTP services and proxies. Restrict dashboards and data sources to operators. Even aggregate activity can reveal when an organization answers a Snapshot.

Fly scrapes the port in the [Fly template](../fly.toml.example). Choose a Prometheus data source with access to those metrics and verify the deployment’s `app` label.

For self-managed Prometheus on the same host, merge these entries into the configuration. For remote scrapes, replace the loopback address with the private listener.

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

Use distinct `app` labels for production and QA. Scrape each process once per data source, with one target per app. The rules expect `job="opendx"` and the `up` series. Check managed collectors’ labels and health metrics. Adapt selectors or use the provider’s scrape health checks as needed.

## Import the dashboard

In Grafana, select **Dashboards → New → Import**, upload [opendx.json](grafana/opendx.json), map the Prometheus data source and choose one **App**. Match the collector’s scrape interval. Allow several scrapes for rates and percentiles. If the App list is empty, check the `app` label and scheduler metric.

| Panel | Interpretation |
|---|---|
| Scheduler | Shows time since the last completed pass (or startup) and the last tick’s start delay. Delay can stay flat during a stall. A pass can finish with Slack errors. The simulator uses its stepped clock. |
| HTTP | Request counts by status and p95 latency across routes, including health checks. Low traffic makes p95 unstable. |
| Directory freshness | `opendx_directory_sync_age_seconds` measures time since the last successful scheduled refresh. It starts at `+Inf` in production and stays at zero offline. People sync on restart and hourly. Failures retry each minute. |
| Slack | Calls and errors by API method. Confirmed messages count combined DMs once under their first Notification kind. Local runs without a bot token count the in-memory outbox. Check persisted invitation and results status in Admin Overview after restarts. |
| Completed Responses | Estimated hourly increase across the app. Prometheus extrapolates window boundaries, so counts can be fractional. The dashboard omits Person and Team breakdowns. See the Snapshot page for exact Participation. |

## Enable and test alerts

Copy [opendx.rules.yml](prometheus/opendx.rules.yml) beside the Prometheus configuration. CI runs `make alerts` with Prometheus 3.5.0. Before reloading, run these checks from the repository root with the `promtool` version matching your server.

```sh
(cd docs/prometheus && promtool check rules opendx.rules.yml && promtool test rules opendx.test.yml)
go test ./internal/app -run '^Test(OperationsQueries|SchedulerPassAge)'
```

The [synthetic cases](prometheus/opendx.test.yml) cover error bursts, a stalled scheduler, an unavailable target and a healthy deployment. The Go tests compare queries with exported samples from local OpenDX and simulated Slack.

After reloading, verify **all five rules** in Prometheus and configure Alertmanager routing. Fly scraping alone leaves alerting unconfigured. Use equivalent managed alerts if your provider cannot load rule files.

| Alert | Starting threshold | First response |
| --- | --- | --- |
| OpenDXScrapeUnavailable | Target unreachable or entire job absent for 3 minutes | Check the Machine, private listener, scrape configuration and `/healthz`. Other apps in the job can mask a removed target. |
| OpenDXDirectoryStale | Last scheduled People sync older than 65 minutes for 5 minutes | Check the bot token, permissions and Slack connectivity. Failed refreshes delay Snapshot opening. |
| OpenDXSchedulerStalled | Last pass older than 180 seconds for 2 minutes | Compare Slack throughput with the pending batch size. Check sync, database and scheduler errors. Adjust for large workspaces. |
| OpenDXSlackErrors | At least 3 estimated errors per method in 10 minutes for 1 minute | Check rate limits and app permissions. Inspect confirmed, pending, failed and unconfirmed counts. |
| OpenDXHTTPServerErrors | At least 5 estimated 5xx responses in 5 minutes for 1 minute | Check recent deployments, database availability and disk capacity. Inspect logs without collecting survey payloads. |

## Investigate Slack delivery

After HTTP 429, each client tracks `Retry-After` per Web API method. It accepts seconds or an HTTP date and defaults to 60 seconds for missing or invalid values. During the wait, calls to that method return immediately without sending requests or incrementing API counters. The scheduler retries pending deliveries on later passes.

Keep the single Machine running during investigation. Restarts preserve pending deliveries but clear retry deadlines, risking an early request. A failed DM opening leaves an invitation pending until retry or Snapshot close.

**Never clear attempted flags or replay unconfirmed DMs.** Slack may have accepted the message before its reply was lost.

## Evaluate a pilot

Record both historical checks at baseline. Aim for **zero new violations**. At startup the scheduler reads retained Closed Snapshots, then checks newly closed Snapshots and the Open Snapshot after lifecycle delivery passes. Scrapes read cached gauges. A stalled pass can leave stale values.

| Panel | Interpretation |
| --- | --- |
| Pilot checks across recorded history | `opendx_snapshots_below_minimum` counts Open and Closed Snapshots with fewer than three frozen Respondents. It excludes paused Drafts. `opendx_confirmed_late_kickoffs` counts confirmed invitations claimed strictly after the recorded close, comparing instants across time zones. Missing timestamps and unknown outcomes cannot establish a violation. Slack receipt and display times remain unknown. |
| Latest Snapshot invitations | Sum all five `opendx_latest_invitations` states for the planned total. Compare confirmed with planned. Pending includes failed DM opens. Failed means Slack refused the post. Unconfirmed includes historical attempts with unknown outcomes. Pending invitations expire at close. |
| Final Participation | `opendx_last_closed_participation_ratio` divides completed Responses by Respondents frozen at opening. It is unavailable before the first close or below the Minimum group size. |
| Snapshot link sign-ins reaching the page | Compare `opendx_link_signins_total` at stages `landed` and `started` separately for `survey` and `results`. A Slack redirect with a supported destination starts the flow. A successful GET after sign-in records a landing. Cancellations, unavailable Snapshots and unfollowed redirects produce no landing. |

After the callback, a signed browser marker stores only the destination and expiry. It expires after one minute or clears on the first matching GET. Counter labels contain only destination type and stage. Ordinary sign-ins, existing sessions and MCP consent are excluded.

Pasted links and DM clicks look identical. Repeat visits count separately. A sign-in crossing the rolling hour boundary can temporarily push the ratio above 100%. Rehearse locally with `go test ./internal/app -run '^TestPilot'`.

Ask the Team which Driver it would prioritize and what it will try. Keep that discussion outside telemetry.

## Audit retention

The audit log retains the actor, action and selected operational fields for the database’s lifetime. New entries omit sensitive form values and tool arguments. Upgrades preserve historical entries. Restrict access to the database and backups.
