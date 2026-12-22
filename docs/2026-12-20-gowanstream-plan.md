# GoWanStream v0.1 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.
> Pola user (AwanDesa): implementer → reviewer segar → fixer →
> re-reviewer sampai bersih per task/area, laporan tiap tahap selesai
> di chat ini, loop reviewer dibatasi scope (temuan eksotis di luar
> scope = minor diketahui, tidak memblokir).

**Goal:** Panel self-hosted Go satu binary untuk live RTMP video
pre-recorded: aset, playlist, live, jadwal — engine kokoh, UI slate.

**Architecture:** Go stdlib `net/http` + `html/template` embed,
SQLite pure-Go, satu supervisor goroutine per stream dengan nomor
generasi, scheduler satu goroutine tick 15 detik, SSE untuk status.

**Tech Stack:** Go (versi stabil terbaru saat mulai), modernc.org/sqlite,
golang.org/x/crypto (argon2id), ffmpeg/ffprobe eksternal, Docker
multi-arch GHCR, GitHub Actions.

**Spec:** `docs/2026-12-20-gowanstream-design.md` (disetujui user
2026-12-20, termasuk 10 keputusan perilaku §12).

## Global Constraints

- Tanpa Next.js, tanpa Postgres, tanpa framework frontend/build JS.
- Env wajib: tidak ada. Default addr `:8080`, data `./data`.
- Warna UI persis: latar `#0F172A`, permukaan `#1E293B`/`#243143`,
  border `#334155`, Video `#4ADE80`, Audio `#F472B6`, muxing kelak
  `#DB2777`. Tanpa neon/glow, tanpa garis aksen kiri tebal.
- Stream key terenkripsi AES-256-GCM, tidak pernah utuh di UI/log.
- Stop harus membunuh proses sungguhan; generasi basi tidak boleh
  menghidupkan stream; stop manual menang atas scheduler.
- Bahasa UI: Indonesia, keterangan fitur kalimat sederhana.
- Go belum terpasang di VM Muse: pasang toolchain di
  `~/workspace/tools/go` (bukan /usr/local) pada Task 1, atau andalkan
  CI; tes lokal wajib jalan sebelum klaim selesai.

## Review Focus

1. Stop/restart tepat saat ffmpeg mati sendiri atau retry berjalan —
   tidak boleh ada dua proses, tidak boleh bangkit lagi.
2. Server restart di tengah live terjadwal — reconcile benar, tidak
   ada proses yatim, tidak ada run dobel.
3. Upload besar terputus di tengah lalu resume — file utuh, disk
   penuh ditolak bersih tanpa file parsial yatim.
4. Jadwal lintas tengah malam + pola hari + timezone — run berikutnya
   benar, tumpang tindih tertolak.
5. Stream key bocor lewat log ffmpeg, pesan error, atau riwayat —
   redaksi di semua jalur keluar.

---

### Task 1: Fondasi repo + toolchain + CI kerangka

**Files:** `go.mod`, `cmd/gowanstream/main.go`, `internal/config/`,
`.github/workflows/ci.yml`, `README.md`, `.gitignore`
**Interfaces:** `config.Load() (Config, error)` — Addr, DataDir,
Secret, TZ dari env dengan default desain §3.

- [ ] Pasang Go di `~/workspace/tools/go`, verifikasi `go version`
- [ ] Tes config default + override env, jalankan, gagal dulu
- [ ] Implementasi config + main yang menyalakan HTTP server kosong
      dengan `/healthz`
- [ ] CI: go vet + go test + build linux amd64/arm64
- [ ] Commit lokal (repo GitHub dibuat Task 12, push sekali jalan)

### Task 2: Database + migrasi + settings

**Files:** `internal/db/`, `internal/db/migrations/0001_init.sql`
**Interfaces:** `db.Open(path) (*sql.DB, error)` WAL + foreign_keys;
`db.Migrate(db) error`; settings get/set typed.

- [ ] Tes migrasi dari kosong + idempotent jalan dua kali
- [ ] Skema semua tabel desain §4 + `schedules.days` (bitmask hari)
      + `streams.owner` (manual/jadwal) + `runs`
- [ ] Commit

### Task 3: Auth, setup, sesi, CSRF

**Files:** `internal/auth/`, `internal/web/` (middleware, template
dasar, layout slate, sidebar + nav bawah HP)
**Interfaces:** `auth.HashPassword/Verify`, session cookie HttpOnly,
`web.RequireAuth`, token CSRF per sesi.

- [ ] Tes: setup hanya saat belum ada user; login salah ditolak;
      ganti password mencabut sesi lain; POST tanpa CSRF ditolak
- [ ] Halaman setup/login + layout panel kosong semua menu
- [ ] Screenshot layout ke user sebelum lanjut jauh (cek warna)
- [ ] Commit

### Task 4: Aset — upload chunked + probe + kesiapan

**Files:** `internal/assets/`, `internal/probe/`, halaman Aset
**Interfaces:** `assets.Upload` (init/chunk/complete, offset server),
`probe.Probe(path) (MediaInfo, error)`, `assets.Readiness(info)
(bool, []string)`.

- [ ] Tes resume chunk, chunk dobel/hilang, batas ukuran, sisa disk,
      file palsu ditolak, tabrakan nama mustahil
- [ ] Worker probe antrean terbatas; thumbnail video; badge
      READY/BELUM READY + alasan
- [ ] Folder satu tingkat, tab Video/Audio/Gambar, daftar lebar,
      drag-drop banyak file + progres
- [ ] Guard hapus aset dipakai playlist/stream/jadwal (pesan pemakai)
- [ ] Commit

### Task 5: Playlist + tujuan

**Files:** `internal/playlists/`, `internal/destinations/`, halaman
Playlist + bagian Tujuan di Live
**Interfaces:** CRUD + urutan item; `destinations.ValidateRTMP(url)`
tanpa userinfo/query; key enkripsi/dekripsi + tampil 4 char terakhir.

- [ ] Tes validasi RTMP wajar, enkripsi roundtrip, key tak tampil utuh
- [ ] Playlist urut/acak + loop, peringatan item tidak kompatibel
- [ ] Guard hapus playlist/tujuan yang dipakai stream
- [ ] Commit

### Task 6: Engine stream (supervisor)

**Files:** `internal/engine/`
**Interfaces:** `engine.Manager.Start/Stop/Restart(streamID, owner)`,
status + event channel untuk SSE, ring buffer log teredaksi.

- [ ] Tes state machine dengan ffmpeg asli file pendek: start→live→
      stop proses benar-benar mati; stop saat starting/retrying;
      start dobel ditolak; generasi basi diabaikan
- [ ] Concat demuxer + stream_loop + acak saat start; aset tunggal
      loop on/off; selesai alami exit 0 tanpa retry
- [ ] Retry backoff 5/15/30/60 maks 5, reset sesudah stabil 5 menit
      (durasi stabil bisa di-inject untuk tes)
- [ ] stderr dikuras ke ring buffer, redaksi key; tes stderr banjir
      file panjang tidak deadlock; `-progress` untuk bitrate/uptime
- [ ] Satu tujuan satu live bersamaan ditolak
- [ ] Commit

### Task 7: Halaman Live + SSE + riwayat

**Files:** `internal/web/` halaman Live/Riwayat, endpoint SSE
**Interfaces:** SSE event status/log per stream; runs tercatat tiap
live (mulai/selesai/hasil/alasan tanpa key).

- [ ] Tes riwayat tercatat untuk selesai/dihentikan/gagal
- [ ] Start dengan peringatan keras bila BELUM READY/tidak kompatibel
- [ ] Edit stream/playlist/tujuan saat live berlaku start berikutnya,
      dinyatakan di UI
- [ ] Commit

### Task 8: Jadwal + scheduler

**Files:** `internal/scheduler/`, halaman Jadwal
**Interfaces:** `scheduler.NextRun(schedule, now)`, tick 15 detik,
kepemilikan run manual vs jadwal.

- [ ] Tes NextRun sekali/harian+pola hari lintas tengah malam, zona
      waktu aplikasi, tumpang tindih stream sama ditolak
- [ ] Stop manual menang; start manual membuat run jadwal dilewati;
      failed tidak di-start ulang; terlewat >10 menit dilewati,
      ≤10 menit mulai sisa durasi; jadwal tidak memaksa loop
- [ ] Nonaktif/hapus jadwal saat live menghentikan stream run itu;
      edit berlaku run berikutnya
- [ ] Commit

### Task 9: Reconcile boot + beranda + notifikasi + pengaturan

**Files:** `internal/engine/reconcile.go`, halaman Beranda/Pengaturan
**Interfaces:** boot membersihkan status basi, memulai ulang jadwal
dalam jendela; lonceng hanya gagal 24 jam berbadge.

- [ ] Tes reconcile: live basi → stopped; jadwal dalam jendela →
      mulai; stop manual sebelum restart tidak dihidupkan lagi
- [ ] Beranda papan kendali + status server ringkas; pengaturan
      timezone/batas upload/ganti password
- [ ] Commit

### Task 10: QA menyeluruh lokal

- [ ] Semua tes hijau lokal + di CI; cek tes penting benar-benar
      jalan, bukan ter-skip
- [ ] QA panel tiap menu (browser): form, modal, upload contoh,
      live ke RTMP lokal (server RTMP tes), jadwal pendek
- [ ] Screenshot semua halaman desktop + HP ke user, perbaiki slop
- [ ] Commit perbaikan QA

### Task 11: Docker + compose + install.sh

**Files:** `Dockerfile`, `compose.yml`, `install.sh`
- [ ] Image multi-arch, ffmpeg di dalam, bind 127.0.0.1 default,
      volume data, healthcheck
- [ ] install.sh idempotent; uji simulasi Docker install + update
      (secret/data tidak berubah)
- [ ] Trivy gate HIGH/CRITICAL ada fix
- [ ] Commit

### Task 12: Repo publik + rilis v0.1.0 + QA user

- [ ] Buat repo publik awanservers/GoWanStream, push sekali jalan,
      pastikan token GitHub mencakup repo baru
- [ ] Tag v0.1.0: CI hijau, image GHCR multi-arch, binary rilis,
      Release notes
- [ ] Deploy QA (tempat/port diputuskan user, tidak mengganggu
      AwanStream :8080 yang jalan), QA panel di sana
- [ ] Laporan akhir + checklist; keputusan pakai/migrasi di user
