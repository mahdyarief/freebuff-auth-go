# Exec plan: E2E shared history, fallback saldo, dan sisa celah v1

Status: ◐ sebagian — Fase A–C dan D1 (rilis v0.1.2) selesai; D2 (uji manual M1–M6) menunggu user · Dibuat: 2026-11-28 · Induk: [go-rewrite-and-shared-history](2026-11-28_go-rewrite-and-shared-history.md)

## Tujuan

Menutup celah antara rencana induk dan kode yang dirilis di v0.1.1. Ruang lingkupnya:

1. Membuktikan shared history end-to-end lewat binary asli (J6–J13).
2. Memperbaiki bug yang ditemukan oleh test tersebut.
3. Menambah fallback saldo yang dijanjikan ADR 0005.
4. Merapikan docs yang usang.

Hasilnya dirilis sebagai v0.1.2, bersama fitur kolom HOURS yang sudah ada di working tree.

Di luar ruang lingkup: `profile move` (diputuskan tidak dibuat sama sekali, lihat Decision log), uji manual dengan akun asli M1–M6 (butuh izin user, lihat Fase D), dan mode read-only share. Mode read-only share baru dikerjakan bila M3 gagal.

## Kondisi awal (diverifikasi 2026-11-28)

| Area | Ada | Belum |
|---|---|---|
| `internal/history` | Enable/Disable/Adopt/SyncIn/SyncOut/FreshTraceFor/RecordOwners/Doctor/Export, 12 unit test | — |
| Hook CLI | `historyPreRun`/`historyPostRun` di `cmd_run.go:83,116`; `historyAdoptProfile` di add/login/import | — |
| E2E (`e2e/e2e_test.go`) | J1, J2, J3, J4+J5, J14+J16 | **J6–J13, J15** |
| Fake Freebuff | login, chat baru, `--continue [id]` (mengembalikan traceSessionId yang dibaca), report `<pid>.json` | Report belum mencatat `chat_id` dan `trace_session_id`, sehingga J7 tidak bisa diassert dari luar |
| Saldo | `GET /api/v1/freebuff/session` | Fallback `--source usage` (`POST /api/v1/usage`) untuk 404/405 (ADR 0005 keputusan 1) |
| `doctor` | binary/keychain/saldo | Peringatan chat BYOK (risiko R-c) |
| Docs | README, ADR, RELEASING | `docs/internals/README.md` masih "(planned)"; T15 exec plan induk menyebut `NPM_TOKEN` + 7 paket; checklist acceptance belum dicentang |

**Dugaan bug (harus dibuktikan dulu, jangan langsung diperbaiki).** `history.Enable` (`internal/history/history.go`, loop "Link every profile") selalu memanggil `LinkProjects`, juga ketika `Mode == sync`. Akibatnya mode sync tidak benar-benar sync, dan tidak ada fallback otomatis ke sync bila link gagal (misalnya filesystem tanpa symlink atau junction). Test J11 harus menangkap ini lebih dulu.

**Working tree belum di-commit.** Isinya fitur HOURS dan README npm-first:

- `internal/credits/hours.go` dan `internal/credits/hours_test.go`
- `internal/cli/{views,picker_tui,cmd_credits,cmd_list,list_credits}.go`
- `e2e/e2e_test.go`
- `README.md`

Semua test hijau. Commit ini dulu sebagai commit pertama (Task 0).

## Aturan keras (berlaku untuk semua task)

- Binary dan test **hanya** dijalankan lewat `bash scripts/sandbox.sh …` atau target `make`. Jangan pernah menyentuh `~/.config/freebuff-auth`, `~/.config/manicode`, atau keychain/Credential Manager asli.
- Jangan pernah mencetak, mencatat, atau menulis token, `device-key.json`, atau `credentials.json` ke output.
- `internal/history` dan `internal/credits` tidak boleh mengimpor `registry`/`tokenstore`. Larangan ini dijaga harness.
- TDD: test merah dulu, lalu implementasi, lalu hijau, lalu `make verify`.
- Commit kecil per task. Stage path secara eksplisit; jangan pakai `git add -A` atau `git commit -a`. Akhiri pesan commit dengan `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.
- **Tidak boleh** push, tag, `make release`, atau npm publish tanpa izin eksplisit user.

## Tasks

Status: ☐ belum · ◐ sebagian · ☑ selesai dan terverifikasi.

### Fase A: Persiapan

- ☑ **A0 Commit pekerjaan HOURS** yang sudah ada. (commit `d56f203`)
  - Jalankan `bash scripts/sandbox.sh go test ./...`, lalu commit file-file di atas dengan pesan "Show balances as hours alongside Bucks; npm-first README".
- ☑ **A1 Perluas report fake Freebuff.**
  - Tambah `ChatID string \`json:"chat_id,omitempty"\`` dan `TraceSessionID *string \`json:"trace_session_id,omitempty"\`` ke `fakefreebuff.Report`.
  - Isi `ChatID` untuk chat baru maupun `--continue`. Isi `TraceSessionID` hanya untuk `--continue`, berupa pointer ke string kosong bila field tidak ada.
  - Test unit di `internal/testutil/fakefreebuff`.
  - Selesai: `dispatch` mengembalikan `(code, chatDir, trace)` dan `Main` menulis satu report saja; report mencatat `chat_id` untuk chat baru dan `--continue`, `trace_session_id` hanya untuk `--continue` (pointer ke string kosong bila pre-hook sudah menghapus trace). Test: `TestNewChatCreatesStandardFiles`, `TestContinueByIDPrintsTraceSessionID`, `TestContinueWithFreshTracePrintsEmptyID`, `TestReportRecordsInvocation`, `TestExitCodeOverride`.
- ☑ **A2 Helper e2e untuk history** di file baru `e2e/history_test.go`:
  - `e.chats(dir) []string` mengembalikan id chat di `projects/*/chats/*`.
  - `e.isLink(path) bool` mengenali symlink dan junction. Pakai `fsx` bila sudah ada helper-nya.
  - `hashTree(dir)` menghasilkan checksum per file.
  - `e.runAs(alias, fakeUserID, args...)` menjalankan `run -a` dengan env `FAKE_USER_ID`.
  - `e.reportFor(pid)` atau `e.lastReport()`.
  - Selesai: `e.chats`, `e.isLink` (memakai `fsx.IsLink`), `hashTree`, `e.runAs`, `e.reportFor`, `e.lastReport`, dan helper `exitCode`. Struct `report` di `e2e_test.go` kini memuat `chat_id` dan `trace_session_id`.

### Fase B: E2E shared history (setiap J = satu test, nama `TestJ<n>_…`)

Setiap test memakai `newEnv(t)` dan profil dari `e.addProfile`. Isi awal dibuat dengan menjalankan fake (`run -a X`), bukan dengan menulis file chat sendiri, supaya formatnya sama dengan aslinya.

- ☑ **J6 Enable.**
  - Persiapan: 2 akun, masing-masing punya 2 chat; `message-history.json` total > 1000 entri. Lalu `history enable --yes`.
  - Assert:
    - chat di `shared/projects` = gabungan id;
    - `projects/` di setiap profil dan di dir live adalah link;
    - `backups/history-*` ada;
    - `message-history.json` bersama ≤ 1000 entri;
    - `history status --json` melaporkan mode `link`;
    - menjalankan `enable` kedua kali tidak mengubah apa pun (idempoten).
  - Selesai: `TestJ6_EnableSharedHistory`. **Bug ditemukan dan diperbaiki:** `Enable` memakai ulang catatan `.migration.json` yang sudah `done` sehingga setiap `enable` berikutnya menambahkan step lagi dan menulis ulang store. Sekarang `Enable` keluar lebih awal bila mode sudah sesuai dan semua `projects/` sudah link, dan memulai catatan migrasi baru bila yang lama sudah selesai.
- ☑ **J7 Resume lintas akun.**
  - Langkah: `run -a A` membuat chat X, lalu `run -a B -- --continue X`.
  - Assert:
    - exit 0;
    - report B memuat `chat_id == X` dan `trace_session_id == ""` (fresh trace);
    - `owners.json[X]` adalah key akun B;
    - `run-state.json` milik X di store bersama tidak lagi memuat `traceSessionId` A.
  - Selesai: `TestJ7_ResumeAcrossAccounts` (hijau tanpa perubahan kode).
- ☑ **J8 Paralel + shared.**
  - Langkah: `run -a A` dan `run -a B` dijalankan bersamaan (`FAKE_SLEEP_MS=1500`); masing-masing membuat chat.
  - Assert:
    - kedua chat terlihat dari `profiles/A/projects`, `profiles/B/projects`, dan dir live;
    - `message-history.json` memuat entri kedua sesi;
    - `accounts.json` tidak berubah (pakai `registryHash`).
  - Selesai: `TestJ8_ParallelRunsInSharedMode`. **Bug ditemukan dan diperbaiki:** dua sesi yang selesai bersamaan melakukan read-merge-write pada `shared/message-history.json` tanpa lock, sehingga satu entri hilang (last writer wins). `SyncOut` sekarang memegang lock eksklusif (`internal/history/lock_*.go`, flock/LockFileEx) selama merge itu.
- ☑ **J9 Akun baru mewarisi history.**
  - Langkah: setelah J6, `login --alias c` dijalankan dengan `FAKE_USER_ID` baru.
  - Assert:
    - `profiles/<c>/projects` adalah link;
    - `run -a c -- --continue <chat A>` berhasil, dan trace-nya fresh.
  - Selesai: `TestJ9_NewAccountInheritsHistory` (hijau; catatan: `config_dir` di `accounts.json` tidak selalu bernama sama dengan key, jadi test memakai `config_dir`).
- ☑ **J10 Disable dan rollback.**
  - Langkah: `history disable --yes`.
  - Assert:
    - setiap profil punya direktori `projects/` biasa (bukan link);
    - isinya byte-identik dengan store bersama sebelum disable (pakai `hashTree`);
    - `accounts.json` hanya memuat key v1 (pakai ulang helper dari J1);
    - `history status` melaporkan `off`.
  - Selesai: `TestJ10_DisableRollsBack` (hijau tanpa perubahan kode).
- ☑ **J11 Mode sync.**
  - Langkah: `history enable --yes --mode sync`, lalu ulangi assert J7 dan J8.
  - Assert yang berbeda dari mode link:
    - `projects/` **bukan** link;
    - perubahan muncul di profil lain setelah `run` berikutnya (`SyncIn`).
  - Konflik: chat yang sama diubah di dua profil. Pemenangnya yang paling baru; salinan yang kalah disimpan sebagai backup (lihat komentar "the loser is kept aside" di `history.go`).
  - **Diperkirakan merah** karena dugaan bug di atas. Perbaikannya di B-fix.
  - Selesai: `TestJ11_SyncMode` + `TestJ11_FallbackWhenLinksUnavailable`. Dugaan bug terbukti: `Enable` selalu me-link. Perbaikan ada di B-fix.
- ☑ **B-fix Mode sync sungguhan + fallback otomatis.**
  - Dalam mode sync, `Enable` tidak me-link. Yang dilakukan: salin store bersama ke setiap profil (`SyncIn`).
  - Dalam mode link, bila `LinkProjects` gagal karena platform tidak mendukung link (bukan karena error IO lain), `Enable` jatuh ke sync. Fallback ini dicatat di `.migration.json` dan dilaporkan di output `history enable` sebagai `Shared history is on (sync mode; links unavailable)`.
  - Untuk test, tambahkan env khusus sandbox `FREEBUFF_AUTH_TEST_NO_LINKS=1` yang memaksa link gagal. Env ini hanya dihormati bila `internal/sandbox` aktif.
  - Unit test di `internal/history` dan e2e `TestJ11_…FallbackWhenLinksUnavailable`.
  - Update ADR 0003 (Decision + Consequences).
  - Selesai: `Enable` tidak me-link di mode sync (`replaceLinkWithCopy`); mode link jatuh ke sync saat `LinkProjects` mengembalikan `errLinksUnavailable` atau error “tidak didukung” platform (`linkfail_unix.go`, `linkfail_windows.go`); `FREEBUFF_AUTH_TEST_NO_LINKS=1` hanya aktif bila `sandbox.Enabled()`; fallback dicatat sebagai `fallback:sync` dan ditampilkan CLI. `SyncIn`/`SyncOut` kini juga menyalin proyek di mode sync, memakai mtime terbaru dari `run-state.json`+`chat-messages.json`, dan menyimpan salinan yang kalah di `shared/conflicts/<chatId>-<ts>/`. Unit test: `TestEnable_SyncModeCopiesInsteadOfLinking`, `TestEnable_FallsBackToSyncWhenLinksUnavailable`, `TestSyncOut_ParksTheLosingCopy`. ADR 0003 diperbarui.
- ☑ **J12 Keamanan.**
  - Hash `credentials.json` dan `device-key.json` di setiap profil diambil sebelum J6 sampai J10 dan sesudahnya, lalu dibandingkan; hasilnya harus sama.
  - `remove <akun yang sedang jalan>` tanpa `--force` harus exit 6.
  - `history enable` saat ada sesi berjalan harus ditolak.
  - Selesai: `TestJ12_SecurityBoundaries` (hijau tanpa perubahan kode; `remove --yes` tanpa `--force` sudah exit 6).
- ☑ **J13 Crash migrasi.**
  - Tambahkan hook khusus sandbox `FREEBUFF_AUTH_TEST_CRASH_AT=<step>` di `history.Enable`. Step-nya: `adopt:<n>`, `message-history`, `link:<n>`, `before-config`. Hook memanggil `os.Exit(99)` tepat setelah step itu ditulis ke `.migration.json`.
  - Test: untuk setiap step, mulai dari env baru, jalankan `enable` dengan crash di step itu, lalu jalankan `enable` lagi tanpa crash.
  - Assert untuk setiap step:
    - tidak ada chat yang hilang (gabungan id sama);
    - semua `projects/` ter-link;
    - `history doctor` tanpa masalah.
  - Lakukan hal yang sama untuk `Disable`.
  - Selesai: hook `crashAfterStep` di `internal/history` (hanya bila `sandbox.Enabled()`), dengan step `adopt:<n>`, `message-history`, `link:<n>`, `copy:<n>`, `unlink:<n>`, `before-config`. `Disable` kini juga mencatat `.migration.json` agar bisa dilanjutkan. E2E: `TestJ13_CrashDuringMigration` (11 subtest: 8 enable + 4 disable).

### Fase C: Saldo, doctor, docs

- ☑ **J15 Cache dan offline (e2e).**
  - Langkah: jalankan `list` dengan fakeapi hidup, matikan fakeapi, lalu jalankan `list`, `list --no-credits`, dan `credits --all`.
  - Assert:
    - `list` menampilkan `42*` dan `8:24*`;
    - `--no-credits` tidak membuat request (dicek dari rekaman fakeapi sebelum dimatikan dan port yang sudah tertutup);
    - `credits --all` exit 5 (network).
  - Selesai: `TestJ15_CacheAndOffline`. Catatan: cache masih "fresh" 60 detik, jadi test menua `fetched_at` di `cache/credits.json` agar jalur basi tercapai. `credits --all` dengan cache basi **exit 0** (nilai ditampilkan dengan `*` dan baris `* cached value`), sesuai perilaku yang sudah diuji di `cmd_credits_test.go`; exit 5 hanya bila tidak ada nilai cache sama sekali. Test mengecek kedua kasus.
- ☑ **C1 Fallback `--source usage`** (ADR 0005 keputusan 1).
  - Bila `GET /api/v1/freebuff/session` membalas 404/405, `credits.Client` mencoba `POST /api/v1/usage` dengan body `{"fingerprintId":"cli-usage","authToken":<token>}`.
  - Token hanya dikirim di body request, tidak pernah di URL atau log.
  - Pemetaan:
    - `remainingBalance` menjadi `Balance`;
    - `next_quota_reset` menjadi `Daily.ResetAt` bila ada.
  - Flag `credits --source session|usage|auto` (default `auto`).
  - fakeapi: mode baru `session-404` dan rekaman body. Test harus memastikan token tidak muncul di URL atau log.
  - Update ADR 0005 dan README (bagian Freebucks).
  - Selesai: `credits.Source` (`session|usage|auto`), `fetchUsage` + `ParseUsage`, flag `credits --source[=]` dan entri help. fakeapi punya `ModeSession404`, handler `POST /api/v1/usage`, dan merekam `Body`. Unit test: `TestFetch_FallsBackToUsageWhenSessionMissing`, `TestFetch_SourceControlsTheEndpoint`. E2E: `TestC1_UsageFallback`. ADR 0005 dan README diperbarui.
- ☑ **C2 Peringatan BYOK di `history doctor`.**
  - Chat yang `run-state.json`-nya menandakan BYOK dilaporkan sebagai peringatan: "BYOK chats cannot be resumed from another account".
  - Penanda BYOK sudah dipastikan dari `sdk/src/run-state.ts`: `RunState.inference = { source: 'byok', connectionId, revision, model }`. Chat Codebuff biasa berisi `{ source: 'codebuff' }` atau tidak punya field ini.
  - `sdk/src/run.ts` menolak resume bila `connectionId`/`revision`/`model` berbeda, dengan pesan "This session is bound to a different inference connection; start a new task."
  - Peringatan cukup membaca `inference.source == "byok"` dari `run-state.json`. Jangan membaca atau mencetak field lain.
  - Selesai: `Layout.byokProblems` di `Doctor` (kind `byok-chat`, detail "BYOK chats cannot be resumed from another account"). Unit test: `TestDoctor_FlagsBYOKChats` (memastikan field lain tidak ikut dilaporkan).
- ☑ **C2b `--continue` tanpa id di mode shared.**
  - Masalahnya: `getMostRecentChatDir` di Freebuff (`cli/src/project-files.ts`) memilih chat dengan `run-state.json`/`chat-messages.json` paling baru. Di mode shared, pilihan itu mencakup chat yang **sedang dipakai sesi akun lain**.
  - `ensureChatUnused` (`internal/cli/cmd_run.go`) langsung lolos bila `chatID == ""`. Akibatnya dua sesi bisa menulis chat yang sama, dengan pola last-writer-wins pada `run-state.json`.
  - Perbaikan: bila mode ≠ off dan argumen berisi `--continue` tanpa id, wrapper me-resolve id dengan aturan yang sama (mtime maksimum dari dua file itu di `projects/<basename cwd>/chats/`). Lalu:
    1. jalankan `ensureChatUnused`;
    2. catat `chat_id`;
    3. teruskan ke Freebuff sebagai `--continue <id>` yang eksplisit.
  - Test e2e: A sedang berjalan di chat X, lalu B menjalankan `--continue` tanpa id. Hasilnya harus ditolak dengan exit 6, kecuali ada `--force`.
  - Selesai: `resolveContinueChat` di `cmd_run.go` (memakai `history.Layout.MostRecentChat`, hanya aktif bila mode ≠ off dan `--continue` diberi tanpa id). E2E: `TestC2b_BareContinueRefusesBusyChat` (exit 6, pesan menyebut chat dan `--force`).
- ☑ **C3 Docs.**
  - `docs/internals/README.md`: hapus semua "(planned)" dan sesuaikan dengan kode.
  - Exec plan induk:
    - T15 diperbarui ke paket npm tunggal dan trusted publishing (OIDC), dengan status ☑ (v0.1.0 dan v0.1.1 sudah dirilis);
    - T8b diperbarui ke J1–J16;
    - centang acceptance criteria yang sudah terbukti, dengan merujuk nama test.
  - README "Shared history": jelaskan fallback sync.
  - `make verify-full` harus hijau.
  - Selesai: `docs/internals/README.md` tanpa "(planned)" dan disesuaikan dengan kode (sync mode, `.lock`, `.migration.json`, fallback `--source`, `Enabled()`); plan induk T8b → J1–J16, T15 → satu paket npm + trusted publishing (☑), acceptance criteria dicentang dengan nama test; README "Shared history" menjelaskan fallback sync dan `shared/conflicts/`.

### Fase D: Rilis dan uji nyata (butuh izin user)

- ☑ **D1 Rilis v0.1.2.** (tag `v0.1.2` di `da8cd51`; workflow Release sukses di 3 OS; `npm view freebuff-auth version` = `0.1.2`, dist-tag `latest`)
  - Jalankan `make release-check` secara lokal.
  - **Berhenti dan minta izin.** Setelah disetujui: `git push origin main`, lalu `make release VERSION=v0.1.2`.
  - Pantau dengan `gh run watch`. Setelah selesai, pastikan `npm view freebuff-auth version` = `0.1.2`.
- ☐ **D2 Uji manual M1–M6** di salinan profil, mengikuti runbook di exec plan induk. Dijalankan oleh user, atau oleh agent dengan izin eksplisit.
  - Yang paling penting **M3**: resume chat akun A dari akun B dengan server asli.
  - Bila M3 ditolak server, buka plan baru untuk mode read-only share (R-b).

## Verifikasi akhir

```bash
bash scripts/sandbox.sh go test ./...            # semua paket hijau
make e2e                                          # J1–J16 semua PASS (tampilkan daftar)
make verify-full                                  # vet, test, harness, e2e, cross-vet, smoke, docs
git status --short                                # bersih kecuali file untracked lama (.trail/cache, MEMORY.md)
```

Laporan akhir agent wajib berisi:

- output asli `make e2e` (daftar `--- PASS`);
- daftar commit;
- bug yang ditemukan dan diperbaiki;
- task yang tidak selesai beserta alasannya.

## Decision log

| Date | Decision | Rationale |
|---|---|---|
| 2026-11-28 | E2E history memakai fake Freebuff untuk membuat chat, bukan fixture tulisan tangan | Format file sama dengan yang dibaca kode; fixture mudah basi |
| 2026-11-28 | Hook crash dan no-links hanya aktif di sandbox | Tidak boleh ada jalur test yang bisa dipicu di instalasi user |
| 2026-11-28 | `credits --all` dengan cache basi tetap exit 0 (nilai ditandai `*`) | Perilaku ini sudah diuji di `cmd_credits_test.go` dan lebih ramah offline; exit 5 hanya bila tidak ada nilai cache sama sekali. J15 menguji kedua kasus |
| 2026-11-28 | Salinan yang kalah dalam konflik sync disimpan di `shared/conflicts/<chatId>-<ts>/` | Komentar “the loser is kept aside” di `history.go` belum punya implementasi; satu direktori per konflik lebih mudah diperiksa daripada satu indeks JSON |
| 2026-11-28 | **Menggantikan baris di atas.** Salinan yang kalah menjadi fork chat di store (`fork.go`), diindeks di `shared/conflicts.json`; salinan yang hanya prefix lebih tua tidak disimpan; `doctor --fix` memigrasikan `shared/conflicts/` lama | Folder `conflicts/` tidak terlihat di `/history`, dan setiap chat yang diubah sesi lain selama run ikut terparkir (konflik palsu). Juga: `doctor` tidak lagi melaporkan atau me-link `projects/` di mode sync |
| 2026-11-28 | `profile move` tidak diimplementasikan (keputusan user) | `rename` sudah memberi nama yang mudah dikenali tanpa menyentuh folder; memindah folder memutus item keychain yang di-key oleh path, jadi nilainya tidak sebanding dengan risikonya. Agent tidak boleh menambahkannya. |
