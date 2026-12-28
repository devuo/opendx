# Release simulator

The release simulator (`cmd/opendx-sim`) runs the real OpenDX app on your machine against:

- a **disposable fixture database**, which you can reset whenever you like,
- a **fake clock** that only moves when you tell it to, so you can jump straight to Snapshot milestones,
- a **loopback fake Slack** (`internal/slacksim`). OpenDX's real Slack Web API client (`slack.WebAPI`) talks to it, and so does OpenDX's real Sign in with Slack code. The whole-app test harness signs in through this same fake.

Use it to rehearse a release before a real deploy: you see the Slack requests OpenDX makes, and you open the links it delivers in a real browser. It is a development tool. It is not in the Docker image and never runs on Fly.

## Run it

```sh
make sim
```

The `make sim` task starts three servers:

| Server | URL | What it is |
| --- | --- | --- |
| Console | http://localhost:8081 | Scenario controls, delivered Slack DMs, captured Slack requests |
| OpenDX | http://localhost:8080 | The real app, with Sign in with Slack turned on and the dev login turned off |
| Fake Slack | http://localhost:8082 | OpenID Connect provider and Web API (`users.list`, `conversations.open`, `chat.postMessage`) |

The scenario lives in `./data/sim`: the SQLite database plus `state.json`, which holds the fixture, the clock and the session secret. `make sim-reset` throws it away and starts the default fixture again. Without `-reset`, the simulator only resumes a scenario it saved itself. If the directory holds anything else, such as the `make dev` database in `./data` or a damaged `state.json`, it refuses to start and deletes nothing. Run `go run ./cmd/opendx-sim -h` to see the flags (directory, addresses, fixture).

## Console

- **Fixture**: pick a fixture and press **Reset scenario**. A reset deletes the database, clears captured Slack traffic and sets the clock back to the fixture's start.
- **Restart OpenDX**: waits for any queued results DMs, then stops OpenDX and starts it again on the same database and clock. Browser sessions survive, because the session secret is part of the scenario. Restarting the `opendx-sim` process also resumes the scenario. Captured Slack traffic is kept in memory, so it survives **Restart OpenDX** but starts empty when the process restarts.
- **Time**: one button per upcoming Snapshot milestone, plus **+1 minute**, **+1 hour** and **+1 day**. The clock only moves forward, in whole minutes. Each step waits until OpenDX's scheduler has finished processing the new time, including the hourly People sync when it falls due (it runs first, in the same pass), so the console shows the result straight away and repeated runs give the same result. A step also waits first for any delivery OpenDX started outside its scheduler ticks, such as the results DMs after an Admin closes the Snapshot, so those DMs carry the time of the close. A jump runs a single scheduler pass at the new time, the same as a Machine that was down for that long.
  - **Send date**: the Draft Snapshot opens and kickoff DMs go out.
  - **Next delivery time**: the next time the Notification planner can deliver. For a Draft, that's the delivery time on the Monday a week before the send date (the Admin's 7-day notice). For an Open Snapshot, it's the next weekday delivery time after kickoff day (reminders, Team lead updates and Admin progress). The planner never delivers on Saturdays or Sundays. The fake Slack gives every Person the UTC timezone.
  - **Deadline passed**: the day after the Friday deadline, when post-deadline Notifications can go out.
- **Slack rate limits**: the fake Slack answers the next *n* `chat.postMessage` requests with HTTP 429 and `Retry-After: 60`. OpenDX leaves the Notification pending and retries it on the next scheduler tick. Press **+1 minute** to see the retry under **Slack requests**.
- **Delivered Slack DMs**: every message the fake Slack accepted, newest first, with its link button. Open a link in your browser the way a Respondent would.
- **Slack requests**: every Web API request, with its status, its JSON body and the response.
- `GET /api/state` returns the same information as JSON.

### Signing in

OpenDX's **Sign in with Slack** sends you to the fake Slack. If your browser isn't signed in to the fake Slack yet, it shows a picker of the workspace's active People. Choose someone and you go straight back to OpenDX. **Sign out of the fake Slack** in the console clears that choice. Sign out of OpenDX too before you sign in as someone else, or use a private window. Ada Moreno, the first seeded Person, is the bootstrap Admin, so she becomes Admin the first time she signs in.

When you open **Take survey** or **View results** from a DM while signed out, Sign in with Slack returns you directly to that Snapshot’s survey or results in the same tab.

## Fixtures

Every fixture starts from the seeded organization: the Teams, People and published past Snapshots from `internal/seed`, with the same People in the fake Slack directory. The clock starts at Monday 2027-01-04 09:00 UTC.

| Fixture | Starting point |
| --- | --- |
| `kickoff` (default) | A Draft Snapshot is scheduled for Monday 2027-01-11, with a one-week window and daily Respondent reminders at 09:00. |
| `open` | `kickoff` advanced to its send date: the Snapshot is Open and all 18 Respondents have their kickoff DM. |
| `seeded` | Only the seeded organization and its past Snapshots. No Snapshot is scheduled. |

## The Playwright journey

`e2e/` holds a Playwright journey that rehearses one release in Chromium. It starts the simulator on a fresh temporary directory, using fixed ports 18080–18082 on `localhost` (the same host name a person uses, so Sign in with Slack cookies work as they do by hand), and then:

1. resets to `kickoff` and has the fake Slack rate-limit the next `chat.postMessage`,
2. advances to the send date: the kickoff gets a 429, nothing is delivered, and the request log shows `Retry-After`,
3. advances one minute: OpenDX retries, and all 18 kickoff DMs arrive,
4. restarts OpenDX: the clock, the Snapshot and the DMs are unchanged,
5. has three Respondents each open their kickoff DM's **Take survey** link, sign in through the fake Slack and answer every survey step,
6. advances past the deadline. Ada signs in, sees **Close the Snapshot** under **Needs attention**, opens Snapshot settings and sees 3 of 18 Responses in the Participation bar. She closes the Snapshot, returns to Overview and uses the sidebar to reach the newly published Results,
7. checks that all 20 People get a **View results** DM, then opens one link: the new Snapshot's Drivers results show an Experience Index from three Responses.

Run it with:

```sh
make e2e
```

The first run installs `@playwright/test` and Chromium. CI runs the journey in the `e2e` job.

## Scenario coverage

The simulator adds a browser-level rehearsal on top of the existing checks. It doesn't replace them. Each layer tests through the highest seam it can reach (see AGENTS.md).

| Scenario | Whole app over HTTP (`internal/app`) | MCP over streamable HTTP (`internal/app/mcp*_test.go`) | Simulator (`internal/sim`, `internal/slacksim`) | Playwright journey (`e2e/`) |
| --- | --- | --- | --- | --- |
| Switch OPENDX1–3 within one context and check publication for each | `TestQAPickerBoundary`, `TestHybridSandboxLocal` (slackqa tag) | | Loopback OIDC | `qa/runner.cjs` via [QA harness](slack-sandbox.md#switch-identities-in-chromium) |
| Sender preview, personalized invitations, three isolated Respondents, publication after the third Response and suppression below three applicable ratings | | | Kickoff fixture with three eligible people | `three-sessions.spec.ts` (simulated Slack) |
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
| Overview after sign-in and close | `TestOverviewRunningAndClosed` | | | Step 6 checks the close action in Needs attention, the Participation bar in Snapshot settings, cancelling and confirming publication, the redirect to Overview and sidebar navigation to the newly published Results |
| Keyboard access, accessible names, contrast and horizontally scrollable tables | | | `open` fixture | `accessibility.spec.ts` runs axe-core and checks keyboard focus in Chromium. |
| Survey and Heatmap at 320, 390 and 1280 px | `TestSurveyStepCountFollowsCSATAudience`, `TestHeatmapDataTypesByTeamAndHRAttribute` | `TestMCPHeatmapMatchesTheWebApp` | `open` fixture | `responsive.spec.ts` checks touch and keyboard input, focus, saved ratings after Back, navigation, range labels and scrolling within the Heatmap |
| Resume a survey, confirm a CSAT Comment and correct Allocation totals | `TestSurveyResumeAndCompletionNavigation`, `TestSurveyStepCountFollowsCSATAudience`, `TestCSATStepTakesOptionalCommentsAndPublishesResults`, `TestAllocationStepRefusesTotalsOtherThan100` | | `kickoff` fixture | `survey-completion.spec.ts` checks touch and keyboard opt-in, removal, missing confirmation, restored visibility after Back and the completion link |
| Survey completion | `survey_test.go`, `TestAdminTracksResponsesByFrozenTeam`, `TestLastResponseClosesSnapshotBeforeDeadline` | | | Step 5, in a real browser with htmx and Alpine |
| Earliest close and results DMs | `TestTwoWeekSnapshotCanCloseAfterFirstFriday`, `TestSnapshotCanCloseAtExactlyNinetyPercentParticipation`, `TestSnapshotCloseDeliversResultsToActivePeopleAfterRestart` | `TestMCPDestructiveToolsNeedConfirm`, `TestMCPCanCloseSnapshotEarlyAtHighParticipation` | `TestResetAndAdvanceThroughSnapshotMilestones` (Deadline passed milestone), `TestCloseDeliversResultsBeforeNextConsoleAction` (immediate advance or restart) | Steps 6–7 |
| Published results and the Minimum group size | `TestDriversResultsPublishOnClose` and the other results tests | `TestMCPDriverResultsMatchTheWebApp`, `mcp_results_test.go` | | Step 7 |
| Reminders, Team lead updates and Nudges | `reminders_test.go`, `role_notifications_test.go`, `nudges_test.go` | `mcp_admin_test.go` (scheduling Nudges) | `TestNextDeliveryTimeSkipsWeekendsAndDelivers` | |
| Repeatable rehearsals (People sync and Snapshot tick in one pass) | | | `TestIdenticalRehearsalsMakeTheSameSlackRequests` | Run-to-run |

These are not rehearsed by the simulator: the real Slack app and its manifest scopes, Fly deploys, volumes, Litestream and Sentry. Verify them separately before deployment.
