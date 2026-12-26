# Checking Snapshot and Slack behavior

Run `make tla` with Java 17+ and shasum. The first run downloads the pinned TLA+ tools JAR into bin and verifies its SHA-256. CI runs five finite models as a separate job. TLC explores interleavings of the specified actions. The Go tests exercise the implementation. There is no automatic check that every Go transition matches the specification.

## Compare decisions with Go

`make tla-compare` runs two case exporters under TLC, then replays their printed tuples in [Go tests](../internal/survey/model_test.go). The tests require the expected number of distinct inputs and compare each decision. Both exporter modules extend the checked models. CI runs this after the positive and negative checks.

- **CloseCases** projects one representative of each reachable open state by frozen population, completed Responses, survey duration and day. Go checks the earliest manual close and the deadline for all 756 combinations.
- **DriverCases** projects all 256 ways four People can submit a favorable, other or non-applicable answer, or leave it pending. Go checks suppression and each visible Driver score and sample size against an unfiltered published aggregate.

These comparisons cover individual decisions. They do not prove that the database, HTTP routes or scheduler implement every transition. Application tests exercise those boundaries separately.

## Sensitivity checks

Run `make tla-controls` after the normal checks. It copies the specifications to `bin/tlc-controls/` and introduces one known regression per model. The command succeeds only if TLC returns its safety violation code and names the expected invariant. Each log contains a trace for diagnosis. CI runs both targets.

| Model | Deliberate fault | Required counterexample |
|---|---|---|
| Snapshot | Resume a paused Draft on restart | RequiresApproval |
| ClosePolicy | Use the current roster for Participation | Availability |
| Delivery | Disable expiry and exclusion at close | NoKickoffAfterClose |
| Results | Count non-applicable answers toward the publication threshold | ReleasePolicy |
| Privacy | Let Admins read all Limited Comments | NamedVisibility |

## Snapshot

[Snapshot.tla](Snapshot.tla) represents at most one Open Snapshot and one Draft. The four People in [Snapshot.cfg](Snapshot.cfg) allow populations below, at and above the minimum of three, including changes in membership that preserve the count. Keep Minimum aligned with scoring.MinimumGroupSize.

| Property | Behavior | Implementation checks in internal/app |
|---|---|---|
| ValidSave, MinimumAtOpen, PauseOnShortfall | Scheduling and opening each require three eligible People. A failed opening pauses the Draft. | TestSnapshotWithNoEligiblePeople, TestSnapshotEligibility, TestMCPSnapshotEligibility |
| RequiresApproval | A paused Draft remains paused across directory changes and restarts until an Admin saves a schedule. | TestSnapshotRequiresReschedulingAfterPopulationDrops |
| ValidOpening, FrozenUntilClose | Opening freezes the current population. A later directory change cannot replace it or open a second Snapshot. | TestSnapshotOpensOnSendDateAndFreezesQuestionsAndPopulation, TestSecondSnapshotWaitsForOpenSnapshotToClose |
| DueProgress | A continuously enabled scheduler tick eventually runs under weak fairness. | Fake clock in the opening tests |

Save abstracts the date selection. SendDate can follow immediately. Stop and Restart can surround any transaction. SQLite commits are atomic in this model. The history variable approved records permission separately from the durable Draft state. It has no database column. DueProgress permits an interruption, a reschedule or an earlier Snapshot remaining open. It gives no real-time delivery bound. The model omits question contents, working days, scoring and individual Responses.

To check sensitivity in a temporary copy, replace the Restart assignment with `draft' = IF draft = "paused" THEN "due" ELSE draft`. TLC should violate RequiresApproval. Lower only the Tick threshold by one and MinimumAtOpen should fail. Restore the original model between experiments.

## Closing policy

[ClosePolicy.tla](ClosePolicy.tla) checks the [earliest close decision](../docs/adr/0004-earliest-close.md). The sample populations cover an empty legacy Snapshot, three Respondents, 90% exactly, and two fractional boundaries. A pending manual request can race the last Response. The checker validates publication exactly once when closed and immutable counts after close. Here publication means the database state transition. Slack acceptance is checked separately by Delivery.

Days are representatives relative to Monday UTC. The first Saturday enables manual closing in both one- and two-week Snapshots. The scheduled deadline determines whether work is overdue. The model abstracts role checks, clock resolution and storage failures. See TestClosePolicyUsesFrozenPopulationAndSerializesLastResponse, TestSnapshotCanCloseAtExactlyNinetyPercentParticipation and TestTwoWeekSnapshotCanCloseAfterFirstFriday.

## Delivery

[Delivery.tla](Delivery.tla) models a single kickoff row, one scheduler and the order in [lifecycle_delivery.go](../internal/app/lifecycle_delivery.go). A failed DM opening leaves the row pending. MarkAttempt commits before posting. Only a definite HTTP 429 resets the attempt. A crash or lost response after marking can leave zero or one acceptance. AtMostOneAcceptance depends on those assumptions and on a single Slack request producing at most one acceptance. It does not imply eventual delivery.

TestSnapshotKickoffDeliversToEachRespondent and TestSnapshotCloseDeliversResultsToActivePeopleAfterRestart cover normal delivery and restart. The Playwright release scenario exercises a rate limit.

### Closing during a delivery

The normal model checks NoKickoffAfterClose, NoPendingAfterClose and ConfirmedOnlyIfAccepted. The scheduler rechecks the pending row after opening the DM. Closing expires pending kickoffs in the same SQLite transaction. A process-local guard covers the conditional claim through the Slack reply. All close paths take the same guard before entering a write transaction. The database stays available during the HTTP call. This depends on the single-process architecture in ADR 0001.

TestCloseWhileOpeningKickoffDM exercises the web, MCP and automatic close paths. TestKickoffPostFailureAcrossRestart covers the durable outcomes. TestKickoffPostAllowsUnrelatedWrite checks unrelated work can commit while a post is waiting.

Run `make tla-late-kickoff` to reproduce the **former** race. This negative control sets GuardClose to FALSE and intentionally exits with an invariant violation. TLC can then order MarkAttempt, Close and StartPost in that order. The production configuration in Delivery.cfg has GuardClose enabled and requires every invariant.

## Publication and Comments

See [Results and Privacy](Results.md) for the corresponding model boundaries, the minimum of three applicable Responses, frozen question wording and Team membership, and live authorization for named Comments.
