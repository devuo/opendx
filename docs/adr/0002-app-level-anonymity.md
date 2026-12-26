# Response anonymity is enforced in the application, not the database

Responses are stored linked to the Respondent. Anonymity is enforced only by the application:

- the Minimum group size (3) applies to every aggregate,
- no web view or MCP tool returns individual answers,
- Limited Comment visibility is respected.

CSAT Comments show the author's name. On an item whose Audience includes a self-reported Attribute rule, a viewer who knows the rule can sometimes infer the author's Attribute answer. The Respondent must confirm that possibility before saving a Comment on such an item. Global and Limited visibility still apply, and rating aggregates still require the Minimum group size.

## Operator responsibilities

- Tell Respondents that database operators can see individual answers.
- Restrict access to SQLite files, backups and exports.
- Never record a survey submission payload together with the Person in logs or traces.
