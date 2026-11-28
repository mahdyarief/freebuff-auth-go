# Exec plan: Satu chat dibuka oleh dua sesi (concurrent chat guard)

Status: ☑ selesai (v0.1.4-dev, 2026-11-29) · Dibuat: 2026-11-28 · Terkait: [history-e2e-and-gaps](2026-11-28_history-e2e-and-gaps.md) (C2b), ADR 0003, risiko R-d di [plan induk](2026-11-28_go-rewrite-and-shared-history.md)

## Masalah

Freebuff tidak mengunci chat. Setiap checkpoint, `saveChatState` (`cli/src/utils/run-state-storage.ts` di CodebuffAI/codebuff) menulis ulang **seluruh** `run-state.json` dan `chat-messages.json` dari memori proses, secara atomik lewat temp lalu rename. Bila dua sesi memegang chat yang sama:

```
A: load X (m1..m5)           B: load X (m1..m5)
A: kirim a6 → tulis m1..m5,a6
                              B: kirim b6 → tulis m1..m5,b6   ← a6 hilang dari disk
A: kirim a7 → tulis m1..m5,a6,a7                             ← b6 hilang dari disk
```

Kedua sesi bergantian menimpa satu sama lain (last writer wins). Proses yang terakhir menulis "menang", dan percakapan sesi lain hilang dari disk walau masih ada di memorinya. `--continue` berikutnya hanya melihat satu cabang.

Di mode shared history kemungkinannya jauh lebih besar, karena semua akun melihat chat yang sama. Hal ini juga bisa terjadi tanpa shared history: dua terminal dengan akun yang sama.

## Cara sebuah sesi bisa memegang chat X

| # | Jalur | Wrapper tahu? | Status sekarang |
|---|---|---|---|
| P1 | `run -a B -- --continue X` | Ya (argumen) | Dijaga `ensureChatUnused`, ditolak kecuali `--force` |
| P2 | `run -a B -- --continue` (tanpa id; Freebuff memilih chat dengan mtime `run-state.json`/`chat-messages.json` terbesar, lihat `getMostRecentChatDir`) | Bisa, bila wrapper me-resolve id dengan aturan yang sama | **Tidak dijaga** (`chatID == ""` langsung lolos) |
| P3 | Di dalam TUI: `/history`, lalu pilih X | **Tidak**. Proses anak memegang terminal; wrapper hanya melihat file | Tidak dijaga |
| P4 | `freebuff` langsung tanpa wrapper | Tidak | Tidak dijaga, di luar kendali |

Pencegahan saja tidak cukup, karena P3 dan P4 tidak bisa diblokir. Desainnya karena itu berlapis: **cegah yang bisa dicegah, deteksi dan selamatkan yang tidak bisa.**

## Desain

### L1: Cegah saat launch (P1, P2)

- P2 di-resolve ke id eksplisit oleh wrapper. Ini task C2b di plan history-e2e: aturannya meniru `getMostRecentChatDir`, yaitu `max(mtime run-state.json, chat-messages.json)` di `projects/<basename cwd>/chats/*`. Wrapper lalu meneruskan `--continue <id>`.
- Bila chat sedang dipakai sesi lain, ada tiga perilaku, dipilih lewat `config.json history.on_busy_chat`:

| Nilai | Perilaku |
|---|---|
| `refuse` (default) | Exit 6, dengan pesan dan hint untuk `--fork` atau `--force` |
| `fork` | Salin chat X ke chat baru X′ (L3), lalu jalankan `--continue X′`. Sesi lain tetap di X |
| `force` | Perilaku lama: biarkan, dengan risiko saling timpa |

- Flag per-run: `run --fork` dan `run --force` mengalahkan config.

### L2: Deteksi saat berjalan (P3, P4, dan kasus `--force`)

Selama proses anak hidup, setiap `run -a` menjalankan **chat watcher** di goroutine:

- Setiap `watch_interval` (default 2 s), cek mtime dan ukuran `chat-messages.json` di chat yang berubah sejak watcher mulai. Chat yang tidak berubah tidak dibaca.
- Bila sebuah chat berubah, baca `chat-messages.json`, lalu bandingkan dengan **snapshot terakhir** chat itu. Snapshot disimpan di `shared/.guard/<chatId>/`, atau `<profile>/.fa-guard/` bila history mati.
  - **Tidak ada divergensi:** versi baru adalah perpanjangan snapshot (urutan id pesan snapshot adalah prefix dari versi baru). Perbarui snapshot.
  - **Ada divergensi:** ada pesan di snapshot yang hilang dari versi baru. Itu tanda ada penimpaan. Selamatkan snapshot lewat L3.
- Pembanding memakai field `id` dari ChatMessage. Format id di Freebuff asli adalah `user-<ms>` atau `sys-<ms>`; format id pesan AI harus dipastikan dari source (task G0). Bila ada pesan tanpa `id`, pembanding jatuh ke `sha256(json pesan)`.
- Satu chat bisa diawasi beberapa watcher sekaligus (dua `run -a`). Koordinasinya lewat lock file `shared/.guard/<chatId>/lock` (`O_CREATE|O_EXCL`, berisi pid, dan stale bila pid mati). Hanya pemegang lock yang menulis snapshot dan fork. Yang lain hanya membaca.
- `run-state.json` ikut di-snapshot bersama `chat-messages.json` dari poll yang sama, supaya fork bisa di-resume dengan konteks model, bukan hanya transkrip.
- Batasan biaya:
  - snapshot hanya untuk chat yang berubah selama sesi ini;
  - chat > `guard.max_chat_bytes` (default 32 MB) dilewati, dengan peringatan di `history doctor`;
  - snapshot dihapus 7 hari setelah chat tidak berubah.

### L3: Selamatkan sebagai fork, bukan menimpa balik

Saat divergensi terdeteksi, cabang yang kalah (isi snapshot) ditulis sebagai **chat baru**:

- **Id fork:** format id Freebuff (ISO timestamp, `:` diganti `-`) dengan waktu saat fork. Id ini unik dan lolos `resolveRequestedChatDir`, yang hanya mensyaratkan basename tanpa separator.
- **Isi fork:**
  - `chat-messages.json` dan `run-state.json` diambil dari snapshot;
  - `traceSessionId` dihapus (fresh trace);
  - `chat-meta` **tidak** disalin. Menurut `chat-history.ts`, sidecar yang tidak cocok jatuh ke parse penuh, jadi aman.
- **Indeks:** `shared/conflicts.json` berisi `{forkId: {from: X, branchHead: <id pesan pertama setelah prefix bersama>, createdAt, sessions: [pid…]}}`.
- **Dedupe (mencegah fork berulang saat dua sesi terus bergantian menimpa):** cabang dikenali dari `branchHead`. Bila cabang dengan `branchHead` yang sama kalah lagi dengan isi yang lebih panjang, fork lama **diperbarui**, bukan dibuat fork baru. Satu pertengkaran antara A dan B menghasilkan paling banyak satu fork per cabang.
- Fork muncul di `/history` Freebuff dengan judul asli, karena `chat-title` ikut disalin. `freebuff-auth history conflicts` menampilkan daftarnya dan `--continue <forkId>`.

### L4: Beri tahu user

Proses anak memegang terminal, jadi wrapper **tidak** mencetak apa pun saat sesi berjalan, supaya TUI tidak rusak. Pemberitahuan baru ada setelah proses anak keluar:

```
! Chat "Refactor auth" was also written by another session (pid 4120).
  Your earlier version is saved as chat 2026-11-28T10-41-07.123Z.
  › freebuff-auth run -a work -- --continue 2026-11-28T10-41-07.123Z
```

- Pemberitahuan yang sama muncul di `history status` dan `history doctor`. Kolom SESSION di `list` menampilkan `running ×2 (same chat)` bila dua sesi terdeteksi menulis chat yang sama.

### Mode sync

`SyncOut`/`SyncIn` sudah punya "the loser is kept aside". Ini disatukan dengan L3: penyimpanan pihak yang kalah memakai fungsi fork yang sama dan tercatat di `conflicts.json`, sehingga hanya ada satu konsep konflik.

## Keputusan yang dipilih dan alasannya

| Keputusan | Alternatif yang ditolak | Alasan |
|---|---|---|
| Deteksi dari isi file (prefix id pesan) | Atribusi penulis per proses (handle file, ETW/inotify, patch Freebuff) | Tidak portabel atau butuh mengubah Freebuff. Isi file cukup untuk membuktikan ada yang hilang |
| Fork chat baru | Merge otomatis dua cabang ke satu transkrip | `run-state.json` menyimpan `sessionState` model. Menggabungkan dua state model tidak bermakna dan bisa merusak resume |
| Default `refuse` | Default `fork` | Tidak ada efek kejutan. User memilih fork secara sadar |
| Lock per chat, `O_EXCL` + pid | Satu lock global | Sesi di chat berbeda tidak saling menunggu |
| Tidak mencetak saat sesi berjalan | Notifikasi di tengah sesi | Output wrapper akan merusak tampilan TUI |

## Aturan keras

Berlaku semua aturan di [history-e2e-and-gaps](2026-11-28_history-e2e-and-gaps.md#aturan-keras-berlaku-untuk-semua-task): sandbox saja, tanpa token atau kredensial di output, TDD, commit kecil dengan path eksplisit, dan tanpa push/tag/release tanpa izin. Tambahan untuk plan ini:

- Watcher **hanya membaca** chat milik Freebuff. Watcher tidak pernah menulis ke folder chat yang sedang dipakai. Fork selalu ditulis ke folder baru.
- `internal/history` tidak boleh mengimpor `registry`/`tokenstore`. Kode guard ditaruh di `internal/history/guard.go`, atau paket baru `internal/chatguard` dengan aturan impor yang sama, ditambahkan ke lint harness.
- Lock dan snapshot ditulis atomik (`fsx`). Crash di tengah fork tidak boleh menghasilkan fork setengah jadi yang terlihat di `/history`: tulis dulu ke `chats/.tmp-<id>`, lalu rename.

## Tasks

Status: ☐ belum · ◐ sebagian · ☑ selesai dan terverifikasi. Kerjakan **setelah** C2b di plan history-e2e selesai, karena L1 bergantung padanya.

### Fase G0: Fakta dan fake

- ☑ **G0.1 Pastikan dari source Codebuff** (`gh api repos/CodebuffAI/codebuff/contents/<path>`):
  - format `id` semua varian ChatMessage (`cli/src/types/chat.ts`, pembuat pesan AI di `use-send-message.ts`);
  - apakah id stabil antar-checkpoint;
  - apakah pesan lama pernah diubah di tempat (streaming, edit, compaction);
  - apakah `/compact` atau ringkasan menghapus pesan lama.

  Bila compaction menghapus prefix, aturan "pesan snapshot hilang = penimpaan" akan salah positif. Rancang pengecualiannya (misalnya penanda compaction di run-state) dan catat di Decision log. **Jangan menebak.**
- ☑ **G0.2 Fake Freebuff yang realistis:**
  - `Message` diberi field `id` dan `variant` sesuai G0.1;
  - mode `FAKE_CHECKPOINTS=n` dan `FAKE_CHECKPOINT_MS=ms` menulis ulang chat utuh n kali dari memori, menambah satu pesan setiap kali, meniru `saveChatState`;
  - `FAKE_CHAT_SELECT=<id>` meniru P3 (pindah chat dari dalam TUI tanpa argumen `--continue`).

  Test unit fake.

### Fase G1: Pencegahan (L1)

- ☑ **G1.1** `config.json history.on_busy_chat` (`refuse|fork|force`, default `refuse`) beserta validasinya, plus flag `run --fork`. `--force` sudah ada. Test config dan parser flag.
- ☑ **G1.2 Fungsi fork** `history.ForkChat(src, opts) (forkID, error)`:
  - atomik (tmp lalu rename);
  - tanpa `traceSessionId`;
  - tanpa chat-meta;
  - mencatat ke `conflicts.json`.

  Unit test: isi byte-identik kecuali trace, crash di tengah tidak meninggalkan fork yang terlihat, dan id lolos aturan `resolveRequestedChatDir` (basename, tanpa `/` atau `\`).
- ☑ **G1.3** `run` dengan chat sibuk:
  - `refuse` → exit 6 dengan hint;
  - `fork` → `ForkChat`, lalu `--continue <forkId>`, dan `runs` mencatat `chat_id = forkId`.

  E2E: A sedang memegang X; B dengan `--continue X` dan B dengan `--continue` tanpa id, masing-masing diuji di ketiga mode.

### Fase G2: Deteksi dan penyelamatan (L2, L3)

- ☑ **G2.1 Pembanding cabang** `diverged(snapshot, current []Message) (lost []Message, branchHead string, ok bool)`.
  - Unit test tabel: perpanjangan normal, penimpaan satu pesan, penimpaan beberapa pesan, pesan tanpa id (fallback hash), file kosong, file rusak, dan kasus compaction dari G0.1.
- ☑ **G2.2 Watcher**: goroutine di `cmd_run` selama proses anak hidup. Isinya poll mtime/size, snapshot, lock per chat, dan batas ukuran. Watcher harus berhenti bersih saat proses anak keluar atau saat menerima sinyal.
  - Unit test dengan clock dan interval yang bisa diatur lewat env khusus sandbox `FREEBUFF_AUTH_TEST_GUARD_MS`.
- ☑ **G2.3 Dedupe fork** berdasarkan `branchHead`. Test: A dan B bergantian menimpa 5 kali; hasilnya paling banyak 1 fork per cabang, dan fork berisi versi terpanjang dari cabang itu.
- ☑ **G2.4 E2E ping-pong.**
  - Langkah: shared mode; A dan B memakai `--force --continue X` dengan `FAKE_CHECKPOINTS=5 FAKE_CHECKPOINT_MS=300` secara bersamaan.
  - Assert:
    - setelah keduanya selesai, gabungan pesan di X dan fork-nya memuat **semua** pesan dari kedua sesi;
    - `conflicts.json` berisi entri;
    - tidak ada file di folder X yang ditulis wrapper (cek lewat hash saat jeda, atau pastikan hanya fake yang menulis).
- ☑ **G2.5 E2E P3**: A memegang X; B diluncurkan tanpa argumen lalu `FAKE_CHAT_SELECT=X`. Deteksi dan fork harus berjalan sama seperti G2.4.
- ☑ **G2.6 Sync mode** memakai `ForkChat` untuk pihak yang kalah. Regresi: test sync yang sudah ada tetap hijau, dan konflik tercatat di `conflicts.json`.
  - Sudah dikerjakan di v0.1.2: `internal/history/fork.go` (`keepLoser`, `forkChat`, `messagesPrefix`, `conflicts.json` dengan dedupe per hash) dan migrasi `shared/conflicts/` di `doctor --fix`. G1.2 sebaiknya memakai ulang `forkChat`, bukan membuat fungsi baru. Sisa G2.6 di bawah ini hanya relevan bila ada perubahan.
  - Kondisi sebelumnya (commit `e19fa54`): salinan yang kalah disimpan di `shared/conflicts/<chatId>-<ts>/`. Lokasi itu tidak terlihat di `/history` dan tidak tercatat di indeks.
  - Ganti mekanisme ini, jangan dibiarkan berdampingan:
    1. pihak yang kalah di sync ditulis lewat `ForkChat`;
    2. `history doctor --fix` memigrasikan direktori lama `shared/conflicts/*` menjadi fork chat beserta entri `conflicts.json`;
    3. direktori lama baru dihapus setelah migrasi terverifikasi.
  - Test migrasi wajib ada.

### Fase G3: UX dan docs

- ☑ **G3.1 Pemberitahuan setelah proses anak keluar** (teks seperti di L4), lewat stderr. Untuk `--json`, field `conflicts` ditambahkan ke output `run`, bila `run` punya mode JSON; bila tidak, cukup ke `history status --json`.
- ☑ **G3.2 Perintah `history conflicts`** menampilkan tabel (FORK, FROM, TITLE, CREATED, SESSIONS) dan hint `--continue`. `history conflicts --clear <forkId>` hanya menghapus entri indeks, **bukan** chat-nya. `history doctor` melaporkan fork yang belum ditinjau, chat yang dilewati karena terlalu besar, dan lock basi.
- ☑ **G3.3 Kolom SESSION di `list`**: `running ×2 (same chat)` bila dua sesi live mencatat `chat_id` yang sama, atau watcher melihat penulis ganda.
- ☑ **G3.4 Docs:**
  - **ADR 0006** "Concurrent chat guard": isi masalah, lapisan L1–L4, dan tabel keputusan di atas;
  - **README**: subbagian "Two sessions, one chat" di bawah Shared history, berisi perilaku default, `--fork`, `history conflicts`, dan batasan bahwa `freebuff` langsung tanpa wrapper tidak terlindungi saat sesi berjalan, tapi tetap diperiksa pada `run` berikutnya;
  - **exec plan induk**: risiko R-d diperbarui dengan mitigasi ini.

## Verifikasi

```bash
bash scripts/sandbox.sh go test ./...
make e2e            # termasuk TestGuard_* (G1.3, G2.4, G2.5)
make verify-full
```

Kriteria selesai:

- tidak ada pesan yang hilang dalam skenario ping-pong (G2.4) maupun pindah chat di TUI (G2.5);
- default `refuse` mencegah P1 dan P2;
- watcher tidak pernah menulis ke folder chat milik Freebuff;
- harness hijau.

## Risiko

- **Salah positif karena compaction atau penghapusan pesan oleh Freebuff.** Mitigasi: G0.1 wajib selesai sebelum G2.1. Fork salah positif tetap tidak merusak apa pun, hanya menambah satu chat di `/history`.
- **Watcher terlewat versi antara dua poll.** Penulis yang tertimpa biasanya menulis lagi di checkpoint berikutnya (isi memorinya masih lengkap), jadi cabangnya terlihat lagi. Pesan yang benar-benar hilang tanpa checkpoint ulang hanya mungkin bila sesi keluar tepat setelah tertimpa. Untuk menutup celah itu, watcher melakukan poll terakhir saat proses anak keluar.
- **Chat besar (multi-MB) dibaca berulang.** Mitigasi: hanya dibaca saat mtime atau size berubah, dengan batas `max_chat_bytes`.
- **Lokasi snapshot berisi transkrip.** Permission-nya sama dengan store, 0700/0600. `history export` dan `disable` tidak menyalin `.guard/`.

## Decision log

| Date | Decision | Rationale |
|---|---|---|
| 2026-11-28 | Lindungi lewat cegah (launch) + deteksi isi file + fork | P3/P4 tidak bisa dicegah dari wrapper; isi file adalah satu-satunya sinyal portabel |
| 2026-11-28 | Default `on_busy_chat = refuse` | Tanpa perilaku kejutan; `fork` opt-in |
| 2026-11-29 | G0.1: pembanding memakai urutan **id** pesan, bukan isi | Isi pesan berubah di tempat (streaming, `isComplete`, collapse). Id stabil: `user-<ms>`, `sys-<ms>`, `ai-<ms>-<rand>` dll. |
| 2026-11-29 | G0.1: kehilangan yang **hanya** berisi pesan user tidak dihitung sebagai penimpaan | Freebuff sendiri menghapus pesan "steering" user saat interrupt lalu me-requeue-nya. Penimpaan cabang selalu ikut menghilangkan balasan AI; pesan user yang hilang ditulis ulang oleh sesinya sendiri. `/compact` tidak menghapus transkrip, `/new` pindah folder chat. |
| 2026-11-29 | Snapshot disimpan di memori watcher, bukan `shared/.guard/` + lock per chat | Tiap watcher hanya butuh versi yang ia lihat; dedupe antar-watcher sudah dijamin oleh lock indeks `conflicts.json` (`.conflicts.lock`) dan `branch_head`. Tidak ada salinan transkrip tertinggal di disk, jadi tidak perlu pembersihan 7 hari. |
| 2026-11-29 | Bare `--continue` di-resolve di **semua** mode (bukan hanya shared) dari folder profil | Satu akun di dua terminal juga bisa saling timpa; folder profil di mode link menunjuk ke store bersama, di mode sync sudah berisi hasil sync-in. |
| 2026-11-29 | Fork saat launch (`--fork`) tidak pernah di-dedupe | Dua `--fork` dengan isi sama harus mendapat chat berbeda, kalau tidak keduanya kembali memegang chat yang sama. |
| 2026-11-29 | Watcher bisa dimatikan dengan `history.guard: false` | Jalan keluar bila polling tidak diinginkan. |

