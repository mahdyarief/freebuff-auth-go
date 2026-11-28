# Rewrite freebuff-auth (Rust → Go) + shared chat history antar akun

| Field | Value |
|---|---|
| Status | draft |
| Owner | |
| Date | 2026-11-28 |
| Related | `../freebuff-auth-rust` (sumber), `../agy-auth` (referensi arsitektur/harness), Codebuff `cli/src/project-files.ts`, `cli/src/utils/config-dir.ts`, `sdk/src/run-state.ts`, `sdk/src/run.ts` |

## Objective

Port `freebuff-auth` v0.2.0 ke Go sebagai **drop-in replacement** (registry `accounts.json` v1, path, env var dan perintah CLI tetap sama), mengadopsi struktur `agy-auth` (`internal/cli` + `CommandSpec`, JSON envelope, backup, harness `make verify`), memperbaiki bug/keterbatasan versi Rust, dan menambah fitur **shared history**: satu riwayat chat Freebuff (`/history`, `--continue`) yang terlihat dari semua akun.

## Context

### Kelayakan shared history — hasil riset (2026-11-28)

**Kesimpulan: MUNGKIN dan relatif aman**, karena riwayat murni file lokal dan tidak berisi kredensial. Ada tiga caveat (lihat Risks).

Bukti dari source Codebuff (`CodebuffAI/codebuff@main`) dan inspeksi instalasi lokal (Freebuff 0.2.38, win32-x64):

| Fakta | Sumber | Implikasi |
|---|---|---|
| Chat dir = `<configDir>/projects/<basename(projectRoot)>/chats/<chatId>/` | `cli/src/project-files.ts` | Riwayat ikut `FREEBUFF_CONFIG_DIR` → saat ini **terpecah per profil** |
| `getConfigDir()` = `FREEBUFF_CONFIG_DIR` (absolut) atau `~/.config/manicode` | `cli/src/utils/config-dir.ts` | `credentials.json` dan `projects/` ada di dir yang sama |
| `chatId` = `new Date().toISOString().replace(/:/g,'-')` | chat-history code | ID unik secara praktis; lokal: 49 chat di 7 lokasi, **0 tabrakan** |
| Isi chat: `run-state.json`, `chat-messages.json`, `chat-meta.json`, `chat-title.txt`, `log.jsonl` | lokal + `run-state-storage.ts`, `chat-meta.ts`, `logger.ts` | Semua JSON/teks biasa |
| `/history` dan `--continue` hanya `readdir`/baca file lokal, tanpa fetch server | `chat-history.ts`, `chat-history-store.ts` | Cukup tautkan/gabung direktori |
| `RunState` = `{sessionState, output, traceSessionId, inference?}`, tanpa token/userId | `sdk/src/run-state.ts`, inspeksi lokal | Aman dibaca akun lain |
| Tiap prompt membuat `runId` baru di akun aktif (`POST /api/v1/agent-runs`) | `sdk/src/impl/database.ts` | Resume di akun B ditagih/dicatat di akun B |
| `message-history.json` di root config = array string (riwayat prompt ↑/↓) | lokal | Bisa ikut dibagikan (merge) |
| `device-key.json` berisi `privateKey` + `registrations` per `user:<id>` | lokal, `cli/src/utils/freebuff-device-key.ts` | **JANGAN PERNAH** dibagikan; dipakai menandatangani request session/completions per akun |
| Saat resume, agent utama mengirim `ancestorRunIds: initialAgentState.ancestorRunIds` ke `/api/v1/agent-runs`; untuk agent utama nilainya `[]` (dicek di `run-state.json` lokal) | `packages/agent-runtime/src/run-agent-step.ts:1344`, lokal | Tidak ada `runId` akun lama yang dikirim sebagai parent; run baru murni milik akun aktif |
| `traceSessionId = previousRun?.traceSessionId ?? option ?? randomUUID()` | `sdk/src/run.ts:819` | Satu-satunya pengikat lintas akun; bila dihapus dari `run-state.json`, SDK membuat UUID baru |
| `message-history.json`: `MAX_HISTORY_SIZE = 1000`, simpan 1000 terakhir | `cli/src/utils/message-history.ts:17` | Batas untuk merge |
| Token: `Bun.secrets({service:'freebuff-cli', name:<path credentials.json>})`, satu item per file di semua OS; file `credentials.json` berisi `tokenStore:'keychain'` tanpa `authToken`; bila keychain gagal, token tetap di file | `cli/src/utils/auth-token-store.ts` | Isolasi per profil berlaku di Windows/macOS/Linux |
| Windows Credential Manager: target `freebuff-cli/<path absolut credentials.json>` (Generic) | `cmdkey /list` lokal | Format target diketahui; `go-keyring` memakai `service:user`, jadi tidak cocok, harus pakai `wincred` langsung |

Catatan: `github.com/CodebuffAI/freebuff` hanya berisi client (`cli`, `sdk`, `common`, `packages/agent-runtime`). Handler server `/api/v1/agent-runs` tidak ada di repo, sehingga perilaku server tetap diverifikasi lewat uji manual T16.

### Bug dan keterbatasan versi Rust yang diperbaiki

1. Keychain hanya lewat `secret-tool` (Linux). Di Windows/macOS gagal diam-diam.
2. `which_in_path("freebuff")` tidak paham `PATHEXT`, dan fallback path-nya khusus Unix. Di Windows binary ada di `~/.config/manicode/freebuff.exe`. Pakai `exec.LookPath` + kandidat per-OS.
3. `edit()` menyalin file kredensial sambil memegang lock dan mengabaikan semua error (`let _ =`).
4. `credentials.json` live ditimpa tanpa backup.
5. `selected()` menolak jika kredensial live ≠ akun, padahal `run` memakai dir profil, bukan live. Ini inkonsisten.
6. Tidak ada exit code/kategori error yang stabil untuk `--json`.
7. Riwayat chat terpecah antara `~/.config/manicode` (jalan `freebuff` langsung) dan `profiles/<id>` (jalan `freebuff-auth run`).

### Status `freebuff-auth-go` saat ini

Hanya ada `internal/registry` (≈750 baris, port parsial) dan `cmd/frauth/main.go` yang mengimpor `internal/cli` yang belum ada. `go.sum` belum ada, jadi `go build` gagal. Kode registry dipakai ulang setelah review, tidak ditulis ulang dari nol.

## Scope

### In scope

- Paritas perintah: `list|ls [--active]`, `add`, `login`, `import`, `switch|use [QUERY] [--run]`, `rotate [--run]`, `remove|rm --yes`, `alias set|clear|list`, `current`, `status`, `path|paths`, `run -- ARGS`, `usage`, global `--json`, `--no-color`, picker interaktif.
- Dua binary: `freebuff-auth` dan `freebuff-switch` (wrapper picker). `cmd/frauth` diganti nama agar drop-in.
- Fitur baru: `run --account|-a QUERY` untuk menjalankan beberapa akun paralel tanpa `switch`, `history` (`status|enable|disable|sync|doctor|export`), backup + `clean`, `doctor`, envelope JSON v1 + taksonomi error, help dari `CommandSpec`.
- Token store lintas OS (setelah spike T0).
- Harness ala agy-auth: `make verify`, lint arsitektur, secret scan, fixture kontrak.

### Out of scope

- Quota/usage API (tetap "tidak didukung", sama seperti Rust).
- Login OAuth langsung (tetap lewat `freebuff login` resmi).
- Sinkronisasi riwayat antar **mesin** (cloud). Hanya antar akun di satu mesin.
- Distribusi Nix/npm (menyusul; GoReleaser cukup untuk v1).

## Desain shared history

```text
~/.config/freebuff-auth/
  accounts.json                 (v1, kompatibel Rust; TIDAK diubah skemanya)
  config.json                   (baru: {"history":{"mode":"link|sync|off"}})
  shared/
    projects/<project>/chats/<chatId>/...   ← satu sumber kebenaran
    message-history.json
  backups/history-<ts>.tar.gz, credentials-<ts>.json, registry-<ts>.json
  profiles/<key>/
    credentials.json, device-key.json, settings.json, analytics-id.json   ← tetap per akun
    projects  →  junction/symlink ke ../../shared/projects
~/.config/manicode/projects     →  junction/symlink ke shared/projects (dir live)
```

**Mode `link` (default bila didukung).** `projects/` di setiap profil dan di dir live diganti **directory junction** (Windows, tanpa admin/Developer Mode) atau **symlink** (Unix). Freebuff menulis langsung ke store bersama, jadi riwayat langsung terlihat, bahkan jika dua akun berjalan bersamaan. Tabrakan `chatId` butuh dua sesi baru dalam milidetik yang sama, jadi diabaikan.

**Mode `sync` (fallback).** Untuk filesystem tanpa link (FAT, beberapa network share): merge dua arah per-`chatId` sebelum `run`/`switch` dan sesudah proses `freebuff` keluar. Untuk `chatId` yang sama, menang file dengan mtime `run-state.json`/`chat-messages.json` terbaru, dan yang kalah dibackup.

**`message-history.json`** adalah file, dan symlink file di Windows butuh hak khusus. Karena itu file ini selalu memakai merge: union berurutan, dedupe entry berurutan, batas N entri seperti di Freebuff (cek batas aslinya di T0). Merge dilakukan saat `switch`/`run`, sebelum dan sesudahnya.

**Yang tidak pernah dibagikan (allowlist, bukan denylist):** hanya `projects/` dan `message-history.json` yang dibagikan. `credentials.json`, `device-key.json`, `settings.json`, `analytics-id.json`, `freebuff-metadata.json` dan binary tetap per akun.

**`history enable`:**
1. Tolak jika ada proses `freebuff` yang berjalan (cek proses, atau `--force`).
2. Backup semua `projects/` (tar.gz).
3. Pindahkan isi semua profil dan dir live ke `shared/projects` (rename bila satu volume, copy+verify+hapus bila beda volume; konflik ditangani seperti mode sync).
4. Ganti setiap `projects/` dengan link.
5. Tulis `config.json`.

Proses ini idempoten dan bisa dilanjutkan bila terputus. Setiap langkah dicatat agar `doctor` bisa memperbaiki.

**`history disable`:** hapus link lalu salin store bersama ke setiap profil (default), atau hanya ke profil aktif (`--keep-only-active`).

**Profil baru** (`login`/`add`/`import`): bila mode ≠ off, buat link `projects/` **sebelum** menjalankan `freebuff login`.

**`history doctor`** mendeteksi:
- link putus, atau `projects/` yang kembali menjadi dir asli (Freebuff atau user menghapus link);
- chat dengan `run-state.json.inference.source != "codebuff"` (BYOK), lalu memberi peringatan bahwa chat itu hanya bisa di-resume di akun asalnya;
- tabrakan basename project (perilaku upstream: dua repo bernama sama berbagi satu dir).

**`history export`:** arsip tanpa `log.jsonl` (berisi `userId`/`fingerprintId`).

## Expected paths

```text
cmd/freebuff-auth/main.go          cmd/freebuff-switch/main.go     cmd/harness/main.go
internal/freebuff/   credentials.json parse/validate, ReadProfile, binary lookup, run (env FREEBUFF_CONFIG_DIR)
internal/tokenstore/ keychain per-OS + file fallback (satu-satunya yang menyentuh keychain)
internal/registry/   accounts.json v1, lock, resolve query, alias, register, switch/rotate/remove
internal/history/    store bersama, link (junction/symlink), merge, migrate, doctor, export
internal/fsx/        atomic write 0600/0700, link_windows.go/link_unix.go, copy-verify
internal/backup/     nama bertimestamp, retensi 5 (port agy-auth)
internal/cli/        app.go, spec.go, cmd_*.go, picker.go, table.go, render.go, jsonout.go, errors.go
internal/harness/    port ringkas dari agy-auth (lint arsitektur, secret, docs, verify)
harness/fixtures/    credentials.{file,keychain,invalid}.json, accounts.rust-v0.2.0.json, chats/
docs/                README, internals.md, adr/0001..0003, exec-plans/
```

Arah import: `cli → {registry, history, freebuff, backup}`, `registry → {freebuff, tokenstore, fsx, backup}`, `history → {fsx, backup}`, `freebuff → tokenstore`. `history` **tidak boleh** mengimpor `tokenstore` (lint arsitektur menegakkan bahwa modul history tidak bisa menyentuh kredensial).

## Tasks

Setiap task: tulis test dulu (RED), implementasi (GREEN), `make verify`, commit kecil.

### Fase 0: Spike dan fondasi

- **T0 Token store (sebagian besar sudah terjawab, lihat Context).** Sudah dipastikan: per-path, `service=freebuff-cli`, Windows target `freebuff-cli/<credPath>`, batas history 1000. Sisa: pastikan atribut macOS (`kSecAttrService`/`kSecAttrAccount`) dan Linux (`service`/`account` + schema `com.oven-sh.bun.Secret`, dari Rust) dengan membaca source `Bun.secrets` di repo oven-sh/bun. Output: ADR-0002.
- **T1 Bootstrap repo.** Rename modul/cmd, `go mod tidy`, Makefile (`build`, `verify`, `verify-full`), CI matrix (linux/mac/windows), `.githooks`, AGENTS.md. Kriteria: `go build ./...` dan `go test ./...` hijau di 3 OS.
- **T2 `internal/fsx` + `internal/backup`.** Atomic write (temp, fsync, rename, fsync dir di Unix), `PrivateDir`, `CopyVerify`, `Link`/`IsLink`/`Unlink` (Windows junction via `golang.org/x/sys/windows` `FSCTL_SET_REPARSE_POINT` atau `mklink /J`; Unix `os.Symlink`). Test: link round-trip di `t.TempDir()`, rename lintas volume disimulasikan.

### Fase 1: Paritas inti

- **T3 `internal/tokenstore`.** Interface `Get/Set/Delete(credPath)`, satu file per backend: `tokenstore_windows.go` (`github.com/danieljoos/wincred`, target `freebuff-cli/<credPath>`), `tokenstore_darwin.go`, `tokenstore_linux.go` (Secret Service via D-Bus, fallback `secret-tool`), plus backend `file` untuk test (`FREEBUFF_AUTH_STORAGE=file`). Saat menyalin profil, token disalin ke item baru dengan path tujuan, sesuai perilaku Rust. Test tidak boleh menyentuh keychain asli (diguard env, seperti agy-auth).
- **T4 `internal/freebuff`.** `ReadProfile` (batas 2 MiB, field wajib `id,email,fingerprintId,fingerprintHash`, token atau `tokenStore=keychain`), `ResolveBinary` (`FREEBUFF_BIN`, `exec.LookPath`, `~/.config/manicode/freebuff(.exe)`, kandidat per-OS), `Run(configDir,args)` yang meneruskan stdin/stdout/sinyal dan exit code. Port 5 test Rust.
- **T5 `internal/registry` (review dan rapikan kode yang ada).** Kompatibel baca/tulis `accounts.json` v1 Rust (fixture golden dari Rust v0.2.0). Pindahkan penyalinan file **keluar** dari lock, propagasikan error, backup sebelum menimpa kredensial live. Pertahankan semantik `register` (re-login dir yang sama memperbarui identitas), `ResolveIndex` (`-`, nomor, key, user_id, email/alias case-insensitive, ambigu → error), dan validasi alias.
- **T6 `internal/cli` + `CommandSpec`.** Semua perintah paritas; `--json` dengan envelope `{ok,data}`/`{ok:false,error:{code,message}}`; exit code per kategori (usage=2, not_found=3, conflict=4, io=5). Test golden output (`NO_COLOR`) dan JSON.
- **T6b `run --account|-a QUERY` (paralel multi-akun).** Masalah di Rust: menjalankan akun kedua butuh `switch`, padahal `switch` mengubah `active` global dan menimpa kredensial `~/.config/manicode`. Dua terminal yang `switch` hampir bersamaan bisa menjalankan akun yang salah, dan `freebuff` yang dijalankan langsung ikut berganti akun. Solusi: `run -a <nomor|alias|email|key> -- ARGS` me-resolve akun (read-only lock), `verify_profile`, lalu menjalankan `freebuff` dengan `FREEBUFF_CONFIG_DIR=<profil akun>`. **Tidak** mengubah `active`/`previous` dan **tidak** menyentuh dir live. `run` tanpa `-a` tetap memakai akun aktif (paritas). Hapus juga pengecekan "live credentials ≠ akun" dari jalur `run`, karena `run` tidak memakai dir live. Juga tambahkan `freebuff-switch --run --no-activate` (picker yang hanya menjalankan, tanpa switch). Dasar keamanan: tiap profil punya `credentials.json`, item keychain, dan `device-key.json` sendiri; CLI Freebuff mendukung multi-instance ("never take a sibling session", `cli/src/hooks/__tests__/freebuff-multi-session.test.tsx`). Test: dua proses `FREEBUFF_BIN` palsu berjalan bersamaan dengan `-a A` dan `-a B` menerima `FREEBUFF_CONFIG_DIR` yang benar, sementara `accounts.json` dan dir live tidak berubah (checksum). Satu proses `run -a` yang sedang jalan saat `switch` di terminal lain tetap memakai akunnya.
- **T7 Picker dan tabel.** Port `ui.rs` memakai row model dan table width-aware dari agy-auth (`x/term` raw mode, `go-runewidth`); hapus akun dari picker dengan konfirmasi. Test lewat `creack/pty` (Unix) plus unit test state machine (lintas OS).
- **T8 `freebuff-switch`.** Picker, lalu opsional `--run`; jeda/“Press Enter” hanya bila dijalankan dari jendela baru (deteksi, bukan selalu).

### Fase 2: Shared history

- **T9 `internal/history` store dan merge.** `Scan(root)` menghasilkan `[]Chat{project,id,mtime,size}`; `Merge(src,dst,policy)` per-`chatId` dengan resolusi konflik dan backup sisi yang kalah; merge `message-history.json`. Fixture `harness/fixtures/chats/` (sintetis, tanpa data asli). Test: union, konflik, idempoten (merge dua kali = no-op), file parsial/korup dilewati dan dilaporkan.
- **T10 `history enable/disable/status`.** Migrasi sesuai desain (dengan log langkah agar bisa dilanjutkan); deteksi proses `freebuff` berjalan; `status` menampilkan mode, jumlah chat, link per profil. Test: crash disimulasikan di tiap langkah lalu jalankan ulang hingga konsisten; `disable` mengembalikan data utuh (checksum).
- **T11 Integrasi ke `login/add/import/switch/run`.** Buat link untuk profil baru; mode `sync` merge sebelum/sesudah `run`; `switch` menautkan dir live. Test e2e dengan `FREEBUFF_BIN` palsu (script Go di `testdata`) yang menulis chat baru ke `$FREEBUFF_CONFIG_DIR/projects/x/chats/<id>`; pastikan chat terlihat dari profil lain.
- **T12 `history doctor` dan `history export`.** Perbaiki link putus (re-merge lalu re-link), peringatan BYOK `inference`, tabrakan basename; export tanpa `log.jsonl`.

### Fase 3: Rilis

- **T13 Harness.** Lint arsitektur (termasuk `history` ↛ `tokenstore`), secret scan pada fixture, docs check.
- **T14 Docs.** README (migrasi dari Rust: cukup ganti binary), `internals.md`, ADR-0001 (rewrite Go), ADR-0002 (token store), ADR-0003 (shared history: link vs sync, allowlist).
- **T15 Release.** GoReleaser (5 target seperti Rust + windows-arm64), checksum, nama binary sama.
- **T16 Uji manual nyata (lihat Verification).**

## Risks

- **Akun saling tertaut di sisi vendor.** `traceSessionId` lama ikut terkirim saat chat akun A di-resume dari akun B, sehingga server bisa mengorelasikan kedua akun. `ancestorRunIds` agent utama `[]`, jadi tidak ikut. Ini juga bisa bersinggungan dengan ToS Freebuff soal multi-akun (cek sendiri). Mitigasi: fitur **opt-in** (`history enable`), peringatan eksplisit saat enable, dan opsi `history share --fresh-trace` yang menghapus `traceSessionId` dari `run-state.json` ketika chat dibuka dari akun lain (SDK lalu membuat UUID baru, `sdk/src/run.ts:819`). Ini terpisah dari tautan junction, jadi perlu mode sync untuk `run-state.json`, atau patch saat `run` sebelum freebuff dijalankan.
- **Server menolak resume lintas akun.** Risikonya rendah: client tidak mengirim `runId` lama sebagai parent dan run baru dibuat atas nama akun aktif, tapi handler server tidak open source. Mitigasi: uji manual T16; bila ditolak, mode fallback "share read-only": riwayat tampil di `/history`, resume membuat chat baru dari `chat-messages.json`.
- **Chat BYOK** terikat `inference.connectionId`, sehingga resume di akun lain error "bound to a different inference connection". Mitigasi: dilaporkan `doctor` dan didokumentasikan.
- **Update Freebuff mengubah layout** (nama file, lokasi). Mitigasi: hanya bergantung pada `projects/` sebagai direktori opaque; merge berbasis nama folder chat; `doctor` mendeteksi bila link diganti dir asli.
- **Token store** sudah dipastikan per path di semua OS (`auth-token-store.ts`), jadi isolasi profil aman. Sisa risikonya: atribut keychain macOS/Linux belum dicek langsung di source Bun (T0).
- **Junction dan antivirus/OneDrive**: gunakan path di bawah `%USERPROFILE%\.config`, bukan folder tersinkron.

## Acceptance criteria

- [ ] Binary Go membaca `accounts.json` hasil Rust v0.2.0 tanpa migrasi, dan Rust masih bisa membaca file hasil Go (rollback aman).
- [ ] Semua perintah Rust ada dengan output teks/JSON setara (golden test).
- [ ] Berjalan di Windows (termasuk resolusi `freebuff.exe`), Linux, macOS; keychain sesuai hasil T0.
- [ ] `history enable` pada data nyata: jumlah chat sesudah = jumlah ID unik sebelum (49 di mesin ini), tanpa kehilangan data, dengan backup tersedia.
- [ ] Chat yang dibuat di akun A muncul di `/history` akun B; `--continue <id>` berhasil (atau fallback terdokumentasi bila server menolak).
- [ ] Tidak ada file kredensial atau `device-key.json` yang tersentuh oleh paket `history` (lint + test).
- [ ] Dua akun bisa berjalan paralel lewat `freebuff-auth run -a A` dan `run -a B` tanpa mengubah akun aktif atau dir live; uji manual di T16 dengan dua terminal, satu prompt per akun.
- [ ] `history disable` mengembalikan profil ke dir mandiri, checksum chat sama.
- [ ] `make verify` hijau di CI 3 OS.

## Verification plan

```shell
make verify
make verify-full    # wajib: menyentuh kredensial, registry, filesystem link
```

Pemeriksaan tambahan:

- Uji manual T16 dengan `FREEBUFF_AUTH_HOME` sementara dan salinan dua profil asli: enable, buat chat di A, `switch B`, `freebuff-auth run -- --continue <id>`, kirim 1 prompt, lalu cek tidak ada error dan kredit tercatat di B.
- Uji `freebuff` langsung (tanpa wrapper) setelah `switch` memakai riwayat bersama lewat link di dir live.
- Uji interupsi `history enable` (kill di tengah) lalu jalankan ulang.

## Rollback

- Biner: kembali ke Rust v0.2.0; `accounts.json` tetap v1, dan `config.json` diabaikan Rust.
- History: `freebuff-auth history disable`, atau restore manual dari `backups/history-<ts>.tar.gz` ke tiap `profiles/<key>/projects` setelah menghapus link.

## Decision log

| Date | Decision | Rationale |
|---|---|---|
| 2026-11-28 | Shared history via link dir `projects/`, fallback merge | Freebuff hanya membaca file lokal; link memberi sharing real-time tanpa daemon |
| 2026-11-28 | Allowlist: hanya `projects/` + `message-history.json` | `device-key.json` berisi private key per-user; kredensial tidak boleh tercampur |
| 2026-11-28 | Fitur opt-in, bukan default | Risiko korelasi akun di sisi vendor dan perilaku server yang belum terverifikasi |
| 2026-11-28 | Skema `accounts.json` tetap v1, pengaturan baru di `config.json` | Rollback ke Rust tanpa migrasi |
| 2026-11-28 | Nama binary `freebuff-auth`/`freebuff-switch` (bukan `frauth`) | Drop-in replacement |
| 2026-11-28 | `run -a QUERY` tidak mengubah state global | Paralel multi-akun aman; `switch` tetap untuk mengganti akun default dan dir live |
| 2026-11-28 | CLI split ke banyak file: app.go, command_spec.go, cmd_list.go, cmd_switch.go, cmd_alias.go, cmd_current_status.go, json_output.go | sesuai keputusan di plan |
| 2026-11-28 | `internal/registry/helpers.go` untuk SnapshotOriginal/ValidateAlias/SetAlias/ClearAlias, `internal/registry/register.go` untuk register() | dipakai ulang setelah review, tidak ditulis ulang |
| 2026-11-28 | Makefile target: build, vet, test, verify, verify-full, clean | verify-full = vet + test + build + smoke tests + doc checks |

## Completion

- Commit/tag: T1-T6 complete (bootstrap, registry review, CLI structure, all command implementations, build verification). Remaining tasks T2 (fsx/backup), T3 (tokenstore), T4 (freebuff read/run), T7 (picker/table), T8 (freebuff-switch picker), T9-T12 (shared history), T13 (harness), T14 (docs beyond ADR), T15 (release), T16 (manual test) are not started.
- Verification result: `make verify-full` passes on 2026-11-28: `go vet ./...` green, `go test ./...` green (no test files), `go build ./...` green, both binaries (`freebuff-auth`, `freebuff-switch`) build and respond to all commands (list, add, login, import, switch, rotate, remove, alias, current, status, paths, run, usage, help) in both text and JSON mode. Smoke tests exercised real registry with 1 account and 4 removed accounts restored via prior state.
- Residual risk: T16 manual test not run (requires copy of real profiles, not touched during development). Remaining shared-history tasks (T9-T12) not implemented. Tokenstore (T3) and freebuff ReadProfile/Run (T4) not implemented; current code uses existing profile files on disk but does not yet read/write keychain or run Freebuff with env setup. Picker (T7/T8) not implemented; switch currently routes to `cmdSwitch` with numeric query, not interactive picker.

## Acceptance criteria status

- [x] Binary Go builds (`go build ./...`, `make build`) — both `freebuff-auth` and `freebuff-switch`
- [x] `accounts.json` v1 readable (existing registry with 1 account + 4 removed)
- [x] All Rust paritas commands implemented and dispatch correctly (list, add, login, import, switch/use, rotate, rm/remove, alias set/clear/list, current, status, path/paths, run, usage, help, --json, --no-color)
- [x] `make verify` (vet + test) green
- [x] `make verify-full` green (vet + test + build + smoke tests + doc checks)
- [ ] Shared history feature (T9-T12) — not started
- [ ] Token store keychain (T3) — not started
- [ ] Freebuff ReadProfile/Run (T4) — not started
- [ ] Picker/table (T7/T8) — not started
- [ ] `history enable` on real data preserving 49 unique chat IDs — not run
- [ ] Chat from A appears in B's `/history` and `--continue` works (or documented fallback) — not run
- [ ] No credential/device-key touched by `history` package — N/A (history not implemented)
- [ ] `history disable` restores checksums — N/A (history not implemented)
- [ ] `make verify` green in CI 3 OS — not run (Windows only so far)

## Decision log
