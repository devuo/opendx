# Rehearse a Snapshot in Slack

## Choose the test environment

Start with `make sim` or `make e2e`. Both use a local directory, clock, sign-in service and Slack outbox. The Go integration test below exercises the stricter QA configuration over loopback HTTPS with separate browser sessions, three allowed users, an unlisted identity and an identity from another workspace.

```sh
go test ./internal/app -run 'Test(SlackSandbox|SandboxRehearsal)' -count=1
```

For a live rehearsal, use a dedicated [Slack developer sandbox](https://docs.slack.dev/tools/developer-sandboxes/) and a separate Slack app. In the [Developer Program](https://api.slack.com/developer-program), sign in, create a free sandbox named **OpenDX QA** and choose an empty sandbox for interactive accounts. The seven-user template fills all eight Basic member slots with the owner and demo profiles. Basic has no guest slots. Use the template only for directory and delivery checks. Check the expiration date. Record the workspace ID and copy member IDs from profiles. Confirm which accounts can actually sign in and open DMs. A sample directory entry alone does not establish access to a browser session. For an end-to-end run, use at least three authorized, independently accessible accounts. Keep additional identities in the simulator until access is arranged.

## Isolate the installation

1. Choose a dedicated HTTPS origin and a private, empty data directory. Use one OpenDX process. Keep the metrics port private.
2. Create a Slack app from [the manifest](../slack-manifest.yaml) in the sandbox. Change the app name and bot display name to **OpenDX QA**. Replace `https://YOUR-OPENDX-URL` with that origin, keeping `/auth/slack/callback`. Review the scopes and install in the sandbox only. Keep the bot installation separate from [Sign in with Slack](https://docs.slack.dev/authentication/sign-in-with-slack/). OpenDX requests openid, email and profile when a Person signs in. Adding them to the installation request conflicts with bot scopes.
3. Inject the following variables through the test deployment's secret manager. Keep credentials, authorization codes and session cookies out of source control, chat and logs.

| Variable | Value |
|---|---|
| OPENDX_BASE_URL | HTTPS origin matching the redirect URL |
| OPENDX_DATABASE | A dedicated path such as /data/qa/run-01/opendx-qa.db |
| OPENDX_SLACK_TEST_WORKSPACE | Expected workspace ID beginning with T |
| OPENDX_SLACK_TEST_USERS | Comma-separated unique member IDs, including the test Admin |
| OPENDX_BOOTSTRAP_ADMIN_EMAIL | Verified Slack email for that Admin |
| OPENDX_SLACK_CLIENT_ID, OPENDX_SLACK_CLIENT_SECRET | Credentials of the sandbox app |
| SLACK_BOT_TOKEN | Bot token from that installation |
| OPENDX_SESSION_SECRET | Fresh random secret of at least 32 characters |
| OPENDX_DEV_LOGIN | Leave unset |

Run `opendx sandbox-check` first. It calls `auth.test` and `users.list`, checks the bot, workspace ID and active roster (excluding pending invitations flagged by Slack as `is_invited_user`), and opens no database or DM. It cannot certify that this is a sandbox, prove who controls a user, validate the OAuth secret, test write scopes or verify HTTPS routing. Check the workspace in the portal independently.

Only start `opendx serve` after authorizing the roster and test messages. The scheduler processes due work at startup. The database is bound to the workspace and sorted roster on first setup. Restarts verify this binding before migrations. For a different roster or workspace, choose a fresh directory and session secret. Keep the old directory private. QA refuses seeding and dev login. It limits sync and sign-in to the roster, checks the workspace on sign-in, and labels test messages with **[OpenDX QA]**.

## Live acceptance checks

Use a distinct browser profile per account. Do not copy cookies between profiles. Use synthetic answers. Tell testers that Comments have named authors.

| Scenario | Expected observation |
|---|---|
| Admin signs in and syncs People | Only roster members appear. The verified bootstrap account is Admin. |
| Two active People assigned to a Team | Scheduling is refused. No kickoff goes out. |
| Assign a third, schedule and wait for opening | Each eligible Person gets one labelled invitation. Check recipients in Slack and aggregate confirmations in Overview. |
| Open an invitation while signed out | Sign-in returns to that survey. A user outside the roster is denied. |
| Submit two Responses, then the third | Results stay closed until the third Response. With exactly three Respondents this closes automatically. |
| Open the results DMs with fresh sessions | The links return to published results. A Driver with only two applicable ratings remains Hidden. |
| Restart on the same volume | No duplicate invitations or results. Confirm scheduler progress in private metrics. |

Use the simulator for clock jumps, deactivation, forced rate limits, delivery failures and interrupted requests. A Slack API confirmation does not prove a Person read a DM. Inspect ambiguous attempts before deciding on follow-up. Record only counts and timings. After the run, stop the test process, revoke test app access and apply the agreed retention policy to data and backups.

## Three-person rehearsal

Run the offline version with no credentials. Run this test in isolation because
it temporarily replaces the process-wide default HTTP transport.

```sh
go test -tags slackqa ./internal/app -run '^TestHybridSandboxLocal$' -count=1 -v
```

The live variant uses the Slack Web API for directory sync and DMs. It uses
a disposable local database, synthetic OIDC identities, a test clock and
local HTTP form submissions. It replaces localhost buttons with plain text.
It cannot prove Slack sign-in, message reads or link navigation.

Only for an authorized sandbox, verify the workspace ID and exactly three
distinct consenting test IDs before starting. Set OPENDX_SLACK_TEST_WORKSPACE,
OPENDX_SLACK_TEST_USERS (comma-separated, first is local test admin) and
SLACK_BOT_TOKEN in a temporary environment. Never commit credentials.
The command below sends **six real DMs**. Check for partial delivery before
repeating it. Each invocation has a fresh duplicate guard.

```sh
go test -tags slackqa ./internal/app -run '^TestHybridSandboxLive$' -count=1 -v -timeout=5m -args -hybrid-send
```

### Switch identities in Chromium

The picker at `/qa` is mounted only by the temporary HTTPS test server in
`internal/app/qa_picker_test.go` with the `slackqa` build tag. Neither
`opendx serve` nor a production binary built with the tag contains that handler.
The page offers OPENDX1 (test Admin), OPENDX2 and OPENDX3 in roster order. A
same-origin POST sets only the local simulator's short-lived identity choice
and starts OpenDX's normal OIDC callback flow. Use a private test machine.

For Linux, install the locked dependencies with `npm ci --prefix e2e` and provide Chromium
at `/usr/bin/chromium`. Run from the repository root on Linux. No Slack
credentials are needed for this offline check.

```sh
go test -tags slackqa ./internal/app -run '^(TestQAPickerBoundary|TestHybridSandboxLocal)$' -count=1 -v -timeout=5m -args -hybrid-browser
```

For the authorized live rehearsal described above, append `-hybrid-browser`
after `-hybrid-send` in the live command. This replaces the HTTP submissions
in that run. It does not require an additional run or a Slack browser session.
Do not run both live commands for the same rehearsal.

The browser uses one fresh context, no Slack token, one local OpenDX origin and
the local sign-in simulator. The test checks two pre-publication denials,
submits all three Responses, then returns to the first two identities to
verify the same privacy threshold for every viewer. The Go harness checks
Slack receipts separately. It tears down the selector and database on exit.

### macOS handoff

Open **opendx QA.command** in the e2e folder from Finder. It needs Node.js 20+
and npm. When Finder cannot find a compatible Node.js, the launcher tries
the default version from NVM. The offline Snapshot also needs the Go toolchain from go.mod. The
launcher offers to install the locked Playwright dependencies and Chromium.
If macOS asks for a security decision, review the source first. Leave
Gatekeeper and device management policies intact.

- **Offline test** runs the temporary selector and the three-Response
  rehearsal with the Slack simulator. It sends no external messages.
- **Slack profiles** opens three dedicated Chromium windows for manual
  sign-in. Enter the sandbox home URL with a trailing slash. Never enter
  a magic link into the launcher. Each window has an identity tab. Check
  the workspace and account before continuing. Close all three windows
  before reopening the launcher.

Chromium stores its own sessions under Library/Application Support/opendx/Slack QA
in the current user's home directory. Keep that folder private. No Slack
session is exported into the repository. Treat profiles as local credentials.
The profile launcher does not send invitations, submit Responses or validate
OAuth. A real login rehearsal also needs an accessible HTTPS OpenDX server with
a matching redirect URL, an authorized test roster and a fresh Snapshot.
The plain-text messages from the hybrid rehearsal contain no working links.

### Follow the invitation and results buttons in three profiles

The tagged Go tests start one temporary OpenDX server with a fresh QA database.
They sync the roster, reject scheduling with only two eligible People, assign
the third, and schedule a two-week Snapshot for today if it’s Monday in UTC
or for the next Monday otherwise. One scheduler tick opens it. For a future
Monday, the harness restores the test clock after opening so the time jump
doesn’t invalidate Slack sign-in tokens. The browser signs out of OpenDX
before following each invitation and each results button. The Slack
session stays in its own profile. The test expects two pre-close 404s,
automatic close on the third Response, three confirmed messages of each
kind, and Hidden for both the score and count of the Driver with just two
applicable ratings.

The offline checks cover all seven start days and run the browser journey
both today and on a simulated Tuesday. They use disposable profiles,
simulated OIDC and links from the Slack simulator’s captured messages.

```sh
go test -tags slackqa ./internal/app -run '^(TestProfileMonday|TestProfileJourneyLocal|TestProfileJourneyTuesdayLocal)$' -count=1 -timeout=5m -args -hybrid-browser
```

For the live test, register `https://127.0.0.1:18443/auth/slack/callback`
on a dedicated sandbox app and install its bot using the manifest above.
Only this Mac can follow the links while the test runs. A temporary TLS
key is trusted by the test processes for that run. No system trust changes
are needed. Set the workspace ID, three member IDs in OPENDX1–3 order,
OPENDX1's bootstrap email, Slack client credentials and bot token as above.
Set `OPENDX_SLACK_WORKSPACE_URL` to the exact workspace home URL used by
the launcher. Close the three signed-in windows before starting.

**This sends real Slack messages.** Run only with explicit permission for
those three accounts. Keep the windows available for Slack consent. Each
invocation starts a fresh Snapshot, so check for partial deliveries before
retrying. The live test is disabled in CI.

```sh
go test -tags slackqa ./internal/app -run '^TestProfileJourneyLive$' -count=1 -timeout=25m -args -profile-send
```
