# opendx

A single-tenant, open-source developer-experience survey tool. An organization runs recurring Snapshots, collects responses through Slack, and reads the aggregated results in the web app or through MCP.

## Language

### Survey

**Snapshot**:
One run of the survey for the whole organization. It has a send date, a response window and a close, and it is the unit that results are reported and compared by.
_Avoid_: Survey run, cycle, wave

**Question library**:
Every Driver, Workflow, CSAT item, Attribute and Allocation question the organization can choose from. Each Snapshot uses a selection from it.
_Avoid_: Question bank, catalog

**Archived question**:
A question taken out of the Question library because its meaning changed. It is kept so past Snapshots still show it. Its replacement is a new question with no shared history.
_Avoid_: Deleted question, retired question

**Driver**:
A dimension of developer experience. It is rated on a 5-point frequency scale (Never to Always) and scored as percent favorable.
_Avoid_: Factor, dimension

**Workflow**:
A behavioral question about a friction point, measured in real units (times per month, hours per week, %). It has an optimal range that a response falls inside or outside.
_Avoid_: Behavioral question

**Driver score**:
The share of answered ratings for a Driver that are favorable (Very often or Always), 0–100. "I don't know / Not applicable" answers are excluded.
_Avoid_: Percent favorable (that's the method), sentiment

**Experience Index**:
The headline number for a Snapshot or group: the unweighted average of its Driver scores, 0–100.

**Optimal range**:
The answers to a Workflow that count as healthy. A Workflow's "% in target" is the share of answered responses inside it.
_Avoid_: Target, recommended target

**Outcome**:
One of the fixed headline questions: speed, quality (technical stability), ease of delivery, energy, and weekly time loss.

**CSAT item**:
An internal or third-party tool or practice. It is rated on a 5-point satisfaction scale and scored as percent favorable.

**Allocation question**:
A question where the respondent splits 100% of their time between fixed categories.

**Minimum group size**:
The fewest Respondents (3) an aggregate must cover before it is shown. Individual responses are never shown to anyone, Admins included.

**Comment**:
Free text attached to a Vote (required) or a CSAT rating (optional). It is never anonymous. It is either Global (visible to everyone) or Limited (visible only to the author's Team and its parent Team).

**Attribute**:
A property of a person, used to filter and break down results (e.g. Developer Type). A self-reported Attribute is answered on the Driver ratings step.
_Avoid_: Tag

**Audience**:
The Respondents eligible to rate a CSAT item. It can include everyone or be narrowed by Team or Attribute.
_Avoid_: Targeting, shown to

**Participation**:
The share of a Snapshot's Respondents who have given a Response, overall or for a Team.
_Avoid_: Response rate, completion rate

**Change**:
The difference between a number and the same number in the previous closed Snapshot. Scores move in points (+8.5); percentages move in "pts" (−6 pts).
_Avoid_: Delta, pp

**Earliest close**:
The first moment an Admin may close an Open Snapshot: after it has been open 5 working days, or as soon as Participation reaches 90%, whichever comes first.

**Response**:
One Respondent's completed answers to a Snapshot. Partly answered surveys are not Responses.
_Avoid_: Submission, answer set

**Vote**:
A respondent's pick of 1–3 Drivers they most want improved, each with a required, non-anonymous comment.
_Avoid_: Ranking, priority

### People

**Respondent**:
A person included in a Snapshot's population who is asked to answer it.
_Avoid_: Participant, contributor, user

**Person**:
Someone in the organization's Slack workspace. Slack decides whether a Person exists and is active. A Person deactivated in Slack has left the organization.
_Avoid_: User, employee, member

**Team**:
A node in the organization's tree, owned and maintained in opendx. A Person belongs to one Team, and Teams nest under parent Teams.
_Avoid_: Squad, tribe, group

**Team lead**:
The Person linked to a Team as responsible for it. This is not a permission role: it decides who gets team-level Notifications.
_Avoid_: Manager, owner

**Admin**:
A Person who can change settings, Teams, People, Snapshots and Nudges, in the web app or through MCP. Every other Person can only read published results.
_Avoid_: Owner, superuser, snapshot admin

**Attrition**:
People who belonged to a Team and were later deactivated in Slack, counted over a time period.

**Nudge**:
A scheduled Slack direct message, sent on behalf of a chosen person, that reminds people who haven't answered yet.
_Avoid_: Reminder (the automatic messages are Notifications)

**Notification**:
An automatic Slack message the bot sends based on a person's role and where the Snapshot is in its lifecycle.
