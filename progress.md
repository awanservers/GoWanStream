# GoWanStream — Ledger Progres

Pola AwanDesa: implementer → reviewer segar → fixer → re-reviewer
sampai bersih per task. Scope koordinator ini: Task 1–3 saja.
Repo lokal saja; TANPA repo GitHub/push/rilis/deploy (Task 12).

- Desain: docs/2026-12-20-gowanstream-design.md (disetujui user)
- Rencana: docs/2026-12-20-gowanstream-plan.md

## Task 1 — Fondasi repo + toolchain Go + CI kerangka
- ✅ Implementer: selesai 19:42 WIB. Go 1.27.5 terpasang di
  ~/workspace/tools/go, checksum SHA256 tarball resmi terverifikasi.
  config.Load + tes 5/5 PASS, main /healthz 200, graceful shutdown,
  CI kerangka, build amd64+arm64 lokal hijau. Belum commit.
- ✅ Reviewer: BERSIH, 0 mayor, 7 minor. Vet/test/healthz/secret
  tidak bocor terbukti sendiri oleh reviewer.
- ✅ Fixer: 4 minor murah beres (README dilunakkan, bind dulu baru
  log, .gitignore .env*/sqlite3, port 0 ditolak + tes). Vet/test
  hijau, healthz 200, port bentrok tanpa log "jalan".
  Minor ditunda tercatat: timestamp log belum TZ aplikasi,
  validasi secret (Task 5), timeout 30dtk vs upload/SSE (Task 4/7),
  komentar paket config masih menjanjikan file kunci otomatis.
- ✅ Re-reviewer: BERSIH. Minor sisa: *.sqlite3-journal belum
  ter-ignore (dampak kecil, DB di data/).
- ✅ Commit: 21a03b4 "Task 1: fondasi Go, config, healthz, CI kerangka"

## Task 2 — Database SQLite + migrasi + settings
- ✅ Implementer: selesai 19:48 WIB. modernc.org/sqlite v1.64.0,
  12 tabel, migrasi embed idempotent, settings typed, tes db 7/7 +
  config 5/5 hijau, build amd64/arm64, restart nyata migrasi tidak
  mengulang, integrity ok. Belum commit.
- ✅ Reviewer: BELUM BERSIH, 4 mayor ringan: SetTimezone("")→UTC
  diam-diam; env TZ vs settings dua sumber; runs.result belum bisa
  'dilewati'; schedules.days=0 lolos. Tes 12/12, FK/migrasi terbukti.
- ✅ Fixer: 4 mayor beres (timezone kosong/Local ditolak setter+
  getter, SeedTimezone env sekali lalu settings menang, runs
  'dilewati', days 1-127), tes baru hijau, boot Makassar→restart
  Jayapura settings tetap Makassar.
- ✅ Re-reviewer: BELUM BERSIH, 3/4 mayor beres. Residual: config
  tetap validasi TZ tiap boot sehingga DB lama + TZ invalid/kosong
  gagal boot padahal settings menang; cfg.Location jebakan env.
- ✅ Fixer ronde 2: config baca TZ mentah, cfg.Location dihapus,
  validasi hanya SeedTimezone DB segar, tes integrasi boot baru.
  19 tes hijau; probe DB lama TZ invalid/kosong/Local healthz 200,
  DB segar TZ invalid exit 1.
- ✅ Re-reviewer ronde 2: BERSIH, 19/19 tes, probe boot lengkap.
  Minor: timestamp log ikut env TZ, bukan settings (kosmetik).
- ✅ Commit: 8c5b2db "Task 2: SQLite, migrasi, settings timezone"

## Task 3 — Auth/setup/sesi/CSRF + layout panel slate
- ✅ Implementer: selesai 19:59 WIB. argon2id, sesi hash di DB,
  CSRF panel+pra-sesi, rate limit login, ganti password cabut sesi
  lain, layout slate 7 menu sidebar+nav bawah, izin data 0700/DB
  0600. Tes 34/34, curl setup→login→panel + CSRF 403 terbukti.
  Belum commit; screenshot belum (verifikasi akhir koordinator).
- ✅ Reviewer: BELUM BERSIH, 3 mayor: rate limit login bisa
  dilewati paralel + argon2 tanpa batas konkurensi + hard-lock
  IP bersama proxy; GET tak dikenal tampil Beranda 200 (catch-all);
  ganti password tidak merotasi token sesi ini. Tes 34/34.
- ✅ Fixer: 3 mayor beres. Limiter reservasi sebelum verify per
  username + jeda progresif maks 60dtk (bukan hard-lock) +
  semaphore argon2 maks 4; route /{$} + 404 Indonesia; ganti
  password rotasi token sesi atomik. Tes hijau + race, burst
  24 paralel = 4x401/20x429.
- ✅ Re-reviewer: BERSIH. Minor baru: eviction limiter bisa reset
  jeda tapi mahal (flood 4200 username), cap map lunak inflight,
  semaphore bocor bila argon panic (tak terjangkau input).
- ✅ Commit: 688566a "Task 3: auth, sesi, CSRF, layout panel slate"
- ✅ Verifikasi akhir koordinator: go vet + go test ./... hijau
  5 paket, /healthz 200, setup tanpa CSRF 403, setup→panel 200,
  6 menu lain 200, screenshot desktop+HP (beranda+pengaturan)
  di docs/screenshots/, layout slate bersih dinilai mata.

## Ringkasan Task 1–3: SELESAI BERSIH
- Task 1 commit 21a03b4, Task 2 commit 8c5b2db, Task 3 commit 688566a
- Berikutnya Task 4 (aset/upload) menunggu perintah parent/user.
- Belum: repo GitHub/push/CI nyata/rilis/deploy (Task 12),
  binary arm64 belum dijalankan, visual belum dinilai user.

## Task 4 — Aset: upload chunked + probe + kesiapan
- ✅ Implementer: selesai 2026-12-20 malam (belum commit, menunggu
  review). Migrasi 0002 (assets.probe_status, upload_sessions,
  asset_notices). Paket baru internal/probe (ffprobe isi sungguhan,
  GOP diukur dari paket keyframe, thumbnail ffmpeg) dan
  internal/assets (upload init/chunk/complete offset server:
  dobel/tumpang tindih aman, offset melompat 409+offset benar,
  resume via sesi tersimpan klien; batas settings + cek disk
  sebelum/selama chunk, cadangan 100 MiB; nama disk id acak;
  worker probe 2 antrean, status memproses→READY/BELUM READY+alasan;
  file palsu/jenis tidak cocok tab dihapus bersih baris+file+
  thumbnail dan alasannya tampil sebagai pemberitahuan "Upload
  ditolak" di halaman Aset + JS menunggu hasil probe; folder satu
  tingkat per jenis, hapus folder berisi = aset pindah ke tanpa
  folder; guard hapus menyebut playlist/stream/jadwal aktif;
  thumbnail auth + path traversal ditolak). Halaman Aset tab
  Video/Audio/Gambar slate persis, daftar lebar, drag-drop banyak
  file + progres per file, responsif HP. Timeout: Read/WriteTimeout
  global dimatikan, deadline per request (default 30 dtk, chunk
  3 menit per chunk) — SSE Task 7 wajib menghapus deadline tulis
  (tercatat di kode main + middleware).
- Tes: go vet bersih, go test ./... -count=1 hijau 7 paket (60 PASS
  termasuk subtes; baru: probe 6, assets 11, web aset 2 — resume/
  dobel/offset salah, batas ukuran, disk inject, palsu bersih,
  tabrakan nama, ffmpeg asli READY/bisu/GOP panjang/audio/gambar/
  sampul MP3, guard playlist/stream/jadwal, folder, CSRF/auth API,
  traversal). Race assets+web hijau, build windows/amd64 +
  linux/arm64 hijau (binary tidak dijalankan). Smoke server asli:
  setup→upload chunked video H264+AAC GOP2→probe READY, thumbnail
  200, restart bersih.
- Minor diketahui: reservasi disk antar-upload bersamaan belum ada
  (cek ulang tiap chunk menutup disk penuh bersih); chunk dobel
  ber-isi beda diterima sebagai sudah-terima (klien resume file
  yang sama); nama folder beda huruf besar/kecil dianggap beda;
  shutdown memotong chunk yang sedang jalan sesudah 10 dtk
  (resume menutupnya); visual halaman Aset belum dinilai user/
  screenshot belum dibuat.
- ❌ Reviewer segar 2026-12-20: BELUM BERSIH, 4 mayor.
  1. Chunk lambat >30 dtk responsnya mati (aset.go:536 write
     deadline dipasang sebelum body dibaca); probe drip 35 dtk:
     offset tersimpan 100 tapi klien EOF. JS failures hanya reset
     saat chunk 200 (aset.js:163,175), jadi uplink <~1,1 Mbps
     menyerah sesudah 11 chunk (~44 MiB) padahal offset maju.
  2. Error probe transien menghapus file bagus (worker.go:68-71):
     ffprobe tidak ada/timeout bukan ErrNotMedia tapi aset+file
     tetap dihapus + pemberitahuan; probe stub membuktikan baris
     hilang, file kosong. Binary tanpa ffmpeg = tiap upload
     terhapus, harus upload ulang sesudah ffmpeg dipasang.
  3. GOP salah untuk PTS ber-offset (probe.go:246,252): TS
     output_ts_offset 10, keyframe tiap 2 dtk, terukur GOP 11,4
     → BELUM READY alasan bohong; ekor juga kurang hitung sebesar
     start_time (TS normal 1,46) sehingga GOP ekor panjang bisa
     lolos READY palsu.
  4. Complete tidak idempotent (upload.go:318,357; aset.js:189):
     respons complete hilang di jaringan → sesi sudah terhapus,
     complete/status ulang 404, seret file sama = upload ulang
     penuh + aset dobel. Probe complete dobel = ErrNotFound.
  Minor: filter folder beda jenis/tidak ada tampil kosong padahal
  aset ada (aset.go:213, probe web); pemberitahuan ditolak permanen
  tanpa tanggal/tombol tutup di semua tab; badge READY + bar progres
  hijau juga untuk audio/gambar; antrean probe >256 = goroutine tak
  terbatas (worker tetap 2); map kunci sesi tak pernah dibersihkan;
  sesi kedaluwarsa masih bisa chunk sebelum cleanup (probe);
  nama file >200 rune ekstensinya terpotong lalu ditolak (probe);
  cleanup menyapu file rename-complete ber-mtime >1 jam di jendela
  sebelum insert (probe); reject probe gagal FK (dipakai saat
  probe) meninggalkan status memproses selamanya; pesan error mentah
  DB tampil di redirect form; daftar aset tanpa pagination.
  Terverifikasi sendiri: go vet bersih, go test ./... 7 paket hijau,
  -v probe 6/assets 11/web aset 2 PASS tanpa skip (ffmpeg ada,
  CI memasang ffmpeg), race assets+web hijau, build windows/amd64
  + linux/arm64 hijau; auth+CSRF semua 14 route aset, traversal,
  folder hapus tengah upload (SET NULL), chunk 17 MiB ditolak sesi
  utuh — semua terbukti kode/probe di salinan /tmp, repo asli tak
  diubah selain catatan ini.
- ✅ Fixer 2026-12-20: 4 mayor beres, tiap mayor tes regresi yang
  terbukti gagal sebelum fix (Go + harness Node /tmp untuk JS).
  1. Deadline tulis chunk baru dipasang sesudah chunk diproses
     (selama body dibaca deadline tulis middleware dihapus; deadline
     baca 3 mnt/chunk tetap membatasi slow-drip, terbukti tes).
     JS failures reset juga bila offset server maju (409/status),
     bukan hanya chunk 200.
  2. Error probe transien (ffprobe hilang/timeout/dll) tidak lagi
     menghapus aset: dipertahankan memproses + BELUM READY + alasan
     jelas, jalan keluar tombol "Periksa ulang"
     (POST /aset/{id}/probe-ulang) + antre ulang otomatis saat boot;
     hanya ErrNotMedia/jenis tidak cocok yang reject+hapus.
     Antrean probe kini dedupe per aset. Reject yang gagal FK juga
     mencatat alasan (tidak MEMPROSES bisu).
  3. GOP dinormalisasi start_time kontainer (awal = kf pertama −
     start_time, ekor = durasi − (kf terakhir − start_time)): TS
     output_ts_offset 10 kf 2 dtk kini READY (sebelumnya 11,4 BELUM
     READY), TS ekor 3,4 dtk tanpa kf kini BELUM READY (sebelumnya
     lolos 1,94). Sekalian thumbnail TS: output-seek +
     format=yuvj420p (mjpeg menolak limited-range).
  4. Complete idempotent: baris sesi dipertahankan ber-asset_id +
     completed_at sampai kedaluwarsa 24 jam (kolom ditambah di
     migrasi 0002 yang belum rilis/commit). Complete/status ulang
     mengembalikan aset yang sama (status: offset penuh + aset_id +
     selesai), chunk dobel sesudah complete aman, cleanup sesi
     kedaluwarsa tidak menyentuh aset. JS retry complete (jaringan
     putus/5xx) memeriksa status sesi; kunci localStorage
     dipertahankan sesudah complete sehingga seret file sama
     mengambil aset yang sudah jadi, dan dibuang bila sesi
     kedaluwarsa/aset dihapus/ditolak (upload baru).
  Minor sekalian: filter folder beda jenis/tidak ada menampilkan
  semua aset jenis itu; pemberitahuan ditolak ada tanggal+jam zona
  aplikasi + tombol Tutup (POST /aset/pemberitahuan/{id}/tutup).
  Tes: go vet bersih, go test ./... -count=1 hijau 7 paket (68 RUN
  termasuk subtes; 8 tes regresi baru), race assets+web+probe
  hijau, node --check aset.js + harness JS 4 skenario PASS
  (sebelum fix 3/3 FAIL). Belum commit, menunggu re-reviewer.
  Minor sisa tercatat: badge READY/bar hijau audio/gambar; antrean
  probe >256 goroutine tak terbatas; map kunci sesi tak dibersihkan;
  sesi kedaluwarsa masih bisa chunk sebelum cleanup; nama >200 rune
  ekstensi terpotong; cleanup vs file rename-complete mtime >1 jam;
  pesan error mentah DB di redirect form; daftar aset tanpa
  pagination; reservasi disk antar-upload; chunk dobel isi beda;
  folder beda huruf; shutdown memotong chunk (resume menutup);
  visual halaman Aset belum dinilai user. Catatan perilaku baru:
  file yang sama diseret lagi dalam 24 jam mengembalikan aset yang
  sudah ada (bukan salinan kedua); ganti nama file bila memang mau
  salinan.
- ✅ Re-reviewer segar 2026-12-20: BERSIH, 4/4 mayor + 2 minor
  (filter folder, pemberitahuan tutup) terbukti beres dengan probe
  sendiri di salinan /tmp + server asli, bukan percaya laporan.
  1. Chunk lambat: server asli chunk dikirim 35 dtk (melewati
     deadline middleware 30 dtk) respons 200 offset 200; slow-drip
     (deadline baca dipersingkat di probe) ditolak, offset tidak
     maju, sesi sama tetap bisa chunk normal sesudahnya (resume
     tidak rusak). Harness Node aset.js asli: 15x chunk respons
     putus tapi offset server maju tetap selesai (failures reset),
     offset macet tetap menyerah >10 dengan pesan resume, 409
     offset maju juga mereset failures.
  2. Probe transien jalur nyata PATH tanpa ffprobe (bukan stub):
     aset bagus dipertahankan memproses+BELUM READY+alasan Periksa
     ulang, file utuh byte-per-byte, tanpa pemberitahuan ditolak;
     PATH pulih + Reprobe -> selesai READY + thumbnail tanpa
     upload ulang; Reprobe aset selesai ditolak sopan. File palsu
     + audio di tab video tetap terhapus bersih baris+file+
     thumbnail, 2 pemberitahuan, sesi selesai tidak menghidupkan
     aset (status selesai tanpa aset_id, complete ErrNotFound).
  3. GOP varian sendiri: TS offset 10 kf2 GOP 2,008 READY, offset
     3600 GOP 2,000 READY, TS normal READY, TS ekor 3,4 GOP 3,400
     BELUM READY, TS offset+ekor BELUM READY, MP4 kf2 READY, MP4
     ekor/GOP4 BELUM READY — semua sesuai.
  4. Complete idempotent: 8 complete paralel = aset sama, total 1
     aset; HTTP complete 3x + status selesai ber-aset_id + chunk
     dobel sesudah complete aman; abort sesi selesai hanya
     melupakan sesi (aset tetap); aset dihapus -> status selesai
     tanpa aset_id, complete ErrNotFound. JS: complete respons
     hilang diambil dari status sesi (tanpa upload/complete
     ulang), complete 500 retry tepat 1x lagi lalu sukses, seret
     file sama sesudah complete tanpa init/chunk/complete, sesi
     ditolak -> upload baru.
  Minor filter folder (beda jenis/tidak ada/rusak/negatif tampil
  semua, folder=0 tanpa folder, folder valid menyaring) dan
  pemberitahuan (tanggal+jam zona aplikasi, Tutup ber-CSRF,
  tanpa CSRF 403 notice utuh) terbukti probe web. Regresi scope:
  auth 401/303 + CSRF 403 semua 14 route aset terbukti probe
  enumerasi; folder dihapus tengah upload -> aset tanpa folder;
  resume/dobel/offset salah, batas, disk, guard hapus, traversal
  hijau di suite. go vet bersih, go test ./... -count=1 -v hijau
  7 paket 68 RUN tanpa skip (tes regresi baru benar jalan: assets
  transien/complete/TS, probe GOP offset/ekor, web chunk lambat/
  filter+notice/probe-ulang), race assets+web+probe hijau, build
  windows/amd64 + linux/arm64 hijau (tidak dijalankan), node
  --check aset.js bersih. Warna slate persis (#0F172A/#1E293B/
  #243143, video #4ADE80, audio #F472B6) dari variabel Task 3.
  Minor sisa: daftar fixer sebelumnya (badge/bar hijau audio/
  gambar, antrean probe >256 goroutine, map kunci sesi, sesi
  kedaluwarsa bisa chunk sebelum cleanup, nama >200 rune,
  cleanup vs mtime rename-complete, error DB mentah di redirect,
  tanpa pagination, reservasi disk antar-upload, chunk dobel isi
  beda, folder beda huruf, shutdown memotong chunk, visual belum
  dinilai user, file sama diseret lagi <24 jam = aset lama bukan
  salinan) plus temuan kecil re-reviewer: teks peringatan boot
  main.go masih "upload akan ditolak probe" padahal kini
  dipertahankan; slow-drip chunk dijawab 500 generik dan JS
  berhenti (pesan menyesatkan, resume manual menutup; chunk
  4 MiB >3 menit memang batas desain); seret ulang file yang
  gagal transien tidak memicu probe ulang sendiri (tombol
  Periksa ulang di daftar yang jalan); GOP ekor dihitung dari
  durasi kontainer sehingga audio jauh lebih panjang dari video
  (probe: video 6 dtk kf2 + audio 10 dtk) terukur GOP 6,0 BELUM
  READY — arah aman (bukan READY palsu), eksotis di luar scope.
  Belum commit, menunggu koordinator commit.

- ✅ Commit koordinator: 4dbf890 "Task 4: aset, upload chunked resume, probe, kesiapan" (re-reviewer BERSIH)

## Task 5 — Playlist + tujuan
- ✅ Implementer: selesai 2026-12-20 malam (belum commit, menunggu
  review). Tanpa migrasi baru (skema Task 2 cukup). Paket baru
  internal/playlists (CRUD nama/mode urut-acak/loop, item video saja
  audio/gambar ditolak jelas, posisi selalu rapat 1..n dalam
  transaksi, naik/turun + reorder penuh drag, guard hapus menyebut
  nama stream, hapus cascade item saja aset utuh) dan
  internal/destinations (ValidateRTMP rtmp/rtmps saja tanpa
  userinfo/query/fragment, host wajib, port 1-65535; stream key
  AES-256-GCM nonce acak tiap simpan, DB hanya nonce+ciphertext).
  Keputusan: item dobel BOLEH (dinyatakan di UI + tes); toleransi
  fps 1% (29.97~30 dan 23.976~24 satu kelompok, 25 vs 30
  diperingatkan); peringatan codec video/audio, resolusi, fps,
  item BELUM READY/memproses tampil jelas tanpa menghalangi simpan;
  kunci dari GOWAN_SECRET via HKDF-SHA256 (salt gowanstream, info
  "gowanstream stream-key v1") atau file secret.key acak 32 byte
  hex 0600 di data dir dibuat otomatis (O_EXCL, rusak ditolak jelas,
  izin diketatkan); secret env terisi <16 karakter ditolak di
  config.Load (boot) + NewCipher (minor fase 1 tertutup, pesan tanpa
  nilai secret). Key tampil hanya ••••+4 terakhir (key <8 semua
  tertutup), edit key kosong = tidak berubah, ganti eksplisit,
  DecryptKey internal saja tanpa endpoint, kunci berubah = mask
  tertutup + peringatan ganti key (halaman tetap jalan). Halaman
  Playlist penuh (daftar lebar, thumbnail/judul ellipsis/durasi
  total/badge, pencarian + filter folder pemilih video, drag JS
  vanilla + naik/turun tanpa JS) dan Live jujur stream menyusul +
  bagian Tujuan CRUD. Slate persis variabel Task 3, tanpa
  neon/garis kiri, HP responsif, CSRF+auth semua POST, nama
  ter-escape html/template, error non-validasi generik ke user
  (detail ke log). Sekalian teks peringatan ffmpeg main.go
  diluruskan (upload dipertahankan BELUM READY, bukan ditolak).
- Tes: go vet bersih, gofmt bersih, go test ./... -count=1 hijau
  9 paket (84 tes PASS; baru playlists 4, destinations 6, web
  playlist/live 4, config secret 1 — validasi RTMP terima/tolak,
  roundtrip + ciphertext tanpa key + nonce beda + file kunci 0600
  konsisten restart + secret pendek ditolak, key tak tampil utuh
  di halaman/redirect, CRUD+urutan+mode/loop, audio ditolak,
  peringatan muncul/tidak, guard playlist/tujuan baris stream
  langsung di DB, CSRF/auth 11 route, injeksi nama playlist).
  Smoke server asli: secret pendek gagal boot jelas, setup→tujuan
  (mask ••••4321, key utuh tidak tampil, plaintext tidak ada di
  folder data, secret.key 600)→playlist; screenshot desktop+HP
  playlist + desktop live dinilai mata bersih (di /tmp, belum
  dinilai user). Belum commit/push/rilis/deploy.
- Minor/belum terbukti: drag JS belum dites browser sungguhan
  (node --check + endpoint reorder teruji; naik/turun tanpa JS
  jalan); daftar playlist tanpa pagination (semua playlist + item
  dimuat satu halaman); pemilih video satu daftar global mengikuti
  saringan, bukan per playlist; ganti GOWAN_SECRET sesudah ada
  tujuan = key lama tidak terbaca sampai diisi ulang (dinyatakan
  di UI); visual belum dinilai user.
- ❌ Reviewer segar 2026-12-20: BELUM BERSIH, 1 mayor.
  1. Drag batal meninggalkan urutan tampilan bohong
     (static/playlist.js: dragover langsung insertBefore mengubah
     DOM, drop mengirim urutan; dragend tanpa drop — Esc, lepas di
     luar baris/di teks petunjuk — hanya menghapus class, tanpa
     memulihkan urutan asal atau reload). Harness Node DOM minimal
     menjalankan playlist.js asli: seret baris 1 ke bawah baris 3
     lalu dragend tanpa drop = tampilan 2,3,1, fetch 0, reload 0,
     nomor posisi basi; user mengira urutan baru berlaku padahal
     server tetap 1,2,3 sampai halaman dimuat ulang. Drop normal
     terbukti mengirim urutan (fetch 1). Perbaikan murah: dragend
     tanpa drop memulihkan urutan asal/reload + tes regresi.
  Terverifikasi sendiri (kode+probe di salinan /tmp, repo asli tak
  diubah selain catatan ini): go vet + gofmt bersih, go test ./...
  -count=1 -v hijau 9 paket 84 RUN/PASS 0 skip (baru playlists 4,
  destinations 7, web playlist/live 4, config secret 1 benar
  jalan), race playlists+destinations hijau, build windows/amd64
  + linux/arm64 hijau (tidak dijalankan), node --check bersih.
  Probe sendiri: RTMP terima rtmp/rtmps/host tanpa path/IPv6/
  underscore/port 01935 + normalisasi skema-host huruf kecil path
  utuh, tolak http/userinfo kosong/query+fragment kosong/tanpa
  host/port 0+65536+dobel/backslash/spasi-tab; peringatan
  23.976~24 dan 29.97~30 tanpa false alarm, rantai fps
  30/29.75/29.5 tetap diperingatkan, codec audio aac vs mp3,
  bisu vs aac (BELUM READY), memproses, BELUM READY tanpa
  menghalangi simpan; item dobel posisi rapat, audio/gambar
  ditolak, item playlist lain tak bisa dihapus/digeser, 20
  AddItem paralel semua sukses posisi rapat (satu koneksi DB),
  reorder+add paralel integritas rapat (reorder ditolak sopan
  "tidak lengkap"), guard playlist+tujuan menyebut dua stream,
  cascade item saja aset utuh; AES-256-GCM HKDF, nonce beda,
  plaintext key tidak ada di seluruh folder data (DB/WAL/file
  kunci), mask ••••+4 (pendek tertutup), edit kosong tak berubah
  termasuk saat kunci berubah (mask tertutup + KeyReadable=false,
  ganti eksplisit pulih), file kunci 0600 + file longgar 0644
  diketatkan + rusak ditolak tanpa ditimpa, secret <16 ditolak
  config+NewCipher tanpa membocorkan nilai, server asli secret
  pendek & file kunci rusak exit 1 pesan jelas, key tak tampil di
  halaman/redirect/log/error, DecryptKey hanya internal+tes tanpa
  endpoint; auth anon 303 + CSRF 403 semua 13 route baru, metode
  salah 404, injeksi nama playlist/tujuan/cari/galat ter-escape,
  cari+filter folder picker (folder audio/asing/rusak reset
  semua, folder=0 tanpa folder), thumbnail/ellipsis/durasi
  total/badge tampil, Live jujur "Fitur stream menyusul" tanpa
  tombol stream palsu, CSS baru hanya variabel slate Task 3
  (tanpa hex/neon/garis kiri baru).
  Minor: host FQDN titik akhir (a.rtmp.youtube.com.) dan IDN
  non-punycode ditolak; spasi tepi GOWAN_SECRET ikut HKDF
  (dihitung trim untuk panjang tapi tidak dinormalisasi, ganti
  spasi = kunci berubah, peringatan UI menutup); file kunci rusak
  membuat panel tidak boot sama sekali (pesan + jalan keluar
  jelas, bukan diam-diam menimpa); file kunci tanpa fsync + balap
  dua proses boot pertama bisa membaca file setengah tertulis;
  izin 0600 no-op di Windows; reorder >~1.300 item kena batas
  form 16 KiB; form buat/hapus playlist tidak mempertahankan
  cari/folder picker (ubah/tambah/geser mempertahankan); durasi
  total mengabaikan item yang durasinya belum diketahui; kata
  "sambungan antar lagu" padahal video; edit tujuan kunci tak
  terbaca + key kosong menjawab "Tujuan disimpan" (daftar tetap
  memperingatkan); daftar tanpa pagination + pemilih global +
  visual belum dinilai user (catatan implementer).
- ✅ Fixer 2026-12-20: 1 mayor beres. playlist.js menyimpan urutan
  asal saat dragstart; dragend tanpa drop (Esc/lepas di luar baris)
  memulihkan urutan DOM asal + nomor posisi tanpa reload/fetch.
  Drop normal tetap mengirim urutan (dragend sesudah drop tidak
  memulihkan); drop gagal non-200/jaringan memulihkan urutan asal
  + alert pesan gagal + reload (respons hilang bisa berarti server
  sudah menyimpan, reload memastikan urutan server). Seret baru
  ditahan selagi kirim urutan berjalan. Tes regresi JS disimpan di
  repo tanpa dependensi baru: internal/web/playlist_js_test.mjs
  (node:test + DOM minimal menjalankan playlist.js asli;
  `node --test internal/web/playlist_js_test.mjs`), 5 skenario:
  batal, drop sukses, seret saat menyimpan, drop gagal non-200,
  drop gagal jaringan. Terbukti gagal sebelum fix: batal + 2 drop
  gagal FAIL (tampilan 2,3,1 bohong), drop sukses PASS; sesudah
  fix 5/5 PASS. Minor murah sekalian: "sambungan antar lagu" →
  "sambungan antar video" (4x peringatan playlists.go). Minor
  lain reviewer dibiarkan tercatat. go vet bersih, gofmt bersih,
  go test ./... -count=1 hijau 9 paket, node --check playlist.js +
  tes JS bersih. Belum commit, menunggu re-reviewer.
- ✅ Re-reviewer segar 2026-12-20: BERSIH, 1/1 mayor drag batal
  terbukti beres sendiri, tanpa mayor baru dalam scope.
  `node --test internal/web/playlist_js_test.mjs` 5/5 PASS (batal
  pulih urutan+nomor tanpa fetch/reload, drop sukses kirim
  csrf+urutan dan dragend sesudahnya tak memulihkan, seret saat
  simpan ditahan, drop gagal non-200 dan jaringan pulih+alert+
  reload). Probe tambahan sendiri di /tmp (playlist.js asli, DOM
  2 daftar) 10/10 PASS: batal sesudah drop sukses pulih ke urutan
  baru bukan lama, batal sesudah dragover bolak-balik, drop posisi
  sama, drop dobel hanya 1 fetch, fetch sukses/gagal selesai
  sebelum dragend tak dirusak dragend, seret dari tombol ditolak,
  dragover/drop antar-playlist tak bocor + batal pulih, seret lagi
  sesudah simpan selesai terkirim (saving tak macet), saving per
  daftar (playlist lain bebas). Minor "antar lagu" terkonfirmasi
  hilang (4x "antar video" di playlists.go). Regresi scope sekilas:
  go vet bersih, go test ./... -count=1 hijau 9 paket; paket
  playlists+destinations+web+config -v 42 RUN/PASS 0 FAIL 0 SKIP
  (termasuk PlaylistLiveAuthCSRF, TujuanWebKeyTidakTampilUtuh,
  GuardHapusWebMenyebutStream, ValidateRTMP, enkripsi/mask key).
  Minor sisa: daftar reviewer sebelumnya (host titik akhir/IDN
  ditolak, spasi tepi secret, file kunci rusak panel tak boot,
  tanpa fsync/balap boot pertama, 0600 no-op Windows, reorder
  >~1.300 item batas form, form buat/hapus tak mempertahankan
  saringan picker, durasi total abaikan item belum diketahui,
  edit tujuan kunci tak terbaca + key kosong "Tujuan disimpan",
  tanpa pagination, pemilih global, visual belum dinilai user)
  plus kecil re-reviewer: tombol naik/turun/hapus tetap aktif
  selagi kirim urutan berjalan (klik saat itu balapan dengan fetch,
  tampilan akhir tetap urutan server sesudah muat ulang); fetch
  urutan tanpa timeout klien (jaringan macet = seret tertahan +
  tampilan belum terkonfirmasi sampai fetch gagal); nomor posisi
  ikut baris selama seret, baru rapi saat drop/batal. Belum
  commit, menunggu koordinator commit.

- ✅ Commit koordinator: f5b9c65 "Task 5: playlist dan tujuan RTMP terenkripsi" (re-reviewer BERSIH)

## Ringkasan Fase 2 (Task 4–5): SELESAI BERSIH
- Task 4 commit 4dbf890, Task 5 commit f5b9c65.
- Verifikasi akhir koordinator: go vet bersih, go test ./... hijau
  9 paket; server nyata data sementara: setup→login→upload chunked
  2 video H264+AAC GOP2 asli→probe READY→playlist 2 item→tujuan
  RTMP, key hanya tampil ••••4321 dan tidak ada plaintext di folder
  data. Screenshot aset+playlist desktop+HP di docs/screenshots/,
  dinilai mata bersih slate daftar lebar. Visual user belum dinilai.
- Berikutnya Task 6 engine stream menunggu perintah parent/user.

## Task 6 — Engine stream (supervisor)
- ✅ Implementer 2026-12-22: selesai lokal, belum commit (menunggu
  reviewer). Paket baru internal/engine (engine.go Manager+validasi+
  snapshot konfigurasi, supervisor.go state machine+proses,
  redact.go redactor streaming+ring log, proc_unix/windows.go
  process group) + wiring minimal web.Server (engine hidup,
  s.Engine() untuk Task 7/8, Close = shutdown engine bersih) dan
  main shutdown menghentikan stream sebelum log berhenti. Tanpa
  migrasi baru: skema Task 2 (streams.status/generation/owner/loop,
  runs.owner/schedule_id/result) sudah cukup. Tanpa halaman Live
  baru (Task 7).
- Keputusan desain: satu supervisor goroutine per stream, semua
  start/stop/restart/shutdown lewat channel-nya dan terserialisasi
  (perintah terakhir yang berlaku, tidak pernah dua ffmpeg);
  generasi persisten naik tiap start DAN stop, timer/callback/exit
  membawa generasi+attempt, yang basi diabaikan. Konfigurasi
  snapshot saat start (sumber, urutan acak, tujuan, URL, key di
  memori supervisor): edit saat live + retry tetap snapshot lama,
  restart membaca konfigurasi segar (dan restart yang konfigurasinya
  tidak valid/bentrok tidak menghentikan run lama). Live = frame
  progress pertama (-progress pipe fd 3 terpisah); starting tanpa
  frame >30 dtk = percobaan gagal di-retry. Retry backoff
  5/15/30/60/60 maks 5, stabil 5 menit mereset; semua durasi
  injectable via Options. Selesai alami loop-off exit 0 = run
  selesai tanpa retry; exit 0 saat loop = gagal. Stop: q stdin →
  SIGTERM process group → SIGKILL, stopped hanya sesudah Wait;
  stop stopped = no-op sopan, stop failed = mengakui jadi stopped.
  Satu tujuan satu live termasuk starting/retrying (klaim manager,
  klaim basi dibersihkan malas). Runs: satu run per start (retry di
  dalamnya), restart menutup run lama dihentikan + run baru; alasan
  di runs.error_message + streams.stop_reason, selalu teredaksi.
  Redaksi streaming menahan ekor yang mungkin awal key, jadi key
  terbelah antar-chunk dan URL utuh ber-key tidak bocor ke log/
  snapshot/run/DB. Validasi start menolak sumber kosong/bukan
  video/file hilang/key tak terbaca/ffmpeg hilang tanpa mengubah
  status; BELUM READY tetap boleh live (§12.7). Reconcile boot
  bukan Task 6: supervisor lahir stopped jujur apa pun status aktif
  basi di DB (generasi lanjut dari DB, start tidak ditolak, stop
  menulisnya stopped; failed tetap tampil failed), pembersihan
  massal + jadwal dalam jendela tetap Task 9. API Task 7/8
  didokumentasikan di komentar paket: Start/StartWithOptions
  (owner+schedule_id), Stop, Restart, Snapshot/Snapshots (status,
  generasi, owner, uptime, bitrate/frame/out_time, retry, PID,
  urutan putar, log teredaksi), Subscribe event transisi status
  (subscriber lambat melewatkan event, baca Snapshot ulang),
  Shutdown(ctx).
- Tes: 23 tes engine ffmpeg asli + RTMP server lokal ffmpeg listen
  (media terbukti byte/durasi file hasil server, bukan cuma proses
  hidup): start→live→stop PID+process group mati, start dobel
  ditolak, selesai alami tanpa retry, playlist loop melewati akhir
  daftar, acak teracak saat start (shuffle inject), concat nama
  spasi+kuotip, stop saat starting (TCP menggantung) dan retrying,
  generasi/timer basi disuntik + backoff lama tidak menghidupkan
  run baru, retry tujuan mati lalu hidup media mengalir lagi,
  retry habis→failed+run gagal tanpa key, reset sesudah stabil
  (inject 1,2 dtk), start-timeout retry→failed, satu tujuan dua
  stream ditolak saat retrying dan live, validasi (kosong/hilang/
  audio/key rusak/asing) tanpa run/status bergerak + BELUM READY
  boleh live, snapshot edit saat live retry tetap tujuan+playlist
  lama, restart run baru konfigurasi segar, stderr banjir debug
  tidak deadlock + ring terbatas, shutdown dua stream bersih,
  status basi boot, owner jadwal+schedule_id tercatat, video bisu
  tetap live, 24 perintah bersamaan terserialisasi, redactor per
  byte. go vet ./... bersih, gofmt bersih, go test ./... -count=1
  hijau 10 paket (engine 86 dtk), go test -race ./internal/engine/
  hijau (87 dtk), build windows/amd64 + linux/arm64 hijau (binary
  tidak dijalankan), tidak ada ffmpeg yatim sesudah tes.
- Minor/belum terbukti: belum live ke platform RTMP asli
  (YouTube/Facebook/Twitch) dan belum shutdown main dengan stream
  live lewat panel (belum ada UI start, Task 7); file concat
  sementara di /tmp bisa tertinggal bila server di-kill -9;
  kegagalan tulis status DB hanya dicatat log server (transisi
  berikutnya menulis ulang); hapus/edit stream yang sedang aktif
  harus diguard halaman Task 7 (engine tidak menolak edit DB
  langsung); key berisi karakter query (?&#) tidak di-escape ke URL
  (key platform normal tidak mengandungnya); suite engine ~86 dtk
  karena media realtime -re. Belum commit/push/rilis/deploy.

### Reviewer Task 6 (2026-12-22): BELUM BERSIH — 3 mayor
- Mayor 1 Windows mati total: -progress pipe:3 + cmd.ExtraFiles
  (supervisor.go:461,505) tidak didukung Windows (os/exec:
  StartProcess >3 file = EWINDOWS), jadi tiap start di Windows
  gagal meluncurkan lalu retry→failed, meski proc_windows.go ada.
  Build windows hijau tidak membuktikan jalan. Fix murah:
  -progress pipe:1 + cmd.Stdout (stdout memang kosong).
- Mayor 2 restart membekukan manager: startOrRestart memegang m.mu
  selama sup.command (engine.go:388,411), restart termasuk killProc
  sampai StopGrace+TermGrace (produksi maks 8 dtk). Probe ffmpeg
  bandel (abaikan q+SIGTERM, grace 1,5+1,5 dtk): Snapshot stream
  lain menunggu 2,80 dtk. Snapshot/Snapshots/Start/Stop/Shutdown
  stream lain ikut membeku; SSE Task 7 akan macet tiap restart
  stream yang tujuannya macet. Klaim tujuan harus atomik tanpa
  memegang kunci selama roundtrip perintah.
- Mayor 3 satu tujuan satu live (§12.8) bisa dilewati baris tujuan
  dobel: klaim per destination_id (engine.go:401-406), tidak ada
  UNIQUE URL/key di destinations. Probe: dua baris tujuan URL+key
  sama persis, dua stream start bersamaan sama-sama diterima
  (starting), tidak ada ErrDestinationBusy — ke platform asli dua
  publisher key sama saling menendang. Klaim per URL+key (hash)
  atau tolak tujuan dobel saat dibuat.
- Minor diketahui: live stall tanpa watchdog progress (probe:
  frame berhenti sesudah live, 3x StartTimeout tetap live retry=0;
  desain §6 hanya retry saat ffmpeg mati — pertimbangkan watchdog
  sebelum rilis); snapshot nama/destination basi sesudah edit DB
  saat stopped dan stream terhapus tetap mengembalikan snapshot
  lama (Snapshots() benar mengecualikannya); bitrate/frame dan
  LastError basi sesudah stop/selesai; key pendek (mis. "live"/"a")
  mengacak log karena semua kemunculan diredaksi + prefix key <4
  karakter bisa lolos saat Flush; key ?&# tidak di-escape (sudah
  dicatat implementer, probe live lokal jalan tapi nama stream
  terpotong di ?); URL ber-key terlihat di ps aux (argumen ffmpeg);
  timer/live event bisa terbuang bila channel penuh saat supervisor
  macet lama (mis. DB terkunci); killProc menunggu tanpa batas
  sesudah SIGKILL bila pipe dipegang proses cucu; Shutdown kedua
  langsung nil walau shutdown pertama timeout; main mematikan HTTP
  sebelum engine (SSE Task 7 akan membuat srv.Shutdown timeout
  10 dtk — urutan perlu dibalik/ditangani Task 7).
- Terverifikasi reviewer sendiri (salinan /tmp, repo asli tidak
  diubah): go vet + gofmt bersih; go test ./... -count=1 hijau
  10 paket (engine 86,2 dtk); go test -race ./internal/engine/
  hijau (87,3 dtk); build windows/amd64 + linux/arm64 hijau;
  tidak ada ffmpeg yatim. Probe tambahan lulus: restart invalid
  (tujuan bentrok/file hilang) tidak membunuh run lama (PID sama);
  20 start bersamaan A/B tujuan sama tepat 1 sukses; klaim bebas
  sesudah selesai alami; redactor chunk acak key khusus/unicode/
  slash tidak bocor; key ?&# live lokal tanpa bocor log/DB/run;
  8x stop balapan exit alami bersih runs tertutup; shutdown saat
  retrying+starting bersih (DB stopped, run dihentikan "Server
  berhenti", PID mati); hammer 30 perintah campuran ke stream live
  (juga di bawah -race) akhir stopped tanpa run menggantung;
  panel.Close() dengan stream live: 0,35 dtk, PID mati, DB stopped,
  run dihentikan. Klaim implementer lain (media RTMP sisi server,
  concat loop/acak, retry/reset/timeout, validasi, snapshot edit,
  stderr banjir, status basi, owner jadwal) terbukti dari suite
  yang dijalankan ulang + baca kode.
- ✅ Fixer 2026-12-22: 3 mayor + watchdog stall + minor snapshot
  beres, tiap mayor tes regresi terbukti gagal sebelum fix
  (internal/engine/engine_fix_test.go, 9 tes baru).
  1. Windows: -progress pipe:1 + cmd.Stdout (stdout ffmpeg kosong
     untuk output RTMP), ExtraFiles/fd 3 dihapus tuntas; stderr
     tetap pipe sendiri dikuras ke ring teredaksi. Pembangunan
     perintah diekstrak ke buildCmd supaya bentuknya dites unit:
     argumen pipe:1, tanpa pipe:3, ExtraFiles kosong, Stdout/
     Stderr terisi (aset + playlist). Sebelum fix tes gagal persis
     di pipe:3/ExtraFiles/Stdout kosong. Build windows/amd64 hijau
     (binary tidak dijalankan; tidak ada mesin Windows di sini).
  2. Restart tidak membekukan manager: kunci operasi per stream
     (opMu) menserialisasi start/stop/restart stream yang sama,
     kunci manager hanya dipegang sebentar untuk reservasi klaim
     tujuan atomik (claim pending + token) lalu dilepas selama
     roundtrip perintah supervisor. Rollback reservasi hanya
     melepas klaim sendiri; klaim lama dipulihkan hanya bila run
     lama masih aktif di identitas sama (start dobel ditolak),
     restart pindah tujuan melepas klaim identitas lama, reservasi
     pending stream lain = sibuk dan tidak pernah dibersihkan
     sebagai basi. Tes ffmpeg stub bandel (abaikan q+SIGTERM,
     grace 1,5+1,5 dtk): sebelum fix Snapshot stream B menunggu
     2,70 dtk; sesudah fix Snapshot/Start B dan penolakan C tujuan
     sama semua <1,2 dtk saat restart A berjalan, restart selesai
     PID baru live. Balapan 12 start dua stream tujuan sama tepat
     1 sukses; klaim sesudah start dobel + restart pindah tujuan
     dites tidak bocor/rusak.
  3. Satu tujuan satu live per identitas efektif: klaim manager
     berkunci hash SHA-256 URL ternormalisasi (skema/host kecil,
     slash ekor + port bawaan dibuang) + stream key; key plaintext
     tidak jadi kunci map/log. Dua baris tujuan URL+key sama
     (termasuk varian slash ekor) ditolak ErrDestinationBusy —
     sebelum fix diterima live bersamaan. URL sama key beda dan
     key sama URL beda tetap boleh bersamaan (dites).
  Watchdog progress stall (keputusan koordinator): Options.
  ProgressStallTimeout injectable, bawaan 30 dtk, hanya sesudah
  live. frame/out_time tidak maju melewati batas (blok progress
  angka sama tidak menggeser catatan maju) = percobaan dibunuh
  lalu retry backoff seperti mati sendiri; alasan "media berhenti
  mengalir (frame tidak maju selama …)" di LastError/log/run
  tanpa key. Timer stall tersendiri diganti tiap cek (tidak
  menumpuk di stream 24/7), generasi/attempt basi diabaikan, stop
  manual yang antre selama kill tetap menang. Tes stub
  deterministik (panggilan pertama frame macet sesudah ~1 dtk,
  berikutnya maju): live→retrying alasan stall→live lagi run yang
  sama→stop tidak bangkit; stream sehat frame maju melewati
  beberapa batas stall (700 ms) tetap live retry 0. Sebelum fix
  tes stall gagal (progress stub ke stdout dibuang pipe:3, tidak
  pernah live, dan belum ada watchdog).
  Minor sekalian: snapshot stream tidak aktif membaca nama/tujuan
  segar dari DB (edit saat stopped langsung terlihat), stream
  terhapus = ErrNotFound bukan snapshot lama (Snapshots melewati
  yang terhapus di tengah baca), bitrate/frame/out_time nol dan
  LastError/RetryCount bersih sesudah stop/selesai/stop mengakui
  failed. Dites satu paket, gagal sebelum fix di keempatnya.
  Tes: go vet ./... bersih, gofmt bersih, go test ./... -count=1
  hijau 10 paket (engine 121,4 dtk), go test -race
  ./internal/engine/ hijau (106,2 dtk), build windows/amd64 +
  linux/arm64 hijau (tidak dijalankan), tidak ada ffmpeg yatim.
  Belum commit, menunggu re-reviewer.
  Minor sisa tercatat (tidak disentuh): key pendek mengacak log
  redaksi + prefix key <4 karakter bisa lolos saat Flush; key
  ?&# tidak di-escape ke URL; URL ber-key terlihat di ps aux;
  timer/live event bisa terbuang bila channel penuh saat
  supervisor macet lama; killProc menunggu tanpa batas sesudah
  SIGKILL bila pipe dipegang proses cucu; Shutdown kedua langsung
  nil walau shutdown pertama timeout; urutan shutdown main
  HTTP-sebelum-engine (SSE Task 7); file concat /tmp tertinggal
  bila server di-kill -9; kegagalan tulis status DB hanya log;
  guard hapus/edit stream aktif urusan Task 7; belum live ke
  platform RTMP asli; suite engine ~2 menit karena media realtime.
- ❌ Re-reviewer segar 2026-12-22: BELUM BERSIH, 1 residual
  mayor 3. Mayor 1, 2, watchdog, dan minor snapshot terbukti
  beres sendiri (probe di salinan /tmp, repo asli tidak diubah
  selain catatan ini); mayor 3 beres untuk varian yang dites
  fixer tapi masih lolos satu varian port.
  1. Windows beres: satu-satunya jalur bangun perintah
     buildCmd (supervisor.go:531) -progress pipe:1 +
     cmd.Stdout, ExtraFiles/pipe:3 nol di seluruh repo
     (grep), stderr pipe sendiri dikuras; aset+playlist+retry
     semua lewat buildCmd yang sama. Progress terbaca live
     ffmpeg asli (frame/bitrate/out_time terisi, media
     352.434 byte diterima RTMP lokal). Build windows/amd64 +
     vet windows engine + linux/arm64 hijau (binary Windows
     tidak dijalankan, tidak ada mesin Windows).
  2. Restart tidak membekukan manager beres: probe sendiri
     ffmpeg stub bandel abaikan q+SIGTERM (grace 1,5+1,5 dtk),
     selama restart A: Snapshot B dan A 0 ms, penolakan C
     tujuan sama 0 ms ErrDestinationBusy tanpa key di pesan,
     Stop B selesai 1,50 dtk (grace-nya sendiri) sebelum
     restart A selesai, PID A baru live PID lama mati. Klaim
     utuh: restart ke tujuan sibuk dan restart invalid (file
     hilang) tidak membunuh run lama (PID sama) dan klaim lama
     tetap menolak stream lain; start dobel sesudah edit ke
     tujuan bebas ditolak AlreadyActive tanpa membocorkan
     klaim tujuan bebas; sesudah semua stop tujuan bisa dipakai
     lagi. Balapan 12 start tujuan sama tepat 1 sukses (suite).
     Hammer probe 6 ronde stop/restart/start/snapshot bersamaan
     stream sama (juga -race): akhir selalu konsisten
     (aktif=1 PID hidup+1 run terbuka+B ditolak busy;
     stopped=PID 0+0 run terbuka+B bisa start), tidak ada dua
     proses/klaim nyangkut.
  3. Tujuan dobel SEBAGIAN: URL+key sama, slash ekor (termasuk
     //), skema/host huruf besar, port bawaan :1935/:443
     (termasuk IPv6) ditolak; URL sama key beda dan key sama
     URL beda boleh; klaim berkunci hash 64 hex, key plaintext
     tidak ada di kunci klaim/pesan busy/log/run. RESIDUAL:
     port nol-depan lolos — destinationIdentity
     (engine.go:352-355) membuang port bawaan via
     strings.HasSuffix ":1935"/":443", jadi :01935/:0443 yang
     diterima ValidateRTMP menghasilkan identitas beda dari
     tanpa port, dan :01936 beda dari :1936. Probe unit 3/3
     varian nol-depan identitas beda; probe e2e dua baris
     tujuan rtmp://127.0.0.1:<port>/live vs
     rtmp://127.0.0.1:0<port>/live key sama: A live, B
     diterima aktif (retrying) bukan ErrDestinationBusy —
     tujuan efektif sama, di platform asli dua publisher key
     sama. Perbaikan murah: normalisasi port numerik di
     destinationIdentity (parse u.Port() ke int, buang bila
     bawaan skema, tulis ulang kanonik tanpa nol depan) +
     tes regresi varian nol-depan.
  4. Watchdog beres: stall sesudah live dibunuh+retry alasan
     "media berhenti mengalir" tanpa key, pulih run sama
     (suite); stream sehat stub 700 ms dan ffmpeg asli RTMP
     lokal batas 1,5 dtk melewati >2x batas tetap live retry 0;
     probe stop manual SAAT stall-kill berjalan (stub bandel
     q+TERM, grace 1,2+1,2 dtk): stop menang, kembali 1,79
     dtk, stopped PID mati, run dihentikan, tidak bangkit
     melewati backoff. Bawaan 30 dtk terverifikasi dari
     withDefaults, masuk akal.
  5. Minor snapshot beres (suite fixer + probe selesai alami:
     nama/tujuan segar sesudah edit, terhapus ErrNotFound,
     bitrate/frame/out_time/LastError/RetryCount bersih
     sesudah stop dan selesai alami, run selesai).
  Regresi scope: go vet ./... bersih, gofmt bersih,
  go test ./... -count=1 hijau 10 paket (engine 107,6 dtk),
  go test -race ./internal/engine/ hijau (107,7 dtk), probe
  -race subset hammer/restart-bandel/stall-kill/balapan
  hijau, tidak ada ffmpeg yatim. Media RTMP lokal, stop
  starting/retrying, retry mati→hidup, selesai alami, redaksi
  key, runs, shutdown terbukti suite yang dijalankan ulang.
  Minor sisa: daftar fixer sebelumnya plus rtmp vs rtmps
  host+key sama identitas beda (endpoint/skema beda, di luar
  daftar varian; platform umumnya host beda) — tidak
  memblokir. Belum commit, menunggu fixer ronde 2 residual
  port nol-depan lalu re-review.
- ✅ Fixer ronde 2 2026-12-22: residual port nol-depan beres.
  destinationIdentity (engine.go) tidak lagi membuang port
  bawaan via HasSuffix ":1935"/":443": port u.Port() di-parse
  numerik (strconv.Atoi), dibuang hanya bila bawaan skemanya
  (rtmp 1935, rtmps 443), selain itu host ditulis ulang kanonik
  net.JoinHostPort(hostname, port tanpa nol depan) sehingga
  IPv6 tetap terkurung benar; tanpa port host IPv6 dikurung
  manual. Skema/host huruf kecil dan slash ekor path dibuang
  seperti sebelumnya; URL sama key beda dan key sama URL beda
  tetap identitas beda (boleh bersamaan). Port kosong sesudah
  titik dua (ditolak ValidateRTMP) dipertahankan apa adanya,
  tidak digabung dengan tanpa port.
  Tes regresi baru di engine_fix_test.go:
  TestIdentitasTujuanPortNolDepan (unit: :01935/:0001935 =
  tanpa port, rtmps :0443/:000443 = tanpa port, :01936 =
  :1936, IPv6 :01935/:0443/:01936, slash ekor + huruf
  skema/host, port bukan bawaan skema :0443 rtmp dan :01935
  rtmps tetap dipertahankan kanonik dan beda dari tanpa port,
  rtmp vs rtmps beda, URL sama key beda beda) dan
  TestTujuanDobelPortNolDepanDitolak (e2e: dua baris tujuan
  rtmp://127.0.0.1:<port>/live vs ...:0<port>/live key sama,
  B ditolak ErrDestinationBusy dan tidak jalan).
  Bukti gagal sebelum fix (tes baru di kode lama): unit 12/12
  pasangan nol-depan identitas beda, e2e B diterima err=nil
  bukan ErrDestinationBusy — FAIL 1,883 dtk. Sesudah fix
  kedua tes + TestTujuanDobelURLKeySamaDitolak +
  TestTujuanURLSamaKeyBedaDanKeySamaURLBedaBoleh PASS.
  Verifikasi: gofmt bersih, go vet ./... bersih,
  go test ./internal/engine/ -count=1 hijau (104,2 dtk),
  go test -race ./internal/engine/ -count=1 hijau
  (117,9 dtk), go test ./... -count=1 hijau 10 paket
  (engine 112,4 dtk). Belum commit, menunggu re-reviewer.
- ✅ Re-reviewer ronde 2 2026-12-22: BERSIH. Residual port
  nol-depan terbukti beres sendiri (probe di salinan /tmp,
  repo asli tidak diubah selain catatan ini).
  1. Unit destinationIdentity (probe sendiri 15 pasangan sama
     + 8 pasangan beda + key/URL beda): rtmp :01935/:0001935 =
     tanpa port, rtmps :0443/:000443 = tanpa port, :01936 =
     :1936, IPv6 :01935/:0443 dibuang benar dan :01936 =
     :1936 (kurung siku utuh), port bukan bawaan skema
     rtmp:0443 dan rtmps:01935 dipertahankan kanonik dan beda
     dari tanpa port, rtmp vs rtmps beda, URL sama key beda
     beda, key sama URL/path beda beda, slash ekor (termasuk
     ///) + huruf skema/host sama.
  2. E2E probe sendiri: dua baris tujuan
     rtmp://127.0.0.1:<port>/live vs ...:00<port>/live key
     sama — A live, B ditolak ErrDestinationBusy (pesan tanpa
     key), B stopped PID 0 tidak jalan; sesudah A stop (dan
     listener RTMP tes satu-publisher dinyalakan ulang di port
     sama) B bisa start dan live, lalu stop bersih.
  3. Regresi: diff fixer ronde 2 hanya destinationIdentity
     (fungsi murni, satu pemanggil buildRunConfig) + tes di
     engine_fix_test.go; tidak menyentuh konkurensi/mayor
     1/2/watchdog, jadi -race tidak diulang (fixer sudah
     menjalankannya hijau). gofmt bersih, go vet ./...
     bersih, go test ./internal/engine/ -count=1 hijau
     (108,6 dtk), go test ./... -count=1 hijau 10 paket
     (engine 106,9 dtk), tidak ada ffmpeg yatim.
  Minor sisa sama seperti daftar sebelumnya (eksotis luar
  scope, tidak memblokir). Belum commit, siap commit
  koordinator.

- ✅ Commit koordinator: Task 6 engine supervisor (re-reviewer ronde 2 BERSIH)

## Task 7 — Halaman Live + SSE + Riwayat
- ✅ Implementer 2026-12-22: selesai lokal, belum commit (menunggu
  reviewer). Paket baru internal/streams (CRUD stream: tepat satu
  sumber aset video/playlist, audio ditolak, playlist kosong
  ditolak, tujuan wajib ada; Warnings() alasan spesifik BELUM
  READY/memproses + kompatibilitas playlist; Runs() riwayat) +
  migrasi 0003_riwayat_nama_stream (runs.stream_name snapshot +
  stream_id ON DELETE SET NULL: hapus stream berhenti boleh,
  riwayat tetap terbaca bertanda "(sudah dihapus)"; engine
  insertRun mengisi stream_name). Halaman Live penuh slate persis
  (daftar lebar, badge status Indonesia Berhenti/Memulai…/LIVE/
  Mencoba lagi/Menghentikan…/Gagal dari engine Snapshot, uptime/
  bitrate/frame/retry berikutnya, log terakhir teredaksi, bagian
  Tujuan existing tetap) + halaman Riwayat (mulai/selesai/durasi/
  hasil selesai/dihentikan/gagal/dilewati/berjalan/alasan/owner
  manual-jadwal, urut terbaru, zona aplikasi berlabel, pagination
  50/halaman). Start/stop/restart POST+CSRF+auth, error manusia
  (bentrok tujuan menyebut pemakai, sudah berjalan, validasi),
  tanpa key di pesan/log/HTML/SSE/riwayat. Peringatan keras:
  sumber BELUM READY/memproses atau playlist tidak kompatibel
  wajib checkbox konfirmasi eksplisit; tanpa konfirmasi server
  menolak menyebut alasan spesifik (start DAN restart), sumber
  siap start langsung. SSE satu koneksi GET /live/events (auth
  401 anon): event status semua stream saat buka + transisi engine
  + tick 1 dtk (bitrate/uptime/log), heartbeat komentar 15 dtk,
  deadline baca/tulis middleware dihapus handler, JS vanilla
  live.js update tanpa reload + reconnect jeda bertingkat 1–15
  dtk + pilihan sumber saling mengosongkan. Shutdown dibalik:
  panel.Close menutup SSE (sseDone) lalu engine, main memanggil
  panel.Close SEBELUM srv.Shutdown — SSE terbuka tidak lagi
  membuat shutdown menunggu deadline 10 dtk (minor Task 1/6
  tertutup). Edit stream/playlist/tujuan saat live berlaku
  start/restart berikutnya dinyatakan di UI + pesan simpan; hapus
  stream aktif ditolak jelas, operasi start/stop/restart/hapus
  satu stream diserialisasi kunci panel per stream (balapan
  start vs hapus tepat satu menang).
- Tes: go vet bersih, gofmt bersih, go test ./... -count=1 hijau
  11 paket (web 17,3 dtk, engine 105 dtk), go test -race
  ./internal/web/ ./internal/engine/ hijau (31,6 + 117,8 dtk),
  node --check live.js + node --test live_js_test.mjs (5) +
  playlist_js_test.mjs (5) PASS. Baru: streams 4 (validasi CRUD,
  warnings aset/playlist/kosong, hapus riwayat tetap + guard
  jadwal, runs urut/pagination), db migrasi 0003 dari DB versi 2
  ber-run lama (nama terisi, hapus stream sesudahnya riwayat
  utuh, idempotent; hitungan migrasi tes lama 2→3), web live 8
  (auth/CSRF semua route baru + SSE anon 401, CRUD validasi web,
  start/stop RTMP lokal asli + start dobel + bentrok tujuan +
  hapus aktif ditolak + edit saat live tidak mengganggu +
  restart menerapkan edit + riwayat tanpa key, peringatan
  konfirmasi start/restart + playlist FPS beda, SSE event
  awal/live/heartbeat/reconnect tanpa key, SSE melewati deadline
  middleware yang dipersingkat 300ms, shutdown SSE terbuka +
  stream live bersih <5 dtk run dihentikan "Server berhenti",
  riwayat lengkap 55 run pagination/zona/hasil/owner + hapus
  stream riwayat terbaca, balapan start vs hapus). Tes lama
  playlist_test disesuaikan (teks "Fitur stream menyusul" diganti
  bagian stream Task 7). Smoke server nyata data sementara +
  RTMP lokal: setup→upload chunked→probe READY→playlist→tujuan
  (key masked)→buat stream playlist→start tanpa konfirmasi→SSE
  event live (bitrate/frame/log teredaksi)→stop (media diterima
  listener 709.131 byte)→riwayat dihentikan/manual/Asia/Jakarta
  tanpa key→SIGTERM dengan SSE terbuka bersih 0,0 dtk rc=0.
  Screenshot bukan tugas implementer (koordinator akhir).
- Minor/belum terbukti: visual Live/Riwayat belum dinilai user/
  screenshot belum; SSE payload mengirim log 30 baris terakhir
  tiap stream tiap tick 1 dtk (panel kecil, diterima); kunci
  operasi panel per stream tidak dibersihkan sesudah stream
  dihapus (sebesar jumlah stream yang pernah disentuh); riwayat
  halaman statis (run berjalan tidak ticking tanpa reload);
  belum live ke platform RTMP asli. Belum commit/push/rilis/deploy.
- ⏳ Reviewer segar 2026-12-22: BELUM BERSIH, 2 mayor (probe di
  salinan /tmp, repo asli tidak diubah selain catatan ini).
  1. Konfirmasi peringatan tidak terikat alasan yang ditampilkan:
     form hanya checkbox konfirmasi=1 (live.html:20,29), server
     menerima konfirmasi apa pun selama warnings saat submit tidak
     kosong (live.go:398), dan SSE tidak memperbarui warnings.
     Probe: halaman menampilkan "Alasan A: GOP jarang", sumber
     berubah jadi "Alasan B: codec tidak didukung", start form lama
     konfirmasi=1 tetap jalan (status starting) — user mengonfirmasi
     risiko yang tidak pernah ia lihat, melanggar maksud §12.7
     (peringatan menyebut alasannya dan harus dikonfirmasi).
     Arah sebaliknya aman (ready→BELUM READY sesudah halaman dibuka
     ditolak spesifik). Perbaikan: hidden hash daftar warnings yang
     ditampilkan, server bandingkan saat start/restart dan tolak
     menyebut alasan baru bila beda; sekalian streamUpdate ikut
     streamLock supaya edit tidak balapan gerbang start. Tes
     regresi konfirmasi basi A→B.
  2. SSE klien macet (berhenti membaca, mis. tab tertidur) memblokir
     shutdown: liveEvents menghapus deadline tulis total
     (live.go:511-512) dan send/heartbeat menulis tanpa deadline,
     jadi handler nyangkut di Write, sseDone tidak menolong, dan
     http.Server.Shutdown menunggu sampai deadline main (10 dtk,
     lalu error) + goroutine/subscriber bocor sampai TCP timeout.
     Probe 300 stream tick dipercepat, klien tidak membaca 8 dtk:
     panel.Close+Shutdown(3 dtk) = context deadline exceeded.
     Perbaikan: SetWriteDeadline pendek (mis. +10 dtk) sebelum tiap
     kirim status/heartbeat. Tes regresi klien macet.
  Terverifikasi sendiri: enumerasi 12 route baru auth (anon 303/
  SSE 401) + CSRF kosong/salah 403 semua POST termasuk tujuan +
  metode salah 404 + ID aneh galat manusia; CRUD gambar/81 rune/
  kontrol/aset+playlist+tujuan hilang ditolak, injeksi nama/reason/
  pesan query ter-escape di Live+Riwayat; RTMP lokal asli start/
  stop/restart, start dobel, bentrok dobel baris URL+key sama
  (slash ekor + skema huruf besar) start+restart ditolak menyebut
  pemakai, key bersih di HTML/redirect/log/SSE/riwayat; edit
  stream/playlist/tujuan saat live PID sama, restart menerapkan;
  hapus aktif ditolak, hapus stopped riwayat "(sudah dihapus)";
  hammer start/stop/edit + edit vs hapus konsisten; selesai alami
  loop-off tercatat selesai, file hilang galat manusia; memproses
  + playlist dikosongkan gerbang konfirmasi; SSE 20 klien semua
  dapat live/bitrate/log tanpa key, putus goroutine kembali ke
  baseline, heartbeat/deadline/reconnect suite; migrasi 0003 dari
  DB v2 ber-run jadwal: FK stream SET NULL + schedule RESTRICT,
  foreign_key_check bersih, CHECK/index utuh; riwayat semua hasil/
  durasi/zona WIB berlabel/urutan/pagination/halaman aneh; UI slate
  persis tanpa neon/garis kiri, daftar lebar, nav bawah HP,
  status Indonesia (template/CSS dibaca, screenshot koordinator).
  go vet + gofmt bersih, go test ./... hijau 11 paket (engine
  106 dtk), -race web 63,5 dtk + engine 116,9 dtk hijau, node
  --check + node --test live+playlist JS 10/10, tidak ada ffmpeg
  yatim.
  Minor: SSE tetap mengirim status/log sesudah logout (auth hanya
  saat koneksi dibuka; tanpa key — cek sesi berkala bila murah);
  warnings/stream baru/hapus dari tab lain tidak ter-update SSE
  tanpa reload; reconnect JS mencoba selamanya saat sesi habis;
  badge status bisa ikut terpotong nama stream sangat panjang
  (cek screenshot); minor implementer sebelumnya tetap. Belum
  commit, menunggu fixer 2 mayor lalu re-review.
- ✅ Fixer 2026-12-22: 2 mayor + minor SSE logout beres, 5 tes
  regresi baru di internal/web/live_fix_test.go terbukti gagal
  sebelum fix (hash tidak ada di halaman; edit selesai selagi
  kunci gerbang dipegang; SSE tetap terbuka sesudah logout;
  Shutdown klien macet context deadline exceeded 3,0 dtk).
  1. Konfirmasi terikat alasan: warningsHash SHA-256 atas daftar
     peringatan persis yang ditampilkan (panjang+isi tiap alasan,
     urutan sama, tanpa data sensitif), hidden peringatan_hash di
     form Start DAN Restart. Server start+restart membandingkan
     hash submit dengan warnings saat itu: beda (termasuk form lama
     tanpa hash) ditolak menyebut alasan terbaru spesifik + minta
     muat ulang/konfirmasi ulang, tidak jalan, tanpa run; sama
     jalan; ready tanpa warnings tetap start langsung tanpa
     konfirmasi/hash. Sekalian streamUpdate ikut streamLock yang
     sama dengan start/stop/restart/hapus. Tes: alasan A di halaman
     → sumber berubah B → submit hash A ditolak tidak starting,
     hash B diterima; restart basi B→C ditolak, hash C diterima;
     edit menunggu kunci gerbang (DB tak berubah selagi kunci
     dipegang); balapan edit sumber vs start hash lama 5 ronde
     selalu konsisten (edit menang = start ditolak tidak jalan;
     start menang = PlayOrder sumber lama terkonfirmasi).
  2. SSE klien macet: deadline tulis tidak lagi dihapus total;
     SetWriteDeadline pendek (sseWriteTimeout, bawaan 5 dtk —
     di bawah deadline shutdown main 10 dtk — injectable untuk
     tes) dipasang segar sebelum tiap kirim status+heartbeat,
     error tulis = handler selesai + subscriber dibersihkan
     (unsubscribe defer). Klien sehat tetap hidup melewati
     deadline middleware (deadline digeser tiap kirim) + heartbeat
     jalan (tes lama). Tes regresi: 250 stream tick 2 ms, klien
     mentah tidak membaca (receive buffer kecil), panel.Close()+
     Shutdown(3 dtk) selesai cepat tanpa deadline, goroutine
     kembali baseline+3.
  Minor sekalian: SSE cek sesi berkala tiap tick/heartbeat
  (SessionByToken token koneksi + id sesi sama), logout/sesi
  dicabut/kedaluwarsa menutup koneksi; tes logout + hapus sesi
  DB keduanya menutup SSE. Minor lain reviewer (warnings/stream
  baru dari tab lain tidak ter-update SSE, reconnect JS selamanya
  saat sesi habis, badge nama sangat panjang, minor implementer)
  dibiarkan tercatat.
  Tes lama TestStartPeringatanButuhKonfirmasi disesuaikan membawa
  peringatan_hash dari halaman. Verifikasi: go vet ./... bersih,
  gofmt bersih, go test ./... -count=1 hijau 11 paket (web
  23,5 dtk, engine 106,9 dtk), go test -race ./internal/web/
  hijau 42,2 dtk (engine tidak disentuh selain komentar main),
  node --check live/playlist/aset.js + node --test live+playlist
  JS 10/10 PASS, tidak ada ffmpeg yatim. Belum commit, menunggu
  re-reviewer.
- ✅ Re-reviewer segar 2026-12-22: BERSIH, 2 mayor reviewer +
  minor SSE logout terverifikasi tertutup (probe sendiri di salinan
  /tmp, repo asli tidak diubah selain catatan ini; belum commit).
  1. Konfirmasi terikat alasan: suite fixer A→B ditolak menyebut B
     + muat ulang, tidak starting, runs 0; form lama tanpa hash
     ditolak; hash B jalan; restart basi B→C ditolak, hash C jalan;
     ready start langsung tanpa konfirmasi/hash. Probe tambahan:
     hash silang stream lain, hash huruf besar, hash benar tanpa
     checkbox, restart tanpa/silang hash — semua ditolak menyebut
     alasan kini, runs tetap 0; hash 64 hex SHA-256 teks peringatan
     yang memang tampil, key tidak ada di halaman/hash dan hash ≠
     SHA-256(key). Edit stream ikut streamLock gerbang start (suite
     kunci dipegang edit menunggu + balapan 5 ronde konsisten);
     probe balapan edit vs start dari READY 12 ronde (start menang
     1–8, edit menang sisanya): start menang PlayOrder sumber ready
     lama, edit menang start ditolak menyebut alasan risk baru —
     tidak pernah jalan dengan alasan tak terkonfirmasi.
  2. SSE klien macet: suite 250 stream tick 2 ms klien tidak
     membaca, panel.Close()+Shutdown(3 dtk) selesai cepat tanpa
     deadline, goroutine baseline. Probe 300 stream tick 2 ms,
     writeTimeout 400 ms, klien mentah receive-buffer 4 KB tidak
     membaca: sesudah pemanasan (supervisor per stream lahir saat
     snapshot pertama, baseline 311) handler liveEvents hilang dari
     stack + goroutine kembali 311 dalam ≤3 dtk TANPA Close/
     Shutdown (deadline tulis per kirim membunuhnya sendiri),
     healthz + SSE klien sehat tetap jalan sesudahnya, lalu
     Close+Shutdown ~0 dtk tanpa deadline. Klien sehat: probe
     requestDeadline middleware 700 ms, baca 2,8 dtk dapat 56 event
     status + 23 heartbeat tanpa key; suite deadline 300 ms +
     heartbeat sesudahnya PASS. Logout + sesi dicabut (suite) dan
     sesi kedaluwarsa di DB (probe) menutup SSE ≤ tick berikutnya.
  Regresi: go vet bersih, gofmt bersih, go test ./... -count=1
  hijau 11 paket (web 34,6 dtk, engine 110,5 dtk), go test -race
  ./internal/web/ hijau 40,9 dtk, node --check live/playlist.js +
  node --test live+playlist JS 10/10, tidak ada ffmpeg yatim.
  Subset bernama PASS: auth/CSRF route Live/Riwayat, start/stop
  RTMP lokal + bentrok + edit saat live, peringatan konfirmasi,
  SSE status/heartbeat/reconnect, shutdown SSE+stream live,
  riwayat lengkap, balapan start vs hapus, 5 tes regresi fixer.
  Minor sisa (tidak memblokir): shutdown dengan klien SSE macet
  pada default sseWriteTimeout 5 dtk bisa menunggu sisa deadline
  tulis itu (≤5 dtk, di bawah deadline main 10 dtk, tanpa error);
  edit playlist/aset di luar kunci stream secara teori bisa
  menyelinap antara cek warnings dan loadConfig engine — probe
  balapan tambah item risk vs start 40 ronde: 39 start ditolak
  menyebut peringatan, 1 bersih, 0 bocor; warnings/stream tab
  lain tidak ter-update SSE, reconnect JS selamanya saat sesi
  habis, badge nama sangat panjang, minor implementer sebelumnya
  tetap. Belum commit/push/rilis/deploy, menunggu koordinator.

- ✅ Commit koordinator: Task 7 Live + SSE + Riwayat (re-reviewer BERSIH)

## Ringkasan Fase 3 (Task 6–7): SELESAI BERSIH
- Task 6 commit 3896e3e, Task 7 commit 8c27c12.
- Verifikasi akhir koordinator sendiri: server nyata data sementara
  + RTMP lokal: setup→upload chunked→probe READY→playlist→tujuan
  (key ••••4321)→stream→start→SSE status live (bitrate ~905 kbps,
  frame maju)→stop→riwayat dihentikan, media diterima listener
  3.302.434 byte, key plaintext tidak ada di folder data/log/UI,
  server SIGTERM exit 0. Screenshot live+riwayat desktop+HP di
  docs/screenshots/, dinilai mata bersih slate daftar lebar, badge
  LIVE + uptime/bitrate/frame tampil. Visual user belum dinilai.
- Berikutnya Task 8 jadwal menunggu perintah parent/user.

## Fase 4 (Task 8–9): jadwal + beranda — dimulai 2026-12-22
- ✅ Task 8 implementer 2026-12-22: selesai lokal, belum commit
  (menunggu reviewer). Paket baru internal/scheduler (satu
  goroutine tick 15 detik + tick langsung saat Start, clock
  injectable Options.Now/SetClock, interface Engine kecil
  StartWithOptions/StopWithReason/Snapshot; wiring asli
  engine.Manager + streams.Warnings di web.New, scheduler hidup
  bersama panel, Close: SSE tutup → scheduler stop → engine
  shutdown) + migrasi 0004_jadwal + halaman Jadwal penuh.
  Jadwal sekali (tanggal+jam zona aplikasi) dan harian (jam +
  pola hari Sen–Min), durasi menit (harian maks 1440, sekali maks
  10080), next_run_at dihitung+disimpan tiap buat/edit/aktif dan
  tiap jendela diproses, tanpa timer per jadwal. Jam tampil
  selalu berlabel zona (mis. 19.00 WIB, zona Asia/Jakarta).
- Keputusan desain penanda persisten (migrasi 0004):
  schedules.window_start_at/window_end_at (akhir jendela snapshot
  saat run mulai, edit durasi saat live tidak mengubahnya),
  window_stream_id (pemilik jendela; edit ganti stream saat live
  tidak mengubah yang jalan, scheduler menghentikan pemilik
  jendela), window_run_id (run persis jendela ini, resume
  memperbaruinya), window_state ''/berjalan/selesai/dilewati/
  gagal/dihentikan-manual. runs dibangun ulang: schedule_id
  ON DELETE SET NULL (jadwal ber-riwayat kini bisa dihapus,
  riwayat tetap) + runs.warning (peringatan kesiapan saat
  scheduler start tanpa konfirmasi manual, tampil di Riwayat;
  engine StartOptions.Warning + insertRun teredaksi, engine
  StopWithReason membedakan stop scheduler dari stop manual).
  Semua §12: stop manual/ambil-alih manual ditandai
  dihentikan-manual tahan restart (dibaca dari hasil+alasan run
  persis jendela), start manual sebelum jam = dilewati tercatat
  runs result dilewati+alasan, failed tengah jendela tidak
  di-start ulang, terlewat ≤10 menit mulai sisa durasi dan
  >10 menit dilewati tercatat (tiap occurrence terlewat
  berurutan tercatat sendiri), selesai alami = jadwal selesai
  tidak memaksa loop, durasi habis scheduler stop pemilik
  jendela, nonaktif/hapus saat live menghentikan run itu, edit
  berlaku run berikutnya dinyatakan UI (occurrence berikutnya
  harus mulai pada/sesudah akhir jendela berjalan), start gagal
  (tujuan bentrok/validasi) = dilewati tercatat tidak diulang
  dalam jendela, run terputus server berhenti dilanjutkan sisa
  durasi sesudah restart (run basi terbuka ditutup jujur dulu).
  Overlap jendela stream sama ditolak buat/edit/aktifkan
  termasuk lintas tengah malam+pola hari (sekali diperiksa
  persis, dua harian setahun ke depan), pesan menyebut pola+
  durasi jadwal lawan; jadwal nonaktif tidak menghalangi.
  Operasi tick/buat/edit/aktif/hapus diserialisasi satu mutex
  service. Guard hapus stream berjadwal existing streams.Delete
  dipertahankan + dites lewat web.
- Halaman Jadwal: daftar lebar ringkas (stream, pola berlabel
  zona, durasi, run berikutnya, badge status
  Menunggu/Live/Berjalan/Nonaktif/hasil terakhir, terakhir
  dilewati/gagal/dihentikan manual jujur), tombol
  Aktifkan/Nonaktifkan, Kelola edit+hapus, form buat; peringatan
  BELUM READY/tidak kompatibel tampil di baris + pesan simpan +
  label pilihan stream. Slate persis variabel existing
  (#0F172A/#1E293B/#243143/#334155, hijau #4ADE80), tanpa
  neon/garis kiri, responsif HP (kelas daftar existing), CSRF+
  auth semua POST, keterangan kalimat sederhana Indonesia.
- Tes: go vet ./... bersih, gofmt bersih, go test ./... -count=1
  hijau 12 paket (engine 106,6 dtk, web 25,9 dtk), race
  scheduler+web hijau, build windows/amd64 + linux/arm64 hijau
  (tidak dijalankan). Baru 20 tes: scheduler 16 (NextRun
  sekali/harian/pola hari/lintas tengah malam/zona beda offset
  Jakarta-Jayapura/DST New York, validasi+overlap lintas tengah
  malam+sentuh persis+stream lain+nonaktif-aktifkan+edit,
  mulai+durasi habis, stop manual menang tahan restart service
  baru, start manual dilewati tercatat, failed+selesai alami
  tidak start ulang, terlewat 9 vs 11 menit, occurrence
  terlewat berurutan 3 tercatat, nonaktif/hapus saat live +
  riwayat schedule_id NULL, edit durasi+stream saat live
  berlaku berikutnya, peringatan tercatat tanpa konfirmasi,
  resume restart bersih+crash run terbuka, start gagal bentrok
  dilewati, ambil alih manual tengah jendela tidak dihentikan
  scheduler, goroutine Start/Stop, harian 24 jam bersentuhan
  stop+start tick sama, edit sekali live tanggal lewat
  dipertahankan), web jadwal 3 (auth/CSRF 4 route, CRUD+
  overlap pesan+peringatan tampil+guard hapus stream berjadwal,
  integrasi asli ffmpeg+RTMP lokal: scheduler start live owner
  jadwal walau BELUM READY, warning tercatat, nonaktif halaman
  menghentikan, riwayat tampil peringatan tanpa key), db
  migrasi 0004 dari versi 3. Smoke server asli: healthz ok,
  setup 303, /jadwal 200 berisi empty state+zona, shutdown
  bersih.
- Minor/belum terbukti: visual halaman Jadwal belum dinilai
  user/screenshot belum dibuat; jam harian yang tidak ada saat
  transisi DST (02.30 spring forward) digeser time.Date ke
  sesudah celah, tetap jalan sekali hari itu; ganti timezone
  aplikasi (UI Task 9) mempertahankan instant next_run_at yang
  sudah tersimpan, occurrence sesudahnya mengikuti zona baru;
  tick langsung saat boot bisa menunda panel sampai stop grace
  bila jendela lama harus dihentikan; crash persis di antara
  catat dilewati dan simpan penanda bisa mencatat dilewati
  dobel sesudah restart (jendela sangat kecil); daftar jadwal
  tanpa pagination. Belum commit/push/rilis/deploy.
- ❌ Task 8 reviewer segar 2026-12-22: BELUM BERSIH, 5 mayor.
  (1) Race stop scheduler vs ambil-alih manual: cek own lalu
  StopWithReason tidak atomik; restart manual yang sedang
  membunuh ffmpeg (run lama masih terbuka, opMutex engine
  terpegang) membuat stop durasi/nonaktif/hapus antre lalu
  membunuh run manual baru — langgar stop manual menang §12.1.
  Perlu stop kondisional per generation/run di engine.
  (2) Harian durasi ~24 jam zona DST spring-forward: jendela
  00.00+1440 berakhir 01.00 hari berikut, occurrence berikut
  00.00 jatuh tempo di dalam jendela sendiri lalu dicatat
  dilewati terlewat 1 jam, stream mati ~23 jam (probe NY).
  (3) Crash run terbuka + server nyala sesudah jendela habis:
  window selesai tapi runs result NULL selamanya (zombie
  riwayat). (4) Jadwal aktif next_run_at NULL (data v3
  migrasi 0004) tidak pernah jalan, SetEnabled(true) tidak
  memperbaiki. (5) Edit saat live jadi sekali di dalam
  jendela berjalan diterima diam-diam next_run NULL, tidak
  pernah jalan tanpa peringatan. Minor: buat/aktifkan
  harian ≤10 menit sesudah jam mulai lompat besok diam-diam;
  aktifkan jadwal lain di dalam jendela berjalan sesudah
  edit-menjauh lolos overlap lalu dilewati tercatat; form
  buat/edit menampilkan field harian+sekali sekaligus.
  Terverifikasi sendiri: vet bersih, tes scheduler+db,
  web TestJadwal (termasuk integrasi ffmpeg asli), race
  scheduler+web jadwal hijau; probe salinan /tmp untuk
  mayor 2–5 + overlap sekali 7 hari/pola hari 1440 benar,
  stop manual restart sebelum tick tetap menang.
- ✅ Task 8 fixer 2026-12-22: 5 mayor + 3 minor reviewer beres,
  tiap mayor tes regresi terbukti gagal sebelum fix
  (internal/scheduler/scheduler_fix_test.go 14 tes baru +
  engine_fix_test.go 1 + web jadwal_test.go 1). Belum commit.
  1. Stop scheduler kondisional atomik: engine.StopIfCurrent
     membawa ekspektasi generasi+run+owner+jadwal (Snapshot kini
     RunID/ScheduleID), supervisor memeriksa saat perintah
     dieksekusi dan menolak sopan ErrRunChanged bila run berganti;
     scheduler hanya memakai stop kondisional untuk durasi habis
     + nonaktif/hapus (interface Engine tanpa stop tanpa syarat).
     Tes balapan stub (restart manual selesai selagi stop antre)
     durasi+nonaktif+hapus, plus tes engine asli ffmpeg bandel:
     restart manual grace penuh, stop kondisional basi ditolak,
     run manual tetap live, ekspektasi cocok tetap menghentikan.
  2. DST spring-forward harian ~24 jam: occurrence yang jatuh di
     dalam jendela sendiri disatukan — jendela diperpanjang tanpa
     celah dan tanpa restart sampai akhir occurrence itu
     (perilaku 24/7 dinyatakan di komentar paket). Hanya bila run
     jendela benar-benar jalan atau terputus server berhenti
     (resume sisa jendela gabungan); stop manual/gagal/selesai
     alami tidak ditelan, occurrence berikutnya normal. Tes
     America/New_York 7–10 Mar (00.00+1440: 8 Mar mulai, 9 Mar
     00.00 EDT occurrence di dalam jendela berakhir 01.00 EDT
     diperpanjang ke 10 Mar 00.00, stop+start bersentuhan),
     varian resume restart + stop manual.
  3. Run zombie ditutup jujur dihentikan/"Server berhenti" di
     semua cabang akhir jendela (durasi habis, penanda rusak,
     stream pemilik terhapus FK NULL, terminal tengah jendela,
     nonaktif/hapus, ambil alih manual sesudah crash, awal
     jendela berikutnya); run yang benar-benar jalan dikecualikan
     per RunID snapshot, jadi zombie + run manual baru tidak lagi
     dianggap milik jadwal. Tes crash+restart lewat jendela,
     stream pemilik terhapus, nonaktif/hapus crash, ambil alih
     manual sesudah crash.
  4. Jadwal aktif next_run_at NULL (data v3): tick memperbaiki/
     menghitung next_run dan jadwal jalan; SetEnabled(true) pada
     yang sudah aktif juga memperbaiki (bukan no-op). Sekali lewat
     belum pernah diproses dicatat dilewati sekali oleh tick.
     Tes migrasi v3 asli (0001–0003 + jadwal aktif NULL → Migrate
     0004 → tick 18.00 next 19.00 → 19.00 start) + aktivasi ulang.
  5. Edit saat live jadi sekali di dalam jendela berjalan ditolak
     pesan jelas menyebut akhir jendela berlabel zona, jadwal lama
     utuh; sekali sesudah akhir jendela boleh dan jalan; sekali
     live yang jamnya dipertahankan tetap boleh (durasi edit).
  Minor sekalian: buat/aktifkan (juga edit/tick-perbaiki) harian
     ≤10 menit sesudah jam mulai mulai sisa durasi hari ini,
     konsisten aturan terlewat, pesan simpan web menyatakannya;
     >10 menit run berikutnya terlihat di next_run/pesan. Overlap
     terhadap jendela yang sedang berjalan (run-nya benar-benar
     live) ditolak buat/edit/aktifkan walau pola pemilik jendela
     sudah diedit menjauh. Form toggle sekali/harian JS vanilla
     kecil static/jadwal.js (data-jenis-field; tanpa JS semua
     field tampil, form tetap jalan) + embed/route. Sekalian:
     adopsi run jadwal yang sudah jalan saat tick terlambat >10
     menit (tidak dicatat dilewati sambil live tanpa pengelola),
     label Live halaman per ScheduleID persis, pesan
     nonaktif/hapus jujur bila siaran diambil alih manual.
  Tes: gofmt bersih, go vet ./... bersih, go test ./... -count=1
  hijau 12 paket (engine 121,3 dtk, web 35,0 dtk, scheduler
  1,0 dtk), race scheduler+web+engine penuh hijau (12,7/48,2/
  123,1 dtk), build windows/amd64 + linux/arm64 hijau (tidak
  dijalankan). Sisa minor lama implementer tetap: visual halaman
  Jadwal belum dinilai user/screenshot belum dibuat; jam harian
  tak ada saat DST digeser time.Date; ganti timezone
  mempertahankan instant next_run tersimpan; tick boot bisa
  menunda panel sampai stop grace; crash persis antara catat
  dilewati dan simpan penanda bisa dilewati dobel; daftar jadwal
  tanpa pagination. Belum commit/push/rilis/deploy.
- ❌ Task 8 re-reviewer segar 2026-12-22: BELUM BERSIH, 5 mayor
  lama beres, 1 mayor baru. Terverifikasi sendiri: vet bersih,
  go test ./... -count=1 hijau 12 paket (engine 111,4 dtk, web
  31,0 dtk), race scheduler hijau, tes web TestJadwal + engine
  stop kondisional asli lolos; probe mandiri salinan /tmp.
  (1) Stop kondisional: durasi/nonaktif/hapus balapan restart
  manual + varian stop+start manual antre tidak membunuh run
  manual, ekspektasi cocok tetap stop (engine asli ffmpeg
  bandel). Interface scheduler tanpa stop tanpa syarat.
  (2) DST spring-forward 00.00+1440 NY: tanpa celah/dilewati,
  resume restart jendela gabungan, stop manual/gagal/selesai
  alami tidak ditelan (probe tick 5 menit sesudah occurrence,
  occurrence berikut mulai normal); fall-back celah 1 jam
  sesuai durasi absolut 24 jam. (3) Zombie tertutup jujur semua
  varian: crash lewat jendela, stream pemilik terhapus,
  nonaktif/hapus/Update-nonaktif crash, ambil alih manual
  sesudah crash; jadwal nonaktif ber-run terbuka baru tertutup
  saat dihapus (minor data lama). (4) next_run NULL v3 jalan
  (migrasi asli), aktivasi ulang memperbaiki, sekali lewat
  >10 menit dilewati tepat sekali, sekali masa depan + harian
  ≤10 menit sisa jalan. (5) Edit sekali dalam jendela ditolak
  jelas termasuk ganti stream, jadwal lama utuh; sekali tepat
  akhir jendela boleh+jalan, edit harian jam dalam jendela
  boleh next besok. Minor fixer aman: buat/aktifkan ≤10 menit
  sisa durasi (manual live tetap dilewati tercatat), form
  toggle JS, label Live per ScheduleID, adopsi run.
  Mayor baru: cek tabrakan memakai jendela yang tidak akan
  jalan lagi. Jadwal sekali yang sudah selesai (tetap enabled,
  next_run NULL) selamanya menghalangi buat/aktifkan jadwal
  harian stream sama yang jamnya tumpang tindih jendela masa
  lalu itu (probe: sekali 10.00–11.00 selesai, buat harian
  10.30 jam 12.00 ditolak bertabrakan; aktifkan harian 10.15
  juga ditolak) — user harus hapus/nonaktifkan sekali lama
  dulu. Wujud kedua akar sama: checkRunningWindow menolak
  buat harian 18.00+120 jam 19.10 di jendela berjalan
  19.00–21.00 yang pemiliknya sudah diedit menjauh, padahal
  occurrence hari ini sudah >10 menit lewat dan run berikutnya
  besok sesudah jendela berakhir. Perlu cek tabrakan hanya
  atas jendela yang benar-benar akan jalan (sekali terminal/
  next NULL dilewati; occurrence pola baru yang sudah lewat
  >10 menit tidak dihitung), dengan tes regresi kedua wujud +
  kontrol sekali masa depan tetap ditolak. Minor sisa lama
  implementer tetap, plus pesan simpan ≤10 menit menyatakan
  live dimulai segera walau stream live manual (tick tetap
  mencatat dilewati jujur). Belum commit/push/rilis/deploy.
- ✅ Task 8 fixer ronde 2 2026-12-22: mayor baru re-reviewer
  (cek tabrakan memakai jendela yang tidak akan jalan lagi) +
  2 minor murah beres. Tes regresi terbukti gagal sebelum fix
  (scheduler_fix_test.go 3 tes baru ber-subtest + web
  jadwal_test.go 1), kontrol tetap ditolak. Belum commit.
  Cek tabrakan kini hanya atas jendela yang benar-benar akan
  jalan, kedua sisi: occurrence kandidat pertama yang akan jalan
  = computeNextRun yang sama dengan next_run tersimpan
  (occurrence ≤10 menit lewat mulai sisa durasi dihitung,
  >10 menit lewat tidak), dan occurrence lawan pertama yang
  akan jalan dihitung dari keadaannya (sekali selesai/terlewat
  >10 menit termasuk enabled next_run NULL terminal = tidak ada
  jendela, tidak lagi menghalangi buat/aktifkan/edit harian
  tumpang tindih jendela masa lalu; sekali masa depan termasuk
  data lama next_run NULL dan sekali/harian ≤10 menit sisa
  tetap menghalangi; occurrence harian lawan terlewat >10 menit
  belum tick tidak menghalangi sekali malam itu). Wujud kedua:
  checkRunningWindow hanya menghitung occurrence kandidat yang
  akan jalan — buat/aktifkan harian 18.00+120 jam 19.10 di
  jendela berjalan 19.00–21.00 pemilik diedit menjauh kini boleh
  (next besok 18.00, start besok terbukti), sedangkan occurrence
  masa depan hari ini / ≤10 menit lewat di jendela berjalan
  tetap ditolak "sedang berjalan", tabrakan pola lawan yang akan
  jalan tetap ditolak, overlap normal existing tetap. Jendela
  berjalan lawan dinilai windowWillRun: live atau crash-resume
  sisa durasi tetap menolak, selesai alami/ambil alih manual
  belum tick tidak menghalangi. Minor sekalian: (1) pesan simpan
  ≤10 menit tidak lagi bilang live dimulai segera bila stream
  live manual/jadwal lain — menyatakan run akan dilewati
  tercatat, memakai jam scheduler (Service.Now) bukan jam dinding
  web; tes web asli ffmpeg manual live + tick dilewati tercatat.
  (2) Jadwal nonaktif ber-run terbuka/penanda berjalan (data lama)
  ditutup jujur saat tick/boot (dihentikan "Server berhenti",
  penanda ke keadaan akhir); run yang benar-benar masih jalan
  tidak disentuh, run manual pengambil-alih dikecualikan, hasil
  stop manual tidak ditimpa. Tes: gofmt bersih, go vet ./...
  bersih, tes scheduler+web hijau (0,5/27,1 dtk), race scheduler
  hijau (11,2 dtk), go test ./... -count=1 hijau 12 paket
  (engine 111,1 dtk, web 27,6 dtk, scheduler 1,1 dtk). Sisa minor
  lama implementer tetap. Belum commit/push/rilis/deploy.
- ✅ Task 8 re-reviewer ronde 2 2026-12-22: BERSIH. Mayor
  tabrakan jendela tak-akan-jalan terbukti beres kedua wujud
  sendiri (probe mandiri 7 tes varian di salinan /tmp, repo asli
  tidak diubah selain catatan ini; tes regresi fixer 18 PASS
  termasuk subtes benar jalan).
  Wujud 1: sekali selesai/gagal/dilewati tercatat/stop manual
  tidak lagi menghalangi buat/aktifkan/edit harian tumpang
  tindih jendela masa lalu; sekali terlewat >10 menit belum
  tick tidak menghalangi dan kandidat masa depan hari itu
  benar start. Kontrol tetap ditolak: sekali masa depan
  (termasuk next NULL data lama), sekali tepat 10 menit lewat
  sisa durasi, kandidat harian occurrence lewat tapi besoknya
  menabrak sekali/harian lawan, sekali besok menabrak harian
  besok, harian lawan masih live. Wujud 2: buat/aktifkan/edit
  harian occurrence hari ini lewat >10 menit di jendela
  berjalan pemilik diedit menjauh boleh (next besok, start
  besok, tanpa dilewati hari ini); kontrol occurrence masa
  depan/≤10 menit lewat (termasuk tepat 10 menit) tetap
  ditolak "sedang berjalan", aktifkan sekali sisa di jendela
  berjalan ditolak, jendela crash-resume/server-stop tetap
  menolak, jendela selesai alami/gagal/ambil alih manual
  tidak menghalangi, sentuh persis akhir jendela boleh.
  Minor aman: pesan simpan ≤10 menit stream live manual
  jujur akan dilewati + tick mencatat dilewati siaran manual
  utuh (tes web ffmpeg asli; cabang jadwal lain kondisi sama
  dibaca kode); nonaktif ber-run terbuka ditutup jujur tick
  termasuk varian takeover manual (manual utuh, penanda
  dihentikan-manual) dan tanpa penanda berjalan, run yang
  benar-benar jalan tidak disentuh, hasil stop manual tidak
  ditimpa. Tidak ada mayor baru scope jadwal.
  Verifikasi: go vet ./... bersih, gofmt bersih, tes
  scheduler+db hijau, web TestJadwal 5/5 (termasuk integrasi
  ffmpeg asli + pesan manual), race scheduler hijau,
  go test ./... -count=1 hijau 12 paket (engine 110,6 dtk,
  web 28,4 dtk, scheduler 1,1 dtk).
  Minor sisa: daftar implementer lama (visual Jadwal belum
  dinilai user/screenshot belum dibuat; jam DST tak ada
  digeser time.Date; ganti timezone mempertahankan instant
  next_run tersimpan; tick boot bisa menunda panel sampai
  stop grace; crash persis antara catat dilewati dan simpan
  penanda bisa dilewati dobel; daftar tanpa pagination) plus
  eksotis re-reviewer tidak memblokir: next_run lawan yang
  jendelanya berjalan dipercaya apa adanya, jadi occurrence
  berikutnya yang sudah lewat >10 menit tapi belum di-tick
  (hanya balapan boot/jam loncat, tick 15 dtk/boot langsung
  memprosesnya) masih bisa menolak kandidat sesaat; pesan
  simpan bisa basi bila siaran live berhenti sebelum tick
  berikutnya (run lalu benar start sisa durasi). Belum
  commit/push/rilis/deploy, siap commit koordinator.
- ✅ Commit koordinator: Task 8 jadwal + scheduler (re-reviewer ronde 2 BERSIH)

## Task 9 — Reconcile boot + beranda + notifikasi + pengaturan
- ⏳ Implementer berjalan.
- ✅ Implementer 2026-12-22 malam: selesai lokal, belum commit,
  menunggu reviewer segar. Reconcile boot eksplisit
  engine.ReconcileBoot (transaksi: run terbuka basi ditutup
  dihentikan "Server berhenti" termasuk stream terhapus; stream
  starting/live/stopping/retrying basi -> stopped generasi+1
  stop_reason "Server berhenti"; failed tetap failed, stop manual
  tidak ditimpa; panggilan kedua/sesudah supervisor lahir error)
  dipanggil web.New sebelum scheduler Start, dan tick boot
  scheduler kini SINKRON di Start() sebelum goroutine berkala,
  jadi urutan boot reconcile -> tick boot (jadwal dalam jendela
  dilanjutkan sisa durasi, terlewat/stop-manual/gagal/selesai/
  dilewati tidak dihidupkan, tanpa dobel/yatim) -> panel melayani
  start manual. Beranda papan kendali server-render segar:
  Sedang live (nama/badge/uptime/bitrate/owner, tautan Live),
  Jadwal terdekat maks 3 (pola+jam zona+durasi), Aset dan
  playlist (jumlah per jenis, BELUM READY selesai-probe dan
  memproses terpisah, playlist+item), Riwayat terakhir 5, Server
  (sisa disk folder data, uptime proses, zona, versi); empty
  state ringkas + tautan aksi, daftar lebar slate, HP responsif,
  tanpa SSE beranda. Lonceng topbar desktop (sidebar) + HP
  (mobile-top) tanpa JS (<details>): badge HANYA gagal 24 jam
  terakhir (runs gagal, finished_at), dilewati 24 jam tampil di
  dropdown tanpa badge, plus stream live + jadwal terdekat;
  panel HP fixed supaya tidak kepotong. Pengaturan lengkap:
  zona aktif + daftar zona umum Indonesia/tetangga/UTC berlabel
  singkatan+offset + input nama IANA lain (isian manual menang),
  batas upload GB (koma desimal, 1 MB-1 TB, langsung dipakai
  init upload berikutnya, upload berjalan tidak dipotong),
  ganti password existing tetap. Ganti timezone lewat
  scheduler.ChangeTimezone (serialisasi mu tick): next_run semua
  jadwal aktif dihitung ulang jam dinding zona baru, sekali
  instant tetap, jendela berjalan tidak diubah (next = occurrence
  pertama pada/sesudah akhir jendela, occurrence zona baru di
  dalam jendela tidak memperpanjang/start dobel), nonaktif tidak
  disentuh, zona invalid ditolak sebelum apa pun berubah.
  panelPage/kosong.html dihapus (semua menu punya halaman).
  Screenshot beranda+pengaturan desktop/HP diperbarui
  docs/screenshots (data contoh, badge lonceng 1; dropdown
  desktop+HP dicek mata, panel HP awalnya kepotong lalu
  diperbaiki fixed; box-shadow dropdown dihapus karena tes
  anti-slop melarang shadow).
  Tes baru: engine reconcile 2 (varian status/run, failed+stop
  manual utuh, tolak sesudah supervisor), scheduler reconcile
  restart segar 4 (resume sekali sisa durasi+tanpa dobel, stop
  manual sebelum restart belum tick tidak dihidupkan,
  gagal/selesai/dilewati tidak dihidupkan, jendela lewat run
  ditutup jujur) + ganti timezone 3 (next_run harian/sekali/
  nonaktif, jendela berjalan utuh termasuk tick occurrence zona
  baru, invalid tidak mengubah apa pun), web 4 (beranda kosong+
  lonceng tanpa badge+auth, beranda isi live asli ffmpeg/RTMP+
  badge persis 1 gagal 24 jam [gagal lama+dilewati tidak ikut]+
  ringkasan aset, pengaturan auth/CSRF/zona invalid/batas
  invalid/simpan custom Makassar 2,5 GB+next_run berubah+init
  upload 413 di atas batas baru, boot panel reconcile+tick
  sebelum melayani). gofmt bersih, go vet ./... bersih, race
  scheduler+web hijau, go test ./... -count=1 hijau 12 paket
  (engine 114,1 dtk, web 37,3 dtk), build windows/amd64 +
  linux/arm64 hijau (binary tidak dijalankan).
  Minor diketahui: ganti timezone tidak memeriksa ulang tabrakan
  antarjadwal (sekali vs harian bisa jadi tumpang tindih di zona
  baru; tick mencatat yang kedua dilewati jujur); occurrence
  harian yang di zona baru baru tiba <=10 menit mulai sisa durasi
  pada tick berikut walau hari itu sudah jalan di zona lama
  (semantik jam dinding, dinyatakan di UI); simpan pengaturan
  tidak atomik antar zona/batas (gagal di batas sesudah zona
  tersimpan = error tampil, simpan ulang idempoten); lonceng
  dibaca segar tiap halaman panel (snapshot semua stream),
  tanpa refresh real-time; visual beranda/pengaturan/lonceng
  belum dinilai user. Belum commit/push/rilis/deploy.
- ❌ Task 9 reviewer segar 2026-12-22: BELUM BERSIH, 2 mayor.
  (1) Crash saat status stopping menelan stop manual:
  supervisor persist stop_reason ("Dihentikan manual"/
  "Jadwal dihapus"/"Restart manual") sebelum killProc grace,
  run masih terbuka; ReconcileBoot menimpa stream+run jadi
  "Server berhenti" semua, jadi tick boot me-resume jendela
  jadwal yang barusan di-stop manual / jadwalnya dihapus
  (probe seed persis keadaan crash itu; cabang resume
  scheduler membaca alasan run). Perlu pertahankan alasan
  stopping saat reconcile. (2) Simpan Pengaturan (handler
  selalu ChangeTimezone, walau zona sama/cuma ganti batas
  upload) membuang occurrence penyatuan DST jendela berjalan:
  harian 00.00+1440 America/New_York mulai hari spring-forward,
  next_run occurrence di dalam jendela diganti occurrence
  sesudah akhir jendela, stream berhenti di akhir jendela asal
  dan mati ~23 jam (probe; regresi mayor DST Task 8 lewat
  jalur pengaturan). Minor: terminal stop-manual/gagal/selesai
  bisa jalan lagi hari sama sesudah ganti zona (occurrence zona
  baru ≤10 menit lewat maupun masih akan tiba; UI belum
  menyatakan), formatGB batas sangat kecil jelek/di bawah min
  input, badge menghitung gagal ber-finished_at masa depan
  (jam mundur), tick boot 1000 occurrence terlewat ~0,28 dtk
  per jadwal, lonceng semua halaman ikut antre mu scheduler
  saat tick stop grace, ffmpeg yatim bila server kill -9 di
  luar container (tanpa Pdeathsig/job object, klaim §6),
  screenshot beranda jadwal terdekat seed-nya tidak konsisten
  (pola 19.00, next 01.25). Terverifikasi sendiri: vet+gofmt
  bersih, tes engine reconcile + web beranda/pengaturan/boot/
  jadwal + scheduler/streams/assets hijau, race scheduler+
  engine probe hijau; probe salinan /tmp: tabrakan hasil ganti
  zona dilewati tercatat tanpa dobel, sekali lewat/berjalan/
  selesai ganti zona benar, resume dua jendela stream sama
  tidak dobel, lonceng batas tepat 24 jam inklusif + badge
  total >5 benar + dilewati tanpa badge, parse batas upload
  NaN/Inf ditolak, key tujuan tidak bocor di
  beranda/pengaturan/live/jadwal/riwayat, render error password
  tetap memuat form aplikasi, screenshot desktop/HP dibaca
  (panel HP fixed, tidak kepotong; dropdown tidak di
  screenshot).
- ✅ Task 9 fixer 2026-12-22: 2 mayor + minor murah reviewer
  beres, tiap mayor/minor tes regresi terbukti gagal sebelum fix.
  Belum commit.
  1. Crash saat stopping: ReconcileBoot mempertahankan alasan
     stopping yang sudah tersimpan supervisor sebelum kill grace
     pada run+stream (Dihentikan manual/Jadwal dihapus/Restart
     manual/Jadwal dinonaktifkan/Durasi jadwal selesai dst);
     "Server berhenti" hanya starting/live/retrying + stopping
     beralasan shutdown; stopping tanpa alasan ditutup
     "Dihentikan" (stop sudah dimulai, tidak di-resume). Tick
     boot tidak me-resume stop-manual/jadwal-dihapus/nonaktif,
     restart-manual crash tidak resume sebagai jadwal; kontrol
     crash live + crash shutdown tetap resume sisa durasi. Tes:
     engine seed 10 varian status/alasan, web boot sungguhan
     (web.New reconcile+tick sinkron) seed crash persis 4 varian
     stopping + 2 kontrol resume.
  2. ChangeTimezone zona sama no-op penuh (simpan Pengaturan
     cuma batas upload tidak menghitung ulang/membuang
     penyatuan DST). Ganti zona sungguhan saat jendela berjalan
     mempertahankan next_run di dalam jendela yang diperlukan
     penyatuan bila masih valid (di dalam jendela, sesudah awal
     jendela); occurrence zona baru berlabel tanggal hari
     berikut di dalam jendela (ganti ke zona lebih maju, jendela
     ~24 jam) juga dijadikan occurrence penyatuan, bukan
     dibuang — tanpa celah ~23 jam, sinkron stop+start
     bersentuhan ke pola zona baru. Occurrence zona baru
     berlabel tanggal sama tetap dianggap run yang sama
     (perilaku lama). Tes DST America/New_York 00.00+1440 zona
     sama + ganti ke Asia/Jakarta, Jakarta->Makassar 24 jam,
     web simpan cuma batas upload zona sama next penyatuan utuh.
  Minor sekalian: formatGB maks 6 desimal rapi (1 MiB "0.001",
  bukan "0.0009765625") dan simpan ulang tampilannya tidak
  ditolak batas minimal; badge+dropdown lonceng mengabaikan
  finished_at masa depan (RecentFailures jendela [since, until]);
  terminal stop-manual/gagal/selesai/dilewati tidak jalan lagi
  hari sama sesudah ganti zona bila occurrence zona baru
  padanan tanggal hari terminal di zona lama (masih akan tiba
  maupun ≤10 menit lewat; kontrol terminal kemarin occurrence
  hari ini tetap jalan), dinyatakan di hint Pengaturan + notice
  simpan. Screenshot seed tidak konsisten tidak disentuh
  (koordinator screenshot akhir).
  Tes: gofmt bersih, go vet ./... bersih, race scheduler+streams
  penuh + engine reconcile + web beranda/pengaturan/boot hijau,
  go test ./... -count=1 hijau 12 paket (engine 115,0 dtk, web
  31,3 dtk, scheduler 1,5 dtk). Minor sisa reviewer lain tetap
  (tick boot occurrence terlewat massal, lonceng antre mu
  scheduler, ffmpeg yatim kill -9 di luar container, screenshot
  seed). Belum commit/push/rilis/deploy.
- ✅ Task 9 re-reviewer segar 2026-12-22: BERSIH, 2/2 mayor +
  minor fixer terbukti beres sendiri (probe varian sendiri di
  salinan /tmp, repo asli tidak diubah selain catatan ini).
  1. Crash stopping: suite engine 10 varian + web boot 4 stopping
     + 2 kontrol hijau; probe boot sungguhan varian lain:
     stopping "Durasi jadwal selesai" -> selesai tanpa resume,
     stopping tanpa alasan/spasi -> "Dihentikan" manual tanpa
     resume, kontrol crash starting + retrying (alasan kegagalan
     attempt) -> resume run baru jadwal, run asal "Server
     berhenti". Stop manual/jadwal dihapus/dinonaktifkan/restart
     manual tidak resume (suite), crash live + crash shutdown
     resume (suite).
  2. Timezone: zona sama no-op + ganti sungguhan DST NY 00.00+1440
     -> Jakarta penyatuan utuh tanpa celah (suite); probe sendiri
     NY -> Chicago (occurrence Chicago 9 Mar 00.00 CDT ikut
     menyatu, sinkron 10 Mar 00.00 CDT stop+start, tanpa celah),
     jendela 24 jam Jakarta -> Dhaka celah tepat 1 jam geser jam
     dinding lalu start lagi (bukan ~23 jam).
  Minor terbukti: formatGB sweep 1 MiB..1 TiB simpan ulang tidak
     pernah ditolak/di luar batas, desimal maks 6, 1 MiB "0.001";
     badge masa depan diabaikan (probe: gagal +1 jam + dilewati
     +2 jam tidak masuk badge/dropdown, tepat sekarang + tepat
     24 jam inklusif badge=2, lewat 24 jam+1 dtk di luar);
     terminal ganti zona tidak jalan lagi hari sama (suite
     manual/gagal/selesai + probe dilewati -> Dhaka besok, dan
     terminal -> Makassar zona maju next besok tidak lompat dua
     hari, kontrol terminal kemarin tetap jalan di suite).
  Race: catatan fixer satu run race web gabungan sempat FAIL
     tanpa detail tidak tereproduksi — race web beranda/
     pengaturan/boot -count=5 hijau (24,9 dtk), race web penuh
     gabungan 2x hijau (66,0 + 57,1 dtk), race scheduler+streams
     penuh + engine reconcile -count=3 hijau. Jujur: flake asal
     tidak ketemu penyebabnya, tidak muncul lagi di 7 run race
     web di atas.
  Verifikasi: go vet ./... bersih, gofmt bersih, go test ./...
  -count=1 hijau 12 paket (engine 121,0 dtk, web 39,6 dtk).
  Minor baru (eksotis, tidak memblokir): ChangeTimezone gagal
  tulis di tengah (probe trigger abort jadwal kedua) —
  settings sudah zona baru + jadwal pertama terhitung ulang,
  jadwal sisanya next_run zona lama, dan simpan ulang zona sama
  kini no-op sehingga tidak memperbaikinya (workaround ganti
  zona lain lalu kembali; occurrence lama jalan sekali lalu
  next berikutnya pola zona baru). Perbaikan murah kelak:
  settings + persist jadwal satu transaksi. Minor sisa reviewer
  lain tetap (tick boot occurrence terlewat massal, lonceng
  antre mu scheduler, ffmpeg yatim kill -9 di luar container,
  screenshot seed tidak konsisten). Belum commit, siap commit
  koordinator.
- ✅ Commit koordinator: Task 9 reconcile boot + beranda + lonceng + pengaturan (re-reviewer BERSIH)

## Verifikasi akhir fase 4 (Task 8–9) — 2026-12-22 malam
- ✅ Verifikator akhir di HEAD a48c62f, tanpa ubah kode/commit:
  go vet ./... bersih; go test ./... -count=1 -v hijau 12 paket,
  222 PASS, 0 FAIL, 0 SKIP (engine 111,7 dtk, web 30,8 dtk).
- ✅ Server nyata data sementara /tmp + listener RTMP ffmpeg lokal,
  semua lewat HTTP panel sungguhan (setup, upload chunked video
  H264+AAC GOP 2 dtk 2.349.536 byte -> probe readiness ready,
  playlist loop, tujuan RTMP lokal, stream, jadwal pendamping
  harian Setiap hari 19.00 WIB durasi 2 jam, run berikutnya
  23 Des 2026 19.00 WIB — pola dan next konsisten).
  1. Jadwal sekali dibuat 21:01:42 WIB mulai 21:02:52 (+70 dtk)
     durasi 2 menit: live otomatis tanpa klik start (run mulai
     21:02:56, terdeteksi LIVE 21:02:58), media listener
     1.048.576 -> 1.572.864 byte mengalir, beranda Sedang live
     Ambient Malam badge LIVE + Jadwal terdekat 19.00 + lonceng
     tampil; screenshot diambil saat live ini.
  2. Stop manual 21:03:19 di tengah jendela (akhir 21:04:52):
     listener final 2.705.368 byte; ditunggu 45 dtk (>2 tick
     15 dtk) masih dalam jendela, tidak bangkit, byte listener
     baru 0; riwayat Dihentikan / Dihentikan manual, durasi 0:23,
     window_state dihentikan-manual.
  3. Jadwal sekali kedua dibuat 21:04:05, jam mulai 21:04:00
     (5 dtk terlewat) durasi 2 menit: pesan panel live dimulai
     segera dengan sisa durasi, LIVE 21:04:13, media listener
     786.432 -> 1.310.720 byte. SIGTERM server 21:04:23 rc=0,
     listener final 1.424.850 byte; server nyala lagi data sama
     healthz 200, LIVE lagi 21:04:26 (resume sisa durasi), media
     listener baru 786.432 -> 1.310.720 byte; run terbuka tepat
     1 sebelum dan sesudah restart (run lama ditutup
     Server berhenti, run resume baru, tidak dobel). Durasi
     habis teramati nyata: jendela berakhir 21:06:00, run
     selesai 21:06:09, tidak live terdeteksi 21:06:10, listener
     final 12.399.539 byte, run terbuka 0, window_state selesai,
     riwayat Dihentikan / Durasi jadwal selesai durasi 1:45
     (result dihentikan + alasan itu memang semantik suite).
  4. Key plaintext tujuan tidak ada di folder data (6 file
     2.544.839 byte diperiksa rekursif), log server, dan halaman
     beranda/jadwal/riwayat/live (snapshot saat live + fetch
     ulang sesudah restart + login ulang).
  5. Screenshot saat live + jadwal terdekat di docs/screenshots/:
     beranda-desktop.png 1280x1100, beranda-hp.png 390x1000
     (menimpa lama), jadwal-desktop.png 1280x1292 (full page),
     jadwal-hp.png 390x1000. Dinilai mata: slate persis, daftar
     lebar, lonceng desktop+HP tampil, tidak ada teks kepotong
     (HP: kartu bawah terpotong viewport wajar, bisa scroll;
     nav bawah tidak menimpa daftar).
- ✅ Cleanup: server+listener berhenti rc=0, tidak ada ffmpeg/
  gowanstream yatim (pgrep kosong), data sementara /tmp dihapus.
- Yang tidak terbukti di skenario ini: visual belum dinilai user;
  tujuan RTMP platform asli (YouTube) belum diuji — listener lokal
  saja; jadwal harian pendamping hanya tampil sebagai jadwal
  terdekat, run hariannya tidak ditunggu (perilaku harian
  dibuktikan suite scheduler).

## Ringkasan Fase 4 (Task 8–9): SELESAI BERSIH
- Task 8 commit 17dc589, Task 9 commit a48c62f.
- Verifikasi akhir: 222 tes PASS 0 FAIL/SKIP 12 paket; skenario nyata
  jadwal live otomatis, stop manual tidak bangkit, restart resume
  sisa durasi, berhenti otomatis durasi habis, key tidak bocor.
- Berikutnya Task 10 QA menyeluruh menunggu perintah parent/user.

## Task 10 — QA menyeluruh lokal
- ⏳ QA per menu berjalan (browser Playwright, data contoh, RTMP lokal).
- ✅ QA setup/login/logout/Beranda/lonceng kosong: lolos desktop+HP.
- ✅ QA Aset: upload/input+drag-drop, probe READY/BELUM READY, palsu ditolak+tutup, folder/filter/rename/pindah/hapus, XSS nama aman, CSRF 403.
- ✅ QA Playlist: buat/edit mode+loop, tambah/keluarkan/naik/turun/drag persisten, cari/filter picker, peringatan BELUM READY+resolusi beda, hapus, guard aset dipakai, CSRF 403.
- ✅ QA Live: tujuan validasi URL/userinfo/query, key mask tak bocor UI/log/data, stream buat/start LIVE sungguhan/restart/stop, playlist live, bentrok tujuan ditolak, BELUM READY wajib konfirmasi (server 403 tanpa), edit saat live tak mengganggu, hapus tujuan/stream guard, CSRF 403. Stream tujuan mati retrying.
- ✅ QA Jadwal: harian pola Sen+Rab, overlap/durasi>1440/tanpa hari ditolak, edit/nonaktif/aktif, sekali live otomatis+stop durasi, stop manual tidak bangkit 45 dtk, CSRF 403.
- ✅ QA Riwayat (isi benar, pagination 63 run seed DB 2 halaman, halaman invalid dijepit), Pengaturan (zona custom invalid/Makassar, batas 1 MiB menolak upload, ganti password + sesi lain tercabut terbukti), lonceng badge 1 + dropdown gagal/jadwal, hapus jadwal harian+sekali.
- ✅ QA visual semua halaman desktop+HP: slate persis computed, tanpa putih bocor/overflow; suite go vet + go test 222 PASS 0 SKIP 12 paket.
- ✅ QA selesai: 0 kritis, 0 mayor, 7 minor baru (favicon 404, banner galat lama sesudah upload reload, datetime-local menolak detik, Restart aktif saat berhenti, Nonaktifkan di jadwal terminal, pesan ulangi password, error batas upload byte mentah). Laporan docs/qa-v0.1.md + 40 screenshot qa-*.png. Belum commit (koordinator sesudah fix).
- ✅ Fixer Task 10: 7 minor baru QA diperbaiki (favicon SVG embed + route /favicon.svg & /favicon.ico + link layout/auth; reload upload aset.js membuang ?galat=/?pesan=; datetime-local step=1 + detik nilai edit dipertahankan; Restart hanya aktif saat stream aktif di render server + SSE, Start hanya berhenti/gagal; toggle disembunyikan untuk jadwal sekali terminal, Hapus tetap; pesan "Password yang diulangi tidak sama. Periksa lagi."; error batas upload satuan MiB/GiB). Regresi terbukti gagal sebelum fix: qa_fix_test.go 4 tes, aset_js_test.mjs baru, live_js_test.mjs + aset batas upload. go vet bersih, go test ./... 226 PASS 0 FAIL/SKIP 12 paket, JS node --test live+aset+playlist 11/11. Minor lama tidak disentuh. Belum commit.
- ⏳ Reviewer segar Task 10: BELUM BERSIH, 1 regresi. Jadwal sekali
  terminal (window_state selesai/dilewati/gagal/dihentikan-manual)
  yang diedit lewat Kelola ke masa depan tetap kehilangan toggle:
  scheduler.Update tidak mereset window_state dan
  jadwalSekaliTerminal (internal/web/jadwal.go) menilai switch
  terminal sebelum cek NextRunAt/start masa depan. Terbukti server
  nyata: edit terminal -> 25 Des 2026 aktif, next_run_at terisi,
  window_state tetap 'selesai', halaman Jadwal Nonaktifkan=0
  (Hapus tetap ada; workaround uncheck "Jadwal aktif" di Kelola).
  Varian nonaktif masa depan kehilangan Aktifkan dengan sebab sama.
  Perbaikan murah: dahulukan NextRunAt != nil / start sesudah now
  sebelum switch terminal (atau reset window_state di Update) +
  tes baris terminal+next masa depan dan terminal+masa depan
  nonaktif. Sisanya bersih: favicon.svg/.ico 200 image/svg+xml
  tanpa login (POST .ico 404, tanpa bentrok auth/CSRF), link
  layout+setup/login/404, aset.js reload buang galat/pesan filter
  jenis/folder utuh, step=1 + detik edit utuh, Restart/Start/Stop
  server+SSE benar semua status termasuk transisi (stopping:
  Restart aktif, engine menserialisasi), harian + sekali berjalan
  tetap toggle, pesan password baru di setup nyata, format byte
  MiB/GiB sama helper panel. go vet + gofmt bersih, tes terkait
  web QA/404 + assets batas hijau, JS node --test 11/11, server
  nyata data /tmp favicon+setup+Live (Start aktif, Stop/Restart
  disabled saat berhenti) terbukti, shutdown bersih. Belum commit.
- ✅ Fixer ronde 2 Task 10: regresi reviewer diperbaiki di UI saja
  (pilihan aman; window_state tidak direset scheduler.Update karena
  itu riwayat jendela terakhir untuk label "Terakhir …").
  jadwalSekaliTerminal kini menilai NextRunAt != nil / start
  sesudah now sebelum switch terminal, jadi sekali terminal yang
  diedit ke masa depan aktif kembali punya Nonaktifkan dan yang
  nonaktif kembali punya Aktifkan; terminal murni tetap tanpa
  toggle, Hapus tetap ada. Regresi baris terminal+next masa depan
  aktif + terminal+start masa depan nonaktif di qa_fix_test.go
  terbukti gagal sebelum fix (Nonaktifkan 2≠3, Aktifkan 1≠2) dan
  hijau sesudahnya. go vet bersih, gofmt bersih, go test ./...
  226 PASS 0 FAIL/SKIP 12 paket. docs/qa-v0.1.md diperbarui.
  Menunggu re-review. Belum commit.
- ✅ Re-reviewer Task 10: BERSIH. Diff jadwalSekaliTerminal
  (internal/web/jadwal.go) dinilai sendiri: NextRunAt != nil /
  start sesudah now dinilai sebelum switch terminal, harian +
  sekali berjalan tetap toggle, terminal murni tetap tanpa toggle.
  go vet web+scheduler bersih, gofmt bersih, tes web
  TestQA|TestJadwal 9/9 PASS, scheduler PASS. Server nyata data
  /tmp: 2 terminal murni (selesai aktif, gagal nonaktif) tanpa
  toggle Hapus tetap; edit Kelola terminal->masa depan aktif
  (window_state tetap 'selesai', next_run_at terisi) kembali
  Nonaktifkan; terminal->masa depan nonaktif (next kosong)
  kembali Aktifkan; klik Aktifkan/Nonaktifkan sungguhan bolak-balik
  benar, shutdown bersih. Tidak ada mayor baru scope QA.
  Belum commit (koordinator).

## Task 11 — Docker + compose + install.sh
- ⏳ Implementer berjalan. Docker tidak ada di VM: image belum bisa dibangun di sini, install.sh diuji simulasi.
- ✅ Implementer Task 11 selesai lokal (belum commit): `Dockerfile`
  multi-stage (build golang:1.27.5-alpine cross-compile
  $BUILDPLATFORM/GOARCH=$TARGETARCH CGO_ENABLED=0, ldflags
  VERSION/COMMIT ke main.Version/Commit yang sudah ada, default panel
  v0.1.0-dev; runtime alpine:3.23 + ffmpeg/ca-certificates/tzdata/
  su-exec, user gowan 10001, VOLUME /data, env GOWAN_ADDR=:8080
  GOWAN_DATA=/data, EXPOSE 8080, HEALTHCHECK exec-form wget busybox
  /healthz — bukan CMD-SHELL/curl yang tidak ada di image).
  `docker-entrypoint.sh`: mulai root hanya untuk chown /data bila
  pemilik bukan 10001 (volume/bind kosong milik root; rekursif hanya
  saat pemilik beda, boot berikut tidak menyapu aset), lalu exec
  su-exec gowan; --user non-root melewati chown. Terbukti simulasi
  lokal: data milik root -> chown 10001 rekursif -> su-exec -> boot
  kedua ok. `compose.yml`: ghcr.io/awanservers/gowanstream:latest,
  ${BIND:-127.0.0.1}:8080:8080, ./data:/data, restart unless-stopped,
  GOWAN_SECRET/TZ dari .env default kosong/Asia/Jakarta, healthcheck
  warisan image. `install.sh` POSIX idempotent pesan Indonesia:
  cek docker (pasang get.docker.com via sudo bila perlu), deteksi
  docker perlu sudo, cek plugin compose, folder ~/gowanstream/data
  (GOWANSTREAM_DIR bisa diganti), .env secret acak 64 hex 0600 hanya
  bila belum ada, compose.yml diunduh atomik dari raw GitHub main,
  pull+up, tampil URL/log/update. Simulasi stub docker/curl/sudo/id
  di /tmp: install baru PASS, update PASS (.env identik byte-per-byte,
  data penanda utuh), docker-belum-ada PASS (installer diunduh, jalan
  via sudo stub, lanjut pull+up); sh -n bersih (shellcheck tidak ada
  di VM). CI: job tes (vet, go test, node --check+node --test 3 file
  JS, build linux amd64/arm64+windows amd64) + job image (build amd64
  load lokal -> Trivy gate HIGH/CRITICAL ignore-unfixed -> push
  multi-arch GHCR latest+sha-xxxx hanya push main, bukan PR;
  packages:write hanya job image). `release.yml` tag v*: tes, binary
  linux amd64/arm64+windows amd64 (ldflags versi tag+commit),
  image semver+latest dengan gerbang Trivy sama, GitHub Release +
  SHA256SUMS, notes dari CHANGELOG.md bagian ## vX.Y.Z atau
  --generate-notes; contents:write hanya job release. CHANGELOG.md
  baru (v0.1.0), .dockerignore, README dilengkapi (one-liner, Docker
  manual, binary+ffmpeg PATH wajib, tabel env incl BIND, data/
  backup/update + peringatan secret, bind LAN, versi). Tambahan kecil:
  flag `-version`/`--version` di main + tes. Verifikasi lokal: YAML
  compose+2 workflow parse python-yaml ok; go vet bersih, go test
  ./cmd ok; binary ldflags VERSION=0.1.0 COMMIT=abc1234 ->
  `-version` = "GoWanStream v0.1.0 (abc1234)", server data /tmp
  healthz 200 "ok", log versi benar, shutdown bersih; cross-build
  arm64 (ELF aarch64 statis) + windows .exe ok. BELUM terbukti:
  image belum pernah dibangun (Docker tidak ada di VM), workflow
  belum pernah jalan, tag golang:1.27.5-alpine/alpine:3.23 dan
  ffmpeg Alpine belum terverifikasi nyata — semua menunggu CI
  pertama sesudah push (Task 12). Belum commit/push.
- ❌ Reviewer segar Task 11: BELUM BERSIH, 3 mayor. (1) Entrypoint
  selalu `exec su-exec gowan` walau `--user root`, jadi saran manual
  di komentarnya sendiri (`docker compose run --rm --user root ...
  chown -R 10001:10001 /data` untuk isi lama sebagian root) jalan
  sebagai gowan dan gagal chown file root — terbukti simulasi stub
  su-exec: boot1 data root ter-chown rekursif 10001 ok, file root
  baru di dalam dir 10001 tidak diperbaiki boot2 (sesuai desain),
  dan perintah chown manual tetap lewat su-exec. Perbaiki: perintah
  selain binary aplikasi exec apa adanya (root tetap root), atau
  ganti saran ke `docker compose exec --user root`. (2) Backup README
  (`tar czf ... data .env compose.yml` tanpa sudo) gagal untuk user
  host biasa: /data bind jadi milik uid 10001 dan db.Open
  mengetatkan folder data ke 0700 (internal/db/db.go), jadi tar
  tidak bisa membaca data sama sekali. Perbaiki panduan (sudo tar /
  tar via container) atau longgarkan. (3) Update via install.sh
  menimpa compose.yml utuh, padahal README menyuruh user mengedit
  compose.yml untuk ganti port host bila 8080 bentrok — update
  diam-diam mengembalikan port 8080, panel bisa gagal bind.
  Perbaiki: port lewat env (mis. ${PORT:-8080} + .env) supaya
  compose tidak perlu diedit, atau installer mempertahankan/backup
  editan. Minor tidak memblokir: contoh GOWANSTREAM_DIR=/opt/...
  mati mkdir permission denied tanpa pesan/sudo untuk user biasa;
  compose.yml.tmp tertinggal bila unduhan gagal (compose lama utuh,
  terbukti simulasi); .env terputus di tengah tulis dipertahankan
  apa adanya run berikut; Trivy hanya scan image amd64, varian
  arm64 yang ter-push tidak ter-scan dan push adalah rebuild;
  VERSION CI hardcode 0.1.0-dev akan menimpa latest rilis dengan
  label versi basi sesudah rilis pertama; rerun release.yml gagal
  di `gh release create` bila release sudah ada; tag non-semver
  tidak divalidasi; action pihak ketiga pin tag bukan SHA;
  container_name tetap bentrok untuk dua instalasi sehost.
  Yang terbukti bersih: HEALTHCHECK exec-form wget busybox (ada di
  Alpine, /healthz publik 200 "ok"); sinyal exec su-exec -> app
  PID 1 + SIGTERM ditangani main; chown rekursif hanya bila pemilik
  dir beda; compose bind default 127.0.0.1; .env secret 64 hex
  0600, update identik byte-per-byte + data utuh (simulasi stub
  docker/curl sendiri, bentuk pipe curl|sh dan file, unduhan gagal
  compose lama utuh); sh -n bersih; YAML compose+ci+release parse
  ok; CI push GHCR hanya push main (PR/fork tidak), permissions
  sempit per job, Trivy gate sebelum push; release tag v* ->
  version tanpa v ke ldflags binary+image semver+latest, notes
  CHANGELOG; build-arg VERSION/COMMIT sampai panel (sidebar v+versi
  + commit) dan `-version` binary ldflags implementer mencetak
  "GoWanStream v0.1.0 (abc1234)" (Go tidak ada di PATH VM reviewer,
  tidak build ulang); ffmpeg Alpine cukup untuk pemakaian kode
  (-c copy + muxer flv + rtmp/rtmps gnutls, probe ffprobe,
  thumbnail mjpeg+scale native, tanpa encoder eksternal); tzdata
  ada + embed time/tzdata di kode; tag golang:1.27.5-alpine dan
  alpine:3.23 terkonfirmasi ada di Docker Hub (cari web reviewer).
  Image/workflow tetap belum pernah jalan nyata (Docker tidak ada).
- 🔧 Fixer Task 11 (3 mayor reviewer + minor murah): (1) entrypoint
  hanya drop privilege untuk binary aplikasi (`gowanstream`/
  `/usr/local/bin/gowanstream`/flag `-*`/tanpa argumen); perintah
  lain (chown/sh manual) exec apa adanya sebagai user pemanggil,
  data tidak disentuh — saran `docker compose run --rm --user root
  ... chown -R 10001:10001 /data` kini benar-benar jalan root.
  (2) README backup+restore pakai `sudo tar` (data uid 10001 0700
  tak terbaca user host; restore sudo memulihkan ownership),
  plus perintah chown perbaikan via container. (3) Port host lewat
  env: compose `${BIND:-127.0.0.1}:${PORT:-8080}:8080`, `.env`
  baru berisi `PORT=8080`, README/compose/Dockerfile menyuruh edit
  `.env` bukan compose.yml; installer mempertahankan `.env`
  byte-per-byte (PORT custom selamat update) dan URL akhir
  mengikuti PORT. Minor sekalian: trap bersihkan compose.yml.tmp
  saat unduhan gagal; pesan jelas + saran sudo bila
  GOWANSTREAM_DIR tak bisa dibuat; CI VERSION `dev-<sha>` (bukan
  hardcode 0.1.0-dev); rerun release idempotent (`gh release view`
  dulu, ada -> `upload --clobber`). Minor lain tetap dicatat saja
  (Trivy amd64 saja/rebuild push, .env terputus tengah tulis, tag
  non-semver, pin SHA action, container_name bentrok dua instalasi).
  Simulasi stub sendiri lulus semua: entrypoint app root
  chown+su-exec / owner benar tanpa chown / -version / chown manual
  root tanpa su-exec+data tak disentuh / sh manual / app non-root
  langsung; install baru (.env PORT=8080 0600, URL 8080), update
  PORT=18080 utuh byte-per-byte + data utuh + URL 18080, .env lama
  tanpa PORT utuh default 8080, unduhan gagal compose lama utuh +
  tmp bersih, dir tak bisa dibuat pesan jelas. sh -n
  install+entrypoint+blok release bersih; YAML compose+ci+release
  parse ok. Image/workflow tetap belum jalan nyata (Docker tidak
  ada di VM). Belum commit — menunggu re-reviewer.
- ⏳ Re-reviewer Task 11: BELUM bisa dinyatakan bersih — verifikasi
  statis 3 mayor lolos (entrypoint: perintah selain binary/flag
  aplikasi `exec "$@"` apa adanya sebagai pemanggil, jadi chown
  manual `--user root` tidak lewat su-exec dan data tak disentuh;
  jalur aplikasi root tetap chown bila pemilik ≠10001 lalu
  `exec su-exec gowan`; README backup+restore kini `sudo tar`
  dua arah; port host `${PORT:-8080}` di compose + `PORT=8080` di
  `.env` baru, installer tidak menulis ulang `.env` yang ada dan
  URL akhir membaca PORT darinya; unduhan compose ke
  `compose.yml.tmp` + trap EXIT/INT/TERM menghapus tmp, `mv` hanya
  sesudah unduhan sukses jadi compose lama utuh bila gagal).
  `sh -n` install.sh+docker-entrypoint.sh bersih; YAML
  compose+ci+release parse ok (ports terkonfirmasi
  `${BIND:-127.0.0.1}:${PORT:-8080}:8080`). Mayor baru scope
  Docker/install/CI tidak ditemukan dari baca statis; minor lama
  tetap (Trivy amd64 saja/rebuild push, .env terputus tengah tulis,
  tag non-semver, pin SHA action, container_name dua instalasi)
  plus kosmetik CI VERSION `dev-<sha>` tampil `vdev-<sha>` di
  panel/`-version`. Simulasi stub TIDAK dijalankan re-reviewer:
  hasil tool pertama memicu execution-risk check yang melarang
  menjalankan isi repo, jadi klaim simulasi fixer belum
  terverifikasi independen — perlu persetujuan eksplisit untuk
  menjalankan simulasi stub, atau terima verifikasi statis ini.
  Image/workflow tetap belum jalan nyata. Belum commit.
- ✅ Verifikasi akhir koordinator: go vet bersih, go test ./... -v 0 FAIL 0 SKIP (226 PASS termasuk subtes menurut fixer), JS 11/11, race engine+scheduler hijau. Re-reviewer statis bersih; simulasi stub fixer+reviewer sebelumnya lulus, re-reviewer terhalang execution-risk menjalankan stub ulang.
- ✅ Commit koordinator: Task 11 Docker/compose/install/CI.
## Ringkasan Task 10–11: SELESAI BERSIH lokal. Berikutnya Task 12 repo publik/rilis/deploy keputusan user. Image+workflow belum pernah jalan (Docker tidak ada di VM).

## Task 12 — Repo publik + rilis v0.1.0
- ⏳ Repo github.com/awanservers/GoWanStream terverifikasi public, kosong, token push=true. Grep secret/domain pribadi bersih. README dipangkas bare minimum + LICENSE MIT ditambah sebelum push pertama.
- ⏳ Push main selesai HEAD 1e88b95 (151 berkas; tree API menolak satu tree besar, jadi beberapa commit berurutan dengan workflow di akhir, CI concurrency membatalkan run antara). Pantau CI main.
- ❌ CI main pertama merah di job image saja: `aquasecurity/trivy-action@0.28.0` tidak ada (tes/vet/JS/build 3 platform hijau). Diperbaiki ke `v0.36.0` (versi terbukti di AwanStream) di ci.yml+release.yml.
- ✅ CI main hijau run 51092538817 (vet/tes/JS/build 3 platform + image multi-arch GHCR + Trivy lolos) di commit 03241c7. Tag v0.1.0 dibuat, pantau release workflow.
- ✅ Release v0.1.0 terbit run 51094351503 hijau semua job. Aset: binary linux amd64/arm64 + windows amd64 + SHA256SUMS. Image ghcr.io/awanservers/gowanstream:0.1.0 = latest, manifest publik amd64+arm64 terverifikasi anonim.
- ⏳ Deploy QA VM instabox awanse (keputusan user): port host 8081 bind 172.17.0.1, /data/gowanstream, image :0.1.0. Akses VM via browser aaPanel — di luar kemampuan subagent generik, diteruskan ke parent sebagai tugas browser. Hostname Cloudflare langkah user.

## Rombak UI sesuai panel acuan (2026-12-26, perintah user)
- ✅ Audit UI panel acuan read-only: docs/panel-acuan-ui-audit-2026-12-26.md.
- ⏳ Implementer rombak semua halaman (shell topbar/sidebar collapse, aksen per menu, token audit, Beranda/Aset/Playlist/Live/Jadwal/Riwayat/Pengaturan/login). Fungsi tidak berubah. Screenshot dulu ke user, belum push/rilis/deploy.
- ✅ Implementer rombak UI selesai: semua halaman gaya panel acuan, tes 12 paket hijau 0 skip, JS 11/11, 22 screenshot panel-* dinilai sendiri.
- ⏳ Reviewer segar visual vs audit + regresi fungsi.
- ✅ Reviewer segar BERSIH 0 kritis 0 mayor (22 screenshot vs audit, fungsi tidak regresi, tes web+JS hijau). Minor dicatat.
- ⏳ Fixer minor murah: checkbox putih bocor, jam 24:xx, urut aset pulih, label tile, kedip collapse.
- ✅ Fixer minor 4/5 beres (putih bocor hilang terbukti screenshot, jam h23, urut pulih, label tile); kedip collapse dilewati CSP script-src 'self'.
- ⏳ Re-reviewer fixer.
- ✅ Re-reviewer BERSIH. Rombak UI sesuai panel acuan selesai lokal, screenshot menunggu penilaian user sebelum push/rilis/deploy.

## Rilis v0.1.1 — UI panel acuan (2026-12-26, persetujuan user)
- ⏳ User menyetujui screenshot, rilis v0.1.1 + deploy QA. Bump CHANGELOG + versi default 0.1.1-dev, berkas sisa v0.1.0 (README bare minimum, LICENSE, trivy v0.36.0, audit UI) di-commit rapi. Tes akhir, push main sekali jalan, pantau CI, tag v0.1.1.
- ✅ Tes akhir lokal: go vet bersih, go test ./... -count=1 -v 205 PASS 0 FAIL 0 SKIP. Push main satu commit d75c813 (50 berkas berubah/baru, CI jalan sekali). CI main hijau run 51964108411 (vet/test/build + image multi-arch + Trivy). Tag v0.1.1 dibuat, pantau release workflow.
- ✅ Release v0.1.1 terbit run 51965088181 hijau semua job (vet/test, binary linux amd64/arm64 + windows, image multi-arch + Trivy, GitHub Release). Aset terverifikasi: 3 binary + SHA256SUMS. Image ghcr.io/awanservers/gowanstream:0.1.1 = latest, manifest publik amd64+arm64 terverifikasi anonim. Siap deploy QA VM instabox oleh parent (update image :0.1.1, port 8081, data/secret tidak diubah). Catatan ledger ini lokal, belum ter-push (menghindari CI jalan lagi hanya untuk ledger).

## Fase Playlist paritas panel acuan (2026-12-26, perintah user)
- ✅ Koleksi di dalam Aset: segmented File Media/Koleksi, pill tab Video/Muxing/Judul/Thumbnail + count, search, sort Nama A-Z/Z-A/Terbaru/Terlama, toggle grid/list, tombol buat per jenis. Menu Playlist sidebar tetap mengarah Koleksi.
- ✅ Video Playlist modal panel acuan (filter folder/search/status, Pilih Semua, badge SEDANG DIPAKAI, panel Urutan Terpilih naik/turun/hapus). Muxing Playlist modal dua kolom hijau/pink + kartu "N Video • M Audio". Judul Playlist grup CRUD + detail search/manual+counter/CSV-TXT impor/ekspor/template. Thumbnail Playlist grup CRUD + detail tarik folder/file/upload baru/bulk hapus bernomor. Badge DIGUNAKAN; hapus terkunci server bila dipakai stream/jadwal (FK RESTRICT + guard), edit terkunci saat stream pemakai live (edit saat berhenti berlaku run berikutnya, isi dibaca segar tiap start).
- ✅ Migrasi 0005_koleksi: playlists.kind, playlist_items.side, title_items, streams.play_mode (loop-urut/loop-acak/tanpa-loop diturunkan dari order_mode/loop lama), schedules.play_mode ('' = ikut stream) + title/thumbnail_playlist_id. Tes migrasi dari skema v4: item lama (termasuk dobel) utuh, mode benar, jadwal lama tidak berubah.
- ✅ Engine muxing satu koneksi RTMP: video concat stream-loop + audio concat, map 0:v copy + 1:a AAC 160k/48kHz stereo aresample, TANPA -shortest. Tanpa Loop dibatasi -t total durasi audio (selesai saat audio habis); Loop/Acak mengacak audio saat start. Temuan tes RTMP lokal: concat+stream_loop gagal seek mp3 di titik loop ("Operation not permitted"), jadi mode loop mengulang entri daftar concat audio target ~7 hari (cap 50.000 entri) tanpa seek. Tes RTMP lokal nyata: Tanpa Loop selesai ~total audio tanpa retry, Loop melewati akhir audio, Acak urutan terbalik terbukti, start berikutnya baca isi terkini, stop bersih tanpa yatim, stream key tidak bocor log/riwayat.
- ✅ Live/Jadwal: dropdown playlist berlabel (Video)/(Muxing), mode putar Loop/Urut-Loop/Acak-Tanpa Loop di stream, jadwal bisa ikut stream/menimpa + pilih grup judul/thumbnail (mengunci hapus grup; rotasi judul/thumbnail YouTube API belum dibangun, fase berikutnya).
- ✅ Keamanan: CSRF semua POST baru (termasuk multipart), validasi tipe aset per sisi server, CSV formula injection dinetralkan ekspor + batas impor 2 MiB/1000 baris, upload gambar maks 20 MiB + ekstensi + isi ffprobe + dimensi >0 (file teks .png ditolak).
- ✅ Tes: go vet bersih; go test ./... -count=1 -v 216 PASS 0 FAIL 0 SKIP (12 paket); JS node --test 10/10. Screenshot 14 berkas docs/screenshots/koleksi-*-desktop/hp.png (4 tab, modal muxing, detail judul/thumbnail) dinilai sendiri, overflowX HP 0, picker HP + tab pill scroll diperbaiki dari screenshot.
- ✅ Commit lokal fase playlist e35a800; BELUM push/rilis/deploy (keputusan user). Beda tersisa vs panel acuan: rotasi judul/thumbnail ke YouTube API belum ada (pilihan grup + guard saja).
- 🔧 Fixer reviewer fase playlist (2026-12-26 malam, commit lokal berikutnya, tanpa push/rilis/deploy):
  - M1 audio muxing beda codec: concat DEMUXER audio diganti concat FILTER — tiap file didecode sendiri via amovie + normalisasi 48kHz/stereo/asetpts sebelum concat, encode AAC; campuran mp3/wav/flac/m4a (sample rate/channel beda) terbukti bunyi bersih RTMP lokal (durasi ~8 dtk, energi bandpass tiap segmen >-38 dB). Escape path filter dua lapis teruji kutip/spasi/kurung/titik-koma/titik-dua/backslash/koma/sama-dengan; mp3 bersampul attached-pic jalan.
  - M2 loop muxing bisu: durasi audio kosong di-ffprobe di SEMUA mode (bukan hanya Tanpa Loop); satu attempt loop dibatasi -t sepanjang siklus (pengulangan daftar target ~24 jam, maks 256 instance amovie), ffmpeg keluar bersih lalu supervisor memulai siklus berikutnya run yang sama tanpa backoff (siklus <1 dtk = gagal, anti putar panas). Terbukti tes siklus pendek + durasi DB NULL: PID berganti, live lagi, media mengalir, satu run.
  - M3 multipart temp: ParseMultipartForm dibuang; parse streaming, part pertama wajib csrf_token dan divalidasi sebelum part file dibaca/disimpan (file mendahului CSRF = 403 tanpa sentuh disk), temp milik sendiri dibersihkan defer cleanup di handler + semua jalur gagal. Tes TMPDIR kosong sesudah sukses/CSRF salah/file-sebelum-CSRF/upload palsu.
  - Minor: impor format dari ekstensi (.txt judul berkoma utuh, .csv parse CSV, ekstensi lain ditolak); dobel item lama dipertahankan modal+server (panel urutan per kemunculan); Ganti Nama grup DIGUNAKAN nonaktif UI + guard server jadwal; endpoint legacy item (+Update lama) guardEdit saat live; filter picker reset tiap modal dibuka; peringatan muxing tidak lagi menyinggung audio video yang dibuang/codec beda antar audio; folder_id sampah/negatif ditolak jelas; template hanya grup judul; grup kosong ditolak server saat dipilih jadwal (+label kosong di dropdown); batas form koleksi/bulk/reorder 16 KiB -> 256 KiB berpesan jelas (1000 item terbukti tersimpan).
  - Tes: go vet bersih; go test ./... -count=1 -v 250 PASS 0 FAIL 0 SKIP; JS node --test 10/10 (aset 1 + live 5 + playlist 4); screenshot koleksi-judul-desktop/hp diperbarui (Ganti Nama+Hapus DIGUNAKAN redup, overflowX 0) dinilai sendiri.
  - Sisa diketahui: siklus loop muxing = koneksi RTMP baru tiap ~24 jam (atau lebih cepat bila daftar audio panjang: 1 putaran saja per siklus); rotasi judul/thumbnail YouTube API tetap fase berikutnya.

## Rilis v0.2.0 — Fase Playlist paritas panel acuan (2026-12-27, persetujuan user)
- ⏳ User menyetujui screenshot Koleksi, rilis v0.2.0 + deploy QA + lanjut fase aset (deploy/fase aset oleh parent sesudah rilis). Bump CHANGELOG + versi default 0.2.0-dev. Tes akhir, push main sekali jalan, pantau CI, tag v0.2.0.
- ✅ Tes akhir lokal: go vet bersih, go test ./... -count=1 -v 250 PASS 0 FAIL 0 SKIP. Push main satu commit 5b08679 (53 berkas, CI sekali). CI main hijau run 51979968062 (vet/test/JS/build 3 platform + image multi-arch + Trivy). Tag v0.2.0 dibuat, pantau release workflow.
- ✅ Release v0.2.0 terbit run 51981069865 hijau semua job. Aset: binary linux amd64 15.212.704 B, linux arm64 14.221.472 B, windows amd64 15.391.232 B, SHA256SUMS.txt. Image ghcr.io/awanservers/gowanstream:0.2.0 = latest, manifest publik amd64+arm64 terverifikasi anonim. Siap deploy QA oleh parent (update image :0.2.0 port 8081, backup dulu, data/secret utuh, AwanStream tidak disentuh), lalu fase aset.

## Fase Aset paritas panel acuan (2026-12-27, implementer lokal, TANPA push/rilis/deploy)
- ⏳ Mulai dari v0.2.0 (250 PASS). Scope: File Media tab underline aksen per jenis + toolbar search/sort/view persisten, folder kartu + breadcrumb + drag pindah + load-more (hapus folder berisi DITOLAK), kartu file grid/list/detail + checkbox bulk + badge TERKUNCI SEDANG DIPAKAI + READY/BELUM READY, preview/rename modal (ekstensi tetap), upload modal bulk per tab (format audit, chunked resume lama di balik modal), import GDrive/link langsung streaming + SSRF guard ketat + status persisten DB + folder Drive rekursif terbatas. Tes baru sort/view/folder guard/bulk/rename/import lokal/SSRF, screenshot aset-* desktop+HP dinilai sendiri.
- ✅ Tahap backend+UI: migrasi 0006 import_jobs; store folder ukuran/tanggal + hapus berisi ditolak, rename ekstensi tetap + terkunci dipakai, sort/search/limit server, bulk hapus/pindah (terkunci dilewati+dilaporkan), UsedAssetIDs playlist/stream/jadwal; upload format dipersempit audit (video MP4/MKV/WEBM, audio MP3/WAV/M4A/FLAC/OGG/AAC, gambar JPG/JPEG/PNG/WEBP/GIF) di server+modal; import GDrive file (konfirmasi virus-scan) + folder rekursif maks 3 tingkat/100 file + link langsung, streaming ke disk, SSRF guard https publik + resolve semua IP publik + pin IP + redirect dicek ulang maks 5 + timeout/batas/disk, status persisten antre/jalan/selesai/gagal, seam tes internal importAllowHosts/importDriveBase tanpa env/UI. Halaman File Media: tab underline Video hijau/Audio pink/Images ungu+count, toolbar aksen per tab (search/sort/GDRIVE/Folder Baru/UPLOAD/view toggle, audio tanpa detail), folder kartu oranye hover rename/hapus, File di Luar Folder, breadcrumb drag-keluar, drag ke folder + tombol Pindah, load-more, kartu grid/list/detail checkbox bulk + badge resolusi/ukuran/bitrate/dimensi + READY/BELUM READY + TERKUNCI SEDANG DIPAKAI, preview player native, rename modal ekstensi tetap, upload modal bulk progres per file (chunked resume lama), import modal + status polling. View/sort persisten localStorage+query.
- ✅ Tes baru tahap ini hijau: assets import link langsung/Drive file konfirmasi/folder rekursif/SSRF (IP privat, metadata, localhost, http, userinfo, resolve privat, redirect ke privat)/tidak publik jujur; sort 4 arah/search % literal/limit; folder guard+ukuran; rename ekstensi+terkunci; bulk; web view/sort/folder/terkunci/bulk CSRF/preview-download/import CSRF-SSRF; JS aset 3/3 (upload modal MULAI, persist view/sort, format ditolak).
- ✅ Screenshot 24 berkas docs/screenshots/aset-*.png (video/audio/gambar grid+list, video+gambar detail, dalam folder, bulk, modal upload/import/preview; desktop 1440 + HP 390, data contoh server lokal, overflowX 0 semua) dinilai sendiri vs audit: aksen tab hijau/pink/ungu berganti di underline+UPLOAD+view toggle, folder oranye nama+N File+ukuran+tanggal, badge TERKUNCI merah + READY/BELUM READY. Perbaikan dari screenshot: folder kartu diperlebar (nama tidak terpotong tombol hover), tanggal folder pendek, meta kartu tidak dobel badge/tanggal, list meta satu baris, status import ringkas, urutan format modal sesuai audit.
- ✅ Tes akhir: gofmt bersih, go vet ./... bersih, go test ./... -count=1 -v 259 PASS 0 FAIL 0 SKIP (12 paket; 250 lama + 9 baru), JS node --test 12/12 (aset 3 + live 5 + playlist 4). Paket assets+web diulang hijau sesudah fix kecil terakhir (HTTP/2 import, drag tidak mulai dari tombol/checkbox).
- Beda tersisa jujur: import Drive belum dites ke Drive asli (hanya server Drive palsu lokal: uc download, konfirmasi virus-scan, embeddedfolderview rekursif); listing folder Drive publik bergantung format HTML embeddedfolderview Google yang bisa berubah. File Google Docs/Sheets/Slides ditolak jelas (bukan media). Import file beda jenis dengan folder tujuan masuk tanpa folder + catatan status (folder per jenis). Belum push/rilis/deploy.
- 🔧 Fixer reviewer fase aset (2026-12-27, commit lokal berikutnya, TANPA push/rilis/deploy):
  - M1 tes import flaky: WaitIdle tidak lagi menunggu probe sebelum import. Counter pending atomik import+probe (naik sebelum masuk antrean, turun sesudah selesai; probe hasil import terhitung sebelum importPending turun, tanpa celah nol palsu), WaitIdle loop sampai keduanya nol. Bukti: `go test ./internal/assets/ -run TestImportLinkLangsungDanDriveFile -count=10` hijau semua; race assets (import/bulk/sort) hijau.
  - M2 load-more mentok 600: pagination offset sungguhan. Chunk 60 kartu per render (mulai=60/120/…, tanpa cap total), JS menempel fragmen kartu chunk berikutnya (define aset-cards, header X-Aset-Has-More/Next-Mulai/Shown/Total, binding kartu baru tanpa dobel listener, checkbox tercentang tidak hilang), tanpa JS link membuka chunk itu halaman penuh, mulai melewati akhir mundur ke chunk terakhir, label "(60 dari 650)". Tes web 650 aset: file-600/649 terjangkau di mulai=600, HasMore jujur habis di ekor; tes store offset tanpa tumpang tindih.
  - Minor: bulk pindah + drag/modal pindah melewati/menolak file TERKUNCI SEDANG DIPAKAI dan melaporkan namanya (MoveAsset guard ErrInUse sama rename/hapus; kartu terkunci draggable=false + tombol Pindah nonaktif); isPublicIP blokir tambahan 0.0.0.0/8, Teredo 2001::/32, 6to4 2002::/16, discard 100::/64, benchmarking 2001:2::/48 + tes (publik v4/v6 tetap lolos); polling import tanpa batas 10 menit selama job antre/jalan (backoff 3→5→10 dtk) dan API/kartu memuat SEMUA job aktif bukan 5 terakhir (ListImportJobsDisplay: semua aktif + selesai/gagal belum ditutup maks 5); kartu status Import bisa ditutup per job selesai/gagal (migrasi 0007 dismissed_at + POST /aset/import/{id}/tutup CSRF, job aktif tidak bisa ditutup); pesan kuota Drive terdeteksi dari halaman "too many users"/quota (HTML 200 maupun 403, file + folder) menyebut kuota habis coba besok; visual folder grid track terbatas 220–260px (2 folder tidak membentang, nama/meta terbaca, tombol hover melayang tanpa padding kanan permanen; sentuh tombol di bawah nama), checkbox grid custom terang beraksen jenis (bukan kotak hitam pekat), URL import panjang wrap rapi HP. Kartu video durasi+codec+tanggal dipertahankan.
  - Tes: gofmt bersih, go vet ./... bersih, go test ./... -count=1 -v 264 PASS 0 FAIL 0 SKIP (259 lama + 5 baru), JS node --test 14/14 (12 lama + polling >200 poll + load-more append). Screenshot baru docs/screenshots/aset-folder-grid-desktop.png + aset-folder-grid-hp.png + aset-import-status-hp.png (server lokal data contoh, overflowX 0) dinilai sendiri: folder 260px tidak membentang, import MENGUNDUH tanpa Tutup + GAGAL/SELESAI ber-Tutup, URL panjang wrap HP, checkbox terang. Perbaikan dari screenshot pertama: grid 6 kolom terlalu sempit (nama tertutup tombol) diganti track 220–260px, checkbox native hitam diganti custom.

## Rilis v0.3.0 — Fase Aset paritas panel acuan (2026-12-27, persetujuan user)
- ⏳ User menyetujui screenshot aset, rilis v0.3.0 + deploy QA + lanjut fase streaming tahap 1 (deploy/streaming oleh parent). Bump CHANGELOG + versi default 0.3.0-dev. Tes akhir lokal: go vet bersih, go test ./... -count=1 -v 264 PASS 0 FAIL 0 SKIP, JS 14/14. Push main sekali jalan, pantau CI, tag v0.3.0.
- ✅ Push main satu commit c73aa43 (51 berkas, CI sekali). CI main hijau run 52056479240. Tag v0.3.0, Release hijau run 52057487327 semua job. Aset: linux amd64 15.876.256 B, linux arm64 14.876.832 B, windows amd64 16.068.608 B, SHA256SUMS.txt. Image ghcr.io/awanservers/gowanstream:0.3.0 = latest, manifest publik amd64+arm64 terverifikasi anonim (digest sama). Siap deploy QA oleh parent, lalu fase streaming tahap 1. Ledger ini lokal belum ter-push.

## CI linux/amd64 saja (2026-12-27, perintah user)
- ✅ ci.yml+release.yml: binary hanya linux/amd64, image hanya linux/amd64 (QEMU dibuang), Trivy tetap. README+CHANGELOG (Belum rilis) diperbarui. YAML valid. Commit lokal, belum push — ikut rilis berikutnya fase streaming.

## Fase Streaming tahap 1 paritas panel acuan, tanpa YouTube API (2026-12-27, implementer lokal, TANPA push/rilis/deploy)
- ⏳ Mulai dari v0.3.0 aset (264 PASS) + commit CI linux/amd64 saja. Scope: Live tab Sesi Aktif/Terjadwal/Riwayat + statistik Total/Sedang Live/Terjadwal/Riwayat, search/filter mode/sort/grid-list persisten, menu Jadwal/Riwayat sidebar ke tab terkait (route lama /jadwal /riwayat tetap membuka tab sama); folder live Semua Sesi + kartu N Sesi buat/rename/hapus berisi ditolak + Masukkan ke Folder sesi/jadwal/riwayat; modal Mulai Live Manual (nama opsional, Manual Video filter folder/search/checkbox/panel urutan naik-turun-hapus vs Gunakan Playlist Video/Muxing berlabel, Loop/Urut-Loop/Acak-Tanpa Loop, platform preset YouTube/Facebook/Custom RTMP URL otomatis/custom bebas, key terenkripsi ••••+4, tujuan lama terpakai); modal Jadwalkan Live (playlist saja, Loop/Tanpa Loop, platform+key, Setiap Hari/Sekali Jalan/Hari Tertentu Senin-Minggu, jam zona aplikasi berlabel WIB/WITA/WIT, durasi chip 1/2/3/6/12/24 jam/Custom menit + estimasi berhenti, multi-slot jumlah+jeda berurutan anti tumpang tindih satu tujuan + gagal sebagian dilaporkan jujur, grup judul/thumbnail dipilih tersimpan tahap 2); kartu aktif timer+badge platform/mode+sumber+mulai/stop+Ubah Stop modal+STOP konfirmasi modal; terjadwal Jeda/Lanjutkan/Edit/Duplikat/hapus + badge DIJEDA (jeda menghentikan run live, tidak jalan sampai dilanjutkan); riwayat durasi+Reaktivasi wajib modal konfirmasi (server menolak tanpa konfirmasi)+Jadwal Ulang modal+hapus. Keputusan §12 tetap.
- ✅ Backend: migrasi 0008_streaming (destinations.platform backfill host URL tanpa mengubah URL/key lama, live_folders, folder_id streams/schedules/runs FK RESTRICT, streams.stop_at/stop_run_id, snapshot runs platform/play_mode/source_label, stream_videos Manual Video berurutan + aset terkunci hapus/rename/pindah); destinations preset URL dipaksa server + FindOrCreate tidak menumpuk tujuan sama; streams CreateManual/CloneForSchedule/SetStopAt/folder CRUD+pindah 3 jenis/RunsFiltered; engine Manual Video concat urutan/acak + snapshot riwayat; scheduler overlap satu tujuan hanya bila diminta modal Jadwalkan (CheckDestination, jalur lama perilaku lama), Ubah Stop tick terikat run persis + SetWindowEnd jendela jadwal, jeda = enabled lama.
- ✅ UI: halaman Live satu template 3 tab (statistik 4 tile, tab underline biru + count, toolbar search/mode/sort auto-apply + grid/list persisten localStorage, folder strip, kartu grid/list badge platform/mode/key masked, tujuan tersimpan + Tambah tujuan modal preset di tab Aktif, semua modal manual/jadwalkan/edit jadwal/folder/pindah/ubah stop/konfirmasi STOP/reaktivasi/jadwal ulang). JS live.js modal generik + picker urutan + platform preset + timer + ingat tab/view; jadwal.js tipe/chip durasi/estimasi/multi-slot. Form/route lama stream/tujuan/jadwal tetap jalan.
- ✅ Tes baru: migrasi 0008 dari skema v7 (platform backfill, folder/stream_videos FK, snapshot riwayat); destinations preset+FindOrCreate+masked; web Manual Video multi RTMP lokal asli + manual playlist tujuan lama RTMP lokal, Jadwalkan multi-slot sebagian gagal jujur tanpa sesi yatim, folder CRUD/pindah 3 jenis/hapus berisi ditolak, platform preset tujuan, Reaktivasi tanpa konfirmasi tidak jalan + berkonfirmasi live, Ubah Stop tick berhenti beralasan + Jeda/Lanjutkan badge DIJEDA. Label toggle jadwal Nonaktifkan/Aktifkan menjadi Jeda/Lanjutkan sesuai scope (tes QA diperbarui labelnya, perilaku sama).
- ✅ Screenshot 10 berkas docs/screenshots/live-*.png (3 tab + modal manual + modal jadwal, desktop 1440 + HP 390, data contoh server lokal, overflowX 0 semua) dinilai sendiri anti-slop. Perbaikan dari screenshot: input search setinggi kontrol lain, badge mode+grup panjang wrap (overflow terjadwal), thumbnail kartu, tombol Start tersembunyi kartu aktif tidak tampil, grid kartu tidak melebar.
- Beda tersisa jujur: overlap satu tujuan saat buat hanya dicek modal Jadwalkan per destination_id sama (baris tujuan lama dobel URL+key sama id beda tidak tertangkap saat buat; runtime tetap satu tujuan satu live + jadwal dilewati tercatat); STOP konfirmasi ditegakkan modal UI, endpoint stop lama tetap menerima POST langsung (kompatibilitas); rotasi judul/thumbnail YouTube API tahap 2 (grup dipilih+tersimpan+terkunci hapus); modal Masukkan ke Folder butuh JS untuk mengisi jenis/id (inti live/jadwal tetap form biasa).
- ✅ Tes akhir: gofmt bersih, go vet ./... bersih, go test ./... -count=1 -v 273 PASS 0 FAIL 0 SKIP (12 paket; 264 lama + 9 baru), JS node --test 14/14. Engine RTMP lokal terbukti Manual Video multi + playlist. Commit lokal fase streaming tahap 1; BELUM push/rilis/deploy (keputusan user, screenshot menunggu penilaian).
- 🔧 Fixer reviewer fase streaming tahap 1 (2026-12-27, commit lokal berikutnya, TANPA push/rilis/deploy): 0 kritis 4 mayor + minor murah, tes regresi tiap mayor terbukti gagal sebelum fix.
  - M1 durasi custom non-chip edit jadwal: chip Custom ter-centang + nilai lama tampil (field tidak tersembunyi), submit tanpa menyentuh durasi tersimpan apa adanya; chip kosong dari halaman lama memakai nilai custom terkirim.
  - M2 anti-overlap satu tujuan ditegakkan scheduler di semua buat/edit/Lanjutkan jadwal aktif (termasuk Duplikat jam sama saat dilanjutkan dan Jadwal Ulang), pesan menyebut jadwal lawan + pola/durasi atau akhir jendela berjalan; edit jadwal preflight dengan tujuan kandidat sebelum stream diubah + rollback bila balapan, jadi penolakan tanpa perubahan sebagian. Jadwal dijeda tetap bisa diedit/diduplikat jam sama; runtime §12 tidak berubah. Tes lama yang mengizinkan stream lain satu tujuan jam sama disesuaikan (tujuan berbeda tetap boleh).
  - M3 klasifikasi platform ketat: hanya URL persis preset yang jadi preset; host jahat mengandung teks platform, teks platform di path, dan URL non-preset server cadangan = Custom RTMP. Migrasi 0008 diperbaiki untuk DB yang belum jalan + migrasi 0009 mengoreksi label salah di DB yang 0008 awalnya sudah jalan (hanya label, URL/key tidak disentuh, preset sah tetap preset, snapshot riwayat dibiarkan). Rename tujuan tidak mengubah URL; JS form platform tidak menimpa URL non-preset saat halaman dibuka.
  - M4 edit jadwal sumber Manual Video/video tunggal: modal menampilkan sumber sekarang apa adanya, playlist hanya diganti bila dipilih eksplisit, stream_videos utuh (UpdateKeepSource nama/tujuan/mode saja); mode Loop/Urut, Loop/Acak, Tanpa Loop dipertahankan di edit jadwal dan Jadwal Ulang.
  - Minor: grid/list persisten benar dibaca (list tersimpan dipasang tanpa membuang filter) dan link tab/view/folder/pagination membawa cari/mode/urut/tampilan/folder; estimasi berhenti dihitung di zona aplikasi via Intl (termasuk DST zona itu, label WIB/WITA/WIT) bukan zona browser; hitungan folder berlabel entri campuran + rincian sesi/jadwal/riwayat dan statistik berpenjelasan satuan; kartu folder diringkas (padding/min-height/tombol sentuh lebih kecil).
  - Tes: gofmt bersih, go vet ./... bersih, go test ./... -count=1 -v 279 PASS 0 FAIL 0 SKIP (12 paket; 273 lama + 6 baru), JS node --test 19/19 (14 lama + 5 baru, jadwal_js_test didaftarkan CI/release). Screenshot live-* 10 berkas diperbarui + live-modal-edit-jadwal-desktop/hp baru (desktop 1440 + HP 390, data contoh server lokal, overflowX 0 semua) dinilai sendiri: sumber Manual Video + Loop/Acak ter-centang + URL cadangan utuh tampil, label folder campuran terbaca.
  - Sisa diketahui: overlap dihitung per baris tujuan (destination_id sama); dua baris tujuan dobel URL+key sama id beda tidak tertangkap saat buat/edit, runtime tetap satu tujuan satu live + jadwal dilewati tercatat (§12).
- ✅ README diperbarui mendetail sesuai fitur akhir streaming tahap 1 (fitur per menu, Docker/binary linux/amd64, env/config, keamanan, batas jujur YouTube API/rotasi + import link publik, MIT; placeholder generik). Commit terpisah, TANPA push.

## Rilis v0.4.0 — Fase streaming tahap 1 + README (2026-12-27, persetujuan user)
- ✅ User menyetujui screenshot streaming, rilis v0.4.0 + deploy QA (deploy oleh parent). Bump CHANGELOG + versi default 0.4.0-dev. Tes akhir lokal: gofmt/vet bersih, go test ./... -count=1 -v 279 PASS 0 FAIL 0 SKIP, JS 19/19. Push main satu commit 29d2848 (84 berkas berubah/baru, 27 terhapus rename panel acuan + template lama, CI sekali). CI main hijau run 52065474996 durasi 427 dtk (v0.3.0: 531 dtk, lebih cepat 104 dtk; job Vet/test/build 248 dtk, Image linux/amd64+Trivy 162 dtk). Tag v0.4.0, Release hijau run 52066308988 durasi 355 dtk (v0.3.0: 432 dtk). Aset hanya linux/amd64 16.101.536 B + SHA256SUMS.txt. Image ghcr.io/awanservers/gowanstream:0.4.0 = latest, manifest publik amd64 saja terverifikasi anonim (digest sama). Ledger ini lokal belum ter-push.

## Fase Streaming tahap 2 — YouTube API + rotasi judul/thumbnail (2026-12-27, implementer lokal, TANPA push/rilis/deploy)
- ✅ Langkah 0 riset dokumentasi resmi Google/YouTube Data API v3 (sumber + keputusan di docs/youtube-api-design.md): OAuth web server flow scope youtube.force-ssl + youtube.readonly; liveBroadcasts insert/bind/transition/update/delete, liveStreams insert ingestionInfo RTMPS, thumbnails.set, videoCategories, kuota unit. Keputusan: iklan berkala DIDUKUNG API via monetizationDetails cuepointSchedule (interval 360–3600 dtk kelipatan 360 = 6–60 menit kelipatan 6, hanya channel YPP — non-YPP ditolak API dan run gagal tercatat, tidak diam-diam live tanpa iklan); pengungkapan AI DIDUKUNG via status.containsSyntheticMedia di videos.update (tidak bisa dibaca balik dari API, panel tidak mengklaim statusnya); selfDeclaredMadeForKids hanya saat insert; monitor stream mati jadi transition langsung ke live tanpa testing.
- ✅ Menu YouTube API: kredensial upload JSON client_secret tipe Web application (Desktop ditolak jelas, peringatan bila redirect URI panel tidak ada di JSON) atau input manual client ID/secret, secret terenkripsi AES-GCM AAD khusus tampil ••••; redirect URI persis origin panel ditampilkan + tombol Salin; tautkan channel OAuth state anti-CSRF sekali pakai ter-hash terikat user kedaluwarsa 10 menit; daftar channel nama/avatar (proxy host Google, CSP tetap)/ID/status jujur Terhubung/Kedaluwarsa-dicabut/Terputus; Cek tautan memaksa refresh; Putuskan revoke best-effort + refresh token terhapus; refresh token terenkripsi, invalid_grant menandai kedaluwarsa.
- ✅ Modal Live Manual/Jadwalkan/Edit Jadwal: checkbox "Buat siaran YouTube otomatis" hanya platform YouTube — channel, judul manual/grup Judul, deskripsi, kategori, privasi, tag, thumbnail file Aset/grup Thumbnail, pengungkapan AI (tidak diatur/ya/tidak), made for kids, iklan berkala interval kelipatan 6 menit. Tanpa checkbox perilaku tahap 1 persis (key manual). Tujuan placeholder per channel menjaga FK/overlap/klaim satu channel satu live, tidak tampil di daftar tujuan manual.
- ✅ Engine: run API membuat liveBroadcast+liveStream, bind, ffmpeg ke ingestion RTMPS + key API (key tidak tampil/log/riwayat, redaksi log existing), frame pertama → poll streamStatus active → transition live, stop/selesai/gagal → transition complete (broadcast belum live dihapus), gagal persiapan sebelum ffmpeg = satu run gagal tercatat tanpa retry membabi buta, pesan kuota/token/YPP jujur, broadcast yatim dibersihkan + klaim rotasi dilepas, retry ffmpeg memakai broadcast sama, broadcast basi sesudah crash ditutup best-effort saat boot.
- ✅ Rotasi: grup Judul/Thumbnail berputar urut per slot/run (multi-slot tiap slot ambil berikutnya), indeks persisten di playlists.rotation_next_index lanjut sesudah restart, klaim atomik, detail grup Koleksi menampilkan item berikutnya + tombol Ambil Berikutnya manual, thumbnail diupload ke broadcast (JPEG/PNG apa adanya, WebP/GIF dikonversi JPEG, maks 50 MiB).
- ✅ Kartu sesi/terjadwal badge YouTube API · channel + tautan video, key tidak tampil sesi API; Riwayat menyimpan yt_video_id + nama channel + tautan video.
- ✅ Tes server Google palsu lokal: OAuth callback + state sekali pakai, kredensial manual/JSON terenkripsi, lifecycle penuh urutan insert→videos.update(tag+AI)→monetisasi(720 dtk)→thumbnail→stream→bind→live→complete, rotasi 3 slot + persisten + manual advance, kuota gagal klaim dilepas, token revoked status kedaluwarsa, iklan non-YPP broadcast dibersihkan, putuskan tautan, thumbnail WebP→JPEG; engine fake preparer + RTMP lokal (lifecycle, gagal persiapan run gagal, GoLive gagal), web menu/callback/modal kuota/jadwal multi-slot 3, migrasi 0010 dari skema 0009, JS blok API toggle/platform.
- ✅ Screenshot 6 berkas docs/screenshots/youtube-api-*.png + live-manual-youtube-api-*.png + jadwal-youtube-api-*.png (desktop 1440 + HP 390, data contoh server lokal, overflowX 0 semua) dinilai sendiri anti-slop. Perbaikan dari screenshot: bottom nav HP 8 menu label pendek YT API/Atur supaya tidak kepotong.
- ✅ README diperbarui jujur (menu YouTube API, siaran otomatis, rotasi, batas YPP/interval iklan, AI tidak terbaca balik, kuota, crash broadcast tutup manual Studio). CI node --check youtube.js.
- ✅ Tes akhir: gofmt bersih, go vet ./... bersih, go test ./... -count=1 -v 296 PASS 0 FAIL 0 SKIP (279 lama + 17 baru), JS node --test 20/20. Commit lokal fase streaming tahap 2; BELUM push/rilis/deploy (keputusan user, screenshot menunggu penilaian, uji channel YouTube asli belum — server Google palsu saja).
- 🔧 Fixer reviewer fase streaming tahap 2 (2026-12-27, commit lokal berikutnya, TANPA push/rilis/deploy): 7 mayor + minor murah, tes regresi tiap mayor.
  - M1 persiapan YouTube asinkron: start kembali segera (request manual/scheduler Tick tidak terblokir, pesan jujur "sedang disiapkan"), konteks persiapan dibatalkan stop/restart/shutdown, persiapan selesai sesudah stop broadcast-nya ditutup tanpa ffmpeg yatim, video id dicatat segera sesudah broadcast terbuat (cleanup boot menemukan), shutdown menunggu drain cleanup terbatas. Gagal persiapan tetap satu run gagal tercatat.
  - M2 GoLive retry error transien poll liveStreams + transition live (termasuk liveStarting) sampai PollTimeout; error nontransien (kuota/token) tidak di-retry membabi buta.
  - M3 Complete retry terbatas 6 percobaan (transition complete status liveStarting/live, hapus broadcast belum-live, error transien) dengan jeda kecil muat konteks penutupan; gagal akhir jujur menyebut percobaan + tutup manual Studio; broadcast terhapus tautan videonya dibersihkan dari riwayat.
  - M4 klaim rotasi konkuren: migrasi 0011 tabel rotation_released (pool indeks klaim gagal); release memasukkan indeks ke pool, klaim mengambil pool terkecil dulu — dua klaim gagal bersamaan indeks kembali 0, Advance manual saat persiapan tidak membakar item yang sedang diklaim.
  - M5 grup jadwal tri-state (migrasi 0011 title/thumbnail_group_disabled): pakai grup jadwal / ikut grup sesi (kosong, jadwal lama) / tidak pakai grup eksplisit menonaktifkan rotasi jadwal itu saja; Jadwal Ulang "tidak pakai" benar-benar berlaku, Edit tidak menghapus grup sesi diam-diam, field grup absen mempertahankan pilihan lama.
  - M6 disconnect channel / ganti kredensial ditolak jelas selagi sesi API aktif; ganti client ID menandai channel ber-refresh-token kedaluwarsa invalid_client perlu taut ulang, refresh invalid_client/unauthorized_client status jujur sama.
  - M7 validasi item grup batas API saat simpan konfigurasi sesi/jadwal/jadwal ulang: judul grup >100 karakter atau mengandung <> dan thumbnail format tidak diterima/>50 MiB ditolak menyebut item/file; koleksi tambah/edit/impor judul maks 100 tanpa <>, gambar tidak layak ditolak masuk grup thumbnail.
  - Minor: state OAuth dikonsumsi atomik satu pernyataan, scope consent sebagian ditolak menyebut scope hilang, CSRF upload JSON dicek sebelum file diproses (multipart streaming), avatar redirect allowlist host Google, cleanup persiapan gagal menghapus liveStream yatim + error hapus broadcast dicatat/disebut (run gagal itu terjangkau cleanup boot), tautan video basi dibersihkan dari kartu sesi tidak aktif, interval iklan tidak reset saat field absen, thumbnail dicek ukuran via stat sebelum dibaca penuh. Known issue README: stream key terlihat di ps host, cleanup broadcast sesudah crash best-effort.
  - Tes: gofmt bersih, go vet ./... bersih, go test ./... -count=1 -v 321 PASS 0 FAIL 0 SKIP (296 lama + 25 baru), race youtube/scheduler/streams/playlists bersih, JS node --check 5 berkas + node --test 20/20. Screenshot live-modal-edit-jadwal + live-modal-jadwal-ulang desktop 1440 + HP 390 diperbarui/baru (overflowX 0) dinilai sendiri: opsi ikut grup sesi vs tidak pakai grup + hint terbaca, tidak overflow.
- 🔧 Fixer ronde 2 reviewer fase streaming tahap 2 (2026-12-27, commit lokal berikutnya, TANPA push/rilis/deploy): residual M6 + 3 minor, tes regresi tiap temuan terbukti gagal sebelum fix.
  - M6 residual race disconnect/ganti kredensial vs start: kunci bersama guardMu (RWMutex) di youtube.Service — PrepareYouTube + Complete broadcast memegang sisi baca selama panggilan Google, Disconnect/SaveConfig mengambil sisi tulis selama cek run aktif + revoke + hapus token/ganti kredensial; yang kalah ditolak/gagal jujur, tidak saling mendahului (start balapan sebelum run tercatat tidak lagi live dengan token terhapus). Sesudah persiapan, run terbuka + cek activeAPIRun tetap menolak selama live. Disconnect/SaveConfig antar-sendiri terserialisasi writerMu (klik ganda disconnect idempoten), status terputus tidak ditimpa refresh balapan.
  - Minor drain shutdown: prepWG WaitGroup melacak semua goroutine persiapan (termasuk persiapan lama sisa restart) + completeSession basi jalur event generasi lama; drainPrep menunggu semuanya terbatas sambil mengonsumsi event. Query cleanup boot dilebarkan: run dihentikan alasan Restart manual/Dihentikan manual (crash di tengah stop/restart) + catatan gagal ditutup otomatis ikut ditutup, selain Server berhenti/gagal dihapus otomatis; jendela 48 jam tetap.
  - Minor AddItem grup thumbnail validasi CheckThumbnailAsset (format + 50 MiB) sama seperti AddImages; UI playlist.html accept/hint upload thumbnail tanpa BMP.
  - Tes: gofmt bersih, go vet ./... bersih, go test ./... -count=1 -v 329 PASS 0 FAIL 0 SKIP (321 lama + 8 baru: guard dua arah + disconnect dobel + cleanup boot restart/manual, drain restart + completeSession basi, AddItem thumbnail, UI tanpa BMP), race youtube+playlists penuh dan engine/web subset terkait bersih, JS node --check 6 berkas + node --test 20/20.
- 🔧 Fixer ronde 3 kecil reviewer fase streaming tahap 2 (2026-12-27, commit lokal berikutnya, TANPA push/rilis/deploy): 1 mayor + 1 minor, tes regresi terbukti gagal sebelum fix (cleanup boot hanya 5/11 transition; disconnect + ganti kredensial lolos di celah handoff lalu Complete sesi basi gagal token terhapus).
  - Mayor cleanup boot: query CompleteStaleBroadcasts dilebarkan ke SEMUA run result='dihentikan' 48 jam ber-yt_video_id apa pun alasan stop-nya (Server berhenti, Dihentikan/Restart manual, Jadwal dinonaktifkan/dihapus, Berhenti sesuai waktu stop yang diubah, Durasi jadwal selesai, Dihentikan polos/kosong), plus catatan gagal ditutup/dihapus otomatis; Complete idempoten terhadap broadcast sudah tertutup. Run selesai/gagal biasa, >48 jam, tanpa video id tidak disentuh.
  - Minor celah handoff Prepare -> Complete sesi basi vs disconnect/ganti kredensial: kepemilikan sisi baca guardMu diteruskan PrepareYouTube ke sesi (guardHeld) sampai GoLive (cek run aktif mengambil alih selama live, guard tidak bocor) atau akhir Complete; CompleteStaleBroadcasts memegang guard baca melintasi query + seluruh daftar basi (completeLocked tanpa RLock rekursif), kalah dari disconnect yang sudah jalan dicatat log + dicoba boot berikutnya. Disconnect/SaveConfig di celah handoff/selama Complete basi/cleanup boot ditolak jelas, sesudahnya boleh lagi.
  - Tes: gofmt bersih, go vet ./... bersih, go test ./... -count=1 -v 334 PASS 0 FAIL 0 SKIP (13 paket; 329 lama + 5 baru fix3), race youtube penuh + engine subset YouTube/prep (8 tes) bersih, JS node --check 6 berkas + node --test 20/20.

## Rilis v0.5.0 — YouTube API + rotasi (2026-12-27, persetujuan user)
- ⏳ User menyetujui screenshot tahap 2, rilis v0.5.0 + deploy QA (deploy oleh parent). Bump CHANGELOG + versi default 0.5.0-dev. Push main sekali jalan, pantau CI, tag v0.5.0.
- ✅ Rilis v0.5.0 terbit 2026-12-27: push main satu commit 50a9059 (62 berkas berubah, CI jalan sekali, nama panel acuan grep 0), tes akhir lokal go vet bersih + go test 13 paket hijau (334 PASS) + JS 20/20. CI main run 52081966850 success 429 dtk. Tag v0.5.0, release run 52082795638 success 376 dtk: binary gowanstream-v0.5.0-linux-amd64 16.367.776 B + SHA256SUMS.txt. Image ghcr.io/awanservers/gowanstream:0.5.0 = latest, manifest publik amd64 saja terverifikasi anonim, digest sama. Deploy QA oleh parent.

## Audit visual semua menu (2026-12-27, perintah user)
- ✅ Audit dulu dengan data padat (340 aset, 105 koleksi, 130 sesi,
  60 jadwal, 130 riwayat, 8 channel): screenshot + tinggi halaman
  desktop 1440/HP 390 tiap menu/tab/folder/detail/modal di
  docs/audit-visual-2026-12-27.md + docs/screenshots/audit-*.png.
  Temuan: Koleksi/detail/Live aktif+terjadwal tanpa pagination,
  Beranda/YouTube API bertumpuk, tab Pengaturan cuma anchor, modal
  besar bertumpuk, badge terkunci overflow HP 27px, tombol
  Cari/Terapkan.
- ✅ Perbaikan: tab tampilan generik shell.js (panel tetap di DOM,
  form/POST lama utuh, field invalid membuka panelnya), Beranda
  4 tab + live maks 8, Pengaturan tab nyata, YouTube API tab
  Kredensial/Channel, Koleksi+detail+Live aktif/terjadwal/riwayat
  pagination 24, sub-tab Sesi/Tujuan, modal Manual/Jadwalkan/Edit
  Jadwal/Jadwal Ulang/Muxing ber-tab, folder satu baris geser,
  badge overflow 0, search auto-apply. Tinggi contoh: Terjadwal
  21248->8982 desktop, 44347->18398 HP; detail judul 9967->3466 /
  19215->6347; Beranda 2685->1175 / 3851->1842.
- ✅ Tes: regresi baru TestAuditVisualTabDanPagination, go vet
  bersih, go test ./... hijau 13 paket, JS node --test 20/20 +
  node --check. Click-through tab/modal/auto-search/pager tanpa
  console error. Commit lokal saja, tanpa push/rilis/deploy.
- 🔧 Fixer reviewer audit visual (2026-12-27, commit lokal
  berikutnya, TANPA push/rilis/deploy): 4 mayor + minor murah,
  tes regresi tiap mayor.
  - M1 tab YouTube API modal kosong platform Facebook/Custom:
    tombol tab ikut sembunyi+nonaktif, tab aktif pindah ke
    Tujuan. Akar sekalian: option[data-platform] tujuan
    tersimpan membayangi select[data-platform] sehingga platform
    terbaca ID tujuan dan section API selalu sembunyi bila ada
    tujuan tersimpan; selector diperbaiki (preset URL ikut pulih).
  - M2 HP memanjang: pagination Koleksi+Live 24 -> 12, chunk
    Aset 60 -> 24 (load-more tetap, tes 650 aset disesuaikan),
    thumb kosong Terjadwal strip 56px di HP. Tinggi HP:
    Terjadwal 18398 -> 8423, Aset Video folder 15049 -> 7300,
    Koleksi 9500 -> 5154, Aktif 9450 -> 5372, Riwayat
    8547 -> 4931; tabel docs + screenshot sesudah diperbarui.
  - M3 Tujuan Tersimpan + Channel Tertaut pagination 12
    (halaman_tujuan/halaman_channel, pager mempertahankan
    tab/sub-tab, select tujuan modal tetap utuh); sub-tab
    Sesi/Tujuan parameter ?sub=.
  - M4 auto-search pulihkan fokus+kursor sesudah reload
    (sessionStorage penanda form+input+posisi, sekali pakai).
  - Minor: pill tab HP rapat (4 tab modal muat 390px, 316=316),
    aksi tujuan redirect sub-tab Tujuan, sukses JSON kredensial
    ke tab Channel (peringatan redirect URI tetap Kredensial),
    badge DIJEDA satu, ARIA tab aria-controls/tabpanel.
  - Tes: gofmt/vet bersih, go test ./... -count=1 13 paket
    hijau 312 PASS 0 FAIL 0 SKIP, JS node --test 24/24 (shell
    baru 4) + node --check semua static; click-through modal
    Facebook/Custom, fokus auto-search, pager halaman 2.

## Rilis v0.6.0 — audit visual semua menu (2026-12-27)
- ✅ Bump versi default 0.6.0-dev + CHANGELOG v0.6.0 (audit visual: menu/modal ber-tab, pagination 12, chunk Aset 24, filter auto-apply + fokus pulih, overflow HP 0). Tes akhir lokal gofmt/vet bersih, 312 PASS 0 FAIL 0 SKIP 13 paket, JS 24/24. Push main satu commit 5ee8a1d (146 berkas, CI jalan sekali), CI hijau run 52102637559 durasi 386 dtk (v0.5.0: 429 dtk), tag v0.6.0, Release hijau run 52103401383 durasi 418 dtk: binary linux/amd64 16.404.640 B + SHA256SUMS.txt, image ghcr.io/awanservers/gowanstream:0.6.0 = latest amd64 saja digest sama terverifikasi anonim. Deploy QA oleh parent.

## Rampingkan shell: menu dobel + profil (2026-12-27, perintah user)
- Menu Jadwal/Riwayat dihapus dari sidebar + bottom nav (sudah tab di Live); sidebar tinggal 6 menu. Route lama /jadwal + /riwayat tetap membuka tab terkait dengan aksen Live.
- Segmented File Media/Koleksi dihapus dari Aset + Playlist; Aset langsung tab Video/Audio/Images, Playlist langsung Koleksi 4 jenis. Bookmark lama ?view=koleksi -> /playlist, ?view=file/media -> /aset (303, tes TestRedirectViewLama).
- Tombol Keluar merah dihapus dari topbar; profil bawah sidebar (avatar inisial + username + versi) diklik membuka menu Pengaturan + Keluar, sidebar kecil avatar saja, HP avatar di topbar mobile. Menu profil tanpa box-shadow (aturan anti-slop, tes TestHeaderKeamanan).
- README judul menu Aset/Playlist (Koleksi) + CHANGELOG Belum rilis. Screenshot beranda/live/aset/koleksi/profil-menu/sidebar-kecil desktop + beranda HP diperbarui, overflowX 0, nav terbukti 6 menu.
- Tes: gofmt/vet bersih, go test ./... 313 PASS 0 FAIL 0 SKIP 13 paket (web diulang sesudah fix shadow: 85 PASS), JS 24/24. Commit lokal saja, belum push/rilis/deploy.

## Rilis v0.6.1 — perampingan shell (2026-12-27)
- ✅ Bump versi default 0.6.1-dev + CHANGELOG v0.6.1. Tes akhir lokal gofmt/vet bersih, 13 paket hijau, JS 24/24. Push main satu commit 114ff78 (21 berkas, CI sekali), CI hijau run 52120076048 durasi 427 dtk, tag v0.6.1. Release run pertama 52121025845 gagal tes flaky TestAsetUploadFilePalsuBerakhirPemberitahuan (CI kode sama hijau), tag dibuat ulang, Release hijau run 52121593296 durasi 455 dtk: binary linux/amd64 16.404.640 B + SHA256SUMS.txt, image ghcr.io/awanservers/gowanstream:0.6.1 = latest amd64 saja digest sama terverifikasi anonim. Deploy QA oleh parent.

## Perbaiki profil bawah sidebar (2026-12-27, screenshot user)
- Sebab tampilan menempel "A andrewv0.6.1": HTML v0.6.1 tampil dengan
  app.css cache rilis sebelumnya (aset statis tanpa penanda versi,
  max-age 3600), jadi gaya profil belum ada di browser user.
- Perbaikan akar: semua URL /static/... ber-penanda ?v=versi-commit,
  aset ber-penanda immutable 1 hari, tanpa penanda no-cache.
- Layout profil: avatar lingkaran inisial kiri, dua baris username
  tebal + versi kecil muted, chevron kanan berputar saat menu
  terbuka, padding 10/12; sidebar kecil avatar saja, HP avatar
  topbar. Menu Pengaturan/Keluar tetap.
- Tes regresi shell: kelas profil lengkap + penanda versi +
  header cache. gofmt/vet bersih, go test ./... 13 paket hijau
  0 FAIL 0 SKIP, JS 24/24. Screenshot profil-sidebar/menu
  desktop, sidebar-kecil, profil-hp (overflowX 0). Commit lokal
  saja, belum push/rilis/deploy.

## Rilis v0.6.2 — profil sidebar + penanda versi aset (2026-12-27)
- ✅ Bump versi default 0.6.2-dev + CHANGELOG v0.6.2. Tes akhir lokal gofmt/vet bersih, go test ./... 13 paket hijau 0 FAIL 0 SKIP, JS 24/24. Push main satu commit 49c1223 (18 berkas, CI sekali), CI hijau run 52124952199 durasi 405 dtk, tag v0.6.2, Release hijau run 52125992429 durasi 374 dtk: binary linux/amd64 16.404.640 B + SHA256SUMS.txt, image ghcr.io/awanservers/gowanstream:0.6.2 = latest amd64 saja digest sama terverifikasi anonim. Deploy QA oleh parent.

## Halaman publik Branding Google (2026-12-30)
- Route publik tanpa login /about /privacy /terms untuk Application
  home page / Privacy policy / Terms of service URL Google Auth
  Platform saat Publish Production; saling bertaut + tautan dari
  login, tautan relatif (tidak mengikat domain), kontak placeholder
  generik di ketiga halaman.
- Isi jujur: fungsi panel RTMP/YouTube API, data per scope
  youtube.readonly + youtube.force-ssl, token/secret terenkripsi
  AES-256-GCM lokal, tidak dijual/dibagikan, putuskan tautan di menu
  YouTube API / cabut izin di myaccount.google.com/permissions /
  hapus folder data.
- README bagian Halaman publik: contoh URL Branding + redirect URI
  placeholder panel.contoh.id. CHANGELOG Belum rilis.
- Screenshot publik-{about,privacy,terms}-{desktop,hp}.png, dark
  slate/teal, HP nav membungkus tanpa overflow. Tes baru
  TestHalamanPublikTanpaLogin + TestLoginTautanPublik; gofmt/vet
  bersih, go test ./... 13 paket hijau 0 FAIL 0 SKIP, JS 24/24.
  Commit lokal saja, belum push/rilis/deploy.

## Rilis v0.6.3 — halaman publik OAuth (2026-12-30)
- ✅ Bump versi default 0.6.3-dev + CHANGELOG v0.6.3. Tes akhir lokal gofmt/vet bersih, go test ./... 13 paket hijau 0 FAIL 0 SKIP, JS 24/24. Push main satu commit 7bfea2c (18 berkas, CI sekali), CI hijau run 52772008614 durasi ±441 dtk, tag v0.6.3, Release hijau run 52773353518 durasi ±414 dtk: binary linux/amd64 16.416.928 B + SHA256SUMS.txt, image ghcr.io/awanservers/gowanstream:0.6.3 = latest amd64 saja digest sama sha256:dcd28c9c… terverifikasi anonim. Deploy QA oleh parent.

## Pondasi UI/UX: token spacing, type scale, micro-interaction (2026-12-30)
- Working tree awal bersih di HEAD 9f55a09 (ledger v0.6.3 belum
  push dipertahankan, kerja di atasnya). Screenshot sebelum
  pondasi-sebelum-{login,publik-about,beranda,aset,playlist,live,
  youtube-api,pengaturan}-{desktop,hp}.png (1440x900 + 390x844,
  server lokal data temp seed 11 aset/4 playlist/1 stream,
  overflowX 0 semua).
- Spacing token :root --space-1:4px s.d. --space-14:56px
  (kelipatan 4 + setengah langkah 1-5:6, 2-5:10, 3-5:14, 4-5:18,
  5-5:22, 7-5:30, 8-5:34, 9-5:38). 446 pemakaian
  padding/margin/gap/inset/top/bottom/left/right diganti var(...)
  nilai hasil sama persis; ganjil kecil optik 1/2/3/5/7/9px dan
  clearance bottom-nav 104px tetap langsung.
- Type scale tetap --text-2xs:11, xs:12, sm:13, base:15 (body
  lama), md:16, lg:18, xl:20, 2xl:24, 3xl:28, 4xl:32px. 91
  font-size diganti var(--text-*); pemetaan: 10.5/11->11,
  11.5/12/12.5->12, 13/13.5->13, 14/15->15, 15.5/16/16.5/17->16,
  18/19->18, 20/21->20, 22->24, 26/27/28/30->28, 32/34->32.
  Warna/layout tidak diubah.
- Micro-interaction: transisi hover/active/fokus tombol, menu
  sidebar/bottom-nav, tab/pill, kartu klik (quick-tile, folder,
  choice-card, chip, picker), input/search/dropzone; active
  translateY(1px); badge status transisi warna; .alert
  (sukses/error) + modal dialog[open] + backdrop + menu
  profil/notifikasi masuk fade/slide halus; :focus-visible
  eksplisit; @media (prefers-reduced-motion: reduce) mematikan
  animasi/transisi. Tanpa glow/neon/garis aksen baru; chevron
  profil lama dipertahankan. Tidak ada komponen toast di panel,
  jadi animasi masuk dipasang di .alert.
- Tes regresi baru TestPondasiUITokenDanMicroInteraction mengunci
  token, nol font-size px lepas, spacing token, reduced-motion.
- Screenshot sesudah pondasi-sesudah-* menu sama: overflowX 0
  semua desktop+HP, tinggi halaman berubah maks 7px dari sebelum
  (mis. Beranda desktop 1175->1172, publik HP 1546->1553), tidak
  ada layout pecah/geser besar; dinilai mata beranda/aset/
  playlist/live/login.
- Tes: gofmt bersih, go vet ./... bersih, go test ./... -count=1
  13 paket 316 PASS 0 FAIL 0 SKIP, JS node --test 24/24 +
  node --check 6 berkas. Grep nama panel acuan seluruh repo
  kecuali .git bersih 0. CHANGELOG Belum rilis; README tidak
  diubah (token detail internal CSS, bukan fitur pengguna).
  Commit lokal saja, tanpa push/rilis/deploy.
- Fixer review pondasi: nav publik HP sempat dua baris di 390px
  sesudah font nav 14px dipetakan ke --text-base 15px (total lebar
  tautan 346px + gap > ruang 358px). Diperbaiki padding nav HP
  saja (media max-width 760px: 7px var(--space-2)), font tetap
  15px dan desktop utuh (padding 14px). Terukur sesudah: nav
  316px satu baris di 390px, overflowX 0. Screenshot
  pondasi-sesudah-publik-{about,privacy,terms}-{desktop,hp}.png
  (about ditimpa, privacy/terms baru) 1440x900 + 390x844,
  overflowX 0 dan nav satu baris di keenamnya. Tes regresi
  TestPondasiUITokenDanMicroInteraction ditambah kunci aturan
  padding nav HP. Tes: gofmt/vet bersih, go test ./... -count=1
  13 paket 340 PASS 0 FAIL 0 SKIP, JS node --test 24/24 +
  node --check 6 berkas, grep nama panel acuan repo kecuali .git
  bersih 0. Commit lokal saja, tanpa push/rilis/deploy.

## Rilis v0.6.4 — pondasi UI/UX (2026-12-30)
- ✅ Bump versi default 0.6.4-dev + CHANGELOG v0.6.4, commit lokal
  90f4cdc di atas f88aac6. Tes akhir lokal gofmt/vet bersih,
  go test ./... -count=1 13 paket hijau 0 FAIL 0 SKIP, JS 24/24,
  grep nama panel acuan 0. Push main satu commit 6be2597 (41 berkas
  termasuk 36 screenshot pondasi sebelum/sesudah + ledger, CI sekali),
  CI hijau run 52795892945 durasi ±406 dtk, tag v0.6.4, Release hijau
  run 52797192030 durasi ±403 dtk: binary linux/amd64 16.425.120 B +
  SHA256SUMS.txt, image ghcr.io/awanservers/gowanstream:0.6.4 = latest
  linux/amd64 saja (+ attestation) digest sama sha256:f9a5781b…
  terverifikasi anonim. Deploy QA oleh parent.

## Warna semantic token (2026-12-31, keluhan user warna tidak konsisten)
- Audit awal di HEAD 439db27: app.css 134 hex (19 token :root, 6 di
  komentar, 109 pemakaian lepas di luar :root) + 45 rgba lepas;
  template 3 hex (logo), JS 0, favicon 3 hex bukan nilai token.
  Screenshot sebelum warna-sebelum-{beranda,aset,playlist,live,
  youtube-api,pengaturan,login,publik-about}-{desktop,hp}.png
  (1440x900 + 390x844, server lokal data temp, login dengan alert
  error, overflowX 0 semua). Alert login sebelum: teks merah muda
  di latar merah muda, kontras buruk.
- Token baru :root (nilai lama dipertahankan, aksen per menu dan
  layout tidak diubah): --surface-2, --modal, --deep, --black,
  --scrim, --white, --on-accent, --text-2, --coral-soft (teks
  error; --coral polos kontras 3,87:1 di --inner), --orange-soft,
  --indigo-soft, --teal (publik), --blue-deep, --auth-blue (login;
  putih di --blue hanya 2,9:1, di --auth-blue 5,17:1),
  --auth-muted/--auth-border (color-mix dari --muted).
- Pemetaan hex lepas: hijau varian -> --green, biru login ->
  --auth-blue, gradasi login -> --auth-blue/--indigo/--purple,
  abu terang -> --text-2/--auth-muted/--auth-border, teks gelap
  kartu login -> --card, putih -> --white (judul/nama) atau
  --on-accent (tombol/badge/avatar), permukaan -> --surface-2/
  --modal/--deep/--black, badge netral -> --slate-btn/--border-2.
  Alert login terang -> tint gelap color-mix coral/green 16% +
  --card, teks --coral-soft/--green (kontras 5,68/5,05:1).
  Semua 45 rgba -> color-mix token alpha sama persis. Komentar
  CSS tanpa hex. Logo template kelas .mark-bg/.mark-play dari
  token; favicon tetap hex mandiri tapi nilainya = token
  --bg/--border/--green.
- Bukti grep sesudah: hex app.css 33 dan semuanya di blok :root
  (32 nilai unik), hex/rgba di luar :root 0, template+JS 0.
  Tes regresi baru TestWarnaSemanticTokenSaja mengunci aturan ini
  (termasuk favicon wajib nilai token).
- Screenshot sesudah warna-sesudah-* menu sama: overflowX 0 semua
  desktop+HP; dinilai mata login (alert gelap terbaca), beranda,
  playlist HP, publik HP. Beranda/publik praktis sama seperti
  sebelum; yang berubah terasa: pill Server Aktif hijau panel,
  tombol/gradasi login, alert login.
- Tes: gofmt bersih, go vet ./... bersih, go test ./... -count=1
  13 paket 341 PASS 0 FAIL 0 SKIP, JS node --test 24/24 +
  node --check 6 berkas. CHANGELOG Belum rilis. Commit lokal
  saja, tanpa push/rilis/deploy; screenshot menunggu penilaian
  user sebelum rilis.

## Rilis v0.6.5 — warna semantic (2026-12-31)
- ✅ Bump versi default 0.6.5-dev + CHANGELOG v0.6.5, commit lokal
  c1e919a di atas 49a811d. Tes akhir lokal gofmt/vet bersih,
  go test ./... -count=1 13 paket hijau 0 FAIL 0 SKIP, JS 24/24,
  grep nama panel acuan 0. Push main satu commit dde3732 (39 berkas
  termasuk 32 screenshot warna sebelum/sesudah + ledger, CI sekali),
  CI hijau run 52906824518 durasi ±397 dtk, tag v0.6.5, Release hijau
  run 52907699905 durasi ±385 dtk: binary linux/amd64 16.429.216 B +
  SHA256SUMS.txt, image ghcr.io/awanservers/gowanstream:0.6.5 = latest
  linux/amd64 saja (+ attestation) digest sama sha256:25cb3b95…
  terverifikasi anonim. Deploy QA oleh parent.

## Login dark + QA ukuran komponen (2026-12-31, perintah user)
- Screenshot sebelum ukuran-sebelum-{login,beranda,aset,live}-
  {desktop,hp}.png (1440x900 + 390x844, server lokal data temp
  seed 3 aset/1 folder/1 stream, login dengan alert error,
  overflowX 0 semua). Terukur sebelum: toolbar Aset desktop
  search/select/view-toggle 48px top 283, tombol GDRIVE/Folder
  Baru/UPLOAD 46px top 284 (grup ikon 2px lebih tinggi, tidak
  sejajar); btn-sm/pagination/summary 38, view-btn 40x38,
  icon-btn 34x34, aset-check 22x22, notif 42, profil HP 38,
  pill-tab HP 40, tab underline 47,8, badge 28,6 radius 5,
  tombol radius 9 vs input 8 vs kartu 14/16 campur, login
  input/tombol 60 kartu putih radius 10 di gradasi terang.
- Login/setup dark token panel sama: latar --bg, kartu --card
  border --border radius-lg, input --input/--border-2, teks
  --text/--muted, tombol --blue-deep, token --auth-* dihapus
  bersih. Alert tint gelap tetap (coral/green 16% + --card).
  Kontras AA terhitung: text/card 12,95:1, white/card 15,26:1,
  muted/card 5,69:1, placeholder muted/input 4,69:1,
  text/input 10,67:1, tautan blue/card 5,27:1, putih/blue-deep
  4,95:1, alert error 5,68:1, alert ok 5,05:1 (wordmark merah
  4,09:1 teks besar 28px tebal, lolos AA teks besar 3:1).
- Token ukuran :root satu tangga: --control-h 48 (tombol/
  input/select/search/view-toggle/login), --control-h-sm 40
  (btn-sm/pagination/summary/icon-btn/order-btn/aset-check/
  view-btn dalam toggle/bulk select/check label), --tab-h 44
  (pill-tab/tab underline/chip/choice/notif/modal-x/profil HP/
  bottom-nav), --badge-h 26, --count-h 20, --nav-h 52,
  --icon 18/--icon-lg 22/--icon-box 48, padding kontrol
  --btn-pad-x/--btn-sm-pad-x/--input-pad-x, radius
  xs6/sm8/md12/lg16/pill (83 deklarasi border-radius token
  + 9 lingkaran 50%, sisa px di luar :root 0), --card-pad 24/
  --card-pad-compact 16. View-toggle luar persis 48 padding 3px
  isi 44x40 (varian teks Live Grid/List sama), toolbar desktop
  satu baris top sama; HP toolbar membungkus per baris, tiap
  baris 48 sejajar. Pill status/jam HP non-interaktif tetap
  rapat (bukan target sentuh).
- Screenshot sesudah ukuran-sesudah-* menu sama: overflowX 0
  semua desktop+HP, dinilai mata login desktop/HP (dark,
  alert terbaca), aset desktop/HP (toolbar sejajar), live
  desktop (Grid/List toggle sejajar tombol). Terukur sesudah:
  toolbar Aset desktop semua 48 top 279; btn/input/select/
  search/login 48, btn-sm/pagination/icon-btn/view-btn/
  aset-check 40, pill-tab/tab underline/notif/profil HP 44,
  badge 26, modal manual chip/choice min 44 (choice 69,8
  desktop/88,4 HP dua baris teks), modal-x 44, select/input
  modal 48. Tinggi halaman: beranda 1172->1184 desktop,
  1838->1832 HP; aset 997->993 / 1291->1289; live 1070->1069 /
  1541->1553 (target sentuh lebih besar).
- Tes regresi baru TestUkuranKomponenTokenDanLoginDark mengunci
  token, tinggi toolbar/toggle, login dark, hilangnya token
  auth terang + ukuran lama 46/38/34/32, radius token saja;
  ekspektasi lama nav publik/alert disesuaikan.
- Tes: gofmt bersih, go vet ./... bersih, go test ./...
  -count=1 13 paket 342 PASS 0 FAIL 0 SKIP (341 lama + 1 baru;
  putaran pertama 1 FAIL TestHeaderKeamanan box-shadow kartu
  login hilang, bayangan elevasi kartu dikembalikan, hijau),
  JS node --test 24/24 + node --check 6 berkas. Grep nama panel
  acuan seluruh repo kecuali .git bersih 0. CHANGELOG Belum
  rilis. Commit lokal saja, tanpa push/rilis/deploy; screenshot
  menunggu penilaian user sebelum rilis.

## Fixer minor reviewer ukuran/login (2026-12-31)
- Reviewer 0 mayor 4 minor di atas ce9d054, semua dibereskan:
  (1) .section-head a + .notif-item min-height --control-h-sm
  40px (tautan inline paragraf tidak diubah), klaim target
  sentuh CHANGELOG dilunakkan seperlunya. (2) Ikon literal CSS
  .head-icon 30/25 + .folder-icon HP 26 jadi token tangga baru
  --icon-md 20/--icon-xl 26/--icon-2xl 30/--icon-3xl 34/
  --icon-display 40 (+ --logo 44/--logo-sm 36); ikon template
  yang tadinya hanya atribut inline (sec/stat/tile/empty/
  folder kartu+breadcrumb/thumb audio/lonceng/chevron/keluar/
  logo) kini ditimpa token CSS, atribut di luar tangga
  16/17/19 dirapikan ke 18 (render btn/search memang sudah 18,
  lonceng 19->18, head-icon HP 25->26). (3) Input login
  padding-x var(--input-pad-x) 14px (dari 16); hover .btn-auth
  filter none + digelapkan color-mix blue-deep 88% + hitam,
  kontras putih 4,95:1 -> 5,95:1 (brightness .btn:hover lama
  menurunkannya ke 4,21:1 di bawah AA). (4) Hitungan radius
  dibetulkan di progress + CHANGELOG: 83 deklarasi token +
  9 lingkaran 50% (bukan 90 token).
- Tes regresi TestUkuranKomponenTokenDanLoginDark diperluas:
  token ikon, target sentuh, padding/hover login, hitungan
  radius 83+9, atribut svg template wajib tangga
  18/20/22/26/34/40 (+logo 44).
- Screenshot ulang ukuran-sesudah-{login,beranda}-{desktop,hp}
  (server lokal seed sama, dinilai mata bersih): overflowX 0
  semua, section-head a terlihat 40, notif-item pendek 40,
  head-icon 30 desktop/26 HP, input login pad 0 14px tinggi
  48, hover btn-auth terukur rgb(26,99,186) filter none.
  Tinggi beranda 1184->1193 desktop, 1832->1841 HP (kepala
  seksi 40px).
- Tes: gofmt bersih, go vet ./... bersih, go test ./...
  -count=1 13 paket 342 PASS 0 FAIL 0 SKIP, JS node --test
  24/24 + node --check 6 berkas. Grep nama panel acuan seluruh
  repo kecuali .git bersih 0. CHANGELOG Belum rilis diperbarui.
  Commit lokal saja, tanpa push/rilis/deploy.

## Satu aksen biru (2026-12-31)
- Pilihan user: tema dark slate, SATU aksen biru (--accent =
  --blue) untuk tombol utama/menu aktif/tab aktif/link/fokus/
  logo; warna lain hanya semantic status (hijau jalan/sukses/
  ready, merah stop/LIVE/error/keluar-danger, oranye
  peringatan/paused/proses); badge jenis/koleksi/platform/tag
  netral slate.
- Dihapus bersih: body.accent-* per menu (+ field AccentKey Go
  + kelas body), nav/bottom-nav aktif warna-warni, tab aset
  video/audio/gambar + pill koleksi muxing/judul/thumbnail +
  --kind per jenis (picker/checkbox/view-btn/fokus/dropzone/
  upload-bar semua biru), kelas btn-indigo/btn-pink/btn-yellow/
  btn-coral/btn-gdrive/btn-upload/btn-tint-amber/btn-tint-green
  dan tint-green/indigo/orange/purple/pink/yellow (pemakaian
  template dipetakan: aksi utama biru .btn, Start hijau dan
  Stop merah tetap, tint ikon biru kecuali LIVE/gagal coral,
  Kelola slate netral). Toolbar Aset: UPLOAD satu tombol utama
  biru, GDRIVE + Folder Baru slate netral (modal import tetap
  tombol utama biru). Logo mark biru + wordmark biru/putih,
  favicon biru, tz-label muted, avatar profil blue-deep,
  folder icon biru muda redup, badge platform/YouTube/tag
  slate, halaman publik biru (bukan teal). Border-left
  warna-warni playlist/koleksi/info-box/jadwal/riwayat/baris
  live/aset-list dihapus (border netral biasa, anti-slop);
  sisa border-left hanya indikator menu aktif sidebar biru +
  rename-ext none.
- Token :root dihapus nol pemakaian: --indigo, --purple,
  --yellow, --pink, --red (digabung ke --coral), --indigo-soft,
  --teal. Hex/rgba di luar :root tetap 0.
- Tes regresi baru TestSatuAksenBiru melarang token/kelas
  pelangi + aksen per menu/jenis/koleksi + border-left
  warna-warni, mengunci hierarki toolbar Aset dan favicon
  biru; ekspektasi lama warna di TestWarnaSemanticTokenSaja,
  TestHeaderKeamanan, TestUIPanelShellDanHalaman disesuaikan.
- Screenshot 16 berkas docs/screenshots/aksen-sesudah-*
  (beranda/aset/playlist/live/youtube-api/pengaturan/login/
  publik-about, desktop 1440 + HP 390, server lokal data
  contoh): overflowX 0 semua, dinilai mata bersih (menu/tab
  aktif biru semua halaman, Start hijau/Stop merah, badge
  MEMPROSES oranye, platform slate, bottom-nav HP biru).
- Tes: gofmt bersih, go vet ./... bersih, go test ./...
  -count=1 13 paket 343 PASS 0 FAIL 0 SKIP (342 lama + 1 baru;
  putaran pertama 1 FAIL TestHeaderKeamanan masih mengunci hex
  pelangi lama, disesuaikan), JS node --test 24/24 +
  node --check 6 berkas. Grep nama panel acuan seluruh repo
  kecuali .git bersih 0. CHANGELOG Belum rilis. Commit lokal
  saja, tanpa push/rilis/deploy; screenshot menunggu penilaian
  user sebelum rilis.

## Fixer reviewer satu aksen biru (2026-12-31)
- Mayor 1 kontras: isian tombol utama + tab aktif (pill) kini
  --blue-deep (putih 4,95:1, dari --blue 2,90:1), aksen terang
  tetap teks/ikon/tautan/fokus di latar gelap; menu aktif/hover
  sidebar + bottom-nav HP + view-btn teks --blue-soft #5EB2FF
  di slate-btn 5,10:1 (dari 3,98:1); hover isian solid
  (utama/tab/Start/Stop/login) digelapkan color-mix 88% + hitam
  sehingga kontras naik, bukan brightness. Sekalian pill tab
  nonaktif text-2 di slate-btn (muted 4,30:1 di bawah AA),
  checkbox aset tercentang blue-deep, teks coral kecil
  (badge-belum/btn-danger/profil-keluar/icon-danger/notices/
  upload-error) coral-soft, badge notif + badge LIVE overlay
  coral-deep.
- Mayor 2 badge disk beranda ikut status: DiskClass baru
  NORMAL badge-normal hijau, WASPADA badge-proses oranye,
  PENUH badge-belum merah; tes baru
  TestBerandaBadgeDiskIkutStatus membuktikan ketiganya.
- Mayor 3 peringatan/proses oranye: warn-box (border/bg/judul
  orange-soft), confirm-check (+ accent checkbox oranye),
  asset-reason oranye; error sungguhan tetap merah lewat
  asset-reason-error coral-soft (gagal live, stream key tak
  terbaca).
- Minor: dipakai/terkunci satu rupa oranye .badge-used
  (DIGUNAKAN + SEDANG DIPAKAI picker) dan badge-locked oranye
  opak di atas thumbnail + border kartu is-used oranye; Belum
  disimpan + BELUM READY badge-proses oranye; jadwal Live
  label LIVE + badge-live sama persis rupa LIVE sesi/beranda
  (hitam + titik coral + putih, ::before; dot-red dan override
  is-live badge-ready dihapus, hitungan radius kini 82 token +
  8 lingkaran); Start --green-deep #15803D putih 5,02:1, Stop
  --coral-deep #C93B3B putih 5,03:1, hover digelapkan; kelas
  mati template dihapus bersih menu-{{}}/kind-{{}}/info-{{}}
  (+ sekeluarga pill-{{}}/tab-{{}}), ekspektasi ui_panel_test
  pindah ke href+aria-current.
- Tes TestSatuAksenBiru diperkuat: larang hsl/hsla/rgb/rgba di
  CSS/template/JS dan named color dekoratif di nilai deklarasi
  warna CSS (transparent/currentColor boleh), kunci semantic
  per peran di CSS/template/Go/JS (warn/confirm/reason oranye,
  error coral-soft, used oranye, disk mapping, BELUM READY
  oranye, LIVE badge-live), kontras token utama terhitung
  WCAG >= 4,5:1 termasuk hover 88%+hitam yang wajib naik.
- Screenshot ulang 18 berkas docs/screenshots/aksen-sesudah-*
  (beranda/aset/playlist/live/youtube-api/pengaturan/login/
  publik-about + beranda-disk tab Aset & Disk, desktop 1440 +
  HP 390, server lokal seed contoh): overflowX 0 semua,
  dinilai mata bersih (menu aktif biru terang terbaca, tombol/
  tab aktif biru dalam teks putih, DIGUNAKAN oranye, Belum
  disimpan oranye, Start hijau dalam, badge disk NORMAL
  hijau, bottom-nav HP biru terang). Terukur browser: nav
  aktif rgb(94,178,255) di rgb(43,58,79), pill aktif/tombol
  utama bg rgb(29,111,209) teks putih, Start rgb(21,128,61),
  Stop rgb(201,59,59), DIGUNAKAN/Belum disimpan oranye
  rgb(245,158,11). Catatan seed: file contoh MEMPROSES di
  salinan seed kini langsung ditolak probe saat boot sehingga
  screenshot Aset menampilkan pemberitahuan Upload ditolak,
  bukan kartu MEMPROSES seperti sebelumnya.
- Tes: gofmt bersih, go vet ./... bersih, go test ./...
  -count=1 13 paket 344 PASS 0 FAIL 0 SKIP (343 lama + 1 baru
  badge disk), JS node --test 24/24 + node --check 6 berkas.
  Grep nama panel acuan seluruh repo kecuali .git bersih 0.
  CHANGELOG Belum rilis diperbarui. Commit lokal saja, tanpa
  push/rilis/deploy; H1 playlist "Aset" di luar scope tidak
  disentuh.

## Rilis v0.6.6 — login dark + ukuran komponen + satu aksen biru (2026-12-31)
- ✅ Bump versi default 0.6.6-dev + CHANGELOG v0.6.6, commit lokal
  53230b2 di atas 4b1cce6. Tes akhir lokal gofmt/vet bersih,
  go test ./... -count=1 13 paket hijau 0 FAIL 0 SKIP, JS 24/24,
  grep nama panel acuan 0. Push main satu commit a9225de (57 berkas
  termasuk 34 screenshot ukuran/aksen + ledger, CI sekali),
  CI hijau run 52925563423 durasi ±465 dtk, tag v0.6.6, Release hijau
  run 52926561533 durasi ±465 dtk: binary linux/amd64 16.437.408 B +
  SHA256SUMS.txt, image ghcr.io/awanservers/gowanstream:0.6.6 = latest
  linux/amd64 saja (+ attestation) digest sama sha256:a48cf5ed…
  terverifikasi anonim. Deploy QA oleh parent.

## 2026-12-31 — Modal playlist ber-tab, bantuan (?), sidebar ramping, Pengaturan hanya di profil (lokal, belum rilis)

Empat pekerjaan satu scope atas ide/temuan user 2026-12-31, commit
lokal saja tanpa push/rilis/deploy. Screenshot di
`docs/screenshots/` menunggu penilaian user.

1. **Modal playlist ber-tab.** Video: nama di atas, tab Pilih
   Video (filter folder/cari/status/pilih semua/grid checkbox)
   | Urutan (n). Muxing: nama di atas, Pilih Video | Pilih
   Audio | Urutan (n video • m audio), dua daftar urutan
   berdampingan desktop dan bertumpuk HP. Badge count berubah
   langsung, naik/turun/hapus di tab Urutan, Simpan di kaki
   modal mengirim semua field semua tab, edit existing terisi
   semua tab, simpan kosong menampilkan pesan di modal +
   pindah ke tab kosong tanpa menutup modal (validasi server
   tetap). Modal koleksi mati di halaman judul/thumbnail
   dihapus bersih. Screenshot `tabplaylist-{video-pilih,
   video-urutan,muxing-video,muxing-audio,muxing-urutan}-
   {desktop,hp}.png` overflowX 0; cek interaksi browser
   18/18 PASS (edit terisi, count live, urutan/hapus mengubah
   form, state utuh pindah tab, validasi kosong, target
   sentuh tab 44px + tombol urutan 40px HP).
2. **Bantuan (?) keterangan panjang.** Komponen details.help:
   ikon ? 40px, popover token satu aksen biru, tertutup
   default, klik/tap, Enter/Space membuka, Escape menutup +
   fokus kembali, klik luar menutup, hanya satu terbuka, HP
   popover selebar layar minus margin. YouTube API tinggal
   judul/status/redirect URI + Salin/form; langkah OAuth,
   hint redirect, dan kuota pindah ke bantuan. Pola sama:
   Pengaturan (zona waktu), Aset (upload/import), Playlist
   muxing, Live (tujuan, sumber/mode Kelola, jeda jadwal,
   siaran YouTube otomatis x3 modal, grup judul/thumbnail,
   mode Ikut stream, multi-slot). Deskripsi halaman YouTube/
   Live/Playlist dipendekkan, versi penuh di bantuan judul.
   Status/peringatan/aturan/empty-state/konfirmasi dan isi
   dokumen publik about/privacy/terms tetap tampil.
   Kata keterangan tampil sebelum -> sesudah (elemen
   hint/modal-hint/list-hint/muxing-note/yt-steps + intro
   YouTube di template, termasuk modal/tab tersembunyi dan
   pengulangan antar modal; empty-state/status/konfirmasi
   tanpa class hint tidak dihitung): youtube 164 -> 19
   (deskripsi 34 -> 6), live 942 -> 601 (deskripsi 25 -> 10),
   aset 125 -> 44, pengaturan 84 -> 34, playlist 104 -> 82
   (deskripsi 21 -> 4), beranda/login/layout/publik 0 -> 0,
   setup 12 -> 12. Screenshot `bantuan-sebelum-*` dan
   `bantuan-sesudah-*` 7 skenario x desktop/HP +
   `bantuan-terbuka-youtube-{desktop,hp}.png`, overflowX 0;
   cek browser bantuan 14/14 PASS.
3. **Sidebar ramping.** Token --sidebar-w 240px (dari 320),
   --sidebar-tablet-w 208px (dari 260), --sidebar-collapsed-w
   72px (dari 88), --nav-h 44px (dari 52), ikon nav sidebar
   20px, label/nama ellipsis. Terukur browser: desktop
   240/44/20, tablet 208/44/20, collapsed 72/44/20, HP bottom
   nav, overflowX 0. Menu profil collapsed kini fixed di
   kanan sidebar sempit (sebelumnya terpotong overflow-x
   sidebar dan aturan collapsed ikut menggeser menu avatar
   HP sampai overflow; dua-duanya diperbaiki). Screenshot
   `sidebar-{sebelum,sesudah}-{desktop,tablet,collapsed,
   collapsed-profil,hp,hp-profil}.png`.
4. **Pengaturan hanya di profil.** Dihapus dari sidebar +
   bottom nav HP, tinggal di menu profil bawah sidebar
   bersama Keluar (HP avatar topbar). Route /pengaturan
   tetap jalan, profil tampil aktif saat di Pengaturan.

Tes: gofmt bersih, go vet bersih, `go test ./... -count=1 -v`
exit 0, 348 PASS / 0 FAIL / 0 SKIP, 13 paket ok (344 ledger
v0.6.6 + 4 tes baru: modal playlist ber-tab, bantuan,
sidebar, nav tanpa Pengaturan). JS `node --test
internal/web/*_test.mjs` 27/27 PASS 0 skip, `node --check`
6 berkas static bersih. Grep nama panel acuan seluruh repo
kecuali .git = 0. Hex liar di luar :root tetap 0 dan hitungan
radius token tetap terkunci tes pondasi (82 + 8).

## 2026-12-31 — Fixer bantuan (?): popover tidak meluber, Escape tidak menutup modal (lokal, belum rilis)

Dua mayor reviewer atas commit modal playlist/bantuan
diperbaiki, commit lokal saja tanpa push/rilis/deploy.

1. **Popover bantuan overflow.** Posisi popover kini dihitung
   shell.js saat dibuka: fixed, di-clamp ke viewport dan ke
   kotak dialog bila di dalam modal, flip rata-kanan ikon
   bila tidak muat ke kanan, flip ke atas ikon bila tidak
   muat di bawah, max-height ruang yang ada + overflow-y
   auto bila isi lebih tinggi (CSS fallback max-height
   100dvh-32px + scroll). Reposisi saat scroll/resize,
   gulir di dalam popover tidak memicu reposisi. Terukur
   browser headless: modal import desktop 1280x800 popover
   373..753 di dalam dialog 320..960 (sebelumnya meluber
   133px ke kanan dialog), overflow viewport/dialog 0,
   docOverflowX 0; HP 390x844 bantuan Tujuan tersimpan
   dengan ikon dekat bawah (top 694) popover flip ke atas
   539..686, overflow kanan/kiri/bawah/atas 0, isi terbaca
   utuh (sebelumnya terpotong 422px di bawah viewport);
   HP pendek 390x480 isi panjang kredensial max-height
   276px, scrollTop 20 mencapai paragraf terakhir utuh di
   dalam popover+viewport. Screenshot
   `bantuan-fix-import-desktop.png` dan
   `bantuan-fix-hp-dekat-bawah.png`.
2. **Escape menutup bantuan sekaligus modal.** Handler
   Escape shell.js kini preventDefault saat bantuan
   terbuka, jadi cancel bawaan dialog tidak jalan: terukur
   Escape pertama bantuan tertutup, dialog import tetap
   terbuka, draft link utuh, fokus kembali ke ikon
   "Bantuan import"; Escape kedua menutup dialog seperti
   biasa. Enter/Space di ikon membuka/menutup sekali saja,
   klik luar menutup bantuan tanpa menutup dialog.
3. **Minor playlist.** Simpan tanpa pilihan memfokuskan tab
   yang kosong (terukur fokusTab "video" pada muxing
   kosong), pesan + pindah tab tetap.

Tes: gofmt bersih, go vet bersih, `go test ./... -count=1
-v` exit 0, 348 PASS / 0 FAIL / 0 SKIP, 13 paket ok. JS
`node --test internal/web/*_test.mjs` 29/29 PASS 0 skip
(2 tes posisi bantuan baru), `node --check` semua berkas
static bersih. Grep nama panel acuan seluruh repo kecuali
.git = 0.

## Rilis v0.6.7 (2026-12-31)
- Bump 0.6.7-dev + CHANGELOG v0.6.7, commit lokal e7df3d0. Tes akhir go test ./... 13 paket hijau, JS 29/29, grep nama panel acuan 0.
- Push main satu commit fbaea42 (75 berkas), CI run 52990442863 success. Tag v0.6.7, Release run 52991535342 success: binary gowanstream-v0.6.7-linux-amd64 16.449.696 B + SHA256SUMS.txt.
- Image ghcr.io/awanservers/gowanstream:0.6.7 = latest, manifest linux/amd64 saja (+attestation), digest sha256:ffe2f282… Deploy QA oleh parent.

## Optimasi CI (2026-12-31)
- Ukur lama: CI v0.6.7 run 52990442863 = 415 dtk (test 249 +
  image 147 berurutan), Release run 52991535342 = 391 dtk
  (tes ulang commit sama 230). Lokal: engine 164 dtk paket
  terlama, web 45, lainnya <10.
- Cache Go dinyalakan (modul+build, kunci go.sum), ffmpeg apt
  hanya cadangan, tes 5 shard paralel (web, engine-muxing,
  engine-lifecycle, engine-lainnya -skip pelengkap, lainnya
  +vet+JS+build), scan image paralel tes, push digerbang
  tes+scan. Release: verify-ci memeriksa CI commit tag hijau,
  tes tidak diulang; tag hanya dari main hijau.
- Tes/Trivy/linux-amd64 tidak dikurangi.
- Hasil ukur: CI baru run 52993125358 = 166 dtk (415 -> 166,
  -60%), shard terlama web 132 / engine-lifecycle 129, scan
  paralel 76, push 27. Release berikutnya tanpa tes ulang
  230 dtk, tinggal verify-ci + binary/image paralel.
- CI kedua (cache hangat, ffmpeg tanpa apt-get update) run
  52993771429 = 151 dtk success, shard terlama engine-muxing
  104. Ledger ini lokal, ikut push berikutnya.

## Rilis v0.6.8 (2026-12-31)
- Picker satu baris 48f6c1e, tes web hijau. Bump 0.6.8-dev + CHANGELOG v0.6.8.
- Push main satu commit 9dcd3d3 (4 berkas), CI run 52996626903 success 158 dtk. Tag v0.6.8, Release run 52997120195 success 200 dtk (verify-ci, tanpa tes ulang; lama 391): binary gowanstream-v0.6.8-linux-amd64 16.449.696 B + SHA256SUMS.txt.
- Image ghcr.io/awanservers/gowanstream:0.6.8 = latest, manifest linux/amd64 saja (+attestation), digest sama. Deploy QA oleh parent satu perintah.

## Wizard playlist + Live sederhana + QA panel (2026-12-31, lokal)
- Wizard modal playlist sesuai mockup disetujui user: muxing tab
  Pilih dua kolom simetris (terukur 582/582px di modal 1240px,
  baris folder|cari|Pilih Semua sejajar 48px, HP bertumpuk
  video dulu) -> Lanjut -> Urutan (count live n video • m
  audio) -> Simpan Muxing; video Pilih Video -> Lanjut ->
  Urutan -> Simpan. Klik tab Urutan + Enter di tab Pilih
  setara Lanjut (validasi sama), Simpan hanya di Urutan,
  kolom kosong ditandai + difokuskan, edit terisi urutannya.
  Screenshot docs/screenshots/wizard-*.png (9, desktop 1440 +
  HP 390, overflowX <= 0).
- H1/title semua menu cocok sidebar (Playlist bukan Aset;
  /jadwal + /riwayat berjudul Live), tes regresi H1.
- Live satu lapis tab (Sesi Aktif/Terjadwal/Riwayat/Tujuan
  Tersimpan, sub-tab dihapus, ?sub=tujuan lama tetap jalan):
  statistik 4 kartu dobel count tab jadi sebaris Total sesi,
  kartu folder jadi dropdown toolbar (Rename/Hapus Folder
  saat folder terpilih). Screenshot live-sebelum/sesudah +
  live-tujuan-sebelum/sesudah desktop/HP overflowX <= 0.
- QA pondasi menu lain: Aset tab Images -> Gambar + toolbar
  HP cari|urut satu baris, Playlist toolbar HP sama, input
  file target >= 40px, Pengaturan judul dobel tab dihapus +
  form max 640px. Beranda/YouTube API selain itu dinilai
  sesuai pondasi (tile dashboard + tab tunggal). Screenshot
  qa-aset/playlist/youtube-api/pengaturan desktop/HP.
- Tes: gofmt bersih, go vet bersih, go test ./... -count=1
  349 PASS / 0 FAIL / 0 SKIP, 13 paket ok. JS node --test
  30/30, node --check bersih. Hex di luar :root 0, grep nama
  panel acuan 0. Commit lokal saja, belum push/rilis/deploy;
  screenshot menunggu penilaian user.

## Fixer wizard/Live: folder tak dikenal + tab HP + minor (2026-12-31, lokal)
- Mayor folder hantu: ?folder=999 (tak ada di ListLiveFolders)
  kini FolderID direset 0 di buildStreamingPage sebelum href/
  filter/pager Tujuan dibangun (fetch folder dipindah ke
  sebelum pagination tujuan): dropdown Semua Sesi terpilih
  jujur, daftar tampil, tidak terjebak change yang tak
  terpicu. Tes regresi TestFolderTakDikenalResetSemuaSesi
  (tab aktif + tujuan, tanpa folder=999/aksi folder).
  Terukur browser folder=999: terpilih "Semua Sesi (7 entri)"
  value 0, kartu tampil, overflowX 0 desktop/HP.
- Mayor tab Live HP: <=720px gap 28->12px, huruf 16->13px,
  kata panjang disembunyikan (Aktif/Terjadwal/Riwayat/Tujuan,
  nama penuh di aria-label), count rapat; live.js menggeser
  bar tab horizontal saja (tanpa scrollIntoView vertikal)
  bila tab aktif masih di luar kanan. Terukur HP 390 tab
  Tujuan aktif 281..353px terlihat, empat tab muat
  (barScrollWidth=clientWidth=358, scrollLeft 0); HP 320
  scrollLeft 49, tab aktif 232..304 terlihat; overflowX 0.
  Screenshot live-tujuan-sesudah-{desktop,hp}.png diperbarui.
- Minor: Hapus Folder kembali btn-danger (terukur class +
  screenshot live-sesudah-{desktop,hp}.png folder terpilih);
  count dropdown disamakan arti entri campuran "Semua Sesi
  (n entri)" vs folder "n entri (x sesi, y jadwal, z
  riwayat)"; wizard muxing HP select folder baris sendiri
  selebar kolom 290px label "Semua Folder" utuh (sebelumnya
  "Semua F..."), cari+Pilih Semua baris berikut, desktop
  tetap satu baris 192/235/105px. Screenshot
  wizard-muxing-pilih-{desktop,hp}.png diperbarui, overflowX 0.
- Tes: gofmt bersih, go vet bersih, go test ./... -count=1
  350 PASS / 0 FAIL / 0 SKIP, 13 paket ok (349 + 1 regresi
  folder). JS node --test 31/31 0 skip (30 + 1 geser tab),
  node --check static bersih. Grep nama panel acuan seluruh
  repo kecuali .git = 0. Commit lokal saja, tanpa
  push/rilis/deploy.

## Rilis v0.6.9 (2027-01-01)
- Bump 0.6.9-dev + CHANGELOG v0.6.9 (wizard playlist, Live satu lapis, QA pondasi). Push main sekali, CI+Release diukur, deploy QA oleh parent.
