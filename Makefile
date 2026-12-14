# Every target that runs bin/freebuff-auth or bin/freebuff-switch MUST go through
# scripts/sandbox.sh. Never add a recipe line that runs the binary outside it:
# that is how the 2026-11-28 incident wiped the real accounts.json.

GO      ?= go
PKG     := github.com/mahdyarief/freebuff-auth-go
SANDBOX := bash scripts/sandbox.sh

.PHONY: help build vet test harness e2e verify cross-vet smoke verify-full test-ci docs clean _smoke-internal \
	dist npm-test npm-build npm-smoke npm-publish-dry-run release-check release

help:
	@echo "Targets (none of them touch your real ~/.config, keychain or the Freebuff API):"
	@echo "  build        Build bin/freebuff-auth and bin/freebuff-switch"
	@echo "  vet          go vet ./..."
	@echo "  test         go test ./... inside the sandbox (unit + integration + e2e)"
	@echo "  harness      Architecture, secret and docs rules"
	@echo "  e2e          End-to-end scenarios against the fake Freebuff and fake API"
	@echo "  verify       vet + test + every non-cmd package has tests"
	@echo "  cross-vet    go vet for linux, darwin and windows"
	@echo "  smoke        Read-only smoke tests of the built binaries, inside the sandbox"
	@echo "  verify-full  verify + harness + e2e + cross-vet + smoke + docs"
	@echo "  docs         Check required documentation files exist"
	@echo "  clean        Remove bin/, dist/ and npm/out/"
	@echo ""
	@echo "Release (nothing is published; see docs/RELEASING.md):"
	@echo "  dist VERSION=v0.1.0           Cross-build 6 targets + archives + checksums into dist/"
	@echo "  npm-test                      Unit tests for the npm launcher and package builder"
	@echo "  npm-build VERSION=v0.1.0      Assemble the npm package + tarball into npm/out/"
	@echo "  npm-smoke VERSION=v0.1.0      Install the tarball in the sandbox and run it"
	@echo "  npm-publish-dry-run VERSION=v0.1.0   npm publish --dry-run of the tarball"
	@echo "  release-check VERSION=v0.1.0  verify-full + all of the above"
	@echo "  release VERSION=v0.1.1        release-check, then create + push the tag (CI publishes to npm)"

build:
	$(GO) build -o bin/freebuff-auth ./cmd/freebuff-auth
	$(GO) build -o bin/freebuff-switch ./cmd/freebuff-switch

vet:
	$(GO) vet ./...

test:
	$(SANDBOX) $(GO) test ./...

harness:
	$(SANDBOX) $(GO) test -count=1 -run TestRepositoryPassesHarness -v ./internal/harness

e2e:
	$(SANDBOX) $(GO) test -count=1 -v ./e2e

test-ci: verify

verify: vet test
	@echo "=== Every non-cmd package has tests ==="
	@missing=$$($(GO) list -f '{{if ne .Name "main"}}{{if not .TestGoFiles}}{{.ImportPath}}{{end}}{{end}}' ./... | grep -v '^$(PKG)/cmd/' || true); \
	if [ -n "$$missing" ]; then \
		echo "FAIL: packages without _test.go:"; echo "$$missing"; exit 1; \
	fi
	@echo "PASS"

cross-vet:
	GOOS=linux   $(GO) vet ./...
	GOOS=darwin  $(GO) vet ./...
	GOOS=windows $(GO) vet ./...

smoke: build
	$(SANDBOX) $(MAKE) --no-print-directory _smoke-internal

# Only reachable through `make smoke`; refuses to run outside the sandbox.
# Read-only commands against an empty sandbox registry. Never add switch,
# rotate, remove, login, add, import or rename here.
_smoke-internal:
	@if [ -z "$$FREEBUFF_AUTH_SANDBOX" ]; then echo "FAIL: _smoke-internal must run via $(SANDBOX)"; exit 70; fi
	@echo "=== Smoke tests (sandbox $$FREEBUFF_AUTH_SANDBOX) ==="
	@fail=0; \
	check() { name="$$1"; shift; if "$$@" >/dev/null 2>&1; then echo "PASS: $$name"; else echo "FAIL: $$name"; fail=1; fi; }; \
	check "help"                  ./bin/freebuff-auth help; \
	check "list --no-credits"     ./bin/freebuff-auth list --no-credits; \
	check "list --json"           sh -c './bin/freebuff-auth --json list --no-credits | grep -q "\"ok\""'; \
	check "sessions --json"       sh -c './bin/freebuff-auth --json sessions | grep -q "\"ok\""'; \
	check "sessions --idle"       ./bin/freebuff-auth sessions --idle; \
	check "sessions --working"    ./bin/freebuff-auth sessions --working; \
	check "history status"        ./bin/freebuff-auth history status; \
	check "backup list"           ./bin/freebuff-auth backup list; \
	check "current fails (empty)" sh -c '! ./bin/freebuff-auth current'; \
	check "freebuff-switch help"  ./bin/freebuff-switch help; \
	exit $$fail

verify-full: verify harness e2e cross-vet smoke docs
	@echo "=== verify-full: all green ==="

docs:
	@fail=0; for f in README.md AGENTS.md docs/internals/README.md \
		docs/adr/0001-rewrite-go.md docs/adr/0002-token-store.md docs/adr/0003-shared-history.md \
		docs/adr/0004-parallel-run-model.md docs/adr/0005-freebucks-balance.md; do \
		if [ -f "$$f" ]; then echo "PASS: $$f"; else echo "FAIL: $$f missing"; fail=1; fi; \
	done; exit $$fail

VERSION ?=

_need-version:
	@if [ -z "$(VERSION)" ]; then echo "set VERSION, e.g. make $(MAKECMDGOALS) VERSION=v0.1.0"; exit 2; fi

dist: _need-version
	bash scripts/release-build.sh $(VERSION)

npm-test:
	node --test npm/test/npm.test.mjs

npm-build: _need-version
	node npm/scripts/build-npm.mjs --version $(VERSION)

npm-smoke: _need-version
	$(SANDBOX) bash npm/scripts/smoke.sh $(VERSION)

npm-publish-dry-run: _need-version
	DRY_RUN=1 bash npm/scripts/publish.sh $(VERSION)

release-check: _need-version verify-full dist npm-test npm-build npm-smoke npm-publish-dry-run
	@echo "=== release-check $(VERSION): ready to tag (nothing was published) ==="

# Asks before pushing the tag. YES=1 skips the prompt.
release: _need-version
	bash scripts/release-tag.sh $(VERSION)

clean:
	rm -rf bin/ dist/ npm/out/
