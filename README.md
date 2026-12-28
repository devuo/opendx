# OpenDX

OpenDX is a self-hosted developer experience survey tool. Each survey is a **Snapshot**. OpenDX sends invitations and reminders by Slack DM and publishes aggregate results at close.

[Known limitations](#known-limitations) · [Installation](#installation) · [Configuration](#configuration) · [Deployment](#deployment) · [Usage](#usage) · [Local development](#local-development) · [Contributing](#contributing)

![Results Summary showing Participation, the Experience Index and changes since the previous Snapshot](docs/site/images/summary.png)

## Known limitations

- **Single instance.** Run [one always-on server](docs/adr/0001-single-machine-sqlite.md). Each replica runs a scheduler and can send duplicate Notifications.
- **SQLite only.** Use persistent local storage. Keep encrypted backups off the volume and [test restores](docs/recovery.md).
- **One Slack workspace per deployment.** Each workspace needs its own database.
- **[Anonymity](#anonymity) applies in the app, CSV exports and MCP.** Database operators can read individual answers. Comments identify their authors.

## Installation

- **Linux or macOS.** Download the binary archive from [Releases](https://github.com/devuo/opendx/releases/latest). Choose `arm64` for Apple Silicon or ARM64 servers and `amd64` for x86-64. Verify the archive against `SHA256SUMS` before extracting it.
- **Fly.io.** Download **Source code** from [Releases](https://github.com/devuo/opendx/releases/latest) or clone a release tag. [Reserve the app name](#flyio) before configuring Slack.
- **Sample data.** [Run locally without Slack](#local-development).

## Configuration

### Connect Slack

Choose a public HTTPS origin for the server. On Fly.io, [reserve the app name](#flyio) first and use `https://<app-name>.fly.dev`.

1. In [Slack apps](https://api.slack.com/apps), select **Create New App → From a manifest** and choose the workspace.
2. Paste [slack-manifest.yaml](slack-manifest.yaml). Replace `YOUR-OPENDX-URL` with the hostname only, for example `my-opendx.fly.dev`. The resulting redirect URL should be `https://my-opendx.fly.dev/auth/slack/callback`.
3. Copy the **Client ID** and **Client Secret** from **Basic Information**. Install the app and copy the **Bot User OAuth Token** from **OAuth & Permissions**.

### Credentials

Generate `OPENDX_SESSION_SECRET` with `openssl rand -hex 32`. Use the first Admin’s verified Slack email. On Fly.io, save these values in `$HOME/.opendx-secrets` outside the checkout with permissions `0600`.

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
| `OPENDX_DATABASE` | `/data/opendx.db` | SQLite file. |
| `OPENDX_ADDR` | `127.0.0.1:8080` (Fly `:8080`) | HTTP listener. |
| `OPENDX_METRICS_ADDR` | `127.0.0.1:9091` (Fly `:9091`) | Private Prometheus listener. |
| `OPENDX_SESSION_SECRET` | random in development | Signs session cookies and MCP access tokens. Required in production (32+ characters). |
| `OPENDX_SLACK_TEST_WORKSPACE`, `OPENDX_SLACK_TEST_USERS` | unset | Set both to restrict the [Slack sandbox](docs/slack-sandbox.md) to a workspace and roster. |
| `SLACK_BOT_TOKEN` | unset | Restricts sign-in to the bot’s workspace. OpenDX syncs People at startup and hourly. The [manifest](slack-manifest.yaml) lists the required scopes. |
| `OPENDX_BASE_URL` | `https://$FLY_APP_NAME.fly.dev` on Fly, required for standalone production | Public HTTPS origin and MCP OAuth issuer. Omit the trailing slash. |
| `OPENDX_SLACK_CLIENT_ID` | none | Client ID for Sign in with Slack. |
| `OPENDX_SLACK_CLIENT_SECRET` | none | Client Secret for Sign in with Slack. |
| `OPENDX_BOOTSTRAP_ADMIN_EMAIL` | unset | Email of the first Admin. Bootstrap is disabled once any Admin exists, even a deactivated one. |
| `OPENDX_RECOVERY_ADMIN_ID` | unset | Temporary Slack member ID for [Admin recovery](docs/recovery.md#recover-admin-access). |
| `OPENDX_DEV_LOGIN` | off | `1` lets anyone sign in as any Person. Requires a loopback web listener and no Slack credentials. Disabled on Fly. |

## Deployment

### Linux or macOS

1. Set the [credentials](#credentials) in the service environment. Set `OPENDX_BASE_URL` to your public HTTPS origin and `OPENDX_DATABASE` to a file in a writable, persistent directory. Leave `OPENDX_DEV_LOGIN` off.
2. Run `./opendx serve` from the extracted directory. Forward HTTPS traffic to the web listener on port 8080. Keep the metrics listener on port 9091 private.
3. Check `/healthz` on the web listener, then [verify access](#verify-access).

### Fly.io

Sign in with [flyctl](https://fly.io/docs/flyctl/install/). Run the commands from the directory containing the [Dockerfile](Dockerfile) and [Fly template](fly.toml.example).

The template uses one shared CPU and 256 MB of RAM. The example creates a 1 GB volume. Check [Fly pricing](https://fly.io/pricing/) before creating resources.

**First deployment**

Choose a region with `fly platform regions`. The example uses Frankfurt (`fra`).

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

Reuse `fly.toml` and `APP` on upgrades. Keep automatic stops disabled so the scheduler runs when idle. Immediate deployments briefly interrupt service and skip the wait for health checks.

```sh
fly deploy --ha=false --app "$APP"
fly status --app "$APP"
fly volumes list --app "$APP"
curl -fsS --retry 10 --retry-all-errors --retry-delay 3 "https://$APP.fly.dev/healthz"
```

Verify that exactly one Machine exists. Check that it runs with `opendx_data` attached and `/healthz` returns `ok`. To increase RAM, edit `memory` under `[[vm]]` and redeploy.

**Troubleshooting and cleanup**

- If the health check fails, inspect `fly logs --app "$APP"`. Verify the Slack credentials, workspace and volume mount at `/data`.
- Stopped Machines and retained volumes can [incur storage charges](https://docs.fly.io/about/pricing). For disposable installations, verify the app name and back up any data you need before deleting the app and its volumes.

### Verify access

Select **Sign in with Slack** using the bootstrap account. Confirm you can open **People**.

### Upgrades

[Back up SQLite](docs/recovery.md) and verify that the bot token belongs to the original workspace. OpenDX runs migrations and checks the workspace at startup. Startup fails if Slack is unreachable or the workspace differs.

When upgrading from v0.1.0, the first production start binds the database to the workspace. Users must sign in again and renew MCP consent.

OpenDX writes JSON logs to stdout and serves [Prometheus metrics](docs/operations.md) at `:9091/metrics`.

## Usage

### Slack sender

In **Snapshot settings → Lifecycle messages**, choose a sender with their permission. **Preview** shows the name, avatar, invitation and results message. Save the messages before kickoff.

Slack posts through the app and displays an APP label. The same sender appears on reminders and progress updates. A scheduled Nudge can override the sender. Select **OpenDX bot** to use the app identity.

### Schedule a Snapshot

1. In **People**, sync Slack and assign at least three active People to Teams.
2. In **Snapshot settings**, preview the survey and choose a Monday on or after today (UTC). Reschedule expired Drafts. If fewer than three People qualify at opening, correct the Team assignments and save the paused Draft’s schedule again.
3. Respondents open their Slack DM link, sign in and complete the survey in the browser.
4. OpenDX closes the Snapshot at 100% Participation. An Admin can [close earlier](docs/adr/0004-earliest-close.md) at 90% Participation or from midnight UTC on the Saturday after the Monday send date. The deadline alone does not close it.

### Read results

Start with **Results → Summary**. Check Participation before comparing Snapshots. The **Experience Index** gives each available Driver score equal weight.

| View | What to check |
| --- | --- |
| Drivers | The share of applicable ratings marked **Very often** or **Always**. Votes show what Respondents want to improve. |
| Workflows | The average in the original unit and the share of answers within the Optimal range. |
| CSAT | Satisfaction with individual tools and practices. |
| Allocation | How Respondents divide their time across categories. |
| Heatmap | Differences across Teams or Attribute values. |

Compare Driver scores with Workflow results before [choosing an improvement](docs/pilot.md).

[Download the illustrated guides](https://github.com/devuo/opendx/releases/latest/download/opendx-docs.zip). Extract the archive and open `index.html` for screenshots, worked examples and CSV instructions.

### Anonymity

- **Anyone with database access can see individual answers.** OpenDX enforces [anonymity in the application](docs/adr/0002-app-level-anonymity.md). Restrict access to SQLite and its backups.
- Web results, CSV exports and MCP hide aggregates with fewer than three applicable Responses, even for Admins. A Team with three Responses can still have a hidden Driver score if one rating is inapplicable.
- **Comments identify their authors.** Global Comments are visible to everyone with results access. For Limited Comments, OpenDX records the author’s Team at Snapshot opening. Only current members of that Team and its current direct parent can read them. A named CSAT Comment can reveal a self-reported Attribute when that Attribute determines eligibility. OpenDX asks for confirmation before saving it.

### Connect an MCP client

Add `<OPENDX_BASE_URL>/mcp` as a Streamable HTTP server. The client discovers the OAuth settings and opens a browser. Sign in with Slack, check the client name and redirect destination, then approve access.

- **Read access.** Any active Person can list closed Snapshots, compare results, inspect trends and read visible Comments. Start with `list_snapshots`, then `get_overview` or `get_driver_results`. The same privacy rules apply as in the web app.
- **Admin access.** Reconnect and approve Admin access to manage People, Teams, Attributes, questions, schedules and Notifications. Both `delete_team` and `close_snapshot` require `confirm: true`. Admin changes from the web app and MCP appear in `/admin/audit`.

Tokens expire after 24 hours. Deactivating a Person in OpenDX revokes access. Rotating `OPENDX_SESSION_SECRET` signs out all clients.

## Local development

Use Make and the Go version in [go.mod](go.mod). Run from the repository root.

```sh
unset SLACK_BOT_TOKEN OPENDX_SLACK_CLIENT_ID OPENDX_SLACK_CLIENT_SECRET
make dev
```

1. Open [Dev login](http://localhost:8080/dev/login) and choose **Ada Moreno** for Admin access.
2. Compare sample Snapshots in **Results → Summary**.
3. Check the [Slack outbox](http://localhost:8080/dev/slack-outbox) for captured messages.

`make dev` seeds `./data/opendx.db` on first use and reloads Go, templ and CSS changes. Keep it local. Dev login lets anyone who can reach the app sign in as any Person.

To test scheduling and delivery, stop the dev server and run `make sim`. Open the [simulator console](http://localhost:8081) to advance the clock, follow invitations through fake Slack and publish results. See the [simulator walkthrough](docs/simulator.md) or [test with a real Slack sandbox](docs/slack-sandbox.md).

## Contributing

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
