# Rewrite freebuff-auth (Rust → Go): shared history, multi-account paralel, rename, saldo Freebucks

| Field | Value |
|---|---|
| Status | active |
| Owner | |
| Date | 2026-11-28 (revisi 3: + saldo Freebucks D5) |
| Related | `../freebuff-auth-rust` (sumber), `../agy-auth` (referensi arsitektur/harness), https://github.com/CodebuffAI/freebuff (client Freebuff, tanpa server) |

## Objective

Port `freebuff-auth` v0.2.0 ke Go sebagai **drop-in replacement**: `accounts.json` v1, path, env var, nama binary, dan perintah tetap sama. Di atas itu, empat kemampuan end-to-end ditambahkan:

1. **Shared history (opt-in).** Satu riwayat chat Freebuff (`/history`, `--continue`) terlihat dan bisa di-resume dari semua akun.
2. **Multi-account paralel.** `freebuff-auth run -a <akun>` menjalankan beberapa akun bersamaan di satu device tanpa saling mengganggu.
3. **Rename profil.** `freebuff-auth rename <akun> <nama>` (dan tombol `r` di picker).
4. **Cek saldo Freebucks.** `freebuff-auth credits` per akun, dan kolom saldo di `freebuff-auth list`, sehingga terlihat akun mana yang masih punya bucks.

## Insiden 2026-11-28 (wajib dibaca sebelum lanjut)

Implementasi pertama T1–T6 menambahkan target `verify-full` di `Makefile` yang menjalankan `./bin/freebuff-auth switch 1`, `rotate`, `list` dan lainnya **tanpa** `FREEBUFF_AUTH_HOME`/`FREEBUFF_CONFIG_DIR` sementara. Akibatnya pada data asli user:

- `~/.config/freebuff-auth/accounts.json` tinggal **1 akun** (sebelumnya 6 entri, 5 user unik). Tidak ada backup.
- `~/.config/manicode/credentials.json` ditimpa oleh `switch`/`rotate`.
- Folder `profiles/*` (8 dir) dan item keychain **masih utuh**, jadi data bisa dipulihkan lewat `import`.

Selain itu, `go test ./...` "hijau" karena **tidak ada file test**. Klaim "T1–T6 complete" di revisi sebelumnya tidak berlaku. Statusnya sekarang *implemented, unverified*.

Aturan yang lahir dari insiden ini (ditegakkan di Fase R):

- Tidak ada perintah, test, atau target Makefile yang boleh berjalan tanpa sandbox. Lihat "Sandbox guard".
- "Lulus" hanya berarti test yang benar-benar menguji perilaku. Paket tanpa `_test.go` gagal di `make verify`.

## Context

### Fakta Freebuff yang sudah terverifikasi

| Fakta | Sumber | Implikasi |
|---|---|---|
| Chat dir = `<configDir>/projects/<basename(projectRoot)>/chats/<chatId>/` | `cli/src/project-files.ts:55-62` | Riwayat ikut `FREEBUFF_CONFIG_DIR`, jadi saat ini terpecah per profil |
| `getConfigDir()` = `FREEBUFF_CONFIG_DIR` (harus absolut) atau `~/.config/manicode` | `cli/src/utils/config-dir.ts` | `credentials.json`, `device-key.json`, `projects/` ada di dir yang sama |
| `chatId` = `new Date().toISOString().replace(/:/g,'-')` | chat-history code | Unik per milidetik; data lokal: 49 chat di 7 lokasi, 0 tabrakan |
| Isi chat: `run-state.json`, `chat-messages.json`, `chat-meta.json`, `chat-title.txt`, `log.jsonl` | lokal + `run-state-storage.ts`, `chat-meta.ts`, `logger.ts` | JSON/teks biasa; `log.jsonl` berisi `userId` |
| `/history` & `--continue` hanya membaca file lokal; `--continue` tanpa id memilih mtime terbaru `run-state.json`/`chat-messages.json` | `chat-history.ts`, `getMostRecentChatDir` | Cukup tautkan/gabung direktori |
| `RunState` = `{sessionState, output, traceSessionId, inference?}`, tanpa token/userId | `sdk/src/run-state.ts` | Aman dibaca akun lain |
| Resume: agent utama mengirim `ancestorRunIds: []`; run baru dibuat atas nama akun aktif | `packages/agent-runtime/src/run-agent-step.ts:1344`, `sdk/src/impl/database.ts:411` | Tidak ada runId lama yang dikirim sebagai parent |
| `traceSessionId = previousRun?.traceSessionId ?? option ?? randomUUID()` | `sdk/src/run.ts:819` | Satu-satunya pengikat lintas akun; bila dihapus, SDK membuat UUID baru |
| BYOK: `inference.connectionId` beda menghasilkan error "bound to a different inference connection" | `sdk/src/run.ts:630-662` | Chat BYOK tidak bisa di-resume lintas akun |
| `message-history.json`: array string, `MAX_HISTORY_SIZE = 1000` | `cli/src/utils/message-history.ts:17` | Merge dengan batas 1000 |
| Token: `Bun.secrets({service:'freebuff-cli', name:<abs path credentials.json>})`, satu item per file; bila keychain gagal, token tetap di file | `cli/src/utils/auth-token-store.ts` | Isolasi per profil di semua OS; **memindah dir profil memutus token** |
| Windows: Generic credential `freebuff-cli/<path>` | `cmdkey /list` lokal | `go-keyring` (`service:user`) tidak cocok, pakai `wincred` |
| `device-key.json`: private key + registrasi per `user:<id>`, menandatangani request session/completions | `cli/src/utils/freebuff-device-key.ts` | Tidak pernah dibagikan |
| Multi-instance didukung: "never take a sibling session", takeover kapasitas butuh konfirmasi | `cli/src/hooks/__tests__/freebuff-multi-session.test.tsx` | Dua akun paralel aman; satu akun di dua terminal juga didukung Freebuff |

### Fakta API saldo (client source, belum diuji ke server)

| Fakta | Sumber |
|---|---|
| `GET {base}/api/v1/freebuff/session`, `base` = `NEXT_PUBLIC_CODEBUFF_APP_URL` atau `https://codebuff.com`. Header: `Authorization: Bearer <authToken>`, `x-fb-timezone: <IANA zone>` | `cli/src/utils/freebuff-session-api.ts` (`sessionBaseUrl`, `requestFreebuffSession`), `common/src/util/freebucks-timezone.ts` |
| Header device-signature (`device-key.json`) hanya ditambahkan bila ada catalog; GET polos tidak membutuhkannya | `freebuff-session-api.ts` (`if (catalog) … freebuffDeviceHeaders`) |
| Header heartbeat (`FREEBUFF_HEARTBEAT_HEADER`) membuat server **tidak** mengirim saldo; jangan kirim header heartbeat/instance/multi-session | Komentar "A bare heartbeat omits balances and quotas" |
| Respons memuat `freebucks: { balance, daily{limit,spent,remaining,resetAt,streakBonus?,note?}, wallet{balance,monthlyBonus,monthlyUsage?}, quotaExempt?, claimableGrantFreebucks? }`. `balance = daily.remaining + wallet.balance`. Satuan Freebucks; client mengonversi ke "jam" untuk tampilan | `common/src/types/freebuff-session.ts` (`FreebuffFreebucksInfo`, `…Window`, `…Wallet`) |
| `daily.note` bisa berisi `FREEBUCKS_SHARED_DEVICE_NOTE`: akun-akun di satu device bisa berbagi satu pool harian | Komentar `FreebuffFreebucksWindow.note` |
| Legacy: `POST {base}/api/v1/usage` body `{"fingerprintId":"cli-usage","authToken":…}` → `usage`, `remainingBalance`, `balanceBreakdown`, `next_quota_reset` (kredit model Codebuff lama) | `cli/src/hooks/use-usage-query.ts` |

Kode server `/api/v1/agent-runs` tidak open source, jadi perilaku server (resume lintas akun) diverifikasi lewat uji manual M3.

### Bug Rust yang diperbaiki

1. Keychain hanya `secret-tool` (Linux).
2. Lookup binary tidak paham `PATHEXT`; Windows memasang `~/.config/manicode/freebuff.exe`.
3. Penyalinan kredensial di dalam lock dengan error diabaikan.
4. Kredensial live ditimpa tanpa backup.
5. `run` menolak bila kredensial live ≠ akun, padahal `run` tidak memakai dir live.
6. Tidak ada kode error stabil untuk `--json`.
7. Riwayat terpecah antara dir live dan profil.
8. Paralel hanya bisa lewat `switch`, yang mengubah state global (race antar terminal).

## CLI akhir (referensi)

Semua perintah Rust tetap ada dan kompatibel. Yang **tebal** baru atau berubah.

| Perintah | Fungsi |
|---|---|
| `list\|ls [--active] [**--no-credits**] [**--refresh**]` | Tabel akun: nomor, nama, email, aktif, **sesi berjalan**, **kolom Bucks** (saldo Freebucks, D5), tanggal |
| **`credits [Q\|--all] [--refresh] [--json]`** | Detail saldo per akun: total, pool harian (limit/spent/remaining/reset), wallet, bonus bulanan, catatan server |
| `add [--alias N]` | Daftarkan profil default (`~/.config/manicode`) |
| `login [--alias N]` | `freebuff login` di profil baru terisolasi (**ikut shared history bila aktif**) |
| `import DIR [--alias N]` | Daftarkan dir profil yang sudah ada |
| `switch\|use [Q] [--run]` | Ganti akun default + dir live |
| `rotate [--run]` | Round-robin akun default |
| `run [**-a\|--account Q**] [-- ARGS]` | Jalankan Freebuff. Tanpa `-a` memakai akun aktif; **dengan `-a` tidak mengubah state apa pun (aman paralel)** |
| **`rename Q NAME`**, **`rename Q --clear`** | Ganti nama tampilan profil (alias) |
| `alias set\|clear\|list` | Tetap ada; `rename` adalah alias ramah untuk `alias set` |
| `remove\|rm Q --yes` | Lupakan registrasi, dir tidak dihapus; **ditolak bila akun sedang berjalan** |
| `current`, `status`, `path\|paths`, `usage` | Seperti Rust; **`status` menampilkan sesi berjalan dan mode history** |
| **`sessions [--json]`** | Daftar proses Freebuff yang diluncurkan freebuff-auth: pid, akun, cwd, mulai |
| **`history status\|enable\|disable\|sync\|doctor\|export`** | Shared history |
| **`doctor`** | Cek binary, keychain, profil, link history, registry, **jangkauan API saldo** |
| **`backup list`**, **`clean`** | Backup registry/kredensial/history, retensi 5 |
| `freebuff-switch [--run] [**--no-activate**]` | Picker; `--no-activate` = pilih lalu `run -a` tanpa switch; tombol **`r` rename**, `d` hapus; **kolom Bucks dari cache** |
| Global: `--json`, `--no-color` | Envelope `{ok,data}` / `{ok:false,error:{code,message}}`, exit code per kategori |

## Desain

### D1. Model run (single dan paralel)

```text
freebuff-auth run -a work -- --continue 2026-11-28T10-15-30.123Z
  1. resolve "work" (lock baca saja) → Account; verifyProfile
  2. history pre-hook (lihat D2): sync-in bila mode sync; fresh-trace bila perlu
  3. tulis <home>/run/<pid>.json {account_key, pid, started_at, cwd, args_hash, chat_id?}
  4. exec freebuff: env FREEBUFF_CONFIG_DIR=<profil>, stdin/stdout/stderr diwariskan,
     sinyal Ctrl+C diteruskan (Windows: proses anak di console group yang sama)
  5. tunggu exit → history post-hook (sync-out, update owners index) → hapus run/<pid>.json
  6. keluar dengan exit code freebuff
```

- `run -a` **tidak** menyentuh `active`, `previous`, maupun `~/.config/manicode`. `run` tanpa `-a` = `run -a <active>` (paritas).
- `run/<pid>.json` basi (pid mati) dibersihkan oleh `sessions`, `status`, dan `doctor`. Cek pid: `os.FindProcess` + signal 0 (Unix) atau `OpenProcess` (Windows).
- `remove` dan `history disable` ditolak bila ada sesi berjalan untuk akun terkait (`--force` untuk override).
- Bila `--continue <id>` diminta dan chat itu sedang dipakai sesi lain (`run/*.json` dengan `chat_id` sama), muncul peringatan: dua proses akan saling menimpa `run-state.json`. Butuh `--force`.
- `switch` saat ada sesi berjalan diizinkan. Sesi berjalan tidak terpengaruh, karena memakai dir profilnya sendiri.

### D2. Shared history

```text
~/.config/freebuff-auth/
  accounts.json              v1, kompatibel Rust (skema tidak diubah)
  config.json                {"history":{"mode":"off|link|sync","fresh_trace":true}}
  shared/
    projects/<project>/chats/<chatId>/...   satu sumber kebenaran
    message-history.json
    owners.json              {chatId: {last_account_key, updated_at}}
  run/<pid>.json             sesi berjalan
  backups/                   registry-<ts>.json, credentials-<ts>.json, history-<ts>.tar.gz
  profiles/<key>/
    credentials.json device-key.json settings.json analytics-id.json   per akun
    projects → junction/symlink ke shared/projects
    message-history.json     di-merge (bukan link)
~/.config/manicode/projects  → junction/symlink ke shared/projects (dir live)
```

- **Allowlist:** hanya `projects/` dan `message-history.json` yang dibagikan. Selain itu tetap per akun. Paket `internal/history` tidak boleh mengimpor `internal/tokenstore` atau membaca `credentials.json`/`device-key.json` (lint arsitektur + test).
- **Mode `link` (default bila filesystem mendukung).** Directory junction di Windows (tanpa admin) atau symlink di Unix. Freebuff menulis langsung ke store bersama, jadi sesi paralel dari akun berbeda langsung saling melihat chat baru. Chat baru tidak bertabrakan karena ID per milidetik.
- **Mode `sync` (fallback FAT/network share).** Pre-hook: merge `shared → profil`. Post-hook: merge `profil → shared` di bawah `shared/.history.lock`. Unit merge = satu folder chat. Untuk konflik `chatId` sama, menang yang `run-state.json`/`chat-messages.json`-nya lebih baru; yang kalah disimpan ke `backups/`. Salin pakai temp + rename per file, dan lewati chat yang ditulis < 2 detik lalu oleh sesi lain yang masih hidup.
- **`message-history.json`** selalu di-merge (symlink file di Windows butuh hak khusus). Pre-hook mengisi profil dari shared; post-hook menggabungkan kembali di bawah lock: urutan dipertahankan, duplikat berurutan dibuang, simpan 1000 terakhir. Dua sesi paralel aman karena masing-masing menulis file profilnya sendiri dan merge terjadi saat keluar.
- **Owners index + fresh trace.** Post-hook mencatat chat yang `run-state.json`-nya berubah selama sesi sebagai milik akun itu. Bila `fresh_trace=true` (default saat enable), pre-hook `run -a B` menghapus `traceSessionId` dari chat yang owner-nya bukan B (atomic rewrite JSON), lalu menandainya di `owners.json`. Hasilnya, SDK membuat trace baru dan akun tidak terkorelasi lewat trace. Batasan: resume yang dipilih dari layar `/history` di dalam TUI tidak bisa dicegat. Karena itu pre-hook memproses **semua** chat milik akun lain yang belum ditandai, secara inkremental: hanya chat yang owner-nya berubah sejak run terakhir, sehingga tidak perlu mem-parse ulang ratusan MB.
- **`history enable`:**
  1. Tolak bila ada sesi berjalan atau proses `freebuff` aktif.
  2. Tampilkan peringatan korelasi akun dan minta konfirmasi (`--yes`).
  3. Backup tar.gz semua `projects/` + `message-history.json`.
  4. Pindahkan isi semua profil + dir live ke shared (rename bila satu volume; copy+verify+hapus bila beda volume; konflik seperti mode sync).
  5. Ganti setiap `projects/` dengan link, merge semua `message-history.json`.
  6. Isi `owners.json` dari lokasi asal tiap chat, lalu tulis `config.json`.

  Langkah dicatat di `shared/.migration.json`, sehingga proses idempoten dan bisa dilanjutkan.
- **`history disable [--keep-only-active]`:** hapus link, salin shared ke setiap profil (atau hanya profil aktif), lalu mode = off. Shared tidak dihapus sampai `clean --history`.
- **Akun baru:** bila mode ≠ off, `login`/`add`/`import` membuat link **sebelum** `freebuff login` dijalankan, atau segera setelah registrasi untuk `add`/`import` (gabungkan dulu isi `projects/` lamanya).
- **`history doctor [--fix]`** mendeteksi:
  - link putus, atau `projects/` yang kembali menjadi dir asli (`--fix`: merge lalu re-link);
  - chat BYOK (peringatan bahwa chat itu hanya bisa di-resume di akun asal);
  - tabrakan basename project;
  - `owners.json` yang menunjuk akun terhapus;
  - migrasi yang setengah jalan.
- **`history export [--project P] FILE`:** tar.gz tanpa `log.jsonl`.

### D3. Rename profil

- `rename Q NAME` = set alias (validasi Rust: 1–64 karakter, tanpa kontrol/spasi di tepi, bukan angka murni, bukan `-`, unik case-insensitive terhadap alias/email/user_id/key akun lain). `rename Q --clear` menghapusnya.
- Nama tampil di `list`, picker, `sessions`, `current`, dan pesan `run`. Kolom "name" di tabel memakai alias lalu email.
- **Folder profil tidak di-rename.** Item keychain di-key oleh path absolut `credentials.json`, sehingga memindah folder memutus token. Dir tetap `profiles/<uuid>`. (Bila kelak diperlukan: perintah terpisah `profile move` yang menyalin token ke item path baru lalu menghapus yang lama. Diputuskan user 2026-11-28: tidak akan dibuat; `rename` sudah cukup.)
- Picker: tombol `r` membuka input inline dengan nama lama terisi; Enter menyimpan, Esc batal, string kosong = clear.
- Rename aman dilakukan saat akun sedang berjalan, karena hanya metadata registry yang berubah.

### D4. Sandbox guard (dari insiden)

- Env `FREEBUFF_AUTH_SANDBOX=<dir>`: bila diset, binary menolak berjalan (exit 70) kecuali `FREEBUFF_AUTH_HOME` **dan** `FREEBUFF_CONFIG_DIR` keduanya berada di bawah `<dir>`, dan `FREEBUFF_BIN` menunjuk fake.
- `TestMain` di setiap paket yang menyentuh filesystem menyetel `HOME`/`USERPROFILE`, `FREEBUFF_AUTH_HOME`, dan `FREEBUFF_CONFIG_DIR` ke `t.TempDir()`, plus `FREEBUFF_AUTH_STORAGE=file`. Test gagal bila path mana pun resolve ke home asli.
- Semua target Makefile yang menjalankan binary memakai `scripts/sandbox.sh` / `sandbox.ps1`, yang membuat dir sementara, mengekspor env di atas, dan menghapusnya setelah selesai.
- Backup registry otomatis sebelum **setiap** write (`backups/registry-<ts>.json`, retensi 5). Insiden seperti ini jadi bisa dipulihkan dengan satu perintah.

### D5. Saldo Freebucks (`credits` + kolom `list`)

**Sumber data.** `GET {base}/api/v1/freebuff/session` dengan token akun.
- `base` = `FREEBUFF_AUTH_API_URL`, lalu `NEXT_PUBLIC_CODEBUFF_APP_URL`, lalu `https://codebuff.com`. Trailing slash dibuang.
- Header hanya `Authorization: Bearer <token>`, `x-fb-timezone` (zona IANA lokal, bila bisa ditentukan), `User-Agent: freebuff-auth/<versi>`, `Accept: application/json`.
- **Tidak** mengirim header heartbeat, instance, multi-session, takeover, model, wallet-spend, atau device-signature. Tujuannya murni baca dan tidak terlihat seperti sesi.
- Hanya metode GET. POST (admission) dan DELETE tidak pernah dipanggil.
- Fallback opsional `--source usage`: `POST /api/v1/usage` (legacy), dipakai hanya bila endpoint session mengembalikan 404/405.

**Token.**
- Dibaca lewat `freebuff.ReadProfile` + `tokenstore` (sesuai `tokenStore` di `credentials.json`). Read-only: tidak me-refresh token dan tidak menulis `credentials.json`.
- Token tidak pernah dicetak, di-log, disimpan di cache, atau dimasukkan ke pesan error. Error HTTP dilaporkan hanya sebagai status + kode.

**Paket.** `internal/credits` (client HTTP + parser + cache).
- API: `Fetch(ctx, base, token) (Snapshot, error)`, `Snapshot{Balance, Daily{Limit,Spent,Remaining,ResetAt,StreakBonus,Note}, Wallet{Balance,MonthlyBonus,Monthly*}, QuotaExempt, FetchedAt}`.
- Parser toleran: field yang tidak ada → nil, ditampilkan `n/a`. Field tak dikenal diabaikan. `freebucks` null/tidak ada → status `unavailable`.
- Arah import: `credits` hanya memakai stdlib + `fsx`; token diberikan oleh `cli` sebagai string. `credits` ↛ `tokenstore`/`registry`.

**Cache.** `<home>/cache/credits.json` (0600), key = uuid akun, isi snapshot + `fetched_at` + status. Tanpa token. TTL default 60 detik (`config.json: credits.ttl_seconds`).

**`list`.**
- Default mengambil saldo semua akun **paralel** (maks. 4 bersamaan, timeout 4 detik per akun, total ≤ 6 detik), lalu menampilkan tabel. Akun yang cache-nya masih segar tidak di-fetch ulang kecuali `--refresh`.
- Kolom `Bucks`: `balance` dibulatkan, misal `42`. Akhiran `*` = dari cache lama (fetch gagal), `—` = belum pernah berhasil, `!auth` = token ditolak (401/403), `∞` = `quotaExempt`.
- `--no-credits` atau `config.json: credits.in_list=false` → tanpa network, kolom diambil dari cache bila ada.
- Bila ada `daily.note` shared-device, tampilkan satu baris catatan di bawah tabel: saldo harian beberapa akun bisa berasal dari pool yang sama.
- JSON: setiap entri `list --json` mendapat `credits: {status, balance, daily, wallet, fetched_at, stale}` atau `null`.
- Exit code `list` tidak berubah karena kegagalan saldo. Kegagalan hanya tampil di kolom/`stale`.

**`credits`.**
- Tanpa argumen = akun aktif; `Q` = satu akun; `--all` = semua.
- Tampilan per akun: total, pool harian `remaining/limit` (spent, streak bonus, reset dalam waktu lokal + relatif), wallet, bonus bulanan + pemakaian bulanan bila ada, `quotaExempt`, catatan server.
- Selalu fetch (abaikan TTL) kecuali `--cached`.
- Exit code: 0 sukses; kategori `auth` bila 401/403; `network` bila semua fetch gagal.

**Picker.** Kolom Bucks dari cache saja (tanpa network) agar picker tetap instan; tombol `c` me-refresh saldo baris terpilih.

**Sandbox.** Bila `FREEBUFF_AUTH_SANDBOX` aktif, `base` wajib host loopback (`127.0.0.1`/`localhost`/`::1`); selain itu exit 70. Test tidak pernah menghubungi `codebuff.com`.

**Privasi.** Memanggil API = request jaringan atas nama tiap akun dari satu IP/device. Untuk `list` ini terjadi otomatis, jadi README dan output `credits --help` menyebutkannya. Pengguna yang tidak mau cukup set `credits.in_list=false`.

## Arsitektur dan path

```text
cmd/freebuff-auth/  cmd/freebuff-switch/  cmd/harness/
internal/freebuff/    credentials parse/validate, ResolveBinary, Exec (env, sinyal, exit code)
internal/tokenstore/  keychain per-OS + file (satu-satunya yang menyentuh keychain)
internal/registry/    accounts.json v1, lock, query, alias/rename, register, switch/rotate/remove
internal/runs/        run/<pid>.json, cek pid hidup, sesi per akun/chat
internal/credits/     client GET saldo Freebucks, parser toleran, cache TTL (D5)
internal/history/     store, link, merge, owners, fresh-trace, migrate, doctor, export
internal/fsx/         atomic write, PrivateDir, CopyVerify, Link (junction/symlink)
internal/backup/      timestamp + retensi
internal/sandbox/     guard D4
internal/cli/         perintah, spec, picker, tabel, JSON
internal/testutil/fakefreebuff/   binary Freebuff palsu untuk integrasi/e2e
internal/testutil/fakeapi/        httptest server palsu untuk endpoint saldo
e2e/                  skenario J1–J16 (go test -tags e2e)
scripts/sandbox.{sh,ps1}
```

Arah import: `cli → {registry, runs, history, credits, freebuff, backup, sandbox}`; `credits → fsx`; `registry → {freebuff, tokenstore, fsx, backup}`; `history → {fsx, backup, runs}`; `runs → fsx`; `freebuff → tokenstore`. `history` ↛ `tokenstore`/`registry`; `credits` ↛ `tokenstore`/`registry`.

## Fake Freebuff (dasar semua test integrasi)

`internal/testutil/fakefreebuff` di-build sekali di `TestMain`, lalu `FREEBUFF_BIN` diarahkan ke hasilnya. Perilakunya:

| Invocation | Perilaku |
|---|---|
| `login` | Tulis `$FREEBUFF_CONFIG_DIR/credentials.json` (identitas dari env `FAKE_USER_ID`, `FAKE_EMAIL`, `tokenStore:"file"`, token sintetis) |
| *(tanpa arg)* | Buat chat baru `projects/<basename(cwd)>/chats/<iso-ms>/` berisi 5 file, dengan `run-state.json` ber-`traceSessionId` acak; tambah entri ke `message-history.json`; tidur `FAKE_SLEEP_MS` |
| `--continue [id]` | Cari chat (id, atau mtime terbaru seperti Freebuff); gagal exit 3 bila tidak ada; append pesan; catat `traceSessionId` yang terbaca ke stdout |
| selalu | Tulis `$FAKE_REPORT_DIR/<pid>.json` berisi `FREEBUFF_CONFIG_DIR`, user id dari credentials, args, dan exit code; exit dengan `FAKE_EXIT` |

## Fake API saldo

`internal/testutil/fakeapi` = `httptest.Server`; base URL diberikan lewat `FREEBUFF_AUTH_API_URL`. Fixture sintetis, token palsu (`fake-token-<n>`).

| Kondisi | Perilaku |
|---|---|
| `GET /api/v1/freebuff/session` dengan token terdaftar | 200 + fixture `freebucks` milik token itu |
| Token tak dikenal | 401 |
| Mode `slow` | Tidur > timeout, untuk menguji timeout dan fallback cache |
| Mode `shape-old` / `shape-missing` | Tanpa `wallet` / tanpa `freebucks`, untuk parser toleran |
| Mode `shared-note` | `daily.note` berisi catatan shared device |
| Selalu | Catat setiap request (metode, path, nama header) supaya test bisa memastikan: hanya GET, tanpa header heartbeat/instance/device, token tidak bocor di query string |

## Skenario end-to-end (e2e/, wajib hijau)

| ID | Skenario | Langkah | Hasil yang diharapkan |
|---|---|---|---|
| J1 | Setup dan kompatibilitas | Fixture `accounts.json` hasil Rust v0.2.0 + 3 profil; `list --json` | 3 akun, urutan dan `created_at_unix` sama; file tetap bisa dibaca ulang oleh parser Rust (fixture golden) |
| J2 | Tambah akun | `login --alias work` (fake) | Akun baru aktif, dir `profiles/<uuid>`, backup registry dibuat |
| J3 | Rename | `rename work kantor`; `rename 2 kantor` | Nama tampil di list/current; percobaan kedua error `conflict` (exit 4) |
| J4 | Run paralel | `run -a 1` dan `run -a kantor` bersamaan (`FAKE_SLEEP_MS=2000`) | Kedua report memakai config dir benar; `sessions` menampilkan 2; `accounts.json` + dir live checksum-nya tidak berubah |
| J5 | Switch saat berjalan | J4 + `switch 3` di tengah | Sesi berjalan tetap di akunnya; `active` = 3 |
| J6 | Enable history | Profil dengan chat masing-masing; `history enable --yes` | Jumlah chat shared = union ID; semua `projects/` jadi link; backup ada; `message-history` gabungan ≤1000 |
| J7 | Resume lintas akun | Chat dibuat via `run -a A`; lalu `run -a B -- --continue <id>` | Fake menemukan chat; `traceSessionId` terbaca kosong (fresh trace); `owners.json[id]=B` |
| J8 | Paralel + shared | `run -a A` dan `run -a B` bersamaan, masing-masing membuat chat | Setelah selesai, kedua chat terlihat dari profil A, B, dan dir live; `message-history` berisi entri kedua sesi |
| J9 | Akun baru mewarisi history | Mode link, `login` akun C | `profiles/C/projects` adalah link; `--continue <id A>` dari C berhasil |
| J10 | Disable dan rollback | `history disable`; jalankan parser Rust pada `accounts.json` | Setiap profil punya salinan lengkap (checksum sama dengan shared); registry tetap v1 |
| J11 | Mode sync | Paksa `mode=sync` (link tidak tersedia), ulangi J7 + J8 | Hasil sama, plus konflik `chatId` menghasilkan backup sisi yang kalah |
| J12 | Keamanan | Semua skenario | Tidak ada perubahan pada `credentials.json`/`device-key.json` oleh paket history (hash sebelum = sesudah); `remove` akun yang sedang jalan ditolak |
| J13 | Crash migrasi | Kill di tiap langkah `history enable` (hook test), lalu ulangi | Akhirnya konsisten, tanpa chat hilang |
| J14 | List dengan bucks | 3 akun, fakeapi memberi saldo 42 / 0 / 401; `list` lalu `list --json` | Kolom Bucks `42`, `0`, `!auth`; JSON `credits.status` sesuai; exit 0; request paralel ≤4; hanya GET |
| J15 | Cache dan offline | J14, lalu fakeapi dimatikan; `list`, `list --no-credits`, `credits --all` | `list` menampilkan `42*` (stale); `--no-credits` tanpa request; `credits --all` exit kategori `network` |
| J16 | Keamanan saldo | Semua skenario saldo | Token tidak muncul di stdout/stderr/log/cache (grep); `credentials.json` hash tidak berubah; sandbox menolak base non-loopback (exit 70) |

## Tasks

Setiap task: test dulu, implementasi, `make verify`, commit kecil. Status: ☐ belum, ◐ ada kode tanpa test, ☑ selesai dan terverifikasi.

### Fase R: Remediasi insiden (kerjakan pertama)

- ☑ **R1 Sandbox.** `internal/sandbox` (D4), `scripts/sandbox.{sh,ps1}`, perbaiki `Makefile` agar `verify-full` hanya berjalan di sandbox, dan `make verify` gagal bila ada paket non-`cmd` tanpa `_test.go`.
- ☑ **R2 Backup registry otomatis** sebelum setiap write, plus `backup list` dan `backup restore <file>`.
- ☐ **R3 Pemulihan data user (manual, oleh user).** Jangan diotomasi oleh agent. Runbook ada di bagian "Pemulihan".

### Fase 0–1: Fondasi dan paritas

- ☑ **T0 Token store riset** (Context). Sisa: atribut macOS/Linux dari source Bun, dan ADR-0002.
- ☑ **T1 Bootstrap** (Makefile, module, cmd) + CI matrix 3 OS (`.github/workflows/ci.yml`: vet, test, harness, build di ubuntu/macos/windows). `GOOS=linux|darwin|windows go vet ./...` hijau.
- ☑ **T2 `fsx` + `backup`.** Test atomic write dan CopyVerify. Sisa: test junction Windows tanpa admin.
- ☑ **T3 `tokenstore`.** Test backend file. Sisa: test keychain di belakang `FREEBUFF_AUTH_KEYRING_TEST=1`.
- ☑ **T4 `freebuff`.** Test `ReadProfile` (port 5 test Rust), `ResolveBinary`. Sisa: PATHEXT, `Exec` exit code/env dengan fake.
- ☑ **T5 `registry`.** Test backup otomatis, `ResolveIndex`, alias collision. Sisa: golden Rust v0.2.0, re-login, penyalinan di luar lock.
- ☑ **T6 `cli`.** Test perintah paritas + exit code per kategori (`cli.ExitCodeFor`: 0 ok, 1 error, 2 usage, 3 not-found, 4 conflict, 5 network, 6 refused, 70 sandbox) dipakai oleh kedua binary. Sisa: golden teks Rust.
- ☑ **T6a Fake Freebuff** `internal/testutil/fakefreebuff` (tabel "Fake Freebuff") + `internal/testutil/fakebin` (build sekali, set `FREEBUFF_BIN`). Test: login, 5 file chat, `--continue` id/mtime/exit 3, fresh trace kosong, report `<pid>.json`, `FAKE_EXIT`.
- ☑ **T6b `run -a` + `internal/runs` + `sessions`** (D1). `rotate` dan `remove` diimplementasikan (tolak tanpa `--yes`, tolak saat sesi berjalan kecuali `--force`, profil tidak dihapus), `run` mencatat `chat_id` dan menolak chat yang dipakai sesi lain (`ensureChatUnused`, `--force`), backup tidak gagal saat `accounts.json` belum ada. Sisa: E2E J4/J5 (T8b).
- ☑ **T6c `rename`** (D3) + kolom nama di list/current/sessions. `rename Q NAME|--clear` dengan validasi + collision; nama tampil di `list`, `current`, `sessions` (teks dan JSON `account_name`). Plus `--alias` untuk `add`/`login`/`import` dan dedupe pendaftaran user yang sama. Sisa: E2E J3 (T8b).
- ☑ **T6d `internal/credits` + `credits`** (D5): client GET-only, parser toleran (penuh/lama/kosong/rusak), cache `<home>/cache/credits.json` (0600, TTL 60 s, tanpa token), `internal/testutil/fakeapi` (fixture, 401, slow, shape-old/missing, shared-note, rekam request), sandbox loopback guard (`exit 70`). Perintah `credits [Q|--all] [--refresh] [--cached]`. E2E J15/J16 menyusul di T8b.
- ☑ **T6e Kolom Bucks di `list`** (D5): fetch paralel maks 4, timeout 4 s/akun dan 6 s total, cache TTL dari `config.json credits.ttl_seconds`, `--no-credits` / `credits.in_list=false` tanpa network, `--refresh` abaikan cache, catatan shared-device dicetak di bawah tabel, field `credits` di JSON. `internal/config` membaca/menulis `config.json` (atomic 0600). Flag global `--json`/`--no-color` kini diterima di posisi mana pun sebelum `--`. E2E J14 menyusul di T8b.
- ☑ **T7 Picker dan tabel** (row model agy-auth, tombol `r`/`d`/`c`, kolom sesi berjalan, kolom Bucks dari cache). `switch` tanpa argumen interaktif; tabel menampilkan nama, `[active]`, `[running]`, dan `Bucks` dari cache (tanpa network); `c` me-refresh saldo satu baris.
- ☑ **T8 `freebuff-switch`** (`--run`, `--no-activate`). `switch [--run] [--no-activate] [Q] [-- ARGS]`: `--run` menjalankan Freebuff setelah switch, `--no-activate` memilih lalu menjalankan tanpa mengubah `active` (aman paralel). Picker interaktif tanpa argumen sudah ada.
- ☑ **T8b E2E dasar** `e2e/` (binary asli + fake Freebuff + fakeapi, semua di `t.TempDir()`): **J1–J16 hijau** (`make e2e`). J1 fixture Rust v0.2.0; J2 login terisolasi; J3 rename + collision; J4/J5 2 run paralel + sessions + switch saat berjalan; J6/J13 enable tanpa kehilangan chat; J7–J9 resume lintas akun + akun baru; J10 disable; J11 mode sync + fallback; J12 kredensial utuh + tolak remove/enable saat berjalan; J14/J15 kolom Bucks, cache offline dan `--no-credits`; J16 token tidak bocor. Plus `TestC1_UsageFallback` dan `TestC2b_BareContinueRefusesBusyChat`.

### Fase 2: Shared history

- ☑ **T9 `history` store, merge, `message-history` merge** (D2). `internal/history` hanya menyentuh `projects/` dan `message-history.json`, tidak mengimpor `registry`/`tokenstore`. Unit test: merge (urutan, dedupe, cap 1000), enable/disable, adopt, tanpa kehilangan chat.
- ☑ **T10 `history enable/disable/status`** + `.migration.json`. `enable [--yes] [--mode link|sync]` (tolak bila ada sesi berjalan, backup `projects/` dulu, idempoten), `disable [--yes] [--keep-only-active]`, `sync`, `status`. J6/J10/J13 sebagian tercakup unit test; skenario e2e menyusul.
- ☑ **T11 Integrasi hook ke `run/login/add/import/switch`**: pre-run `SyncIn` + fresh trace, post-run `SyncOut` + `RecordOwners`, dan akun baru (`add`/`login`/`import`) otomatis `Adopt` bila mode ≠ off.
- ☑ **T11b Owners index + fresh trace**. `owners.json`, `FreshTraceFor` menghapus `traceSessionId` chat milik akun lain (inkremental), `RecordOwners` menandai chat yang berubah selama sesi.
- ☑ **T12 `history doctor [--fix]`, `history export`**: deteksi `projects/` tidak ter-link, owner yang akunnya sudah hilang, migrasi setengah jalan; `export` menyalin chat tanpa `log.jsonl`. `doctor` global (cek binary/keychain/saldo) belum ada.

### Fase 3: Rilis

- ☑ **T13 Harness:** `internal/harness` — lint arsitektur (`history`/`credits` ↛ `registry`/`tokenstore`), secret scan (pola kredensial nyata; fixture `fake-*` lolos), docs check, larangan path home asli di `_test.go`. `TestRepositoryPassesHarness` menjalankan semuanya atas repo, plus `make harness`.
- ☑ **T14 Docs:** README ditulis ulang (migrasi dari Rust, run paralel, shared history + catatan privasi korelasi, rename, saldo + catatan privasi, daftar perintah), ADR-0001/0002/0003/0004/0005 lengkap, `docs/internals/README.md` ada.
- ☑ **T15 Release (v0.1.0 dan v0.1.1 sudah dirilis):** `scripts/release-build.sh` (6 target, CGO off, `-trimpath`, ldflags Version/Commit/Date, tar.gz/zip, `checksums.txt`), `version`/`--version`/`-V`, npm satu paket universal `freebuff-auth` (binary per platform dibundel, tanpa `postinstall`, tanpa `optionalDependencies`), `.github/workflows/release.yml` (tag `v*` → test 3 OS → GitHub Release → npm publish dengan trusted publishing/OIDC, tanpa `NPM_TOKEN`). Rilis berikutnya (v0.1.2) tetap butuh izin user untuk push/tag. Lihat `docs/RELEASING.md`.
- ☐ **T16 Uji manual nyata** (M1–M6) di salinan profil (butuh izin user).

## Verifikasi

```shell
make verify        # vet + test (unit + integrasi fake), di sandbox
make e2e           # go test -tags e2e ./e2e/... (J1–J16), di sandbox
make verify-full   # verify + e2e + lint arsitektur + build 3 OS
```

Uji manual pada **salinan** profil (`FREEBUFF_AUTH_HOME=$TMP/fa`, salin 2 profil asli; keychain asli dipakai, jadi salin juga item keychain-nya, atau login ulang di profil uji):

- **M1** `run -a A` dan `run -a B` di dua terminal, satu prompt masing-masing. Kredit tercatat di akun yang benar, dan tidak ada sesi yang saling ambil alih.
- **M2** `history enable`, lalu `/history` di A menampilkan chat B.
- **M3** `run -a B -- --continue <chat A>`, lalu kirim satu prompt. Tidak boleh ada error server. Bila ditolak, aktifkan fallback read-only (risiko R-b) dan catat di Decision log.
- **M4** `freebuff` langsung tanpa wrapper setelah `switch` memakai history bersama.
- **M5** `rename` saat sesi berjalan, lalu `list` dan `sessions` menampilkan nama baru.
- **M6** `credits --all` dan `list` terhadap `codebuff.com` asli (dengan izin user). Angka harus sama dengan yang ditampilkan Freebuff (`/usage` atau panel sesi) untuk akun yang sama. Pastikan sesi Freebuff yang sedang berjalan tidak terganggu (tidak keluar, tidak ada takeover). Bila respons berbeda dari tipe di Context, perbarui parser dan catat di Decision log.

## Pemulihan data user (R3, runbook untuk user)

Kondisi 2026-11-28: terdaftar 1 akun; ada 8 dir profil untuk 5 user unik (beberapa user punya 2 dir, yaitu hasil login ulang). Langkah:

1. Backup dulu: salin `~/.config/freebuff-auth` dan `~/.config/manicode/credentials.json` ke tempat aman.
2. Untuk setiap user unik, pilih dir profil dengan `credentials.json` terbaru yang punya item keychain (`cmdkey /list | findstr freebuff-cli`), lalu `freebuff-auth import <dir> --alias <nama>`.
   - Perhatian: `import` di versi Rust **dan** Go saat ini juga menyalin kredensial ke dir live.
3. `freebuff-auth list`, lalu `switch` ke akun yang biasa dipakai.
4. Dir duplikat jangan dihapus sampai semua akun terbukti bisa `run`.

## Risks

- **R-a Korelasi akun di sisi vendor** lewat `traceSessionId`; juga bisa bersinggungan dengan ToS multi-akun. Mitigasi: opt-in, peringatan saat enable, fresh-trace default aktif. Sesi paralel dari satu IP/device tetap terlihat oleh vendor; itu di luar kendali tool.
- **R-b Server menolak resume lintas akun.** Risikonya rendah (tanpa runId lama). Fallback: mode "read-only share" (riwayat terlihat; resume dari akun lain membuat chat baru dengan konteks `chat-messages.json`).
- **R-c Chat BYOK** tidak bisa lintas akun. `doctor` memberi peringatan.
- **R-d Satu chat di-resume di dua sesi paralel** akan saling menimpa `run-state.json` (perilaku Freebuff sendiri). Mitigasi: concurrent chat guard ([ADR 0006](../../adr/0006-concurrent-chat-guard.md)): tolak saat launch (default) atau `--fork`; watcher selama sesi menyimpan cabang yang tertimpa sebagai fork; `history conflicts`.
- **R-e Layout Freebuff berubah.** Bergantung hanya pada `projects/` sebagai dir opaque dan nama folder chat; `doctor` mendeteksi.
- **R-f Junction + OneDrive/antivirus.** Store tetap di `%USERPROFILE%\.config`.
- **R-h Endpoint saldo internal/tak terdokumentasi** dan bisa berubah. Mitigasi: parser toleran, `n/a` alih-alih crash, fallback `--source usage`, `doctor` melaporkan bentuk respons tak dikenal.
- **R-i GET session ternyata punya efek samping** di server (misal tercatat sebagai heartbeat atau aktivitas). Mitigasi: tanpa header instance/heartbeat; M6 memverifikasi; bila ada efek, `list` default ke cache saja (`credits.in_list=false`) dan dicatat di Decision log.
- **R-j Korelasi akun lewat polling saldo** dari satu IP. Mitigasi: TTL cache, tanpa polling di latar, opt-out `credits.in_list=false`, disebut di README.
- **R-k Pool harian dibagi per device**, jadi angka per akun bisa menyesatkan. Mitigasi: tampilkan `daily.note` dari server apa adanya.
- **R-g Test/tooling menyentuh data asli** (sudah terjadi). Mitigasi: Fase R, sandbox guard, backup otomatis.

## Acceptance criteria

- [x] Fase R selesai; `make verify` gagal bila ada paket tanpa test atau path home asli.
- [x] `accounts.json` kompatibel dua arah dengan Rust v0.2.0 (`TestJ1_RustGoldenRegistry`, `TestJ10_DisableRollsBack`).
- [ ] Semua perintah Rust ada dengan output setara (golden).
- [x] Windows, Linux, macOS (CI); `freebuff.exe` terdeteksi (CI `test (ubuntu|windows|macos)` hijau di run rilis v0.1.3 #46196304673; `freebuff-auth setup` menemukan `freebuff.exe` 0.2.38 di Windows user, 2026-11-29). Keychain sesuai T0 masih bagian dari uji manual M1–M6.
- [x] `run -a` paralel tanpa mengubah state global (`TestJ4_J5_ParallelRunsAndSwitch`, `TestJ8_ParallelRunsInSharedMode`; M1 belum).
- [x] `rename` bekerja di CLI dan picker, dengan collision ditolak (`TestJ3_RenameAndCollision`; M5 belum).
- [x] Shared history: enable tanpa kehilangan chat (`TestJ6_EnableSharedHistory`, `TestJ13_CrashDuringMigration`); terlihat dan bisa di-resume lintas akun (`TestJ7_ResumeAcrossAccounts`, `TestJ8_ParallelRunsInSharedMode`, `TestJ9_NewAccountInheritsHistory`; M2/M3 belum); disable mengembalikan data (`TestJ10_DisableRollsBack`); mode sync setara (`TestJ11_SyncMode`, `TestJ11_FallbackWhenLinksUnavailable`).
- [x] Paket history tidak menyentuh kredensial (`TestJ12_SecurityBoundaries` + lint harness).
- [x] `list` menampilkan kolom Bucks per akun, toleran terhadap gagal/timeout/401, dengan `--no-credits` tanpa network; `credits` menampilkan detail (`TestJ14_J16_BucksColumnAndTokenSafety`, `TestJ15_CacheAndOffline`; M6 belum).
- [x] Request saldo hanya GET tanpa header sesi, dan token tidak pernah bocor (`TestJ16` di `TestJ14_J16_BucksColumnAndTokenSafety`, `TestFetch_FallsBackToUsageWhenSessionMissing`).
- [x] `make verify-full` hijau di CI 3 OS: CI menjalankan isi verify-full (vet, `sandbox.sh go test ./...`, harness, npm test) di tiga OS; `make release-check` (verify-full + dist + npm) hijau lokal untuk v0.1.3. Log: GitHub Actions run #46196304673.

## Rollback

- Biner: kembali ke Rust v0.2.0; `accounts.json` tetap v1, dan `config.json`/`run/`/`shared/` diabaikan Rust.
- History: `history disable`, atau restore `backups/history-<ts>.tar.gz`.
- Registry: `backup restore backups/registry-<ts>.json`.
- Saldo: `config.json credits.in_list=false` mematikan network di `list`; `cache/credits.json` boleh dihapus kapan saja.

## Decision log

| Date | Decision | Rationale |
|---|---|---|
| 2026-11-28 | Shared history via link `projects/`, fallback merge | Freebuff hanya membaca file lokal |
| 2026-11-28 | Allowlist `projects/` + `message-history.json` | `device-key.json` = private key per akun |
| 2026-11-28 | Shared history opt-in, fresh-trace default aktif | Kurangi korelasi akun |
| 2026-11-28 | `accounts.json` tetap v1; setting baru di `config.json` | Rollback ke Rust |
| 2026-11-28 | Binary `freebuff-auth`/`freebuff-switch` | Drop-in |
| 2026-11-28 | `run -a` tidak mengubah state global; sesi dilacak di `run/<pid>.json` | Paralel aman, `remove`/`disable` bisa menolak saat berjalan |
| 2026-11-28 | Rename = alias; dir profil tidak dipindah | Item keychain di-key oleh path `credentials.json` |
| 2026-11-28 | Sandbox guard + backup registry otomatis + larangan paket tanpa test | Insiden smoke test pada data asli |
| 2026-11-28 | CLI dipecah: app.go, command_spec.go, cmd_*.go, json_output.go, picker.go | Implementasi T6 (dipertahankan) |
| 2026-11-28 | `registry/helpers.go`, `registry/register.go` | Implementasi T5 (dipertahankan, perlu test) |
| 2026-11-28 | Saldo dari `GET /api/v1/freebuff/session` (field `freebucks`), bukan `/api/v1/usage` | Itu yang dipakai client Freebuff untuk Freebucks; `/usage` = kredit Codebuff lama, jadi fallback saja |
| 2026-11-28 | GET polos tanpa header heartbeat/instance/device | Heartbeat menghilangkan saldo; header sesi bisa terlihat sebagai aktivitas; device key tetap tidak disentuh |
| 2026-11-28 | `list` fetch saldo default (paralel, timeout, cache TTL 60 dtk) dengan opt-out | Permintaan user: lihat bucks per akun di `list`; kegagalan tidak boleh memblok tabel |
| 2026-11-28 | Picker hanya pakai cache saldo | Picker harus instan |
| 2026-11-28 | `verify-full` = verify + harness + e2e + cross-vet + smoke + docs; semua target yang menjalankan binary/test lewat `scripts/sandbox.sh` (TMP juga di dalam sandbox); smoke hanya perintah read-only | Makefile lama masih menjalankan `switch`/`rotate`/`remove --yes` di luar sandbox setelah blok sandbox |
| 2026-11-28 | `current` tanpa akun aktif = error exit 3 (`no_active`), JSON `{ok:false,error:{code,message}}` | Paritas Rust (`manager.selected()?`); versi Go sempat exit 0 dengan error JSON bersarang |
| 2026-11-28 | Rilis tanpa GoReleaser: `scripts/release-build.sh` + `gh release` | Bisa diuji lokal tanpa tool tambahan; 6 target statis tanpa cgo sudah cukup |
| 2026-11-28 | npm: paket utama + paket per-platform via `optionalDependencies` (pola esbuild), tanpa postinstall | Jalan dengan `--ignore-scripts`, tidak ada download saat instal, versi terkunci sama persis |
| 2026-11-28 | Nama npm `freebuff-auth` dan `freebuff-auth-<os>-<arch>` (tanpa scope) | Semua kosong per 2026-11-28; scope `@mahdyarief` butuh akun/org npm dengan nama itu |

## Completion

Diisi saat pindah ke `completed/`. Status 2026-11-28: **belum selesai** — menunggu T8b (J1, J6–J13), T15, T16, R3.

- Commit/tag: `24902c9`, `9bf1c70` (belum ada tag rilis).
- Verification result: `make verify` hijau (vet + 16 paket `ok`), `make harness` hijau, `make e2e` hijau (J2–J5, J14, J16), `GOOS=linux|darwin|windows go vet ./...` hijau.
- Residual risk:
  - Mode `sync` hanya menggabungkan `message-history.json`; penyalinan chat dua arah saat mode sync belum diuji (link mode yang dipakai default).
  - Skenario Rust golden (J1) dan e2e history (J6–J13) belum otomatis.
  - Test berjalan di Windows saja; matriks CI 3 OS belum pernah dieksekusi di GitHub.
  - T15/T16 menunggu izin user; R3 (pemulihan data) tetap tugas user.
