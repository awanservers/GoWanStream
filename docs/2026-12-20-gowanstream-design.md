# GoWanStream — Desain Rinci v0.1 (Scope Inti)

Status: DISETUJUI user 2026-12-20 malam, termasuk 10 keputusan
perilaku §12. Berikutnya rencana bangun, lalu repo/kode.
Keputusan user: scope inti disetujui (aset, playlist, live RTMP, jadwal).
AwanStream Node v0.2.30 tetap jalan; GoWanStream proyek terpisah.

## 1. Tujuan dan bukan tujuan

Tujuan: panel self-hosted ringan untuk live streaming video pre-recorded
24/7 ke RTMP (YouTube/Facebook/Twitch/custom), yang pengawasan proses
ffmpeg-nya kokoh: stream tidak bangkit sendiri sesudah di-stop, jadwal
tidak jadi zombie, restart server tidak meninggalkan proses yatim.

Bukan tujuan v0.1 (belakangan, urutan menyusul keputusan user):
muxing video+audio, import Drive/link langsung, rotasi grup
judul/thumbnail, event otomatis YouTube, upload YouTube, multi-admin,
multi-tujuan per stream, transcode/prepare encode (panel hanya cek
kesiapan, konversi di luar — sama seperti keputusan AwanStream).

Anti-tujuan: fitur yang tampil di UI tapi tidak bekerja; warna UI hasil
tebakan; env wajib banyak; tiga runtime terpisah.

## 2. Pendekatan yang dipertimbangkan

1. **Go satu binary + SQLite + server-rendered (dipilih user).**
   Satu proses mengawasi ffmpeg, scheduler, dan HTTP. Deployment:
   satu binary atau satu container, satu folder data. Goroutine +
   channel cocok untuk banyak proses ffmpeg berjam-jam.
2. Go + Next.js + Postgres — ditolak user: tiga runtime, build
   frontend sendiri, backup/migrasi Postgres, autoinstaller rumit.
   Beban panel ini kecil; yang berat ffmpeg dan jaringan.
3. Tetap Node (AwanStream) — tetap dipakai apa adanya. GoWanStream
   bukan pengganti mendadak; migrasi hanya kalau v0.1 terbukti.

## 3. Stack (keputusan teknis Muse, bisa dikoreksi)

- Go, `net/http` stdlib, `html/template` + aset statis di-embed ke
  binary (`embed.FS`). JavaScript vanilla seperlunya (upload, SSE,
  konfirmasi). Tanpa framework frontend, tanpa build step JS.
- SQLite via driver pure-Go (`modernc.org/sqlite`) supaya binary
  tanpa CGO, cross-compile amd64/arm64 gampang. WAL mode, satu
  writer, migrasi bernomor di-embed, jalan otomatis saat boot.
- ffmpeg/ffprobe eksternal: dari PATH, di Docker image ikut terpasang.
  Binary Go tidak membundel ffmpeg.
- Password: argon2id. Sesi: cookie HttpOnly + tabel sesi server-side
  (bisa dicabut saat password diganti). CSRF token per sesi di semua
  form POST. Header keamanan standar.
- Secret (stream key): terenkripsi AES-256-GCM di DB, kunci dari env
  `GOWAN_SECRET` atau file kunci di folder data yang dibuat otomatis
  (0600) bila env kosong. Stream key tidak pernah tampil utuh di UI
  sesudah disimpan (hanya 4 karakter terakhir), tidak masuk log.
- Env wajib: tidak ada. Opsional: `GOWAN_ADDR` (default `:8080`),
  `GOWAN_DATA` (default `./data`), `GOWAN_SECRET`, `TZ`.
- Port bawaan 8080 seakar (app, Dockerfile, compose sama).

## 4. Model data (SQLite)

- `users` — v0.1 satu admin hasil setup pertama.
- `sessions` — token hash, user, kedaluwarsa.
- `assets` — id, jenis (video/audio/gambar), nama tampil, path relatif
  di folder data, ukuran, durasi, codec video/audio, resolusi, fps,
  bitrate, GOP/keyframe interval, status kesiapan
  (`ready`/`not_ready` + alasan), thumbnail path, dibuat/diubah.
- `folders` — folder aset sederhana satu tingkat per jenis.
- `playlists` — nama, mode urutan (urut/acak), loop on/off.
- `playlist_items` — playlist, aset, posisi. Aset video saja di v0.1.
- `destinations` — nama, URL RTMP (tanpa kredensial/query), stream key
  terenkripsi.
- `streams` — nama, sumber (satu aset ATAU satu playlist), tujuan,
  status, generasi (lihat §6), mulai/berhenti terakhir, alasan berhenti.
- `schedules` — stream, jenis (sekali/harian), jam mulai, durasi menit,
  timezone mengikuti setting aplikasi, aktif/nonaktif, run berikutnya.
- `runs` — riwayat tiap live: stream, mulai, selesai, hasil
  (selesai/dihentikan/gagal), pesan error ringkas tanpa stream key.
- `settings` — timezone aplikasi, batas ukuran upload, retensi log.

Aturan integritas: aset yang dipakai playlist/stream/jadwal aktif tidak
bisa dihapus (pesan jelas menyebut pemakainya). Hapus playlist/tujuan
yang dipakai stream ditolak. Semua foreign key `ON DELETE RESTRICT`
kecuali `playlist_items` (cascade dari playlist).

## 5. Aset dan upload

- Upload drag-drop banyak file, chunked dengan resume (offset server
  yang menentukan; chunk hilang/ dobel tidak merusak file). Batas
  ukuran dari settings, cek sisa disk sebelum dan selama upload.
- Nama file di disk: id acak + ekstensi tervalidasi; nama asli hanya
  nama tampil. Tabrakan nama tidak mungkin.
- Sesudah upload selesai: probe ffprobe asinkron (antrean worker
  terbatas, tidak memblokir HTTP), validasi isi benar-benar media
  (bukan cuma ekstensi), ekstrak thumbnail video, hitung kesiapan:
  H.264 + AAC, keyframe ≤ 2 detik, ada trek audio. Tidak lolos →
  badge BELUM READY + alasan bahasa manusia, aset tetap tersimpan.
- Aset audio/gambar tersimpan dan terprobe di v0.1 (siap untuk muxing
  belakangan), tapi belum bisa jadi sumber live.

## 6. Engine stream (inti yang harus benar)

Satu supervisor goroutine per stream yang aktif. Semua perintah
(start/stop/restart/jadwal) masuk lewat channel ke supervisor itu;
tidak ada goroutine lain yang menyentuh proses ffmpeg stream tersebut.
Ini menghilangkan kelas bug race stop-start dan playlist bangkit lagi.

- State machine: `stopped → starting → live → stopping → stopped`,
  plus `retrying` dan `failed`. Transisi hanya oleh supervisor,
  tersimpan ke DB tiap berubah.
- Generasi: tiap start menaikkan nomor generasi. Timer, retry, dan
  callback lama membawa generasi; yang generasinya basi diabaikan.
  Stop menaikkan generasi, jadi tidak ada yang bisa menghidupkan lagi.
- Satu ffmpeg per stream: playlist memakai concat demuxer
  (`-stream_loop -1` bila loop), stream copy (`-c copy`) ke RTMP,
  satu koneksi RTMP terus-menerus. Mode acak: urutan diacak saat
  start; loop mengulang urutan acak yang sama sampai restart.
  Konsekuensi jujur: item playlist harus kompatibel (codec/resolusi/
  fps sama); panel memperingatkan bila beda, stream tetap boleh jalan.
- Stop sungguhan: kirim `q` ke stdin ffmpeg, tunggu singkat, lalu
  SIGTERM ke process group, lalu SIGKILL. Status `stopped` hanya
  sesudah proses benar-benar mati.
- stderr ffmpeg dikuras terus ke ring buffer log per stream
  (terbatas, stream key diredaksi), tidak pernah memblokir ffmpeg.
  `-progress` dibaca untuk bitrate/frame/uptime di panel via SSE.
- Retry: ffmpeg mati sendiri saat `live` → retry backoff
  5/15/30/60 detik, maks 5 kali berturut-turut; hidup stabil 5 menit
  mereset hitungan. Habis → `failed`, tercatat di runs + notifikasi.
- Reconcile boot: status `live/starting/retrying` di DB saat server
  baru nyala dianggap basi → ditandai `stopped` (alasan: server
  restart), kecuali jadwal yang sedang dalam jendela waktunya →
  supervisor memulai ulang. Tidak ada proses yatim: ffmpeg anak
  process group server, mati bersama server.
- Validasi RTMP: skema `rtmp/rtmps` saja, tanpa userinfo, tanpa query
  (stream key di field sendiri). Validasi wajar, bukan mengejar
  varian encoding eksotis.

## 7. Jadwal

- Jenis: sekali (tanggal+jam) dan harian (jam), durasi menit,
  timezone aplikasi (default Asia/Jakarta, bisa diganti di settings;
  jam tampil selalu dengan label zona).
- Scheduler satu goroutine, tick tiap 15 detik, membaca jadwal aktif
  dari DB. Run berikutnya dihitung dan disimpan; tidak ada timer
  per jadwal yang bisa basi.
- Tumpang tindih: jadwal yang jendelanya bertabrakan untuk stream
  yang sama ditolak saat dibuat/diubah, pesan menyebut jadwal lawannya.
- Jadwal terlewat (server mati saat jam mulai): bila masih dalam
  jendela durasi dan terlambat ≤ 10 menit → mulai sekarang dengan
  sisa durasi. Lewat dari itu → dilewati, tercatat, tidak zombie.
- Pause/nonaktif/hapus jadwal yang sedang live: menghentikan stream
  run itu juga (pelajaran v0.2.27), bukan cuma mematikan jadwalnya.
- Edit jadwal sungguhan: mengubah jam/durasi menghitung ulang run
  berikutnya; jadwal yang sedang live tidak diubah diam-diam —
  perubahan berlaku run berikutnya, dinyatakan di UI.

## 8. Panel (UI)

- Warna persis acuan yang sudah disukai user: slate `#0F172A` latar,
  `#1E293B`/`#243143` permukaan, `#334155` border; aksen semantik
  Video hijau `#4ADE80`, Audio pink `#F472B6`. Tanpa neon/glow,
  tanpa garis aksen kiri tebal, daftar lebar bukan kartu sempit,
  judul satu baris ellipsis, keterangan fitur kalimat sederhana.
- Menu v0.1: Beranda (papan kendali: stream live, jadwal terdekat,
  ringkasan aset, status server ringkas), Aset (tab Video/Audio/
  Gambar), Playlist, Live (stream + tujuan), Jadwal, Riwayat,
  Pengaturan (timezone, batas upload, ganti password).
- Lonceng notifikasi: hanya kegagalan 24 jam terakhir yang berbadge.
- Status live real-time via SSE satu koneksi per halaman.
- Responsif: sidebar desktop, navigasi bawah di HP.
- Mockup/screenshot ditunjukkan ke user sebelum rilis pertama;
  tidak menebak warna/layout berulang kali.

## 9. Deployment dan rilis

- Docker multi-arch (amd64/arm64) GHCR + compose satu service,
  volume folder data, bind `127.0.0.1` default (`BIND=0.0.0.0` LAN).
- Binary rilis GitHub Releases untuk yang tanpa Docker
  (ffmpeg harus ada di PATH; pesan jelas bila tidak ada).
- `install.sh` idempotent: cek/install Docker, buat folder data +
  secret, unduh compose, pull + up. Update tidak mengubah secret/data.
- CI: `go vet`, tes unit + integrasi (ffmpeg asli di runner),
  build multi-arch, Trivy gate HIGH/CRITICAL yang ada fix-nya.
- Versi tampil di sidebar (versi + commit pendek).

## 10. Tes yang wajib ada sejak awal

- State machine supervisor: start→live→stop benar-benar membunuh
  proses; stop saat starting/retrying; start dobel ditolak;
  generasi basi tidak menghidupkan stream.
- Retry backoff + reset sesudah stabil; gagal total tercatat.
- Jadwal: hitung run berikutnya lintas tengah malam/DST-zona,
  tumpang tindih ditolak, terlewat >10 menit dilewati, nonaktif
  saat live menghentikan stream.
- Upload: resume chunk, file palsu ditolak probe, tabrakan nama,
  batas ukuran/disk.
- Guard hapus aset/playlist/tujuan yang sedang dipakai.
- Keamanan: CSRF, sesi dicabut saat password ganti, stream key
  tidak muncul di log/UI/riwayat, URL RTMP berkredensial ditolak.
- Reconcile boot: status basi dibersihkan, jadwal dalam jendela
  dimulai ulang.
- Tes integrasi ffmpeg asli (file pendek) + satu tes file panjang
  untuk stderr banjir (pelajaran deadlock pipe).

## 11. Urutan bangun (sesudah desain disetujui)

1. Fondasi: repo, CI, config, DB+migrasi, auth+setup, layout panel.
2. Aset: upload chunked, probe, kesiapan, guard hapus.
3. Playlist + tujuan.
4. Engine stream + SSE + log + riwayat.
5. Jadwal + reconcile boot.
6. Beranda, notifikasi, pengaturan.
7. Docker/compose/install.sh, rilis v0.1.0, QA panel menyeluruh,
   screenshot ke user sebelum dinyatakan selesai.

## 12. Keputusan perilaku (hasil builder check, rekomendasi Muse)

Menunggu persetujuan user; bila disetujui, ini jadi bagian desain:

1. **Stop manual menang.** Stream jadwal yang di-stop manual tidak
   dihidupkan lagi scheduler sampai run jadwal berikutnya. Stream yang
   di-start manual sebelum jam jadwal tidak diambil alih: jadwal run
   itu dilewati dan tercatat. Kepemilikan run (manual/jadwal) disimpan.
2. **Selesai alami bukan gagal.** Aset tunggal punya pilihan loop
   on/off sama seperti playlist. Konten loop-off yang habis normal
   (ffmpeg exit 0) = run selesai, tanpa retry.
3. **Jadwal tidak memaksa loop.** Durasi jadwal lebih panjang dari isi
   loop-off → stream berhenti saat isi habis, jadwal dianggap selesai.
4. **Failed di tengah jendela jadwal** tidak di-start ulang scheduler;
   notifikasi gagal, tunggu run berikutnya atau start manual.
5. **v0.1 mulai dari kosong.** Migrasi data AwanStream modul
   belakangan bila user mau; v0.1 tidak membaca DB lama.
6. **Edit saat live berlaku start berikutnya.** Ganti sumber/isi
   playlist/URL/key tidak mengganggu yang sedang live; UI menyatakan
   itu. Restart manual untuk menerapkan sekarang.
7. **BELUM READY boleh live dengan peringatan keras** yang menyebut
   alasannya dan harus dikonfirmasi; panel tidak menghalangi total.
8. **Satu tujuan satu live.** Dua stream ke tujuan yang sama tidak
   boleh live bersamaan (ditolak dengan pesan). Tanpa batas jumlah
   stream bersamaan selain itu; beranda menampilkan beban server.
9. **Pola hari masuk v0.1.** Jadwal harian punya pilihan hari
   (Sen–Min, default semua hari) sejak awal, murah sekarang.
10. **Repo + image publik** seperti proyek awanservers lain, supaya
    install.sh dan pull GHCR tanpa login bekerja. v0.1 dipakai user
    dulu di QA sebelum diumumkan ke siapa pun.
