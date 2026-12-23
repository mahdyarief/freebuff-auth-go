# Gateway (`freebuff-auth serve`)

Quick start (native provider, loopback, keyless by default, port 8877):

```bash
freebuff-auth serve
```

Client settings:

- Base URL: `http://127.0.0.1:8877/v1`
- Model: `freebuff-auto` (or an open model ID listed by `GET /v1/models`)

Pick another loopback port with `--port N`; the client uses the same port.
Keyless is the default: no local key file is created or read. Pass `--keyed` to
require a local API key (`--keyless` is kept as an alias for the default; the
two flags are mutually exclusive in either order).

Status: local gateway implementation and local synthetic verification are
complete for the native default provider and the opt-in external
OpenAI-compatible adapter path. The native Freebuff provider is the default
(`--native` is kept as a flag alias), serves `freebuff-auto` plus the open model
IDs discovered from the pinned account's read-only Freebuff catalog, and remains experimental.

**Live test (2026-12-17).** Glyph Cluster activation succeeded, but chat
returned HTTP 410 `update_required`. The cause is unconfirmed. Starting a
session can spend Freebucks even when the chat fails.

## Supported local gateway and providers

Supported now (local, loopback only):

- `freebuff-auth serve` on `127.0.0.1` or `::1` only, default port 8877. A
  non-loopback bind is refused.
- Keyless by default (no local key is created or read) on loopback, with
  explicit `--keyed` to require a local API key.
- `GET /health`, `GET /v1/models` and `POST /v1/chat/completions` with JSON and
  SSE responses. `/v1/models` exposes public model names only, never account
  identity, email, id, profile path, token or per-account handles.
- A read-only `serve monitor` command over owner-only local IPC.
- Native Freebuff provider by default (flag alias `--native`): serves
  `freebuff-auto` plus the open model IDs reported by the pinned account's
  catalog, reuses an existing authorized, active, idle Freebuff session first
  and otherwise makes one admission attempt with local interactive operator
  confirmation of Freebucks spend on the serve terminal, and currently fails live
  inference with HTTP 410.
- An opt-in external OpenAI-compatible upstream adapter selected with
  `--external` and configured with environment variables.

### Native provider (default, flag alias `--native`; experimental)

`freebuff-auth serve` (and `serve --keyless`) use the native Freebuff provider
by default; `--native` is kept as a flag alias for the same provider. It reuses
an existing authorized, active, idle Freebuff session first. If none exists, it
may make one admission attempt for the first chat after a fresh balance read on
the exclusive pinned account, and only with local interactive operator
confirmation of the Freebucks spend on the serve terminal. There is no manual
`run auto` step, no silent spend, no approval from a headless or non-interactive
terminal, and no forced takeover; the provider can still refuse. It does not
call the external `FREEBUFF_GATEWAY_*` adapter, and it never falls back to it.
Any `FREEBUFF_GATEWAY_*` variable is refused unless `--external` is passed.

Preconditions:

- An existing active account in the auth home (or the only account) with a
  valid local login token. An existing authorized, active, idle session is
  reused first; when absent, one admission attempt on the exclusive pinned
  account after a fresh balance read, gated on local interactive operator
  confirmation on the serve terminal. Preconditions are checked before any
  request is sent. `GET /health` and `GET /v1/models` never activate a session.
- `freebuff-auto` plus the open model IDs from the pinned account's catalog are
  exposed and accepted. Other explicit model choices are rejected before any
  work. The selected account stays pinned; an error never switches accounts.
- Loopback bind and the local keyed/`--keyless` rules are unchanged.
- The sandbox refuses the native provider, so sandbox CLI tests check only
  fail-closed behavior, external-environment isolation, keyless handling and
  the absence of secrets or real network use.

### Native model discovery and selection

- `/v1/models` lists `freebuff-auto` plus the model keys the Freebuff catalog
  GET reports as open and released (`access: open` and no future `opensAt`).
  Listing is read-only: it creates no session, sends no prompt, never lets
  `GET /health` or `GET /v1/models` activate a session, and spends no balance.
- A model entry includes the active session model ID only when verified from an
  existing session. The multiplier is shown only when the catalog provides a
  known value; unknown pricing is not guessed or filled in.
- The user picks the model ID in their chat client. A request with an explicit
  model ID is accepted only if the existing session's locked model matches; a
  mismatch is rejected before spend with `model_mismatch`.
- With no existing session, an explicit valid model selection returns
  `409 session_start_required` and is held in memory as `pending_model`, shown
  by the monitor. On the first chat (`freebuff-auto`) the gateway reuses an
  active session first; if none exists it makes a single admission attempt on
  the exclusive pinned account after a fresh balance read, and only when the
  local interactive operator confirms the Freebucks spend on the serve
  terminal. There is no manual `run auto` step and no silent spend: a headless
  or non-interactive serve never approves, and the provider can still refuse.
  The one exception is `freebuff-auth ask`, which supplies its own consent: a
  prompt typed on the command line is the spend approval, so `ask` admits one
  session on the chosen account without a separate prompt. `serve --native`
  never installs that consent.
- The gateway never saves the prompt, never activates a session from
  `/health` or `/v1/models`, and never spends on listing.
- Whether the server supports third-party clients is unknown. Verification is
  sandbox-synthetic only; no live Freebuff behavior is claimed.

Reference implementations for the model/session contract:

- <https://github.com/CodebuffAI/freebuff/blob/c1a77e7390c5763d3d78d95faeb0856161bf8b39/cli/src/utils/freebuff-session-api.ts#L279-L295>
- <https://github.com/chenjh16/freebuff2api/blob/3ffd509/src/session.ts#L141-L159>

Constraints:

- Reuse first, then at most one confirmed admission: an existing session is
  reused first. With no existing session, a first chat may make one admission
  attempt after a fresh balance read on the exclusive pinned account, and only
  with local interactive operator confirmation of the Freebucks spend on the
  serve terminal. No manual `run auto`, no silent spend, no headless approval,
  no forced takeover; the provider may still refuse. Never purchases or tops
  up, and never saves a prompt.
- No takeover: a session used by the CLI, the user or another owner is never
  stolen or reused.
- No spoofing of client or device identity.
- No bypass of ads, restrictions or quota, and no account switching to jump a
  queue or dodge a limit.
- No external fallback of any kind.
- **Fail closed:** if a precondition is missing, uncertain or unverifiable,
  the native provider exits or rejects the request with a clear error. It never
  invents state and never sends a request anyway.
- **Automated tests** use synthetic accounts and state in the sandbox.
  The separate live check above did not produce a chat completion.

P0 status:

- The older P0 blocker still applies to any general native Freebuff transport.
- The Freebuff CLI has no non-interactive `--print` mode, so it cannot be used
  as a subprocess prompt transport.
- The Codebuff SDK documents and uses its own API key. Its docs do not prove
  that Freebuff CLI credentials are eligible, and this gateway has no Codebuff
  SDK fallback.
- Live Freebuff inference through the experimental `--native` path remains
  unvalidated. Only a local synthetic upstream is used for the recorded
  verification. No real account credentials are used in tests, and it is
  unknown whether the Freebuff server supports third-party clients.

### Native safety guards

- **Direct CLI guard fails closed.** The native path authorizes the Freebuff CLI
  subprocess through its process tree. On Linux this is supported; on any OS
  where the check is not supported it fails closed and refuses to run rather
  than proceed unchecked.
- **Credits pinned to the official origin.** The native balance lookup ignores
  `FREEBUFF_AUTH_API_URL` and `NEXT_PUBLIC_CODEBUFF_APP_URL` and always targets
  `nativeBaseURL` (`https://www.codebuff.com`). It refuses redirects, so a server `Location` cannot
  move the request off that origin. The sandbox disables the native credits read
  entirely (no egress); tests inject a synthetic transport instead.
- **Ambiguous delivery requires a restart.** If a billable POST may or may not
  have reached the server (cancellation or connection loss after the request
  started), the session is quarantined and never replayed; the operator must
  restart the session to reconcile it.
- **Error codes are whitelisted.** Only known gateway error codes are relayed to
  the client. An arbitrary server-supplied string is never forwarded as a code.

### Terms of Service and no bypass

Freebuff's Terms of Service apply to Freebuff and Codebuff services:
<https://freebuff.com/terms-of-service>. The page is last updated November 25,
2026 and is **effective December 26, 2026**. Its "Free Access and Human Use"
section restricts free access, including operating more than one free account,
reselling/renting/proxying/relaying access, calling underlying servers directly
or through scripts/custom clients/wrappers/integrations/third-party software,
and automation that operates the products without a human starting and
remaining present in the session. A human-initiated session's own automation is
allowed; third-party bypass is not.

**NO bypass.** This gateway must not be used to evade, bypass, proxy or relay
Freebuff free access, terms, quotas, account limits or identity checks. It does
not switch accounts to jump a queue or dodge a quota. The external adapter only
serves requests to an upstream the operator explicitly configures. The native
provider reuses an existing authorized, active, idle session first and, with
none, makes at most one admission attempt after a fresh balance read on the
exclusive pinned account with local interactive operator confirmation of the
Freebucks spend on the serve terminal; there is no takeover, no silent spend,
no headless approval, no purchase, no spoofing and no bypass. The operator must
ensure that its use complies with the terms. Never use the gateway to bypass
the terms or quotas.

## Usage

Native is the default provider. Both providers bind loopback only. The default
port is 8877; pick any loopback port and tell the client
`http://127.0.0.1:<port>/v1` with model `freebuff-auto` (or an open model ID
listed by `GET /v1/models`).

```sh
# Native default, keyless (loopback only): serves freebuff-auto (plus open
# catalog model IDs), reusing an existing authorized, active, idle Freebuff
# session first; with none, one admission attempt after a fresh balance read
# on the exclusive pinned account with local interactive operator confirmation
# of the Freebucks spend on the serve terminal (no manual run auto, no silent
# spend, no headless approval, no forced takeover; the provider may refuse).
# No local key is created.
# This is the plain quick start; client uses http://127.0.0.1:8877/v1.
freebuff-auth serve

# Another loopback port; the client uses the same port.
freebuff-auth serve --port 9000

# Opt in to a local API key: generated on first run into the auth home as
# gateway.key with owner-only permissions and printed once. --keyless is the
# default (and kept as an alias); --keyed and --keyless are mutually exclusive.
freebuff-auth serve --keyed

# Same native provider; --native is kept as a flag alias for the default.
freebuff-auth serve --native --keyless

# External OpenAI-compatible upstream: requires --external plus all
# FREEBUFF_GATEWAY_UPSTREAM_URL, FREEBUFF_GATEWAY_UPSTREAM_KEY and
# FREEBUFF_GATEWAY_MODEL. See the next section.
freebuff-auth serve --external
```

`--host` accepts only a loopback address. Keyed mode (`--keyed`) requires
`Authorization: Bearer <local-key>`; keyless mode requires none. Missing or
wrong credentials in keyed mode return JSON `401`. `--native` is a flag alias
for the native default and cannot be combined with `--external`; the flags are
mutually exclusive. External provider settings without any flag are also
refused: in native default mode, any set `FREEBUFF_GATEWAY_*` variable fails
before listening with an actionable hint to pass `--external` or unset it.
Native mode never falls back to the external adapter.

### External OpenAI-compatible adapter (opt-in with `--external`)

Pass `--external` to select the external adapter. All three variables are
required. The gateway fails clearly when they are missing or incomplete and
never invents a provider or falls back to CLI credentials.

| Variable | Requirement |
|---|---|
| `FREEBUFF_GATEWAY_UPSTREAM_URL` | Base URL ending in `/v1`; `https://` or loopback `http://` only (`localhost`, `127.0.0.1` or `::1`); no user info, query or fragment. The adapter posts to `<base>/chat/completions`. |
| `FREEBUFF_GATEWAY_UPSTREAM_KEY` | Bearer key for that external upstream. It is not a Freebuff CLI credential. |
| `FREEBUFF_GATEWAY_MODEL` | Upstream model name; `/v1/models` exposes it together with `freebuff-auto`. |

Native mode (the default, or `--native`) does not use these variables. Any set
`FREEBUFF_GATEWAY_*` variable is rejected before listening unless `--external`
is passed; pass `--external` to use them or unset them first. The external
adapter is never built in native mode and an external upstream is never a
fallback. `--external` and `--native` together are rejected.

Synthetic localhost example (fake key and fake model, sandbox only):

```sh
export FREEBUFF_GATEWAY_UPSTREAM_URL="http://127.0.0.1:9000/v1"
export FREEBUFF_GATEWAY_UPSTREAM_KEY="synthetic-test-key"
export FREEBUFF_GATEWAY_MODEL="synthetic-test-model"
freebuff-auth serve --external
```

The examples never use a real credential. A synthetic localhost upstream needs
no real account and is the supported validation path for the external adapter.
The examples below use synthetic data. See the live test result above.

### Local keyless independence

Keyless (the default; `--keyless` is kept as an alias) only removes local
client authentication on the loopback listener. It creates no local key file,
reads no key file, and accepts requests without an `Authorization` header.
`--keyed` opts in to a local API key. Keyless does not provide an upstream
credential, does not relax the
external adapter's required `FREEBUFF_GATEWAY_*` variables, and with the native
provider it still requires the same session preconditions (reuse first, else one
locally confirmed admission attempt). It must not be exposed beyond loopback. A
nonsecret dummy key sent by a client (for example `not-needed`) is never
forwarded upstream; it is only a local placeholder for clients that require a
key field.

### Endpoints

- `GET /health` returns `200` without touching upstream.
- `GET /v1/models` lists public aliases such as `freebuff-auto`, the open model
  IDs from the native catalog or the configured upstream model; never account
  identity. In native mode, listing is read-only and spends nothing.
- `POST /v1/chat/completions` accepts OpenAI Chat Completions JSON. `stream:
  true` returns SSE frames and ends with `[DONE]`.

### `include_usage`, diagnostics and tools

- **`stream_options.include_usage`:** the gateway accepts only `include_usage`
  in `stream_options`. `include_usage: true` requires `stream: true` and is
  passed through in the request body. If the upstream sends a usage chunk, the
  gateway forwards that chunk verbatim in the SSE stream; it never invents a
  usage chunk when the upstream omits one. `include_usage: false` is accepted
  with streaming, and non-streaming requests reject `include_usage: true`.
  Unknown `stream_options` fields return `400 invalid_request`.
- **Diagnostics:** diagnostics are off unless
  `FREEBUFF_GATEWAY_DIAGNOSTICS=1` is set. With it enabled, the gateway writes
  one allowlisted JSON line per request to stderr containing request ID, phase,
  status, latency in milliseconds, and optional public model and sanitized error
  code. It never logs prompts, responses, tool arguments, request headers, raw
  upstream errors, credentials, profile paths or raw request paths.
- **No real tools:** tool calls are not supported in this phase. Non-empty
  `tools`, `tool_choice`, `functions`, `function_call`, `parallel_tool_calls`,
  `role: "tool"`, `tool_calls` and `tool_call_id` are rejected before upstream
  with `400 unsupported_feature`. An empty `tools: []` or `tools: null` is
  accepted as "no tools". The OpenAI Responses API and Anthropic Messages API
  are also unsupported until P6/P7. OpenCode checks below use
  `tool_call: false` for this reason.

### Keyed request

A key is only required when `--keyed` is passed (keyless is the default).

```sh
curl -N http://127.0.0.1:8877/v1/chat/completions \
  -H "Authorization: Bearer $FREEBUFF_GATEWAY_KEY" \
  -H "Content-Type: application/json" \
  -d '{"model":"freebuff-auto","stream":true,"messages":[{"role":"user","content":"hi"}]}'
```

### Read-only monitor (R3)

`freebuff-auth serve monitor` reads snapshots from an already-running gateway
through an owner-only local IPC endpoint:

- Unix: a `0600` socket inside a `0700` directory created under the temp
  directory (`os.TempDir()`, honoring `TMPDIR` and the sandbox boundary) with a
  per-user and per-auth-home name (`fbg-<uid>-<hash>/m.sock`), so the socket
  path stays short; paths over the Unix socket length limit are rejected. The
  client checks directory and socket owner permissions before dialing and
  verifies peer UID after connecting.
- Windows: a named pipe whose DACL allows only the current user, created with
  `PIPE_REJECT_REMOTE_CLIENTS`.

The monitor is read-only. It never polls upstream, never activates or admits a
session, or spends balance. Access is owner-only even in keyless mode. The snapshot
contains no tokens, credentials or request/response payloads.

```sh
freebuff-auth serve monitor --once      # one snapshot, then exit
freebuff-auth serve monitor --json      # implies --once; one stable-key JSON object
freebuff-auth serve monitor             # live dashboard; Ctrl+C exits only the monitor
```

- `--once` and live mode show the gateway snapshot, including per-alias status
  fields defined by the scheduler contract (opaque alias, model, `pending_model`
  when an explicit choice awaits a matching session, `session_remaining` or
  `unknown`, cache TTL, spendable balance estimate,
  daily reset, token expiry, freshness/reason, queue depth, active requests,
  errors and latency).
- `--json` emits one JSON object with stable (sorted) keys.
- Ctrl+C closes only the viewer. The gateway keeps running and a later snapshot
  still succeeds.
- If the gateway is unavailable or the snapshot cannot be read, the command
  exits non-zero with a clear reason and prints no fabricated state.
- If the IPC directory, socket or pipe permissions are not owner-only, the
  server fails closed instead of exposing status.

## R10 client compatibility

The following **10 local synthetic checks passed** with an independent
verification against a local synthetic upstream (synthetic data, no live
inference, no real accounts or credentials):

| # | Client | Auth mode | Check | Result |
|---|---|---|---|---|
| 1 | curl | keyed | JSON (non-streaming) | pass |
| 2 | curl | keyed | SSE (streaming) | pass |
| 3 | curl | keyless | JSON (non-streaming) | pass |
| 4 | curl | keyless | SSE (streaming) | pass |
| 5 | OpenAI Python SDK 3.71.0 | keyed | JSON (non-streaming) | pass |
| 6 | OpenAI Python SDK 3.71.0 | keyed | SSE (streaming) | pass |
| 7 | OpenAI Python SDK 3.71.0 | keyless | JSON (non-streaming) | pass |
| 8 | OpenAI Python SDK 3.71.0 | keyless | SSE (streaming) | pass |
| 9 | OpenCode v2.5.1 (`@ai-sdk/openai-compatible`, `tool_call: false`) | keyed | text stream | pass |
| 10 | OpenCode v2.5.1 (`@ai-sdk/openai-compatible`, `tool_call: false`) | keyless (nonsecret dummy client key) | text stream | pass |

Additional monitor checks passed: `serve monitor --json` exited `0` and emitted
one stable-key JSON object, and the SIGINT exit check returned `0`.

These results cover the local synthetic endpoint only. **No live inference was
tested.** The local synthetic results do not claim live Freebuff compatibility,
tool support, the Responses API or Anthropic Messages compatibility.

### Matrix of recorded local synthetic results

| Client | Version | Base URL | Auth modes | JSON | SSE / text stream | Notes |
|---|---|---|---|---|---|---|
| curl | version not recorded | `http://127.0.0.1:8317/v1` | keyed, keyless | pass | pass (SSE) | local synthetic upstream only |
| OpenAI Python SDK | 3.71.0 | `http://127.0.0.1:8317/v1` | keyed, keyless | pass | pass (SSE) | nonsecret dummy client key only in keyless mode; tools/Responses not tested |
| OpenCode | v2.5.1 | `http://127.0.0.1:8317/v1` | keyed, keyless | not tested | pass (text stream) | `@ai-sdk/openai-compatible`; model `tool_call: false`; nonsecret dummy client key in keyless mode |

The 401, 429, interruption and live upstream scenarios are not part of the 10
local synthetic checks above; their unit/sandbox coverage is in the test suite,
and no live Freebuff result is claimed.

### curl

```sh
# Non-streaming JSON
curl -sS http://127.0.0.1:8877/v1/chat/completions \
  -H "Content-Type: application/json" \
  -d '{"model":"freebuff-auto","messages":[{"role":"user","content":"hi"}]}'

# Streaming SSE
curl -N http://127.0.0.1:8877/v1/chat/completions \
  -H "Content-Type: application/json" \
  -d '{"model":"freebuff-auto","stream":true,"messages":[{"role":"user","content":"hi"}]}'
```

These use the keyless default. With `--keyed`, add
`-H "Authorization: Bearer $FREEBUFF_GATEWAY_KEY"`.

### OpenAI SDK (Python, example)

Verified locally with OpenAI Python 3.71.0 in keyed and keyless modes for JSON
and SSE. In keyed mode set the SDK key to the local gateway key. In keyless mode
use a nonsecret dummy value (for example `not-needed`); the gateway does not
forward it upstream.

```python
from openai import OpenAI

client = OpenAI(
    base_url="http://127.0.0.1:8877/v1",
    api_key="not-needed",  # keyless mode only; use the local gateway key in keyed mode
)
resp = client.chat.completions.create(
    model="freebuff-auto",
    messages=[{"role": "user", "content": "hi"}],
)
print(resp.choices[0].message.content)
```

### OpenCode (example)

Verified locally with OpenCode v2.5.1 for text streaming in keyed and keyless
modes, using `@ai-sdk/openai-compatible`, model `tool_call: false`, and a
nonsecret dummy client key in keyless mode. Use the local gateway key in keyed
mode.

```json
{
  "provider": {
    "freebuff-gateway": {
      "npm": "@ai-sdk/openai-compatible",
      "name": "Freebuff Gateway",
      "options": {
        "baseURL": "http://127.0.0.1:8877/v1",
        "apiKey": "not-needed"
      },
      "models": {
        "freebuff-auto": { "name": "freebuff-auto", "tool_call": false }
      }
    }
  }
}
```

## Operational limits

- **Serialized external slot:** the external upstream slot is serialized. The
  gateway sends one in-flight upstream request at a time against the
  configured external adapter; other requests wait for that slot. The
  read-only monitor reports queue depth and active requests.
- **No automatic retries:** the gateway does not retry a failed upstream
  request by itself. A client retries on its own if it wants to. A partially
  emitted stream is never replayed.
- **Truncated or error SSE fails sanitized:** if the upstream stream is
  truncated or returns an error, the stream fails without looping or retrying.
  The failure is sanitized, so raw upstream errors, payloads and credentials
  are not sent to the client or logged.
- **CLI scheduler is sandbox-only:** the CLI scheduler is validated only in the
  sandbox. When an upstream claim or quarantine state is uncertain, the owner
  must reconcile it; the gateway and CLI do not delete quarantined state or
  accounts blindly.
- **Native mode is experimental and enabled by default.** It reuses an
  existing authorized active idle session first, and with none it makes at most
  one admission attempt after a fresh balance read on the exclusive pinned
  account with local interactive operator confirmation of the Freebucks spend
  on the serve terminal (headless never approves; no forced takeover; the
  provider may refuse). It serves `freebuff-auto` plus the open catalog model
  IDs, fails closed, and makes no claim of live Freebuff inference. Whether the
  server supports third-party clients is unknown.

## Known limits

- **P0 blocker:** no general native Freebuff transport and no Codebuff SDK
  fallback. The Freebuff CLI has no `--print` mode, and the Codebuff SDK
  documents its own API key. The experimental native default reuses an
  existing authorized active idle session first and, with none, makes at most
  one admission attempt after a fresh balance read on the exclusive pinned
  account with local interactive operator confirmation of the Freebucks spend on
  the serve terminal. It serves `freebuff-auto` plus open catalog model IDs, and
  returned HTTP 410 during live inference.
- **No live inference tested:** the verification above used a local synthetic
  upstream only. No real Freebuff accounts or credentials were used.
- **Terms of Service:** no bypass of Freebuff terms, quotas, account limits or
  free-access restrictions is permitted. Do not use CLI credentials against
  Freebuff endpoints through this gateway or any wrapper.
- Tool calls are not supported; tool requests are rejected with
  `unsupported_feature`. The OpenAI Responses API is **not supported** until P6
  and the Anthropic Messages API is **not supported** until P7.
- Keyed mode returns `401` locally for missing or wrong keys. Upstream rate
  limits return `429` and preserve a valid upstream `Retry-After`; unavailable
  or unverifiable upstream state returns `503` without a fabricated
  `Retry-After`. There are no automatic retries and a partially emitted stream
  is never replayed.
- Diagnostics are off by default and enabled only with
  `FREEBUFF_GATEWAY_DIAGNOSTICS=1`; they contain only allowlisted metadata, not
  payloads or credentials.
