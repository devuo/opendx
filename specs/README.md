# Checking Snapshot and Slack behavior

CI runs five finite TLA+ models in a separate job. To run them locally, install Java 17+ and `shasum`, then run `make tla`. On the first run, Make downloads the pinned TLA+ tools JAR to `bin/` and verifies its SHA-256 checksum.

TLC explores possible orders of model actions. Application tests cover SQLite, HTTP routes and the scheduler. The Go comparisons check selected decisions. They cannot establish that every Go transition matches the specification.

## Compare decisions with Go

`make tla-compare` runs two TLC exporters that extend the checked models. [Go tests](../internal/survey/model_test.go) replay their output, verify the number of distinct inputs and compare each decision. CI runs this after the models and sensitivity checks.

- **CloseCases** covers 756 combinations of frozen population, completed Responses, survey duration and day across reachable Open states. Go checks the earliest manual close and the deadline.
- **DriverCases** covers all 256 ways four People can each submit a favorable, other applicable or N/A rating, or leave the answer pending. Go checks suppression, visible Driver scores and sample sizes against an unfiltered published aggregate.

## Sensitivity checks

Run `make tla-controls` after `make tla`. It copies the specifications to `bin/tlc-controls/` and introduces one regression per model. The command succeeds only if TLC returns its safety violation code and names the expected invariant. Each log includes a trace. CI runs both targets.

| Model | Deliberate fault | Required counterexample |
|---|---|---|
| Snapshot | Resume a paused Draft on restart | RequiresApproval |
| ClosePolicy | Use the current roster for Participation | Availability |
| Delivery | Disable expiry and exclusion at close | NoKickoffAfterClose |
| Results | Count N/A ratings toward the publication threshold | ReleasePolicy |
| Privacy | Let Admins read all Limited Comments | NamedVisibility |

## Snapshot

[Snapshot.tla](Snapshot.tla) allows at most one Open Snapshot and one Draft. The four People in [Snapshot.cfg](Snapshot.cfg) cover populations below, at and above three, including membership changes that preserve the count. Keep `Minimum` aligned with `scoring.MinimumGroupSize`.

| Property | Behavior | Implementation checks in `internal/app` |
|---|---|---|
| ValidSave, MinimumAtOpen, PauseOnShortfall | Scheduling and opening each require three eligible People. A shortfall at opening pauses the Draft. | TestSnapshotWithNoEligiblePeople, TestSnapshotEligibility, TestMCPSnapshotEligibility |
| RequiresApproval | A Draft stays paused across directory changes and restarts until an Admin saves a schedule. | TestSnapshotRequiresReschedulingAfterPopulationDrops |
| ValidOpening, FrozenUntilClose | Opening freezes the population. Directory changes cannot replace it or open a second Snapshot. | TestSnapshotOpensOnSendDateAndFreezesQuestionsAndPopulation, TestSecondSnapshotWaitsForOpenSnapshotToClose |
| DueProgress | Under weak fairness, a continuously enabled scheduler tick eventually runs. | Fake clock in the opening tests |

`Save` abstracts date selection. `SendDate` can follow immediately. `Stop` and `Restart` can surround any atomic SQLite transaction. The model tracks approval separately from the durable Draft state in a history variable, `approved`, with no database column.

`DueProgress` allows interruptions, rescheduling and an earlier Snapshot remaining open. It provides no real-time delivery bound. The model omits question contents, working days, scoring and individual Responses.

For manual checks, use a fresh temporary copy for each experiment. In `Restart`, set `draft' = IF draft = "paused" THEN "due" ELSE draft` to violate `RequiresApproval`. Lower only the `Tick` threshold by one to violate `MinimumAtOpen`.

## Closing policy

[ClosePolicy.tla](ClosePolicy.tla) checks the [earliest close decision](../docs/adr/0004-earliest-close.md) for an empty legacy Snapshot, three Respondents, exactly 90% Participation and two fractional boundaries. A manual request can race the last Response. TLC checks that closing publishes exactly once and freezes the counts. Publication means the database transition. The Delivery model checks Slack acceptance separately.

The model samples days relative to Monday UTC. The first Saturday enables manual closing for both one- and two-week Snapshots. The scheduled deadline determines overdue status. The model abstracts role checks, clock resolution and storage failures.

See TestClosePolicyUsesFrozenPopulationAndSerializesLastResponse, TestSnapshotCanCloseAtExactlyNinetyPercentParticipation and TestTwoWeekSnapshotCanCloseAfterFirstFriday.

## Delivery

[Delivery.tla](Delivery.tla) models one kickoff row, one scheduler and the sequence in [lifecycle_delivery.go](../internal/app/lifecycle_delivery.go). A failed DM opening leaves the row pending. `MarkAttempt` commits before posting. Only a definite HTTP 429 resets the attempt. A crash or lost reply after marking leaves zero or one Slack acceptance. `AtMostOneAcceptance` assumes each request yields at most one acceptance. Delivery can still fail.

TestSnapshotKickoffDeliversToEachRespondent and TestSnapshotCloseDeliversResultsToActivePeopleAfterRestart cover delivery and restart. The Playwright release scenario exercises a rate limit.

### Closing during a delivery

The model checks `NoKickoffAfterClose`, `NoPendingAfterClose` and `ConfirmedOnlyIfAccepted`. The scheduler rechecks the pending row after opening the DM. Closing expires pending kickoffs in the same SQLite transaction.

A process-local guard covers the conditional claim through the Slack reply. All close paths take this guard before starting a write transaction. The database remains available during the HTTP call. This depends on the single process in ADR 0001.

TestCloseWhileOpeningKickoffDM covers web, MCP and automatic close. TestKickoffPostFailureAcrossRestart checks durable outcomes. TestKickoffPostAllowsUnrelatedWrite verifies that other writes can commit during a post.

To reproduce the former race, run `make tla-late-kickoff`. This negative control sets `GuardClose` to `FALSE` and intentionally exits with an invariant violation. TLC can then execute `MarkAttempt`, `Close` and `StartPost` in sequence. The production configuration in `Delivery.cfg` enables `GuardClose` and requires every invariant.

## Publication and Comments

[Results and Privacy](Results.md) covers the three-Response threshold, frozen question wording and Team membership, and live authorization for named Comments.
