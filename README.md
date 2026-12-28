# OpenDX

Self-hosted developer experience surveys for one Slack workspace. Each survey is a **Snapshot**. OpenDX sends invitations and reminders by Slack DM, collects Responses in the browser and publishes aggregate results when the Snapshot closes.

[Known limitations](#known-limitations) · [Installation](#installation) · [Configuration](#configuration) · [Deployment](#deployment) · [Usage](#usage) · [Local development](#local-development) · [Contributing](#contributing)

![Results Summary showing Participation, the Experience Index and changes since the previous Snapshot](docs/site/images/summary.png)

## Known limitations

- **Single instance.** Run [one always-on server](docs/adr/0001-single-machine-sqlite.md). Each instance runs its own scheduler, so replicas can send duplicate notifications. Fly.io deployments briefly interrupt service.
- **SQLite only.** The database needs persistent local storage. PostgreSQL and MySQL are unsupported. Keep backups off the volume and [test restores](docs/recovery.md).
- **One Slack workspace per deployment.** Production sign-in, directory sync and survey invitations depend on Slack. Use a separate deployment and database for each workspace.
- **Application-level anonymity.** Database operators can read individual answers. Comments identify their authors. Results with fewer than three applicable Responses are [hidden in the app, CSV exports and MCP](#anonymity).

## Installation

- **Linux or macOS** — Download the archive for your OS and CPU from [Releases](https://github.com/devuo/opendx/releases/latest). Choose `arm64` for Apple Silicon or ARM64 servers and `amd64` for Intel or AMD x86-64. Verify the archive against `SHA256SUMS` before extracting it. It contains `opendx`, `opendx-recovery`, the Slack manifest and the license.
- **Fly.io** — Download **Source code** (ZIP or tar.gz) from [Releases](https://github.com/devuo/opendx/releases/latest) or clone a release tag. Extract the source and follow [Fly.io deployment](#flyio) to reserve the app name before configuring Slack.
- **Try it without Slack** — Follow [Local development](#local-development) to explore sample Snapshots.

## Configuration

### Connect Slack

Choose a public HTTPS origin for the server. On Fly.io, [reserve the app name](#flyio) first and use `https://<app-name>.fly.dev`.

1. In [Slack apps](https://api.slack.com/apps), select **Create New App → From a manifest** and choose the workspace.
2. Paste [slack-manifest.yaml](slack-manifest.yaml). Replace `YOUR-OPENDX-URL` with the hostname only, for example `my-opendx.fly.dev`. The resulting redirect URL should be `https://my-opendx.fly.dev/auth/slack/callback`.
3. Copy the **Client ID** and **Client Secret** from **Basic Information**. Install the app and copy the **Bot User OAuth Token** from **OAuth & Permissions**.

### Credentials

Provide these five environment variables to the server. For the Fly.io instructions below, save them in `$HOME/.opendx-secrets` outside the checkout with permissions `0600`. Generate the session secret with `openssl rand -hex 32` and use the first Admin’s Slack email.

```dotenv
OPENDX_SESSION_SECRET=
OPENDX_SLACK_CLIENT_ID=
OPENDX_SLACK_CLIENT_SECRET=
SLACK_BOT_TOKEN=
OPENDX_BOOTSTRAP_ADMIN_EMAIL=
```

### Environment variables

| Variable | Default | Meaning |
| --- | --- | --- |
| `OPENDX_DATABASE` | `/data/opendx.db` | Path of the SQLite database. |
| `OPENDX_ADDR` | `127.0.0.1:8080` (Fly `:8080`) | Address of the web app. |
| `OPENDX_METRICS_ADDR` | `127.0.0.1:9091` (Fly `:9091`) | Address of the Prometheus metrics endpoint. |
| `OPENDX_SESSION_SECRET` | random in development | Signs session cookies and MCP access tokens. Required in production (32+ characters). |
| `OPENDX_SLACK_TEST_WORKSPACE`, `OPENDX_SLACK_TEST_USERS` | unset | Paired workspace and roster restrictions. See the [isolated Slack rehearsal](docs/slack-sandbox.md). |
| `SLACK_BOT_TOKEN` | unset | Enables the Slack Web API. OpenDX verifies the bot workspace at startup and requires sign-ins from that workspace. People sync on restart and hourly. The bot needs `users:read` and `users:read.email` for sync and `im:write`, `chat:write` and `chat:write.customize` for direct messages. |
| `OPENDX_BASE_URL` | `https://$FLY_APP_NAME.fly.dev` on Fly, required for standalone production | Public HTTPS origin without a trailing slash. The Slack redirect URL is this plus `/auth/slack/callback`, and it is the OAuth issuer for MCP clients. |
| `OPENDX_SLACK_CLIENT_ID` | none | Slack app Client ID for Sign in with Slack. Required in production. |
| `OPENDX_SLACK_CLIENT_SECRET` | none | Slack app Client Secret. |
| `OPENDX_BOOTSTRAP_ADMIN_EMAIL` | unset | Email of the first Admin. Bootstrap is disabled once any Admin exists, even a deactivated one. |
| `OPENDX_RECOVERY_ADMIN_ID` | unset | Temporary Slack member ID for [Admin recovery](docs/recovery.md#recover-admin-access). |
| `OPENDX_DEV_LOGIN` | off | `1` lets anyone sign in as any Person. Requires a loopback web listener and no Slack credentials. Disabled on Fly. |

## Deployment

Keep exactly one server running and store SQLite on a persistent volume.

### Linux or macOS

1. Set the [credentials](#credentials) in the service environment. Set `OPENDX_BASE_URL` to your public HTTPS origin and `OPENDX_DATABASE` to a file in a writable, persistent directory. Leave `OPENDX_DEV_LOGIN` off.
2. Run `./opendx serve` from the extracted directory. Forward HTTPS traffic to the web listener on port 8080. Keep the metrics listener on port 9091 private.
3. Check `/healthz` on the web listener, then [verify access](#verify-access).

### Fly.io

Sign in with [flyctl](https://fly.io/docs/flyctl/install/). Work in the source directory containing the [Dockerfile](Dockerfile) and [Fly template](fly.toml.example). Fly builds the server from source. Creating resources can incur charges.

The template starts with one shared CPU and 256 MB of RAM. Use a 1 GB volume for a small installation. Monitor memory and disk usage as the directory and survey history grow. Increase memory on the same Machine if needed. [Fly pricing](https://fly.io/pricing/) varies by region and account.

**First deployment**

Run `fly platform regions` to check availability. The example uses Frankfurt (`fra`). Create the app and volume in the same organization and use the volume’s region as `primary_region`. Reserve the name before setting the Slack callback URL.

```sh
APP=your-app-name
REGION=fra
fly apps create "$APP"
cp -n fly.toml.example fly.toml
```

Set `app` and `primary_region` in your local `fly.toml` to match `APP` and `REGION`. [Connect Slack](#connect-slack) and prepare the [credentials](#credentials). Create the volume once and stage the secrets.

```sh
fly config validate --strict --app "$APP"
fly volumes create opendx_data --app "$APP" --region "$REGION" --size 1
fly secrets import --stage --app "$APP" < "$HOME/.opendx-secrets"
```

**Deploy and verify**

Keep your local `fly.toml` across upgrades and set `APP` to the existing app name. To increase RAM, edit `memory` under `[[vm]]` and redeploy. Keep automatic stops disabled so the scheduler runs without incoming requests. Immediate deployments interrupt service and skip waiting for health checks.

```sh
fly deploy --ha=false --app "$APP"
fly status --app "$APP"
fly volumes list --app "$APP"
curl -fsS --retry 10 --retry-all-errors --retry-delay 3 "https://$APP.fly.dev/healthz"
```

Verify exactly one Machine exists, it is running with `opendx_data` attached, and the health check returns `ok`. The template keeps the scheduler running but does not cap the Machine count. Keep encrypted off-volume backups and [test restores](docs/recovery.md).

**Troubleshooting and cleanup**

- If the health check fails, inspect `fly logs --app "$APP"`. Verify the Slack credentials, workspace and volume mount at `/data`.
- Stopped Machines and retained volumes can [incur storage charges](https://docs.fly.io/about/pricing). For disposable installations, verify the app name and back up any data you need before deleting the app and its volumes.

### Verify access

Open the app and **Sign in with Slack** using the bootstrap email. Confirm you can open **People**.

**Upgrading an existing database** — Back up first and verify the bot token belongs to the original workspace. The first production start binds the database to the verified Slack workspace. Later starts reject mismatched workspaces and require Slack access at startup. Existing users must sign in again and MCP clients must obtain new consent.

Migrations run at startup. Expect brief downtime during upgrades. Review [backup and recovery](docs/recovery.md) before upgrading and [metrics, alerts and Grafana](docs/operations.md) for monitoring. Logs go to stdout as JSON. Prometheus scrapes `/metrics` on port 9091.

## Usage

### Slack sender

In **Snapshot settings → Lifecycle messages**, choose a sender with their permission. **Preview** shows the name, avatar, invitation and results message. Save the messages before kickoff.

Slack posts through the app and displays an APP label. The same sender appears on reminders and progress updates. A scheduled Nudge can override the sender. Select **OpenDX bot** to use the app identity.

### Schedule a Snapshot

1. **People** — Sync Slack and assign Teams. At least three active People must have a Team.
2. **Snapshot settings** — Review the questions, preview the survey and choose a Monday on or after today (UTC). Reschedule any Draft that missed its entire window. If eligibility falls below three before opening, the Draft pauses. Fix the assignments and save the schedule again to resume.
3. **Slack** — Respondents follow their DM link, sign in and complete the survey in the browser. Sign-in returns them to the linked Snapshot.
4. **Close** — The last Response closes the Snapshot automatically at 100% Participation. An Admin can [close earlier](docs/adr/0004-earliest-close.md) at 90% Participation or from midnight UTC on the Saturday after the Monday send date. The deadline alone does not close it.

### Read results

Start with **Results → Summary**. Check Participation before comparing Snapshots. The **Experience Index** gives each available Driver score equal weight.

| View | What to check |
| --- | --- |
| Drivers | The share of applicable ratings marked **Very often** or **Always**. Votes show what Respondents want to improve. |
| Workflows | The average in the original unit and the share of answers within the Optimal range. |
| CSAT | Satisfaction with individual tools and practices. |
| Allocation | How Respondents divide their time across categories. |
| Heatmap | Differences across Teams or Attribute values. |

For example, 15 favorable ratings out of 16 applicable ratings give a CI pipeline Driver score of **93.8%**. If only 5 of 17 Respondents spend two hours or less per week waiting for CI, the Workflow shows **29.4% in target**. Check both measures before [choosing an improvement](docs/pilot.md).

[Download the illustrated guides](https://github.com/devuo/opendx/releases/latest/download/opendx-docs.zip). Extract the archive and open `index.html` for screenshots, worked examples and CSV instructions.

### Anonymity

- **Anyone with database access can see individual answers.** OpenDX enforces [anonymity in the application](docs/adr/0002-app-level-anonymity.md). Restrict access to SQLite and its backups.
- Web results, CSV exports and MCP hide aggregates with fewer than three applicable Responses, even for Admins. A Team with three Responses can still have a hidden Driver score if one rating is inapplicable.
- **Comments identify their authors.** Global Comments are visible to everyone with results access. Limited Comments are visible to current members of the author’s Team at Snapshot opening and its current direct parent. A named CSAT Comment can reveal a self-reported Attribute when that Attribute determines eligibility. OpenDX asks for confirmation before saving it.

### Connect an MCP client

Add `<OPENDX_BASE_URL>/mcp` as a Streamable HTTP server. The client discovers the OAuth settings and opens a browser. Sign in with Slack, check the client name and redirect destination, then approve access.

- **Read access** — Any active Person can list closed Snapshots, compare results, inspect trends and read visible Comments. Start with `list_snapshots`, then `get_overview` or `get_driver_results`. The same privacy rules apply as in the web app.
- **Admin access** — Reconnect and explicitly approve Admin access to manage People, Teams, Attributes, questions, schedules and Notifications. Both `delete_team` and `close_snapshot` require `confirm: true`. Admin changes from the web app and MCP appear in `/admin/audit`.

Tokens expire after 24 hours. Deactivating a Person in OpenDX revokes access. Rotating `OPENDX_SESSION_SECRET` signs out all clients.

## Local development

From the repository root, use Go (version in [go.mod](go.mod)) and Make. The first run downloads the build tools. No Slack account is required.

```sh
unset SLACK_BOT_TOKEN OPENDX_SLACK_CLIENT_ID OPENDX_SLACK_CLIENT_SECRET
make dev
```

1. Open [Dev login](http://localhost:8080/dev/login) and choose **Ada Moreno** for Admin access.
2. Open **Results → Summary** to explore the sample Snapshots. Select a different comparison date to see how scores changed.
3. Check the [Slack outbox](http://localhost:8080/dev/slack-outbox) for captured messages.

`make dev` seeds `./data/opendx.db` on first use and reloads Go, templ and CSS changes. Keep it local. Dev login lets anyone who can reach the app sign in as any Person.

To rehearse the full journey, stop the dev server and run `make sim`. Open the [simulator console](http://localhost:8081) to advance the clock, follow invitations through fake Slack and publish results. See the [simulator walkthrough](docs/simulator.md) or [test with a real Slack sandbox](docs/slack-sandbox.md).

## Contributing

Create a branch for your change and add a regression test for any bug fix. Run `make check` before opening a pull request. Include regenerated files in the same change. For browser changes, run `make e2e` and describe the scenario you tested.

| Task | Command |
| --- | --- |
| List Make targets | `make help` |
| Check generated files, migrations and Go code | `make check` |
| Run the Playwright journey with Node.js and npm | `make e2e` |
| Check the [TLA+ models](specs/README.md) with Java 17+ | `make tla` |
| Test deliberate faults and compare decisions with Go | `make tla-controls tla-compare` |

[Contribution guide](CONTRIBUTING.md) · [Security](SECURITY.md) · [Changelog](CHANGELOG.md) · [Glossary](CONTEXT.md) · [Architecture decisions](docs/adr/) · [macOS Playwright profiles](docs/slack-sandbox.md#macos-handoff)

## License

[MIT](LICENSE)
