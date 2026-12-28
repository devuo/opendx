# Contributing to OpenDX

Read the [glossary](CONTEXT.md) and [architecture decisions](docs/adr/). Follow [Local development](README.md#local-development) to run with synthetic data.

## Pull requests

1. Keep the change focused. Describe the affected workflow and link the issue when applicable.
2. Add a failing regression test for a bug. Prefer HTTP tests with the app harness and a fake clock. Use the Slack simulator for browser tests.
3. Edit Ent schemas and templ sources directly. Regenerate derived files with `go generate ./...` and `make css`. Add a migration for a schema change. Leave released migrations intact.
4. Format changed Go files and run `make check`. Run `make e2e` for browser changes and update the [scenario table](docs/simulator.md) when adding coverage.
5. Include generated files, test results and any upgrade steps. Use synthetic data for screenshots and examples.

Keep results access behind the results query service. Exercise suppression, Comment visibility and authorization across affected interfaces. Avoid logging survey payloads or personal identifiers.

Report vulnerabilities [privately](SECURITY.md).
