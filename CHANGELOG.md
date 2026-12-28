# Changelog

## [0.2.2](https://github.com/devuo/opendx/compare/v0.2.1...v0.2.2)

- Rebuild with Go 1.26.12 to fix six standard library security advisories. Replace the server and recovery binaries or rebuild the container.
- Shorten installation, upgrade and survey results guides.

## [0.2.1](https://github.com/devuo/opendx/compare/v0.2.0...v0.2.1)

- Update the DX logo and documentation screenshots.

## [0.2.0](https://github.com/devuo/opendx/compare/v0.1.0...v0.2.0)

### Upgrading

- Back up SQLite and verify that the bot token belongs to the original workspace. The first production start binds the database to that workspace. Users must sign in again and renew MCP consent.
- Keep your Fly configuration outside the checkout. For new installations, copy `fly.toml.example` from the source archive. Verify exactly one Machine runs with the volume attached.

### Changes

- Slack invitations name the survey and deadline. Results identify the opening date. Reminders reflect the local deadline and use the selected sender unless a Nudge overrides it.
- Preview sender identity and message content in Snapshot settings. Obtain the sender’s permission before selecting them.
- Use segmented survey ratings and opt in to named CSAT Comments. Restricted Comments still require confirmation.
- Improved mobile layouts, validation and keyboard navigation through results.
- OpenDX reconciles missing members after a complete Slack sync and rejects incomplete or duplicate directory data.
- Reduced the Fly template to 256 MB of RAM and added deployment checks, recovery guidance and browser coverage for the three-Respondent journey.

## [0.1.0](https://github.com/devuo/opendx/releases/tag/v0.1.0)

Initial release with Slack sign-in, scheduled Snapshots, surveys, results, CSV exports, MCP and SQLite recovery.
