# Changelog

## [0.2.0](https://github.com/devuo/opendx/compare/v0.1.0...v0.2.0)

### Upgrading

- Back up SQLite before upgrading. The first production startup verifies and binds the Slack workspace. Verify the bot token belongs to the original workspace. Users must sign in again and renew MCP consent.
- Keep an existing Fly configuration outside the checkout before upgrading. New installations copy `fly.toml.example` from the source archive. Verify exactly one Machine runs with the volume attached.

### Changes

- Slack invitations name the survey and deadline. Results identify the opening date. Reminders reflect the local deadline and use the selected sender unless a Nudge overrides it.
- Preview sender identity and message content in Snapshot settings. Obtain the sender’s permission before selecting them.
- Use segmented survey ratings and opt in to named CSAT Comments. Restricted Comments still require confirmation.
- Improved mobile layouts, keyboard navigation, validation and results navigation.
- Reconcile missing workspace members after a complete Slack directory sync. Reject incomplete or duplicate directory data.
- Reduced the Fly template to 256 MB of RAM and added deployment checks, recovery guidance and browser coverage for the three-Respondent journey.

## [0.1.0](https://github.com/devuo/opendx/releases/tag/v0.1.0)

Initial release with Slack sign-in, scheduled Snapshots, surveys, results, CSV exports, MCP and SQLite recovery.
