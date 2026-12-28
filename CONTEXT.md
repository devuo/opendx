# OpenDX glossary

OpenDX is a single-tenant, open-source tool for recurring developer experience surveys. Respondents follow Slack invitations to the web survey. The web app and MCP publish aggregate results.

## Survey

| Term | Definition | Avoid |
|---|---|---|
| **Snapshot** | One organization-wide survey with a send date, response window and close. Each Snapshot defines a reporting period. | Survey run, cycle, wave |
| **Question library** | The Drivers, Workflows, CSAT items, Attributes and Allocation questions available for each Snapshot. | Question bank, catalog |
| **Archived question** | A question removed from the Question library after its meaning changed. Past Snapshots retain the original. Its replacement starts a separate history. | Deleted question, retired question |
| **Driver** | An aspect of developer experience rated on a five-point frequency scale from Never to Always. | Factor, dimension |
| **Workflow** | A question about friction measured in times per month, hours per week or percentages. Each answer falls inside or outside an optimal range. | Behavioral question |
| **Driver score** | Percentage of applicable ratings marked Very often or Always (0–100). Exclude N/A responses (“I don’t know” or “Not applicable”). | Percent favorable (the scoring method), sentiment |
| **Experience Index** | Unweighted mean of the available Driver scores for a Snapshot or group (0–100). | |
| **Optimal range** | Healthy values for a Workflow. “% in target” measures the share of applicable answers in this range. | Target, recommended target |
| **Outcome** | A fixed question about speed, quality (technical stability), ease of delivery, energy or weekly time loss. | |
| **CSAT item** | An internal or third-party tool or practice rated on a five-point satisfaction scale and scored by percentage favorable. | |
| **Allocation question** | A question asking Respondents to divide 100% of their time among fixed categories. | |
| **Minimum group size** | An aggregate requires at least three applicable Responses. Individual answers stay hidden from all viewers, including Admins. | |
| **Comment** | Named text required for a Vote and optional for a CSAT rating. Everyone with results access sees Global Comments. Only members of the author’s recorded Team and its current direct parent see Limited Comments. | |
| **Attribute** | A property of a Person, such as Developer Type, used for filters and breakdowns. Respondents answer self-reported Attributes on the Driver ratings step. | Tag |
| **Audience** | Respondents eligible to rate a CSAT item. Eligibility can cover everyone or depend on Team or Attribute. | Targeting, shown to |
| **Participation** | Share of Respondents who completed a Response for a Snapshot, overall or by Team. | Response rate, completion rate |
| **Change** | Difference from the same metric in the previous closed Snapshot. Show score changes in points (+8.5) and percentage changes in percentage points (−6 pts). | Delta, pp |
| **Earliest close** | An Admin can close an Open Snapshot at 00:00 UTC on the first Saturday after the Monday send date or at 90% Participation, whichever comes first. | |
| **Response** | One Respondent’s complete set of answers to a Snapshot. Excludes partial answers. | Submission, answer set |
| **Vote** | A Respondent’s choice of a Driver to improve. Each Respondent selects one to three Drivers and adds a named Comment to each. | Ranking, priority |

## People

| Term | Definition | Avoid |
|---|---|---|
| **Respondent** | A Person included in a Snapshot and asked to complete the survey. | Participant, contributor, user |
| **Person** | Someone in the organization’s Slack workspace. Slack determines membership and active status. Deactivation records a departure. | User, employee, member |
| **Team** | A unit in the hierarchy the organization maintains in OpenDX. Each Person belongs to at most one Team. Teams can nest. | Squad, tribe, group |
| **Team lead** | The Person responsible for a Team. This assignment determines who receives Team Notifications and grants no additional permissions. | Manager, owner |
| **Admin** | A Person who can manage settings, Teams, People, Snapshots and Nudges through the web app or MCP. Other People have read-only access to published results. | Owner, superuser, snapshot admin |
| **Attrition** | Number of People deactivated in Slack during the selected period after belonging to a Team. | |
| **Nudge** | A scheduled Slack DM sent on behalf of a chosen Person to Respondents who have yet to answer. | Reminder (an automatic Notification) |
| **Notification** | An automatic Slack message based on a Person’s role and the Snapshot’s stage. | |
