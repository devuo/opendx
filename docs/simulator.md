# Release simulator

The simulator runs OpenDX with disposable SQLite data, a clock you control and a local Slack provider (`internal/slacksim`). Use the console to inspect Slack requests and open survey invitations. The simulator runs locally and is excluded from the production image.

## Run it

```sh
make sim
```

| Server | URL | Purpose |
| --- | --- | --- |
| Console | http://localhost:8081 | Scenario controls, delivered DMs and Slack requests |
| OpenDX | http://localhost:8080 | Sign in with Slack enabled, dev login disabled |
| Fake Slack | http://localhost:8082 | OpenID Connect and Web API (`users.list`, `conversations.open`, `chat.postMessage`) |

`./data/sim` holds SQLite and `state.json` with the fixture, clock and session secret. Keep this directory private. Without `-reset`, the simulator resumes only its own valid scenarios. It leaves unrelated data such as the `make dev` database in `./data` or a damaged state file untouched and refuses startup.

**`make sim-reset` deletes the scenario** and starts the default fixture. Run `go run ./cmd/opendx-sim -h` for directory, address and fixture flags.

## Console

- **Reset scenario** deletes the database, clears Slack traffic and resets the clock to the selected fixture’s start.
- **Restart OpenDX** waits for queued results DMs and restarts the app with its database, clock, session secret and captured Slack traffic. Browser sessions survive. Restarting the simulator process also resumes the scenario but clears in-memory traffic.
- **Slack rate limits** makes the provider return HTTP 429 and `Retry-After: 60` for the next *n* `chat.postMessage` requests. OpenDX keeps the Notification pending. Press **+1 minute** and check **Slack requests** for the retry.
- **Delivered Slack DMs** lists accepted messages newest first. Follow a button to open the survey or results.
- **Slack requests** shows each Web API request, status, JSON body and response. Get console state as JSON with `GET /api/state`.

### Advance time

Use **+1 minute**, **+1 hour**, **+1 day** or a milestone. The clock moves forward in whole minutes. Before advancing, the simulator waits for deliveries outside scheduler ticks so results DMs keep the Admin’s close time.

Each jump runs one scheduler pass at the destination, simulating downtime. Any due hourly People sync runs first. The console waits for the pass to finish.

| Milestone | Effect |
|---|---|
| **Send date** | Opens the Draft and sends kickoff DMs. |
| **Next delivery time** | For a Draft, the Admin notice on the Monday one week before opening. For an Open Snapshot, the next weekday delivery after kickoff day for reminders, Team lead updates and Admin progress. All simulated People use UTC. Scheduled deliveries skip weekends. |
| **Deadline passed** | Advances to the day after the Friday deadline. Scheduled post-deadline Notifications can go out on weekdays. |

### Signing in

Choose **Sign in with Slack** and select an active Person. Ada Moreno is the bootstrap Admin. The provider remembers your choice. To switch accounts, sign out of OpenDX and select **Sign out of the fake Slack** in the console, or use a private window.

When signed out, open **Take survey** or **View results** from a DM. Sign-in returns to that Snapshot’s survey or results in the same tab.

## Fixtures

All fixtures use Teams, People and published Snapshots from `internal/seed`, with matching Slack profiles. The clock starts Monday 2027-01-04 at 09:00 UTC.

| Fixture | Starting point |
| --- | --- |
| `kickoff` (default) | One-week Draft scheduled for Monday 2027-01-11 with daily Respondent reminders at 09:00. |
| `open` | `kickoff` advanced to opening. All 18 Respondents have invitations. |
| `seeded` | Seeded organization and past Snapshots only. |

## The Playwright journey

```sh
make e2e
```

The first run installs `@playwright/test` and Chromium. CI runs the `e2e` job. The journey uses a fresh temporary directory and `localhost` ports 18080–18082 to match manual sign-in cookie behavior.

1. Reset to `kickoff` and rate-limit the next `chat.postMessage`.
2. Advance to the send date. Verify HTTP 429, zero deliveries and `Retry-After` in the request log.
3. Advance one minute. Verify all 18 invitations arrive after retry.
4. Restart OpenDX. Check the clock, Snapshot and DMs remain unchanged.
5. Have three Respondents open **Take survey**, sign in and complete every step.
6. Advance past the deadline. Ada signs in, opens **Close the Snapshot** under **Needs attention** and verifies 3 of 18 Responses in Snapshot settings. She closes the Snapshot, returns to Overview and opens Results from the sidebar.
7. Verify all 20 People receive **View results**. Follow a link and check the new Snapshot’s Drivers page shows an Experience Index from three Responses.

## Scenario coverage

| Scenario | Whole app over HTTP (`internal/app`) | MCP over streamable HTTP (`internal/app/mcp*_test.go`) | Simulator (`internal/sim`, `internal/slacksim`) | Playwright journey (`e2e/`) |
| --- | --- | --- | --- | --- |
| Switch OPENDX1–3 within one context and check publication for each | `TestQAPickerBoundary`, `TestHybridSandboxLocal` (slackqa tag) | | Loopback OIDC | `qa/runner.cjs` via [QA harness](slack-sandbox.md#switch-identities-in-chromium) |
| Sender preview, personalized invitations, three isolated Respondents, publication after the third Response and suppression below three applicable ratings | | | `kickoff` with three eligible People | `three-sessions.spec.ts` (simulated Slack) |
| Restart during a Snapshot, simultaneous final Responses with retries, restart after publication and session expiry | `TestSandboxConcurrentResponsesAcrossRestarts` | | | |
| Persistent profiles, fresh OpenDX sign-in from invitation and results buttons, two pre-close denials and suppression for every viewer | | | Temporary HTTPS server and simulated Slack inboxes | [TestProfileJourneyLocal and TestProfileJourneyTuesdayLocal](slack-sandbox.md#follow-the-invitation-and-results-buttons-in-three-profiles) |
| Scheduling and opening on the send date | `TestSnapshotScheduling`, `TestSnapshotOpensOnSendDateAndFreezesQuestionsAndPopulation` | | `TestResetAndAdvanceThroughSnapshotMilestones` | Steps 1–2 |
| Kickoff DM to every Respondent | `TestSnapshotKickoffDeliversToEachRespondent` (in-memory Slack) | | `TestResetAndAdvanceThroughSnapshotMilestones` (real Web API client, loopback fake) | Steps 2–3 |
| Slack Web API wire format | `internal/slack` unit tests (stubbed transport) | | `TestWebAPIClientAgainstLoopbackFake` | |
| Rate limit and retry | | | `TestRateLimitedPostIsCapturedAndThenAccepted`, `TestRateLimitedKickoffIsRetried` | Steps 1–3 |
| Restart without losing the scenario | `TestSnapshotCloseDeliversResultsToActivePeopleAfterRestart`, `TestRespondentRemindersAreNotRepeatedAfterRestart` | `TestOAuthCodesDontSurviveARestart` | `TestRestartKeepsTheScenario` (OpenDX and the simulator process), `TestStartNeverDeletesADatabaseItCantResume` | Step 4 |
| Sign in with Slack | `TestSignInWithSlack` and the other `auth_test.go` tests | `TestMCPClientAuthorizesThroughSlackAndListsTools`, `TestMCPAuthorizationRefusesPeopleWhoCantSignIn` | `TestAuthorizeLetsABrowserChooseWhoIsSignedIn`, `TestDeliveredLinkOpensInABrowser` | Steps 5–7 |
| Signed-in navigation | `TestShellShowsTheManageGroupOnlyToAdmins`, `TestShellMenuButtonOpensADrawerWithEverySection` | | | Step 6 checks mobile drawer focus, dismissal and resize |
| Admin forms at 320 and 390 px | `TestAdminValidationKeepsDraft` | | `open` fixture | `admin-forms.spec.ts` checks tooltip dismissal, validation from Preview and retained schedule and Nudge drafts |
| Overview after sign-in and close | `TestOverviewRunningAndClosed` | | | Step 6 checks Needs attention, Participation, cancellation, publication, Overview redirect and Results navigation |
| Keyboard access, accessible names, contrast and horizontally scrollable tables | | | `open` fixture | `accessibility.spec.ts` runs axe-core and checks keyboard focus in Chromium. |
| Survey and Heatmap at 320, 390 and 1280 px | `TestSurveyStepCountFollowsCSATAudience`, `TestHeatmapDataTypesByTeamAndHRAttribute` | `TestMCPHeatmapMatchesTheWebApp` | `open` fixture | `responsive.spec.ts` checks touch and keyboard input, focus, saved ratings after Back, navigation, range labels and scrolling within the Heatmap |
| Resume a survey, confirm a CSAT Comment and correct Allocation totals | `TestSurveyResumeAndCompletionNavigation`, `TestSurveyStepCountFollowsCSATAudience`, `TestCSATStepTakesOptionalCommentsAndPublishesResults`, `TestAllocationStepRefusesTotalsOtherThan100` | | `kickoff` fixture | `survey-completion.spec.ts` checks touch and keyboard opt-in, removal, missing confirmation, restored visibility after Back and the completion link |
| Survey completion | `survey_test.go`, `TestAdminTracksResponsesByFrozenTeam`, `TestLastResponseClosesSnapshotBeforeDeadline` | | | Step 5 with htmx and Alpine |
| Earliest close and results DMs | `TestTwoWeekSnapshotCanCloseAfterFirstFriday`, `TestSnapshotCanCloseAtExactlyNinetyPercentParticipation`, `TestSnapshotCloseDeliversResultsToActivePeopleAfterRestart` | `TestMCPDestructiveToolsNeedConfirm`, `TestMCPCanCloseSnapshotEarlyAtHighParticipation` | `TestResetAndAdvanceThroughSnapshotMilestones` (Deadline passed milestone), `TestCloseDeliversResultsBeforeNextConsoleAction` (immediate advance or restart) | Steps 6–7 |
| Published results and the Minimum group size | `TestDriversResultsPublishOnClose` and the other results tests | `TestMCPDriverResultsMatchTheWebApp`, `mcp_results_test.go` | | Step 7 |
| Reminders, Team lead updates and Nudges | `reminders_test.go`, `role_notifications_test.go`, `nudges_test.go` | `mcp_admin_test.go` (scheduling Nudges) | `TestNextDeliveryTimeSkipsWeekendsAndDelivers` | |
| Repeatable rehearsals (People sync and Snapshot tick in one pass) | | | `TestIdenticalRehearsalsMakeTheSameSlackRequests` | Run-to-run |

Before deployment, verify real Slack installation and scopes, Fly deployment and volumes, Litestream and Sentry separately.
