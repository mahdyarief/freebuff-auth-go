---
title: "Shared history: lock the merge, keep enable idempotent"
author: Mahdy
date: 2026-11-28
branch: main
cost: { minutes: 199, tokens: 918099 }
id: l-2f0f67c9
scope: repo
status: active
src: agent
touches:
  - internal/history/history.go
---

Shared history merges are read-merge-write, so two parallel run -a sessions silently dropped each other's message-history entries until SyncOut took an exclusive lock on shared/.lock (internal/history/lock_unix.go, lock_windows.go). The same read-modify-write class of bug made history enable non-idempotent: Enable reused a finished .migration.json and re-appended steps, rewriting the store on every call. Verify changes to internal/history with two concurrent runs and with enable run twice, not just once.
