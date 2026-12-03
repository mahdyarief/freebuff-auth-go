---
title: "Each run profile needs its own device-key.json; run -a generates one when missing"
author: Mahdy
date: 2026-11-29
branch: main
cost: { minutes: 0, tokens: 0 }
id: l-run-device-key
scope: repo
status: active
src: agent
touches:
  - internal/registry/device.go
  - internal/registry/device_test.go
  - internal/cli/cmd_run.go
  - internal/testutil/fakefreebuff/fake.go
  - e2e/e2e_test.go
---

## Decided
- The device key must be written in Freebuff's own format: raw 32-byte Ed25519 public key and 48-byte PKCS#8 DER private key, both unpadded base64url. Freebuff keeps and registers that shape; any other shape is silently discarded and replaced on first run, which re-pools accounts. Commit 99c4b6a did this; b763145 reverted it on the false premise that Freebuff discards the file, so 99c4b6a was re-applied.
- `login` and `import` mint the key at registration time, not just `run`, so an account never starts keyless and lets Freebuff create its own.
- `analytics-id.json` is part of the device identity and must never be copied between an account profile and the live dir (it was, in both `SyncAccountToLive` and `SaveLiveToAccount`).
- `run -a <profile>` guarantees a unique device per account: `registry.Manager.EnsureDeviceKey` generates a fresh Ed25519 `device-key.json` in the profile when it is missing and keeps any existing key. Never overwrites.
- The active account (switch --sync, the one whose token matches live) adopts the live profile's key first via `AdoptLiveDeviceKey` so switching does not mint a new device every run. Still copies, never writes the live key.
- We never generate a key for the live folder; a generated key there would pair with the live account's existing server registration.

## Tried and ruled out
- Deriving the device id from fingerprintId: real profiles have fingerprintId absent/null in device-key.json and registrations == {}. So portability keys off the unique public key file, nothing else.

## Watch out
- Existing non-active profiles keep their old inherited device key. To rotate one, delete its `profiles/<key>/device-key.json`; next `run -a` generates a new device (server treats it as a new device, re-registers on demand).
- Fake Freebuff reports `device_key` so e2e asserts two `run -a` accounts present distinct keys.

In the code: internal/registry/device.go, internal/cli/cmd_run.go (run path).
