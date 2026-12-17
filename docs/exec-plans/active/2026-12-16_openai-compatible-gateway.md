# Exec plan: OpenAI-compatible gateway (`freebuff-auth serve`)

Status: R1–R10 confirmed · 2026-12-16 · local loopback gateway, monitor IPC and external OpenAI-compatible adapter implemented; native (`freebuff-auto` plus open catalog model IDs, reusing an existing authorized active idle session; with none, one consented admission attempt after a fresh balance read on the pinned account, explicit local interactive yes only, no live guarantee) is the default provider with flag alias `--native`, external is opt-in via `--external`, keyless is the default with `--keyed` to opt in, default port 8877; P0 general native transport blocked and documented

## Purpose

Expose a personal OpenAI-compatible API on loopback in one Go binary. Local authentication is the default. R1 permits an explicit exception for inference. Operator controls remain private.

## Current status (2026-12-16)

- **Supported locally:** loopback-only HTTP server, keyless default (no key created or read) with `--keyed` to opt in, default port 8877, `/health`, `/v1/models`, `/v1/chat/completions` JSON/SSE, read-only monitor IPC (`serve monitor --once/--json/live`), error mapping and graceful shutdown. Native is the default provider (flag alias `--native`); external is opt-in with `--external`. Tests use sandbox fakes and synthetic data only; no real credentials or real accounts.
- **P0 blocker and experimental `--native` opt-in:** there is no general native Freebuff transport and no Codebuff fallback. The Freebuff CLI lacks a non-interactive `--print` mode, so it cannot be a subprocess transport. The Codebuff SDK documents its own API key and does not prove Freebuff CLI credentials are eligible. An owner-requested experimental `--native` flag serves `freebuff-auto` plus the open model IDs from the pinned account's read-only Freebuff catalog and reuses an existing authorized, active, idle Freebuff session first; with none, the first chat may make one admission attempt after a fresh balance read on the exclusive pinned account, only with an explicit interactive owner approval (yes) on the local terminal. It never admits silently, never purchases, never spoofs client/device identity, never bypasses ads, restrictions or quota, and has no external fallback. It fails closed on missing or uncertain preconditions, refuses any external `FREEBUFF_GATEWAY_*` variable, and has no live validation (sandbox tests with synthetic data only).
- **External adapter only:** the supported upstream is an explicit OpenAI-compatible endpoint configured with `FREEBUFF_GATEWAY_UPSTREAM_URL` (base URL ending `/v1`, HTTPS or loopback HTTP), `FREEBUFF_GATEWAY_UPSTREAM_KEY`, and `FREEBUFF_GATEWAY_MODEL`. All three are required; missing configuration fails clearly. A synthetic localhost example is in `docs/gateway.md`. Local `--keyless` mode only controls local client authentication and still requires this upstream configuration.
- **Terms of Service and NO bypass:** <https://freebuff.com/terms-of-service> (last updated 2026-11-25, effective 2026-12-26) applies to Freebuff and Codebuff services. Its Free Access and Human Use section restricts multiple free accounts, reselling/proxying/relaying access, direct endpoint access through scripts/custom clients/wrappers/integrations/third-party software, and non-human-initiated automation. This gateway must not be used to bypass Freebuff terms, free access, quotas, account limits or identity checks; no account switching to evade queues or quotas.
- **Not claimed:** R10 client compatibility remains unverified against a live gateway; `docs/gateway.md` records examples, limits and a matrix to fill in sandbox tests. Tool calls/Responses remain P6 and Anthropic Messages remains P7.

## Confirmed requirements

**R1 — Keyless mode, loopback only.** `serve` binds loopback and is keyless by
default: it creates and reads no key. `--keyed` opts in to a local API key;
`--keyless` remains accepted as an alias for the default. `--keyed` and
`--keyless` together are rejected in either order.

**R2 — Account, session and Freebucks awareness.** The picker knows accounts,
running sessions and balances. `/v1/models` exposes only public model names,
never account identity. Operator status explains per-alias availability without
leaking account data.

**R3 — `freebuff-auth serve monitor`, read-only.** A monitor command shows the
live state of an already-running gateway. It is local, read-only and does not
change the gateway: it takes a snapshot of the running gateway only.

**R4 — Account protection only, personal use.** The gateway protects the
operator's own accounts; it does not make Freebuff usable beyond personal,
single-operator use. It applies no artificial global, per-client or per-account
RPM caps, and it respects upstream limits instead: an upstream rate limit
returns `429` (with `Retry-After` preserved when upstream sent a valid value,
never invented), and `503` is reserved for upstream unavailable or
unverifiable state. It never evades a queue or exhausts a quota by silently
switching accounts, retries only a bounded number of times, never replays a
stream mid-flight, and keeps session locks and Bucks safety intact (one owner
per session, reserve before admission, fail closed).

**R5 — Session ownership and recovery.** Coordinate claims with CLI run auto under the same .run-auto.lock. Recheck availability and persist the claim before unlocking. Never hold the global lock during network I/O. Record owner, account key, process identity and unique session ID. A PID can represent several sessions. Treat legacy records as externally owned. Make claims visible to sessions, remove and run auto. Track gateway state from upstream and in-flight work separately from CLI activity logs. On restart reconcile ownership, model and expiry before reuse. Quarantine uncertain claims and release proven stale claims once.

**R6 — Conversation isolation.** Default to stateless chat using only the supplied messages. Reuse of a billing session must never reuse conversation history, tool state or run handles across requests. If an adapter cannot isolate contexts, disable that reuse. Never silently migrate context between accounts.

**R7 — Model discovery and selection.** Expose freebuff-auto and supported public model IDs through /v1/models. Keep account aliases private to the monitor. Show current price, multiplier, eligibility and locked model there, with unknown for missing data. Auto respects the active model. Reject incompatible explicit choices with a clear model_mismatch error before spend. Never silently substitute a model, never admit silently, and never switch accounts to start another session.

Native discovery reads the pinned account's read-only catalog GET once and
lists `freebuff-auto` plus the keys reported open and released (`access: open`,
no future `opensAt`). Listing creates no session, sends no prompt, performs no
automatic admission and spends nothing. A model entry carries the active
session model ID only when verified from an existing session, and a multiplier
only when the catalog provides a known value; unknown pricing is not guessed.
The user picks the model ID in the chat client:

- An existing session's locked model must match the explicit choice; a mismatch
  is rejected with `model_mismatch` before spend.
- With no existing session, the first chat may make one admission attempt after
  a fresh balance read on the exclusive pinned account, and only with an
  explicit interactive owner approval (logged-in operator answers yes) on the
  local serve terminal. A headless or non-interactive terminal is refused, and
  there is no silent admission and no manual `run auto` step.
- The gateway never saves the prompt, never auto-admits without that approval,
  never switches accounts, and never spends on listing. Whether the Freebuff
  server supports third-party clients is unknown; verification is
  sandbox-synthetic only, with no live guarantee. Reference
  contracts:
  - <https://github.com/CodebuffAI/freebuff/blob/c1a77e7390c5763d3d78d95faeb0856161bf8b39/cli/src/utils/freebuff-session-api.ts#L279-L295>
  - <https://github.com/chenjh16/freebuff2api/blob/3ffd509/src/session.ts#L141-L159>

**R8 — Graceful shutdown.** On SIGINT or SIGTERM stop admissions, cancel queued work and drain active requests to a finite deadline. Cancel remaining upstream calls and close streams. Release each request reservation exactly once. Persist unresolved provider ownership for R5 recovery. Monitor Ctrl+C only closes the viewer.

**R9 — Private diagnostics.** Allowlist request ID, public model, phase, status, latency, retry count and stable error code. Default to local aggregate counters and sanitized stderr without persistent request logs. Never capture prompts, responses, tool arguments, headers, raw provider errors, credentials, profile paths or personal identifiers. Apply the same rules to debug output and test fixtures.

**R10 — Client compatibility.** Validate curl, the OpenAI SDK and OpenCode against a sandbox endpoint. Record client version, base URL, auth mode, JSON/SSE result and unsupported features. For clients requiring a key locally, document a nonsecret dummy value only in keyless mode. Never forward it. Report unsupported tools or Responses explicitly until P6. Do not claim full client support from a curl test.

## Proposed defaults

- **Keyless by default.** No key is created or read unless `--keyed` is passed.
  With `--keyed`, a local API key is generated on first run into the auth home
  with private permissions and printed once; requests use
  `Authorization: Bearer <key>`; missing or wrong key → `401`.
- **Keyless only on loopback.** The gateway refuses any non-loopback bind, and
  keyless mode creates no key file.
- **Native by default, external opt-in.** Native (`freebuff-auto` plus open
  catalog model IDs, reusing an existing authorized active idle session; with
  none, one consented admission attempt after a fresh balance read on the pinned
  account; flag alias `--native`) is the default provider. `--external` selects the external adapter; mixed `--native
  --external` is rejected, and any external `FREEBUFF_GATEWAY_*` variable
  without `--external` is refused with an actionable hint. No fallback either
  way.
- Validate Host against the loopback listener. Accept missing Origin for native clients. Reject null or untrusted browser origins. Return JSON errors before streaming starts.
  No permissive CORS: no `Access-Control-Allow-Origin: *`, no credentials echo.
- **Single trusted operator, personal use.** One user on this machine; no
  multi-tenant authorization model. This is R4: account protection for personal
  use, not a public service, and no artificial global, per-client or per-account
  RPM on top of upstream.
- Upstream authentication is required even in keyless mode. Use only a supported credential verified in P0. Never accept an upstream credential from a caller.
- **Read-only live monitor.** `serve monitor` shows a snapshot of an existing
  running gateway: `--once` for a single snapshot, `--json` for one stable-key
  object, Ctrl+C exits the monitor only, and an unavailable gateway exits
  non-zero. The monitor never polls upstream, starts or adopts sessions, or
  spends balance, and access is local and owner-only even keyless, with no
  secrets or payloads in its output.

## Shape

`freebuff-auth serve` (default port 8877, keyless), loopback only
(`127.0.0.1`/`::1`), never `0.0.0.0`; refuse to start otherwise. Client uses
`http://127.0.0.1:8877/v1` with model `freebuff-auto` (or an open model ID from
`GET /v1/models`).

- HTTP endpoints: GET /health, GET /v1/models and POST /v1/chat/completions (JSON and SSE). Model discovery follows R7. Operator status uses separate IPC.

Keyed (`--keyed`):

```sh
curl -N http://127.0.0.1:8877/v1/chat/completions \
  -H "Authorization: Bearer $FREEBUFF_GATEWAY_KEY" \
  -H "Content-Type: application/json" \
  -d '{"model":"freebuff-auto","stream":true,"messages":[{"role":"user","content":"hi"}]}'
```

Keyless (default, loopback only, no key created):

```sh
curl -N http://127.0.0.1:8877/v1/chat/completions \
  -H "Content-Type: application/json" \
  -d '{"model":"freebuff-auto","stream":true,"messages":[{"role":"user","content":"hi"}]}'
```

## Session policy

For each request:

1. **Reuse first.** Reuse a compatible idle session already owned by the
   gateway for the chosen account.
2. **Wait if busy.** If that session is busy, queue and wait up to a deadline
   instead of starting a second turn. Waiting never switches to another account
   to jump the queue or dodge a quota (R4).
3. **Never steal, never switch accounts to evade.** Never take over a session
   started by the CLI (`run`, `freebuff-switch`) or by the user, and never
   silently switch the request to another account to escape a queue or quota.
   A session lock keeps exactly one gateway turn owner at a time.
4. **`unknown` is not idle.** A session whose state is `unknown` is treated as
   unavailable; never assume it is free.
5. **New-session policy.** The gateway reuses an existing authorized, active,
   idle session first. With none, the first chat may make one admission attempt
   after a fresh balance read on the exclusive pinned account, and only with an
   explicit interactive owner approval (yes) in the local serve terminal. It
   never admits silently, never approves from a headless or non-interactive
   terminal, and never switches accounts. The CLI `run auto` rule (20+ Bucks,
   soonest reset) remains only a proposed starting point if automatic selection
   is ever added; it must satisfy the reserve and pool rules below first.
6. **Model selection (native).** The user picks the model ID in the chat
   client, either `freebuff-auto` or an explicit valid selection. An existing
   session must match it or the request is rejected with `model_mismatch`; with
   no existing session, the same consented admission attempt applies on the
   pinned account. The prompt is never saved, listing never spends or activates
   a session, and there is no live guarantee.

## Balance, pricing and freshness

Six facts are kept separate and never conflated:

- **Active account alias** — which account is handling the request, shown as an
  opaque alias only; never email, id or profile path.
- **`session_remaining`** — remaining time derived from the actual gateway
  session expiry. Unknown stays `unknown`; never fabricated from other fields.
- **Token expiry** — when the upstream account token becomes invalid.
- **Daily reset** — when the spendable pool resets.
- **Balance estimate** — our rough hours figure.
- **Cache TTL** — how long the cached spendable balance stays fresh.

Estimate rule: 5 Bucks = 1 hour at 1x; a 3x model consumes triple per hour.
This is an estimate only, never a promise. **Reserve** the estimated time for
an in-flight request so concurrent picks do not oversubscribe the account.
Verify actual provider pricing in **P0**; present any hour figure as an
estimate.

- **Freshness.** Add per-account singleflight around the existing credits cache. Its Put mutex protects writes only. Concurrent readers share an in-flight fetch. A cancelled waiter must not cancel other readers.
- **Admission.** A new billable session requires a fresh verified Freebucks read even inside cache TTL. Never accept legacy usage credits as Freebucks. Revalidate under the claim before committing spend. For an existing session reuse verified unexpired state, refresh stale data before admission and invalidate on reset, expiry, provider refusal or cost change. Refuse insufficient funds and return 503 when unverifiable. The monitor reads snapshots only.
- **Shared device pool MAY be shared.** Accounts on one device may pool their
  daily allowance. Never count the same pool twice when estimating across
  accounts; treat pooling as possible, not guaranteed.
- **Atomic lease** — the picker acquires a lease, rechecks balance and state
  under the lease, then proceeds or releases. Release on completion, error or
  timeout; idempotent.

## Errors and streaming

- **No replay midstream.** Once SSE frames have been emitted, a failure ends the
  stream; it is never replayed or restarted.
- **429 when known.** If upstream returned a rate limit, return `429`. Preserve
  an upstream `Retry-After` header when it is valid; never invent one when
  upstream sent none or sent an invalid value.
- **503 for unavailable or unverifiable.** Reserve `503` for upstream
  unavailable, unreachable, or a state that cannot be verified (session state,
  balance, or capacity). Never fabricate a `Retry-After` in the `503` case.
- **No queue or quota evasion.** The gateway does not switch accounts to jump a
  queue or dodge a quota, and applies no artificial global, per-client or
  per-account RPM. It respects the upstream limit assigned to the account in
  use, retries only within a bounded count, and never replays a partially
  emitted stream.
- All error bodies are JSON OpenAI-style envelopes with a correct status code.

## Operator status

Use owner-only IPC even with --keyless. Use a Unix socket (0600 in a 0700 directory) or a Windows named pipe restricted to the owner by ACL. Fail closed if permissions cannot be enforced. Never expose status on the inference port. Show per alias:

- active account alias (opaque only)
- `session_remaining` from the actual session expiry, or `unknown`
- remaining cache TTL before refresh
- spendable balance (estimate)
- daily reset time
- token expiry
- freshness/reason string

It never shows tokens, credentials or account identity beyond the alias, and
`/v1/models` carries no account leak.

**Monitor (R3).** `freebuff-auth serve monitor` is a live, read-only view of an
already-running gateway, not a second server and not a client of upstream.

- It reads the existing gateway's local status only; it never starts upstream
  polling, never starts or adopts sessions, and never spends balance.
- Fields per alias: the R2 set above (opaque alias, `session_remaining`, cache
  TTL, spendable estimate, daily reset, token expiry, freshness/reason) plus
  model, queue depth, active request count, error count and latency.
- --once prints one snapshot. --json implies --once and emits one stable-key object.
- Ctrl+C exits the monitor only; it never stops or signals the gateway.
- When the gateway is unavailable or the snapshot cannot be read, the monitor
  exits non-zero with a clear reason; it never fabricates state.
- Access is local and owner-only, even in `--keyless` mode, and the snapshot
  carries no secrets, credentials or request/response payloads.

## Isolation

- No shell execution and no filesystem access on behalf of a request. The
  gateway is a transport adapter, not a remote shell.
- Never return tokens, `device-key.json` or `credentials.json` contents in any
  response, log or error. Redact `Authorization` before logging.
- Requests are scoped to the picker's chosen account; a caller cannot name an
  arbitrary profile path.

## Reuse

- `internal/registry` for account lookup and paths; `Lock` for any read racing a
  write.
- `internal/runs` / `internal/activity` for running sessions and `working` /
  `idle` / `unknown` state.
- `internal/credits` for balance, reset, cache freshness and hours estimate.

## Phases

| Phase | Scope | Status |
|---|---|---|
| P0 | Verify supported CLI vs SDK authentication, pricing, session and token expiry sources, isolation and one-binary feasibility. See review gates below. | ☐ General native transport blocked and documented: no Codebuff fallback (CLI lacks `--print`; SDK has separate API key). Experimental `--native` opt-in for `freebuff-auto` reuses an existing authorized active idle session, else one consented admission attempt after a fresh balance read; no live validation |
| P1 | HTTP server: loopback bind, keyed default + `--keyless`, strict Host/Origin, `/health`, `/v1/models`. | Local implementation present; live verification pending (P0 blocked) |
| P2 | `/v1/chat/completions`: non-streaming first, then SSE with no-replay semantics. | Local implementation present; live verification pending (P0 blocked) |
| P3 | Session policy: reuse-first, wait-if-busy, never-steal, atomic lease, coalesced refresh, shared-pool accounting. Session lock, no account switching to evade a queue or quota, Bucks reserve before admission (R4). | Pending; no live session transport |
| P4 | Operator status and read-only monitor (R3): TTL, spendable, reset, freshness/reason; `serve monitor` with `--once`/`--json` snapshot adding model, queue, active requests, errors and latency; no upstream polling, sessions or spend from the monitor; no account or secret leaks. | Monitor IPC and command implemented; live gateway snapshot depends on P3 |
| P5 | Error mapping: `429` on upstream rate limit with upstream `Retry-After` preserved when valid (never invented), `503` for unavailable/unverifiable, bounded retries, no midstream replay, JSON envelopes. | Implemented for external adapter; sandbox verification pending |
| P6 | Tool calls and OpenAI Responses API compatibility. | ☐ |
| P7 | Anthropic Messages API compatibility. | ☐ |
| P8 | Deferred beyond v1: Prometheus, Docker and multi-user support. | Deferred |

## Review 264 — implementation gates

- **P0:** The Codebuff SDK documents its own API key. Prove whether CLI credentials are eligible and whether a supported adapter works without an extra runtime. If unsupported, document the blocker before live admission. Keep ADR 0005 balance reads read-only. Do not add session mutations to the credits client. Verify provider session remainingMs and expiresAt, model-specific pricing and independent token expiry. Extend snapshots explicitly. Missing values stay unknown. A daily reset or cache TTL never establishes session expiry.
- **P1–P2:** Implement R7 catalog and R6 isolation. Start R9 redaction before the first request. Use fake upstream until P0 and P3 are satisfied.
- **P3–P5:** Require R5 shared claims, per-account singleflight, fresh admission and R8 shutdown before live operation. P4 includes owner-only IPC. Apply R9 to monitor and error paths.
- **v1 exit:** Run R10 against P1–P5 with synthetic data. Record partial compatibility and deferred P6/P7 dependencies separately.

## Acceptance tests

Sandbox only (`scripts/sandbox.sh`). The gateway talks to the fake API and fake
Freebuff, never the real one.

- Check the actual listening addresses for IPv4/IPv6 loopback only. Reject invalid port values. No host override is assumed.
- Keyless requests without credentials work on loopback without creating a key. Verify another OS user cannot read monitor state in either mode.
- Keyed mode returns 401 for absent or incorrect keys and 200 for valid requests.
- Reject mismatched Host or untrusted Origin. Accept native requests without Origin. No permissive CORS.
- `/health` returns `200` without touching upstream.
- `/v1/models` lists `freebuff-auto`; no email, id, path or token.
- Non-streaming chat returns a well-formed OpenAI response.
- Streaming emits valid SSE frames and ends with `[DONE]`; a midstream failure
  ends the stream without replay.
- Reuse: an idle gateway-owned session is reused; a busy one is waited on; a
  CLI-owned session is never stolen; an `unknown` session is not assumed idle.
- Lease: concurrent picks do not oversubscribe one account's pool.
- R4: the gateway applies no artificial global, per-client or per-account RPM;
  a busy session is waited on, not moved to another account to jump a queue or
  quota; a session lock admits one gateway turn owner per session.
- 429 on an upstream rate limit; an upstream `Retry-After` is preserved verbatim
  when valid, and no `Retry-After` is invented when upstream sent none or an
  invalid value. Upstream unavailable or unverifiable → 503 without a fabricated
  `Retry-After`. Retries are bounded; a midstream failure is never replayed.
- Status keeps `session_remaining`, token expiry, balance estimate, daily reset
  and cache TTL distinct; an unknown session duration renders `unknown`; a
  request with an insufficient or unverifiable balance is refused (fail closed)
  and a stale cache is refreshed before admission.
- No token or credential string appears in any response body or log line.
- `serve monitor --once` against a sandboxed running gateway prints one snapshot
  with the R2 fields plus model, queue, active requests, errors and latency;
  `--json` emits a single stable-key object for the same snapshot.
- Ctrl+C ends the monitor without stopping the gateway; a subsequent snapshot
  still succeeds.
- The monitor against an unavailable gateway exits non-zero with a reason and
  prints no fabricated state.
- The monitor issues no upstream request, starts or adopts no session and
  spends no balance; its output contains no token, credential or payload.

### Review 264 — sandbox scenarios and expected results (pending)

| Case | Expected result |
|---|---|
| Restart with two hours remaining | Verify upstream ownership and remaining time. Resume only a verified compatible gateway session without a second charge. Unknown ownership blocks reuse. |
| Client cancels SSE | Cancel upstream work, never replay, release the reservation once and reconcile uncertain state. |
| Session expires mid-request | Stop the stream, mark expired, refresh before the next admission and never silently renew or retry the turn. |
| Two apps in parallel | Distinct canary messages never cross contexts. Serialize a shared session, share one concurrent refresh and prevent double reservation. |
| CLI busy or racing gateway | One atomic claim wins. Respect legacy CLI records. sessions shows the claim and remove refuses the active account. |
| Disconnect and reconnect | Bound retries before confirmed submission only. On ambiguous delivery do not replay. Reconcile state on reconnect. |
| Daily reset during a session | Invalidate pool snapshot, refresh before admission, preserve reservations and actual session expiry, never double count shared funds. |
| Model mismatch | Reject before spend, keep the locked model and session intact. Verify unknown pricing and expiry remain unknown. |
| Shutdown under load | Reject new work, cancel queue, drain to deadline then cancel, release once and recover unresolved claims. |
| Freshness and privacy | Reject stale-only and legacy-only new-session reads. Check secret and payload canaries are absent from all diagnostics and monitor output. |
| Client matrix | For each R10 client check keyed/keyless, JSON/SSE, model discovery, 401 in keyed mode, 429 and interruption. Record limitations, including missing optional APIs. |

## Open decisions

- Provider adapter: the external adapter is an explicit OpenAI-compatible upstream via `FREEBUFF_GATEWAY_UPSTREAM_URL`, `FREEBUFF_GATEWAY_UPSTREAM_KEY` and `FREEBUFF_GATEWAY_MODEL`. An experimental owner-requested `--native` opt-in serves `freebuff-auto` plus the open catalog model IDs from an existing authorized active idle session with no live validation; no Codebuff SDK fallback. Whether the server supports third-party clients is unknown; verification is sandbox-synthetic only (references: CodebuffAI/freebuff `freebuff-session-api.ts#L279-L295`, chenjh16/freebuff2api `session.ts#L141-L159`). P0 general native transport remains blocked (the CLI lacks `--print`; SDK docs use a separate API key).
- Key storage: reuse `internal/tokenstore`, or a plain file in the auth home.
- Which verified provider model IDs and pricing fields are available for R7?
- Whether `run auto`'s 20+/soonest-reset rule becomes the new-session default
  after reserve and pool rules are applied.
- Whether P6/P7 are needed for v1 client workflows. P8 remains deferred.

## Item 266 — experimental `--native` opt-in (owner-requested)

- **Scope:** opt-in `freebuff-auth serve --native` for `freebuff-auto` plus the
  open catalog model IDs. It reuses an existing authorized, active, idle
  Freebuff session in the operator's auth home first; with none, the first chat
  may make one admission attempt after a fresh balance read on the exclusive
  pinned account, only with explicit interactive owner approval (yes) on the
  local serve terminal, with no live guarantee.
- **Preconditions:** an existing account with valid local credentials;
  `freebuff-auto` and the open, released catalog model IDs as the accepted
  models (an explicit choice must match an existing session or gets
  `model_mismatch`); loopback bind and the normal local keyed or `--keyless`
  rules. Any set `FREEBUFF_GATEWAY_*` variable is rejected before listening so
  the external adapter is never combined with `--native`.
- **Constraints:** no silent admission (only the consented attempt above), no
  purchase, no takeover (CLI, user or other-owner sessions are never stolen),
  no client/device spoofing, no bypass of ads, restrictions or quota, no account
  switching to evade a queue or limit, and no external fallback. No prompt is
  saved and listing never spends or auto-admits. Fail closed when state is
  missing, uncertain or
  unverifiable.
- **Verification:** sandbox CLI blackbox tests cover no accounts, isolation
  from external provider variables, keyless mode, no secret leaks and no real
  network. No live Freebuff validation was done; no real credentials or
  network were used.

## Requirement intake

| # | Requirement | Priority | Owner answer | Notes |
|---|---|---|---|---|
| 1 | Keyless mode, loopback only, no key created | P0 | Confirmed (R1) | Opt-in; keyed stays default. |
| 2 | Account, session, Freebucks awareness; no account leak via models | P0 | Confirmed (R2) | Aliases only; operator status separate. |
| 3 | Actual upstream pricing (1x/3x) and SDK auth model | P0 | Proposed | Verify before trusting estimates. |
| 4 | Session policy: reuse, wait, never steal | P0 | Proposed | `unknown` not idle. |
| 5 | Atomic lease + coalesced refresh + shared-pool accounting | P0 | Proposed | No oversubscribe, no double count. |
| 6 | Error mapping: 429 with upstream Retry-After (never invented), 503 for unavailable/unverifiable | P1 | Proposed | No replay midstream; bounded retries. |
| 7 | Read-only live monitor (`freebuff-auth serve monitor`): `--once`, `--json` single snapshot, R2 fields plus model, queue, active requests, errors and latency; Ctrl+C exits monitor only; unavailable exits non-zero; no upstream polling, sessions or spend; local owner-only even keyless; no secrets or payloads | P1 | Confirmed (R3) | Watches an existing running gateway; read-only by design. |
| 8 | Account protection only, personal use; no artificial global/client/account RPM | P0 | Confirmed (R4) | Respect upstream limits; 429 preserves valid `Retry-After` (never invents), 503 for unavailable/unverifiable; no queue/quota evasion by switching accounts; bounded retries, no midstream replay; session locks and Bucks safety. |
| 9 | Session ownership and recovery | v1 | Confirmed (R5) | Review 264 |
| 10 | Conversation isolation | v1 | Confirmed (R6) | Review 264 |
| 11 | Model discovery and selection | v1 | Confirmed (R7) | Review 264 |
| 12 | Graceful shutdown | v1 | Confirmed (R8) | Review 264 |
| 13 | Private diagnostics | v1 | Confirmed (R9) | Review 264 |
| 14 | Client compatibility | v1 | Confirmed (R10) | Review 264 |
| 15 | | | | |

## References

Related projects, linked for design reference only. No license claims are made
here; check each repository's own license before reusing code.

| Repository | Reference purpose |
|---|---|
| `github.com/Sett1a/freebuff2api` | Prior art: Freebuff → OpenAI-compatible bridge. |
| `github.com/Quorinex/Freebuff2API` | Prior art: same problem, different structure. |
| `github.com/chenjh16/freebuff2api` | Prior art: API surface and routing. |
| `github.com/fdjrr/freebuff2api` | Prior art: account handling. |
| `github.com/router-for-me/CLIProxyAPI` | Prior art: multi-provider local proxy, auth and model routing. |
| `github.com/CodebuffAI/freebuff/tree/main/sdk` | Official SDK — candidate provider adapter (P0). |

## Item 261 — static audit (pinned references)

Audit done 2026-12-16. Each link is pinned to a specific commit and line range
so the claim behind it stays reviewable after the upstream repos move. All four
projects were read for design reference only: no code was copied, no clone was
kept, and every clone used for the audit was removed afterwards.

| # | Project · license | Pinned file:lines | Finding | Adoption decision |
|---|---|---|---|---|
| 261.1 | [Quorinex/Freebuff2API](https://github.com/Quorinex/Freebuff2API) · MIT | [a1c1035 `free_session.go` L62-L77](https://github.com/Quorinex/Freebuff2API/blob/a1c10357098f0615a8b605bf32ed9455e33320e4/free_session.go#L62-L77) | Session refresh is coalesced: concurrent callers share one in-flight refresh with cancellation, not one refresh per request. | Adopt by adding refresh coalescing around the existing cache; reused idle sessions do not refresh per call. |
| 261.2 | [chenjh16/freebuff2api](https://github.com/chenjh16/freebuff2api) · MIT | [3ffd509 `tests/unit/session.test.ts` L40-L94](https://github.com/chenjh16/freebuff2api/blob/3ffd5091c3bf064ec69b2c3226965d2c00750133/tests/unit/session.test.ts#L40-L94) | Tests assert no failover on waiting-room responses and bounded retries for ended sessions. | Adopt: no account switch to jump a queue or quota; retries are bounded, no midstream replay (R4). |
| 261.3 | [i3t2y/FreeBuff2API](https://github.com/i3t2y/FreeBuff2API) · MIT | [6cd58a9 `internal/app/ratelimit.go` L108-L165](https://github.com/i3t2y/FreeBuff2API/blob/6cd58a95075ce0cb86ddffcdd074d67ac7ccf3ff/internal/app/ratelimit.go#L108-L165) | Implements global, per-account and per-client rate-limit buckets. | Excluded by R4: no artificial global, per-client or per-account RPM; respect upstream limits only. |
| 261.4 | [CodebuffAI/freebuff](https://github.com/CodebuffAI/freebuff) · Apache-2.0 | [f76d970 `common/src/types/freebuff-session.ts` L956-L966](https://github.com/CodebuffAI/freebuff/blob/f76d970ac7bebeaedbf24db4c33d4db0486d6183/common/src/types/freebuff-session.ts#L956-L966) | Session type locks the active model and carries `remainingMs` / `expiresAt`; `rateLimit` is optional. | Adopt: keep the active model locked per session; `session_remaining` derives from the real expiry and stays `unknown` when absent, never fabricated. |
