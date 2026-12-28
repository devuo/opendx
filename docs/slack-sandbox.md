# Rehearse a Snapshot in Slack

## Choose the test environment

Start offline with `make sim` or `make e2e`. Both use a local directory, clock, sign-in service and Slack outbox. Test QA restrictions over loopback HTTPS with separate browser sessions for three allowed users, an unlisted identity and an identity from another workspace.

```sh
go test ./internal/app -run 'Test(SlackSandbox|SandboxRehearsal)' -count=1
```

For live tests, create a dedicated [Slack developer sandbox](https://docs.slack.dev/tools/developer-sandboxes/) named **OpenDX QA** in the [Developer Program](https://api.slack.com/developer-program). Use a separate Slack app.

- Choose an empty sandbox for interactive tests. The seven-user template fills all eight Basic member slots including the owner. Basic has no guest slots. Reserve the template for directory and delivery checks.
- Check the expiration date and record the workspace ID and member IDs from profiles. Confirm at least three authorized users can sign in independently and open DMs. Keep inaccessible identities in the simulator.

## Isolate the installation

1. Use one OpenDX process, a dedicated HTTPS origin, a private empty data directory and a private metrics port.
2. Create the app from [the manifest](../slack-manifest.yaml). Set the app and bot display names to **OpenDX QA**. Replace `https://YOUR-OPENDX-URL` with the origin and keep `/auth/slack/callback`. Review the scopes and install only in the sandbox.
3. Reserve `openid`, `email` and `profile` for [Sign in with Slack](https://docs.slack.dev/authentication/sign-in-with-slack/). Including them in the installation request conflicts with bot scopes.
4. Set the variables below through the deployment’s secret manager. Keep credentials, authorization codes and session cookies out of source control, chat and logs.

| Variable | Value |
|---|---|
| `OPENDX_BASE_URL` | HTTPS origin matching the redirect URL |
| `OPENDX_DATABASE` | Dedicated path ending in `opendx-qa.db`, e.g. `/data/qa/run-01/opendx-qa.db` |
| `OPENDX_SLACK_TEST_WORKSPACE` | Workspace ID beginning with T |
| `OPENDX_SLACK_TEST_USERS` | Comma-separated unique member IDs, including the test Admin |
| `OPENDX_BOOTSTRAP_ADMIN_EMAIL` | Test Admin’s verified Slack email |
| `OPENDX_SLACK_CLIENT_ID`, `OPENDX_SLACK_CLIENT_SECRET` | Sandbox app credentials |
| `SLACK_BOT_TOKEN` | Sandbox installation’s bot token |
| `OPENDX_SESSION_SECRET` | Fresh random secret of at least 32 characters |
| `OPENDX_DEV_LOGIN` | Leave unset |

Run `opendx sandbox-check` first. It calls `auth.test` and `users.list` to verify the bot, workspace ID and active roster. It excludes pending invitations flagged `is_invited_user` and opens no database or DM. Independently confirm the sandbox in the portal, account control, OAuth secret, write scopes and HTTPS routing.

**Authorize the roster and test messages before starting `opendx serve`.** The scheduler processes due work immediately. QA disables seeding and dev login, restricts sync and sign-in to the roster, verifies the workspace at sign-in and prefixes messages with **[OpenDX QA]**.

First startup binds the database to the workspace and sorted roster. Restarts verify this binding before migrations. If either changes, use a fresh directory and session secret. Keep the old directory private.

## Live acceptance checks

Use separate browser profiles with independent cookies and synthetic answers. Tell testers that Comments identify their authors.

| Scenario | Expected result |
|---|---|
| Admin signs in and syncs People | Only roster members appear. The verified bootstrap account is Admin. |
| Assign two active People to a Team | Scheduling fails. No invitations go out. |
| Assign a third, schedule and wait for opening | Each eligible Person gets one labelled invitation. Compare Slack recipients with aggregate confirmations in Overview. |
| Open an invitation while signed out | Sign-in returns to that survey. OpenDX denies users outside the roster. |
| Submit two Responses, then the third | Results remain unavailable until the third Response automatically closes the three-person Snapshot. |
| Open results DMs with fresh sessions | Links lead to published results. A Driver with two applicable ratings remains Hidden. |
| Restart on the same volume | Each recipient still has one invitation and one results DM. Verify scheduler progress in private metrics. |

Use the simulator for clock jumps, deactivation, forced rate limits, delivery failures and interrupted requests. Slack confirms acceptance only. Check ambiguous attempts before follow-up. Record only counts and timings. After testing, stop the process, revoke test app access and apply the retention policy to data and backups.

## Three-person rehearsal

Run the offline test without credentials. Isolate it because it temporarily replaces the process-wide default HTTP transport.

```sh
go test -tags slackqa ./internal/app -run '^TestHybridSandboxLocal$' -count=1 -v
```

The hybrid test uses live Slack for directory sync and plain-text DMs. It uses a disposable database, synthetic OIDC identities, a test clock and local HTTP submissions. Test real Slack sign-in and link navigation separately with the three-profile journey. Neither test establishes whether a Person read a message.

**The live command sends six real DMs.** Verify the sandbox and get permission from exactly three distinct users. Set `OPENDX_SLACK_TEST_WORKSPACE`, `OPENDX_SLACK_TEST_USERS` (comma-separated, local test Admin first) and `SLACK_BOT_TOKEN` in a temporary environment. Check for partial delivery before retrying. Duplicate protection resets on each invocation.

```sh
go test -tags slackqa ./internal/app -run '^TestHybridSandboxLive$' -count=1 -v -timeout=5m -args -hybrid-send
```

### Switch identities in Chromium

The temporary HTTPS test server in `internal/app/qa_picker_test.go` mounts `/qa` under the `slackqa` build tag. Production binaries and `opendx serve` exclude this handler even with the tag. Use a private test machine.

The picker lists OPENDX1 (Admin), OPENDX2 and OPENDX3 in roster order. A same-origin POST records a short-lived identity choice in the simulator and starts the normal OIDC callback flow.

On Linux, run `npm ci --prefix e2e`, provide Chromium at `/usr/bin/chromium` and run the offline check from the repository root.

```sh
go test -tags slackqa ./internal/app -run '^(TestQAPickerBoundary|TestHybridSandboxLocal)$' -count=1 -v -timeout=5m -args -hybrid-browser
```

For the authorized live hybrid test, append `-hybrid-browser` after `-hybrid-send` to replace HTTP submissions. **Run only one live variant.**

Chromium uses one fresh context, one local OpenDX origin and simulated sign-in, without a Slack token or session. It checks two pre-publication denials, submits three Responses and revisits the first two identities to verify suppression for every viewer. The Go harness checks Slack receipts separately and removes the picker and database on exit.

### macOS handoff

In Finder, open **e2e/opendx QA.command**. The launcher requires Node.js 20+ and npm, with the NVM default as fallback. Offline tests also require the Go toolchain from `go.mod`. The launcher offers to install the locked Playwright dependencies and Chromium. Review the source before responding to macOS security prompts. Keep Gatekeeper and device policies intact.

- **Offline test** runs the picker and three-Response rehearsal against simulated Slack.
- **Slack profiles** opens three Chromium windows for manual sign-in. Enter the sandbox home URL with a trailing slash. Never enter a magic link. Check each identity tab, workspace and account. Close all three windows before reopening the launcher.

Treat `~/Library/Application Support/opendx/Slack QA` as private credentials. Sessions stay in Chromium outside the repository. The launcher only prepares profiles. To test OAuth, invitations and Responses, use an accessible HTTPS OpenDX server, matching redirect URL, authorized roster and fresh Snapshot. Hybrid DMs contain no working links.

### Follow the invitation and results buttons in three profiles

The tagged tests start one temporary server with a fresh QA database. They sync the roster, verify scheduling fails with two eligible People, assign the third and schedule a two-week Snapshot for the current or next Monday (UTC). One scheduler tick opens it. After advancing to a future Monday, the harness restores the clock to keep Slack tokens valid.

Each profile retains its Slack session and signs out of OpenDX before following each invitation and results button. Expect two pre-close 404s, automatic close on the third Response, three confirmed invitations and three confirmed results DMs. Both score and count must show Hidden for a Driver with two applicable ratings.

Offline checks cover all seven start days. The browser journey runs today and on a simulated Tuesday using disposable profiles, simulated OIDC and links from captured DMs.

```sh
go test -tags slackqa ./internal/app -run '^(TestProfileMonday|TestProfileJourneyLocal|TestProfileJourneyTuesdayLocal)$' -count=1 -timeout=5m -args -hybrid-browser
```

For a live test, register `https://127.0.0.1:18443/auth/slack/callback` on the sandbox app and install its bot using the manifest above. Links work only on this Mac during the test. The test processes trust a temporary TLS key for that run. System trust stays unchanged.

Set the workspace ID, three member IDs in OPENDX1–3 order, OPENDX1’s bootstrap email, Slack client credentials and bot token as above. Set `OPENDX_SLACK_WORKSPACE_URL` to the exact workspace home URL used by the launcher. Close all three signed-in windows before starting.

**This test sends real Slack messages.** Obtain explicit permission for all three accounts. Keep the windows available for Slack consent. Each invocation starts a fresh Snapshot. Check partial deliveries before retrying. CI disables this test.

```sh
go test -tags slackqa ./internal/app -run '^TestProfileJourneyLive$' -count=1 -timeout=25m -args -profile-send
```
