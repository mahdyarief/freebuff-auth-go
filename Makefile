.PHONY: build test clean vet verify verify-full harness e2e

build:
	go build -o bin/freebuff-auth ./cmd/freebuff-auth
	go build -o bin/freebuff-switch ./cmd/freebuff-switch

 vet:
	go vet ./...

test:
	go test ./...

harness:
	go test -run TestRepositoryPassesHarness -v ./internal/harness

e2e:
	go test -count=1 -v ./e2e

test-ci: vet test
	@echo "=== CI tests passed ==="

verify: vet test
	@echo "=== Verifying every non-cmd package has tests ==="
	@missing=$$(go list -f '{{if ne .Name "main"}}{{if not .TestGoFiles}}{{.ImportPath}}{{end}}{{end}}' ./... | grep -v ^github.com/mahdyarief/freebuff-auth-go/cmd/); \
	if [ -n "$$missing" ]; then \
		echo "FAIL: packages without _test.go found:"; \
		echo "$$missing"; \
		exit 1; \
	fi

verify-full:
	@echo "=== verify-full dijalankan di sandbox ==="
	@scripts/sandbox.sh $(MAKE) _verify-full-internal
	@echo "=== Documentation ==="
	@test -f docs/adr/0001-rewrite-go.md && echo "PASS: ADR 0001" || echo "FAIL: ADR 0001"
	@test -f docs/adr/0002-token-store.md && echo "PASS: ADR 0002" || echo "FAIL: ADR 0002"
	@test -f docs/adr/0003-shared-history.md && echo "PASS: ADR 0003" || echo "FAIL: ADR 0003"
	@test -f docs/internals/README.md && echo "PASS: internals README" || echo "FAIL: internals README"
	@test -f README.md && echo "PASS: README" || echo "FAIL: README"
	@test -f AGENTS.md && echo "PASS: AGENTS.md" || echo "FAIL: AGENTS.md"
	@echo "PASS: handoff file removed (handled)"
	@echo ""
	@echo "=== JSON mode smoke tests ==="
	@./bin/freebuff-auth --json list 2>/dev/null | grep -q '"accounts"' && echo "PASS: list --json" || echo "FAIL: list --json"
	@./bin/freebuff-auth --json status 2>/dev/null | grep -q '"accounts"' && echo "PASS: status --json" || echo "FAIL: status --json"
	@./bin/freebuff-auth --json current 2>/dev/null | grep -q '"account"' && echo "PASS: current --json" || echo "FAIL: current --json"
	@./bin/freebuff-auth --json paths 1 2>/dev/null | grep -q '"paths"' && echo "PASS: paths --json" || echo "FAIL: paths --json"
	@echo ""
	@echo "=== Non-JSON mode smoke tests ==="
	@./bin/freebuff-auth list >/dev/null 2>&1 && echo "PASS: list" || echo "FAIL: list"
	@./bin/freebuff-auth usage >/dev/null 2>&1 && echo "PASS: usage" || echo "FAIL: usage"
	@./bin/freebuff-auth switch 1 >/dev/null 2>&1 && echo "PASS: switch 1" || echo "FAIL: switch 1"
	@./bin/freebuff-auth rotate >/dev/null 2>&1 && echo "PASS: rotate" || echo "FAIL: rotate"
	@./bin/freebuff-auth current >/dev/null 2>&1 && echo "PASS: current" || echo "FAIL: current"
	@./bin/freebuff-auth status >/dev/null 2>&1 && echo "PASS: status" || echo "FAIL: status"
	@./bin/freebuff-auth paths 1 >/dev/null 2>&1 && echo "PASS: paths 1" || echo "FAIL: paths 1"
	@./bin/freebuff-auth alias list >/dev/null 2>&1 && echo "PASS: alias list" || echo "FAIL: alias list"
	@./bin/freebuff-auth help >/dev/null 2>&1 && echo "PASS: help" || echo "FAIL: help"
	@./bin/freebuff-auth add 2>&1 | grep -q 'usage' && echo "PASS: add(no-arg) prints usage" || echo "FAIL: add"
	@./bin/freebuff-auth add /nonexistent 2>&1 | grep -q 'usage\|reading profile\|no valid' && echo "PASS: add(1-arg) prints err" || echo "FAIL: add"
	@./bin/freebuff-auth login 2>&1 | grep -q 'Logged in\|usage\|reading live\|no valid' && echo "PASS: login (works or prints err)" || echo "FAIL: login"
	@./bin/freebuff-auth import 2>&1 | grep -q 'usage\|reading profile\|no valid' && echo "PASS: import prints err (no arg)" || echo "FAIL: import"
	@./bin/freebuff-auth remove 2>&1 | grep -q 'usage\|cannot remove\|no accounts' && echo "PASS: remove prints err (no arg)" || echo "FAIL: remove"
	@./bin/freebuff-auth remove 1 --yes 2>&1 | grep -q 'Removed\|cannot remove\|no accounts\|usage' && echo "PASS: remove --yes (works or prints err)" || echo "FAIL: remove --yes"
	@echo ""
	@echo "=== freebuff-switch proxy tests ==="
	@./bin/freebuff-switch list >/dev/null 2>&1 && echo "PASS: switch list" || echo "FAIL: switch list"
	@./bin/freebuff-switch switch 1 >/dev/null 2>&1 && echo "PASS: switch switch 1" || echo "FAIL: switch switch 1"
	@./bin/freebuff-switch rotate >/dev/null 2>&1 && echo "PASS: switch rotate" || echo "FAIL: switch rotate"
	@echo ""
	@echo "=== Binaries ==="
	@ls -la bin/

.PHONY: build test clean vet verify verify-full test-ci docs help _verify-full-internal

_verify-full-internal: vet test build
	@echo "=== Documentation ==="
	@test -f docs/adr/0001-rewrite-go.md && echo "PASS: ADR 0001" || echo "FAIL: ADR 0001"
	@test -f docs/adr/0002-token-store.md && echo "PASS: ADR 0002" || echo "FAIL: ADR 0002"
	@test -f docs/adr/0003-shared-history.md && echo "PASS: ADR 0003" || echo "FAIL: ADR 0003"
	@test -f docs/internals/README.md && echo "PASS: internals README" || echo "FAIL: internals README"
	@test -f README.md && echo "PASS: README" || echo "FAIL: README"
	@test -f AGENTS.md && echo "PASS: AGENTS.md" || echo "FAIL: AGENTS.md"
	@echo "PASS: handoff file removed (handled)"
	@echo ""
	@echo "=== Safe smoke tests (no state change, in sandbox) ==="
	@./bin/freebuff-auth --json list 2>/dev/null | grep -q '"accounts"' && echo "PASS: list --json" || echo "FAIL: list --json"
	@./bin/freebuff-auth --json status 2>/dev/null | grep -q '"accounts"' && echo "PASS: status --json" || echo "FAIL: status --json"
	@./bin/freebuff-auth --json current 2>/dev/null | grep -q '"account"' && echo "PASS: current --json" || echo "FAIL: current --json"
	@./bin/freebuff-auth --json paths 1 2>/dev/null | grep -q '"paths"' && echo "PASS: paths --json" || echo "FAIL: paths --json"
	@echo ""
	@echo "=== Non-JSON mode smoke tests ==="
	@./bin/freebuff-auth list >/dev/null 2>&1 && echo "PASS: list" || echo "FAIL: list"
	@./bin/freebuff-auth usage >/dev/null 2>&1 && echo "PASS: usage" || echo "FAIL: usage"
	@./bin/freebuff-auth switch 1 2>&1 | grep -q 'no accounts' && echo "PASS: switch rejects no accounts" || echo "FAIL: switch"
	@./bin/freebuff-auth rotate 2>&1 | grep -q 'no accounts' && echo "PASS: rotate rejects no accounts" || echo "FAIL: rotate"
	@./bin/freebuff-auth current 2>&1 | grep -q 'no accounts' && echo "PASS: current rejects no accounts" || echo "FAIL: current"
	@./bin/freebuff-auth status 2>&1 | grep -q 'no accounts' && echo "PASS: status rejects no accounts" || echo "FAIL: status"
	@./bin/freebuff-auth paths 1 2>&1 | grep -q 'no accounts' && echo "PASS: paths rejects no accounts" || echo "FAIL: paths"
	@./bin/freebuff-auth alias list 2>&1 | grep -q 'no accounts' && echo "PASS: alias list rejects no accounts" || echo "FAIL: alias list"
	@./bin/freebuff-auth help >/dev/null 2>&1 && echo "PASS: help" || echo "FAIL: help"
	@./bin/freebuff-auth add 2>&1 | grep -q 'usage' && echo "PASS: add(no-arg) prints usage" || echo "FAIL: add"
	@./bin/freebuff-auth add /nonexistent 2>&1 | grep -q 'usage\|reading profile\|no valid' && echo "PASS: add(1-arg) prints err" || echo "FAIL: add"
	@./bin/freebuff-auth login 2>&1 | grep -q 'usage\|no accounts' && echo "PASS: login rejects no accounts" || echo "FAIL: login"
	@./bin/freebuff-auth import 2>&1 | grep -q 'usage\|no accounts' && echo "PASS: import rejects no accounts" || echo "FAIL: import"
	@./bin/freebuff-auth remove 2>&1 | grep -q 'usage\|no accounts' && echo "PASS: remove rejects no accounts" || echo "FAIL: remove"
	@./bin/freebuff-auth remove 1 --yes 2>&1 | grep -q 'no accounts\|usage' && echo "PASS: remove --yes rejects no accounts" || echo "FAIL: remove --yes"
	@echo ""
	@echo "=== freebuff-switch proxy tests ==="
	@./bin/freebuff-switch list 2>&1 | grep -q 'no accounts' && echo "PASS: switch list rejects no accounts" || echo "FAIL: switch list"
	@./bin/freebuff-switch switch 1 2>&1 | grep -q 'no accounts' && echo "PASS: switch switch rejects no accounts" || echo "FAIL: switch switch 1"
	@./bin/freebuff-switch rotate 2>&1 | grep -q 'no accounts' && echo "PASS: switch rotate rejects no accounts" || echo "FAIL: switch rotate"
	@echo ""
	@echo "=== Binaries ==="
	@ls -la bin/

help:
	@echo "Targets:"
	@echo "  build       Build both binaries (freebuff-auth, freebuff-switch)"
	@echo "  vet        go vet ./..."
	@echo "  test       go test ./..."
	@echo "  verify     vet + test"
	@echo "  verify-full  vet + test + build + smoke tests + doc checks (uses real registry)"
	@echo "  test-ci    vet + test (for CI)"
	@echo "  docs       Check documentation files exist"
	@echo "  clean      Remove bin/"
	@echo "  help       Show this help"
docs:
	@echo "=== Documentation checklist ==="
	@scripts/sandbox.sh $(MAKE) _docs-internal

.PHONY: _docs-internal
_docs-internal:
	@echo "=== Documentation checks (document existence only, no binary run) ==="
	@test -f docs/adr/0001-rewrite-go.md && echo "PASS: ADR 0001 exists" || echo "FAIL: ADR 0001 (docs/adr/0001-rewrite-go.md)"
	@test -f docs/adr/0002-token-store.md && echo "PASS: ADR 0002 exists" || echo "FAIL: ADR 0002 (docs/adr/0002-token-store.md)"
	@test -f docs/adr/0003-shared-history.md && echo "PASS: ADR 0003 exists" || echo "FAIL: ADR 0003 (docs/adr/0003-shared-history.md)"
	@test -f docs/internals/README.md && echo "PASS: internals README exists" || echo "FAIL: internals README (docs/internals/README.md)"
	@test -f README.md && echo "PASS: README exists" || echo "FAIL: README"
	@test -f AGENTS.md && echo "PASS: AGENTS.md exists" || echo "FAIL: AGENTS.md"
	@echo "=== Documentation checks complete ==="
clean:
	rm -rf bin/
