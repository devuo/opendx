# Publication, anonymity and named Comments

Run `make tla` and `go test ./internal/app -run '^TestResultsPrivacy'`. TLC checks the two finite models below. The HTTP and MCP tests exercise the Go implementation independently. Neither step establishes a formal refinement between Go and TLA+.

## Results

[Results.tla](Results.tla) follows one Driver from Draft to Closed. [Results.cfg](Results.cfg) uses four People, with a Team of three and one Person who can move in or out of it. An edit can change the Team and question wording at any time. A completed Response can carry a favorable rating, another applicable rating or Not applicable. A pending Response contributes nothing. Close may happen with any number of Responses.

| Property | Behavior and implementation |
|---|---|
| ClosedOnly | An explicit ID for a Draft or Open Snapshot yields no published report. TestResultsPrivacyBeforeClose checks HTTP, CSV and MCP for an Open Snapshot, even as Admin. |
| FreezeAtOpen, KeepOpening, FinalAnswers | Opening records the question wording and Respondents' Team IDs. Later directory or library edits leave those records intact. Only an Open Snapshot accepts a new completed Response. See [snapshots.go](../internal/survey/snapshots.go), [taking.go](../internal/survey/taking.go) and TestSnapshotOpensOnSendDateAndFreezesQuestionsAndPopulation. |
| ReleasePolicy | Each filter and Driver needs at least three applicable ratings. A change requires both periods to meet that threshold. TestResultsPrivacyAppliesPerDriverAcrossChannels switches which Driver has a Not applicable answer between Snapshots. |
| PublishedStable | For a fixed Team hierarchy, changes to a Person's Team or the current wording cannot alter the published result. TestDriversResultsPublishOnClose also checks historical wording. |

The score pair represents the numerator and denominator of the percentage in [drivers.go](../internal/scoring/drivers.go). The model omits formatting and represents a hidden result with a channel-specific marker. The previous Snapshot is summarized by its applicable count for the selected filter. It assumes the same question identity. The real [results service](../internal/results/results.go) also handles archived questions. Reparenting Teams can change the descendants included in a filter. HR Attributes can also change. The stability claim excludes both.

## Privacy

[Privacy.tla](Privacy.tla) starts after opening. [Privacy.cfg](Privacy.cfg) checks the boundary of three Responses. A Global and a Limited Comment on one item represent two distinct authors. Readers are authenticated, active People. A read observes one directory state. The model explores moves between reads, including changes to the viewer's Team, the author's Team, the parent of the author's recorded Team and the Admin flag.

| Property | Behavior and implementation |
|---|---|
| NamedVisibility | Global Comments are published at close. Only the author's recorded Team and its current direct parent see Limited Comments. CSV tables omit the bodies. See limitedCommentTeams in [results.go](../internal/results/results.go) and [csat.go](../internal/results/csat.go). |
| CountsMatchAudience | Counts include only visible Comments across the entire Snapshot, independently of the score filter. [DriversCSV and CSATCSV](../internal/web/views/csv.go) expose counts. A Driver's Vote summary additionally needs three Responses rating the Driver, including Not applicable. |
| RecordedTeamStable, NoRoleOrAuthorOverride | Moving the author or granting Admin cannot override the recorded Team. TestResultsPrivacyRechecksCommentAudience uses the same web and MCP sessions through author, viewer and parent changes, and checks filtered CSV counts. TestMCPCSATCommentsRespectVisibility checks the CSAT path. |

The models do not check interleavings within a single database read, access to the underlying database, inference across overlapping filters, free text identifying a Person or every type of aggregate. See [ADR 0002](../docs/adr/0002-app-level-anonymity.md) for the application boundary.

To test sensitivity in separate temporary copies, change the Results score guard to count Completed instead of Applicable, or replace recorded with author in the Privacy visibility check. TLC should reject the first change in ReleasePolicy and the second in NamedVisibility or NoRoleOrAuthorOverride.
