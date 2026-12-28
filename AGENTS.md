# OpenDX contributor instructions

- Follow [CONTRIBUTING.md](CONTRIBUTING.md), the [glossary](CONTEXT.md) and the [architecture decisions](docs/adr/).
- Test behavior through the app or MCP before changing implementation. Use simulated Slack and synthetic data for automated tests.
- Route results through the results query service. Preserve the minimum of three applicable Responses and the audience rules for Limited Comments.
- Use the injected clock for domain time. Keep the single-process scheduler and persistent SQLite volume.
- Regenerate Ent and templ code and CSS from their sources. Format modified Go files, run `go mod tidy` and `make check` before committing. Run `make e2e` for browser changes.
- Merge a pull request you worked on only at a maintainer’s explicit request and after all required checks pass.
