# Enforce Response anonymity in the application

SQLite links each Response to its Respondent. The application enforces anonymity across the web app, CSV exports and MCP.

- Require at least three applicable Responses for each aggregate.
- Never return individual answers.
- In the web app and MCP, everyone with results access sees Global Comments. Only the author’s recorded Team and its current direct parent see Limited Comments. CSV exports omit Comment text.

Comments identify their authors. If a CSAT item’s Audience depends on a self-reported Attribute, viewers who know the rule may infer the author’s answer. Require the Respondent to acknowledge this risk before saving a Comment. The same visibility and rating thresholds apply.

## Operator responsibilities

- Tell Respondents that database operators can see individual answers.
- Restrict access to SQLite files, backups and exports.
- Never log or trace a survey submission payload together with the Person.
