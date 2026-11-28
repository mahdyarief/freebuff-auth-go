# ADR 0005: Freebucks balance via the session endpoint

**Status:** Proposed (server behaviour unverified until manual test M6)
**Date:** 2026-11-28
**Owner:** -
**Plan:** `docs/exec-plans/active/2026-11-28_go-rewrite-and-shared-history.md`, design D5, tasks T6d/T6e

## Context

Users with several Freebuff accounts want to see which account still has Freebucks,
both in detail (`freebuff-auth credits`) and at a glance in `freebuff-auth list`.

The Freebuff server is not open source. The client (https://github.com/CodebuffAI/freebuff)
shows two ways to read a balance:

| Endpoint | What it returns | Used by the client for |
|---|---|---|
| `GET {base}/api/v1/freebuff/session` | `freebucks: { balance, daily{limit,spent,remaining,resetAt,streakBonus?,note?}, wallet{balance,monthlyBonus,monthlyUsage?}, quotaExempt?, ... }` | Freebucks pool, wallet and session admission (`cli/src/utils/freebuff-session-api.ts`, `common/src/types/freebuff-session.ts`) |
| `POST {base}/api/v1/usage` (body `{"fingerprintId":"cli-usage","authToken":...}`) | `usage`, `remainingBalance`, `balanceBreakdown`, `next_quota_reset` | Legacy Codebuff credits, `/usage` banner (`cli/src/hooks/use-usage-query.ts`) |

Further facts from the client source:

- `base` is `NEXT_PUBLIC_CODEBUFF_APP_URL`, defaulting to `https://codebuff.com`.
- Required header: `Authorization: Bearer <authToken>`. The client also sends `x-fb-timezone`.
- Device-signature headers (from `device-key.json`) are added only when a model catalog is
  attached. A plain GET does not need them.
- A heartbeat GET (`FREEBUFF_HEARTBEAT_HEADER`) makes the server omit balances and quotas.
- `balance = daily.remaining + wallet.balance`. The unit is Freebucks; the client converts
  to "hours" only for display.
- `daily.note` may say that several accounts on one device share one daily allowance.

## Decision

1. Read the balance from `GET /api/v1/freebuff/session` and use the `freebucks` field.
   `POST /api/v1/usage` is only a fallback (`--source usage`) for 404/405.
   - `--source auto` (default) tries the session endpoint first and falls back on
     404/405. `--source session` never falls back; `--source usage` never calls the
     session endpoint.
   - The fallback body is `{"fingerprintId":"cli-usage","authToken":<token>}` and it is
     the only place the token travels: no header, no URL, no log line.
   - Mapping: `remainingBalance` becomes the headline balance and `next_quota_reset`
     becomes `daily.reset_at`. Other legacy fields are ignored, so the display shows
     `n/a` for the daily pool and wallet it cannot see.
2. Send a minimal, read-only request:
   - Headers: `Authorization`, `x-fb-timezone` (when a named IANA zone is known), `Accept`,
     `User-Agent: freebuff-auth/<version>`.
   - Never send heartbeat, instance, multi-session, takeover, model, wallet-spend or
     device-signature headers.
   - Never POST or DELETE the session endpoint.
3. Tokens are read-only:
   - Read through `freebuff.ReadProfile` + `tokenstore`.
   - Never refreshed, never written back, never printed, logged, cached, or put in an error.
4. New package `internal/credits`:
   - HTTP client, tolerant parser (missing fields become `n/a`) and a TTL cache.
   - Takes the token as a string from `cli`.
   - Must not import `tokenstore` or `registry` (architecture lint).
5. Cache at `<home>/cache/credits.json` (0600), keyed by account uuid, no secrets.
   Default TTL is 60 s (`config.json: credits.ttl_seconds`).
6. `list` shows a **Bucks** column by default:
   - Fetches run in parallel: at most 4 concurrent, 4 s per account, 6 s total.
   - Failures never change the exit code. They show as `42*` (stale cache), `—` (never
     fetched), `!auth` (401/403) or `∞` (`quotaExempt`).
   - `--no-credits` or `credits.in_list=false` disables the network.
   - `--refresh` ignores the TTL.
   - The shared-device note from the server is printed under the table.
7. `credits [Q|--all] [--cached] [--json]` shows the full breakdown and always fetches
   unless `--cached` is passed.
8. The picker reads the cache only. `c` refreshes the selected row.
9. When `FREEBUFF_AUTH_SANDBOX` is active, `base` must be a loopback host or the binary exits 70.
   Tests use `internal/testutil/fakeapi` and never contact `codebuff.com`.

## Consequences

- Positive:
  - One command shows which account still has Freebucks.
  - No extra credentials are needed.
  - `device-key.json` stays untouched.
- Negative:
  - The endpoint is internal and undocumented and may change. The tolerant parser, the
    `n/a` display, the fallback endpoint and a `doctor` check limit the damage.
  - Every `list` makes one request per account from the same IP or device. This is a
    possible account-correlation signal. It is mitigated by the TTL cache, by not polling
    in the background, by an opt-out and by a note in the README.
  - The daily pool may be shared per device, so per-account numbers can look identical.
    The server note is shown as-is.
  - It is unverified whether a plain GET is recorded server-side as activity. Manual
    test M6 checks this. If it has side effects, `credits.in_list` defaults to `false`
    and the plan's Decision log is updated.

## Alternatives considered

- **Only `/api/v1/usage`:** rejected. It reports legacy Codebuff credits, not Freebucks.
- **Scraping the Freebuff TUI or running `freebuff` with `/usage`:** rejected. It is slow,
  fragile and needs a real session.
- **Sending the same headers as the Freebuff client (instance, heartbeat, device
  signature):** rejected. A heartbeat drops the balance. The signature needs the device key.
  An instance header could look like a live session.
- **Fetching only in `credits`, never in `list`:** rejected. The user explicitly wants the
  balance in `list`. An opt-out is kept instead.
