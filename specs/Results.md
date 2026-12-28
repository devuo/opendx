# Publication, anonymity and named Comments

Run `make tla` to check both finite models. Run `go test ./internal/app -run '^TestResultsPrivacy'` to exercise the Go implementation over HTTP and MCP. These independent checks cannot prove formal refinement between Go and TLA+.

## Results

[Results.tla](Results.tla) follows one Driver from Draft to Closed. [Results.cfg](Results.cfg) uses a Team of three and a fourth Person who can move in or out. Team membership and question wording can change at any time.

A completed Response can carry a favorable, other applicable or N/A rating. Pending answers contribute nothing. The model allows closing with any number of Responses.

| Property | Behavior and implementation |
|---|---|
| ClosedOnly | Only Closed Snapshots publish reports, even with an explicit ID. TestResultsPrivacyBeforeClose checks HTTP, CSV and MCP for an Open Snapshot, including Admin access. |
| FreezeAtOpen, KeepOpening, FinalAnswers | Opening freezes question wording and Respondents’ Team IDs across directory and library edits. Only Open Snapshots accept new Responses. See [snapshots.go](../internal/survey/snapshots.go), [taking.go](../internal/survey/taking.go) and TestSnapshotOpensOnSendDateAndFreezesQuestionsAndPopulation. |
| ReleasePolicy | Each Driver needs three applicable ratings per filter. A Change requires both periods to meet the threshold. TestResultsPrivacyAppliesPerDriverAcrossChannels switches which Driver has an N/A answer between Snapshots. |
| PublishedStable | With a fixed Team hierarchy, moving a Person or editing current wording leaves published results unchanged. TestDriversResultsPublishOnClose also checks historical wording. |

The score pair holds the numerator and denominator from [drivers.go](../internal/scoring/drivers.go). The model omits formatting and marks hidden results separately for each channel. It represents the previous Snapshot by its applicable count for the selected filter and assumes the same question identity. The [results service](../internal/results/results.go) also handles archived questions.

The stability guarantee excludes changes to HR Attributes and Team parentage. Reparenting can change which descendants a filter includes.

## Privacy

[Privacy.tla](Privacy.tla) starts after opening. [Privacy.cfg](Privacy.cfg) checks the three-Response boundary using a Global Comment and a Limited Comment from different authors on one item.

Readers are authenticated, active People. Each read observes one directory state. Between reads, the model varies viewer and author Teams, the parent of the author’s recorded Team and the Admin flag.

| Property | Behavior and implementation |
|---|---|
| NamedVisibility | Global Comments become visible at close. Only the author’s recorded Team and its current direct parent see Limited Comments. CSV tables omit Comment bodies. See `limitedCommentTeams` in [results.go](../internal/results/results.go) and [csat.go](../internal/results/csat.go). |
| CountsMatchAudience | Counts cover visible Comments across the entire Snapshot, regardless of score filters. [DriversCSV and CSATCSV](../internal/web/views/csv.go) export these counts. A Driver’s Vote summary also requires three Responses rating the Driver, including N/A ratings. |
| RecordedTeamStable, NoRoleOrAuthorOverride | The author’s recorded Team still governs visibility after an author moves or a viewer gains Admin access. TestResultsPrivacyRechecksCommentAudience reuses web and MCP sessions across author, viewer and parent changes and checks filtered CSV counts. TestMCPCSATCommentsRespectVisibility covers CSAT. |

The models exclude interleavings within a single database read, direct database access, inference across overlapping filters, identifying free text and other aggregate types. See [ADR 0002](../docs/adr/0002-app-level-anonymity.md) for the application boundary.

For manual sensitivity checks, use separate temporary copies. In Results, count `Completed` instead of `Applicable` in the score guard to violate `ReleasePolicy`. In Privacy, replace `recorded` with `author` in the visibility check to violate `NamedVisibility` or `NoRoleOrAuthorOverride`.
