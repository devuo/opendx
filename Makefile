# opendx development tasks. Run `make help` for the list.

TAILWIND_VERSION := v4.1.11
TAILWIND := bin/tailwindcss-$(TAILWIND_VERSION)

UNAME_S := $(shell uname -s)
UNAME_M := $(shell uname -m)
ifeq ($(UNAME_S),Darwin)
  TAILWIND_OS := macos
else
  TAILWIND_OS := linux
endif
ifeq ($(filter $(UNAME_M),arm64 aarch64),)
  TAILWIND_ARCH := x64
else
  TAILWIND_ARCH := arm64
endif

DEV_ENV := OPENDX_DEV_LOGIN=1 OPENDX_DATABASE=./data/opendx.db OPENDX_ADDR=localhost:8080 OPENDX_METRICS_ADDR=localhost:9091

.PHONY: help dev seed sim sim-reset e2e build generate css migration migration-check test check

help: ## Show this help
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-16s %s\n", $$1, $$2}'

dev: css seed ## Run locally with live reload, the dev login and a seeded database
	$(DEV_ENV) go tool air

seed: ## Seed ./data/opendx.db with fake data (no-op if it already has People)
	$(DEV_ENV) go run ./cmd/opendx seed

sim: css ## Run the release simulator: opendx, a fake clock and a fake Slack (console at http://localhost:8081)
	go run ./cmd/opendx-sim -dir ./data/sim

sim-reset: css ## Run the release simulator from a fresh default fixture
	go run ./cmd/opendx-sim -dir ./data/sim -reset

e2e: css ## Run the Playwright release journey against the simulator
	cd e2e && npm ci --no-audit --no-fund && npx playwright install chromium && npx playwright test

build: generate css ## Build ./bin/opendx
	CGO_ENABLED=0 go build -o bin/opendx ./cmd/opendx

generate: ## Regenerate ent and templ code
	go generate ./...

css: $(TAILWIND) ## Build internal/web/static/app.css with the Tailwind standalone CLI
	$(TAILWIND) --input internal/web/tailwind.css --output internal/web/static/app.css --minify

$(TAILWIND):
	@mkdir -p bin
	curl -fsSL -o $@ https://github.com/tailwindlabs/tailwindcss/releases/download/$(TAILWIND_VERSION)/tailwindcss-$(TAILWIND_OS)-$(TAILWIND_ARCH)
	chmod +x $@

migration: ## Write a migration for ent schema changes: make migration name=add_teams
	@test -n "$(name)" || (echo "usage: make migration name=<name>" && exit 1)
	go run ./internal/db/gen -name $(name)

migration-check: ## Fail if the ent schema has changes with no migration
	go run ./internal/db/gen -check

test: ## Run the tests
	go test ./...

check: generate css migration-check ## Check Go, migrations and generated files locally
	gofmt -l . | (! grep .) || (echo "gofmt needed" && exit 1)
	go vet ./...
	go mod tidy
	go test ./...
	git diff --exit-code

TLA_VERSION := v1.7.4
TLA_JAR := bin/tla2tools-$(TLA_VERSION).jar
TLA_SHA256 := 936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88
TLC := java -XX:+UseParallelGC -Xmx512m -cp $(TLA_JAR) tlc2.TLC -workers 1

$(TLA_JAR):
	@mkdir -p bin
	curl -fsSL -o $@.tmp https://github.com/tlaplus/tlaplus/releases/download/$(TLA_VERSION)/tla2tools.jar
	echo "$(TLA_SHA256)  $@.tmp" | shasum -a 256 -c -
	mv $@.tmp $@

.PHONY: tla
tla: $(TLA_JAR) ## Check Snapshot, close, delivery, results and privacy models with TLC (Java 17+)
	$(TLC) -metadir bin/tlc-snapshot -config specs/Snapshot.cfg specs/Snapshot.tla
	$(TLC) -metadir bin/tlc-close -config specs/ClosePolicy.cfg specs/ClosePolicy.tla
	$(TLC) -metadir bin/tlc-delivery -config specs/Delivery.cfg specs/Delivery.tla
	$(TLC) -metadir bin/tlc-results -config specs/Results.cfg specs/Results.tla
	$(TLC) -metadir bin/tlc-privacy -config specs/Privacy.cfg specs/Privacy.tla

.PHONY: tla-late-kickoff
tla-late-kickoff: $(TLA_JAR) ## Reproduce the former post-close race without the guard (expected to fail)
	$(TLC) -metadir bin/tlc-late -config specs/LateKickoff.cfg specs/Delivery.tla

PROMTOOL := docker run --rm --network none --user "$$(id -u):$$(id -g)" -v "$(CURDIR)/docs/prometheus:/rules:ro" -w /rules --entrypoint /bin/promtool prom/prometheus:v3.5.0@sha256:63805ebb8d2b3920190daf1cb14a60871b16fd38bed42b857a3182bc621f4996

.PHONY: alerts
alerts: ## Validate alert rules and synthetic scenarios using Docker
	$(PROMTOOL) check rules opendx.rules.yml
	$(PROMTOOL) test rules opendx.test.yml

.PHONY: tla-controls
tla-controls: $(TLA_JAR) ## Check that TLC detects deliberate behavioral regressions
	sh specs/check-controls.sh $(TLA_JAR)

.PHONY: tla-compare
tla-compare: $(TLA_JAR) ## Replay bounded TLC decisions against Go
	cp specs/ClosePolicy.cfg bin/CloseCases.cfg
	echo 'INVARIANT Emit' >> bin/CloseCases.cfg
	$(TLC) -metadir bin/tlc-close-cases -config bin/CloseCases.cfg specs/CloseCases.tla > bin/CloseCases.log || (cat bin/CloseCases.log && exit 1)
	$(TLC) -metadir bin/tlc-driver-cases -config specs/DriverCases.cfg specs/DriverCases.tla > bin/DriverCases.log || (cat bin/DriverCases.log && exit 1)
	go test -tags tlacheck -count=1 -v -run '^TestModel' ./internal/survey
