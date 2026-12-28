# Contributing to OpenDX

Read the [glossary](CONTEXT.md) and [architecture decisions](docs/adr/). Follow [Local development](README.md#local-development) to run OpenDX with synthetic data.

## Pull requests

1. Focus on one workflow and link the relevant issue. For bugs, start with a failing regression test.
2. Prefer HTTP tests with the app harness and fake clock. Use the Slack simulator for browser tests.
3. Edit Ent schemas and templ sources. Run `go generate ./...` and `make css`. Add a migration for each schema change and preserve released migrations.
4. Format changed Go files and run `make check`. For browser changes, run `make e2e` and document new coverage in the [scenario table](docs/simulator.md).
5. Include generated files, test results and upgrade steps. Use synthetic data for screenshots and examples.

Route all results through the results query service. Test suppression, Comment visibility and authorization across affected interfaces. Keep survey payloads and personal identifiers out of logs.

Report vulnerabilities [privately](SECURITY.md).
