# QA Menyeluruh GoWanStream v0.1 — Task 10

Tanggal: 22 Des 2026 malam WIB. HEAD `b5f6f45`.
Metode: browser sungguhan (Playwright + Chromium, desktop 1280px dan HP
390px), server binary lokal data sementara port 18080, listener RTMP
ffmpeg lokal port 11935. Data contoh dibuat ffmpeg: video READY
H264+AAC GOP 2 dtk, video BELUM READY (bisu + GOP 10 dtk), video
320×240, audio MP3, gambar JPG, file palsu berekstensi .mp4.
Tidak ada kode yang diperbaiki di QA ini.

Suite otomatis: `go vet ./...` bersih; `go test ./... -count=1 -v`
hijau 12 paket, 222 PASS, 0 FAIL, 0 SKIP (engine 112,8 dtk, web
32,5 dtk). CI belum ada (repo lokal, Task 12).

## Hasil per menu

### Setup / login / logout — LOLOS
- `/` sebelum setup redirect ke `/setup`. Password tidak sama ditolak
  dengan pesan jelas; password <8 karakter ditahan validasi browser
  (`minlength=8`).
- Setup berhasil langsung masuk Beranda. Logout (tombol ikon) ke
  `/login?ok=keluar`; halaman panel tanpa sesi redirect login.
- Login salah: "Username atau password salah." Login benar masuk.
- POST `/logout` tanpa token CSRF: 403, sesi tetap hidup.
- Route tak dikenal: 404 bahasa Indonesia dengan tautan Beranda.
- Screenshot: `qa-setup-desktop.png`, `qa-login-desktop.png`,
  `qa-login-hp.png`, `qa-404-desktop.png`.

### Beranda — LOLOS
- Kosong: empty state tiap bagian + tautan aksi benar (Upload video
  → `/aset`, buat stream → `/live`, Buat jadwal → `/jadwal`).
- Saat live: stream tampil badge LIVE. Sesudah ada data: jadwal
  terdekat (pola + jam + run berikutnya konsisten), ringkasan aset
  termasuk "BELUM READY 1 aset", playlist "1 (2 video)", riwayat
  terakhir 5, server (sisa disk, uptime, zona, versi) benar.
- Screenshot: `qa-beranda-desktop.png`, `qa-beranda-hp.png`,
  `qa-beranda-live-desktop.png`, `qa-beranda-akhir-desktop.png`.

### Aset (Video/Audio/Gambar) — LOLOS
- Upload banyak file sekaligus via input: video READY badge READY,
  video bisu+GOP panjang badge BELUM READY dengan alasan persis
  ("Tidak ada trek audio… Keyframe tiap 10.0 detik, harus maksimal
  2 detik."), file palsu ditolak + pemberitahuan bertanggal, tombol
  Tutup bekerja.
- Drag-drop (event drop dengan File) masuk antrean dan file palsu
  hasil seret juga ditolak bersih.
- MP3 di tab Video ditolak di klien dengan daftar ekstensi yang
  diterima. Audio dan gambar terupload + terprobe (badge READY —
  minor lama, lihat bawah).
- Folder: buat, nama dobel ditolak ("Folder … sudah ada."), filter
  chip Semua/Tanpa folder/folder, ganti nama folder, hapus folder
  (aset pindah ke tanpa folder, tidak ikut terhapus), pindah aset
  antar folder terbukti di UI dan DB.
- Kelola: ganti nama, pindah, hapus aset (konfirmasi dialog).
  Hapus aset yang dipakai playlist ditolak menyebut nama playlist.
- Nama aset XSS (`<img src=x onerror=alert(1)>…`) tampil literal di
  Aset, Playlist, Live, log; tidak ada elemen `img[onerror]`, tidak
  ada alert.
- POST `/aset/folder` tanpa CSRF: 403. State utuh sesudah refresh.
- Tombol "Periksa ulang" tidak terpicu di QA ini (hanya tampil saat
  probe transien gagal; tidak direproduksi).
- Screenshot: `qa-aset-*.png` (kosong, desktop, audio, gambar,
  filter folder, kelola, batas upload, HP).

### Playlist — LOLOS
- Buat playlist urut+loop; tambah 3 video; peringatan isi tampil
  persis: item BELUM READY + alasan, resolusi antar item beda
  (320×240, 640×360), keterangan tetap boleh live.
- Naik/turun bekerja; naik item teratas ditolak jujur ("Item sudah
  paling atas."); drag baris (Playwright drag) mengubah urutan dan
  persisten sesudah refresh.
- Cari nama + filter folder mempersempit picker dengan benar;
  Reset mengembalikan.
- Edit mode acak + loop mati tampil di meta ("diputar acak ·
  berhenti di akhir"), dikembalikan urut+loop benar.
- Keluarkan item (konfirmasi), peringatan terhitung ulang.
  Playlist kedua dibuat lalu dihapus bersih.
- POST `/playlist` tanpa CSRF: 403.
- Screenshot: `qa-playlist-*.png` (kosong, desktop, kelola, HP).

### Live — LOLOS
- Tujuan: URL http ditolak, userinfo ditolak, query ditolak, semua
  dengan pesan yang menyebut jalan keluarnya. Key tersimpan hanya
  tampil `••••1234`; key utuh tidak ada di halaman, log stream, log
  server, maupun folder data (grep rekursif).
- Stream tanpa sumber ditolak. Tiga stream dibuat (video tunggal,
  video BELUM READY, playlist).
- Start video READY: LIVE ±2 dtk, media mengalir ke listener RTMP
  lokal (0 → 524.288 byte dalam ±5 dtk), meta uptime/bitrate/frame
  jalan (SSE), tombol Start nonaktif + Stop aktif saat live.
- Bentrok tujuan: start stream kedua ke tujuan yang sama ditolak,
  pesan menyebut stream yang sedang memakai.
- BELUM READY: peringatan + checkbox konfirmasi di Start dan
  Restart; start tanpa konfirmasi lewat fetch (token CSRF sah)
  ditolak server 403, stream tetap Berhenti. Dengan konfirmasi:
  LIVE sungguhan, lalu Stop bersih.
- Playlist live sungguhan ke RTMP lokal, meta jalan, Stop bersih.
- Edit nama stream saat live: pesan menyatakan yang live tidak
  berubah, media tetap mengalir (byte listener terus naik).
  Restart: LIVE lagi ±6 dtk. Stop: status Berhenti, tombol Stop
  nonaktif.
- Tujuan mati (port tertutup): status "Mencoba lagi", error tampil
  ("Connection refused"), sesudah retry habis tercatat Gagal di
  Riwayat (durasi run 2:51) dan masuk lonceng.
- Edit tujuan (nama + key baru): mask berubah, key baru tidak tampil
  utuh. Hapus tujuan yang dipakai stream ditolak menyebut ketiga
  stream pemakai; hapus tujuan bebas berhasil. Hapus stream
  berhasil dengan konfirmasi.
- POST start tanpa CSRF: 403.
- Screenshot: `qa-live-*.png` (kosong, desktop, jalan, gagal, HP).

### Jadwal — LOLOS
- Harian pola hari Sen+Rab 23.59 durasi 1 jam: pola, run berikutnya
  (23 Des 2026, 23.59 WIB) konsisten. Overlap stream sama ditolak
  menyebut jadwal lawannya. Durasi harian 2000 menit ditolak.
  Tanpa hari tercentang ditolak.
- Edit jam/durasi/hari, Nonaktifkan (run berikutnya "— (nonaktif)"),
  Aktifkan lagi — semua benar.
- Sekali pendek (Playlist, durasi 1 menit): live otomatis pada
  jamnya (terdeteksi LIVE 21.27.15 untuk jadwal 21.27), berhenti
  otomatis sesudah durasi (Berhenti 21.28.13, akhir jendela 21.28;
  tick scheduler 15 dtk). Peringatan kesiapan playlist tampil di
  form hasil, di daftar jadwal, dan tercatat di Riwayat.
- Sekali kedua (Utama, durasi 3 menit): live otomatis 21.30.18,
  stop manual 21.30.21, 45 dtk kemudian (masih dalam jendela
  sampai 21.33) tetap Berhenti — tidak bangkit.
- Hapus jadwal harian dan sekali berhasil; riwayat tetap ada.
- POST `/jadwal` tanpa CSRF: 403.
- Catatan proses: service QA sempat restart di tengah pengujian
  Jadwal dan membunuh server; data DB utuh, server dinyalakan lagi,
  reconcile boot menandai run retrying sebagai "Server berhenti"
  dengan benar. Pengujian Jadwal diulang dari titik itu.
- Screenshot: `qa-jadwal-*.png` (kosong, desktop, kelola, live,
  akhir, HP).

### Riwayat — LOLOS
- Isi benar dan terbaru di atas: manual/jadwal, hasil
  Dihentikan/Gagal, alasan (Dihentikan manual, Durasi jadwal
  selesai, Restart manual, Server berhenti, error ffmpeg tanpa
  key), peringatan saat mulai, durasi, jam zona aplikasi.
- Pagination: diuji dengan seed 55 run tambahan di DB sementara
  (total 63): "Halaman 1 dari 2 (63 catatan)", Lebih lama → halaman
  2, Lebih baru kembali. `halaman=99` dijepit ke halaman terakhir,
  `halaman=abc` ke halaman 1.
- Screenshot: `qa-riwayat-desktop.png`, `qa-riwayat-hal2-desktop.png`,
  `qa-riwayat-hp.png`.

### Pengaturan — LOLOS
- Zona custom tidak valid ditolak. Simpan Asia/Makassar + batas
  0,001 GB: zona aktif dan batas 1.0 MiB tampil, halaman Aset
  langsung menampilkan maksimal 1.0 MiB, upload file 1,6 MB ditolak
  (pesan byte mentah — minor baru di bawah). Dikembalikan ke
  Asia/Jakarta + 10 GB. Batas 0 ditolak server 400.
- Ganti password: password lama salah ditolak, ulangi tidak sama
  ditolak, benar berhasil dengan pesan sesi lain dicabut. Sesi
  kedua terbukti tercabut (redirect login), password lama tidak
  bisa login, password baru bisa. Sesi ini tetap masuk.
- POST `/pengaturan/aplikasi` tanpa CSRF: 403.
- Screenshot: `qa-pengaturan-desktop.png`, `qa-pengaturan-hp.png`.

### Lonceng — LOLOS
- Kosong: tanpa badge, dropdown menyatakan isinya. Sesudah satu
  kegagalan 24 jam: badge 1 di desktop dan HP, dropdown berisi
  kegagalan (nama, jam WIB, error tanpa key) + jadwal terdekat.
- Screenshot: `qa-beranda-lonceng-desktop.png`,
  `qa-beranda-lonceng-hp.png`, `qa-beranda-lonceng-gagal-desktop.png`,
  `qa-lonceng-hp.png`.

### Visual desktop + HP — LOLOS
- Semua halaman (Beranda, Aset 3 tab, Playlist, Live, Jadwal,
  Riwayat, Pengaturan): latar computed `rgb(15, 23, 42)` persis
  slate #0F172A, teks terang terbaca, CSS termuat, tidak ada elemen
  berlatar putih murni, tidak ada overflow horizontal desktop
  maupun HP (scrollWidth = clientWidth 1280/390).
- Daftar lebar, bukan kartu sempit; tidak ada neon/glow, tidak ada
  garis aksen kiri tebal, tidak ada badge dobel, tidak ada kotak
  kosong besar. Nav bawah HP 7 menu muat (label Pengaturan di tepi
  tapi utuh, terukur 333–388 dari 390px). Badge lonceng HP terlihat.
- Catatan screenshot full-page HP: nav bawah fixed tampak menimpa
  isi di tengah gambar — artefak screenshot full-page, di viewport
  sungguhan nav menempel di bawah dan isi bisa di-scroll.
- Console error satu-satunya: favicon 404 (minor baru di bawah).

## Temuan

### Kritis
Tidak ada.

### Mayor
Tidak ada. Tidak ada kontrol mati, fitur palsu, tombol yang tidak
bertindak pada proses berjalan, validasi yang bisa dilewati, key
bocor, XSS nama, atau form baru tanpa CSRF yang ditemukan.

### Minor baru — semua diperbaiki fixer Task 10 (22 Des 2026 malam)
Tiap perbaikan punya tes regresi yang terbukti gagal sebelum fix
(`internal/web/qa_fix_test.go`, `internal/web/aset_js_test.mjs`,
tambahan `live_js_test.mjs` + `TestUploadBatasUkuranDanEkstensi`).
Sesudah fix: `go vet ./...` bersih, `go test ./... -count=1` hijau
12 paket, 226 PASS, 0 FAIL, 0 SKIP; JS `node --test`
live+aset+playlist 11/11 PASS. Belum commit.

1. **Favicon 404 — DIPERBAIKI.** `static/favicon.svg` (slate + play hijau, sama logo) ter-embed, route `GET /favicon.svg` dan alias `/favicon.ico` (SVG yang sama), link `rel="icon"` di layout + setup/login/404. Tidak ada route/link ikon; browser meminta
   `/favicon.ico` → 404 dan console error di halaman panel.
   Reproduksi: buka panel, lihat console; `GET /favicon.ico` 404.
2. **Pesan galat lama ikut tampil sesudah upload — DIPERBAIKI.** Reload sesudah upload di `aset.js` membuang parameter `galat`/`pesan` dari URL (filter `jenis`/`folder` dipertahankan), reload polos hanya bila URL sudah bersih. URL berisi
   `?galat=Folder "Ambient" sudah ada.`; sesudah upload selesai JS
   memuat ulang halaman (`internal/web/static/aset.js:304-305`,
   `window.location.reload()`) sehingga banner galat lama tampil
   lagi di atas hasil upload yang berhasil. Bukti:
   `qa-aset-desktop.png`.
3. **Input jadwal sekali menolak detik di browser — DIPERBAIKI.** `step="1"` di input `datetime-local`; nilai form edit mempertahankan detik bila jadwal sekali berdetik bukan nol. Field
   `datetime-local` tanpa `step` (`jadwal.html`), jadi nilai berdetik
   bukan nol ditolak validasi browser (stepMismatch) sebelum submit,
   padahal server menerima detik (`internal/web/jadwal.go:311`
   dst). Pengguna picker menit tidak kena; yang mengetik detik
   kena tanpa pesan dari aplikasi.
4. **Restart aktif saat stream Berhenti dan berfungsi sebagai
   Start — DIPERBAIKI.** Restart hanya aktif saat stream aktif (starting/live/retrying/stopping), Start hanya saat berhenti/gagal; berlaku render server (`live.html`) dan update SSE (`live.js`). Klik Restart pada stream berhenti menyalakan live dengan
   pesan "di-restart". Dua tombol (Start dan Restart) sama-sama
   menyalakan; label Restart saat berhenti membingungkan
   (`live.html`, form restart tanpa `disabled`).
5. **Jadwal sekali yang sudah terminal tetap punya tombol
   Nonaktifkan/Aktifkan — DIPERBAIKI.** Toggle disembunyikan untuk sekali terminal (selesai/dilewati/gagal/dihentikan manual, atau jam lewat tanpa run berikutnya); Hapus tetap ada. Harian dan sekali masa depan/berjalan tetap punya toggle. Regresi ronde 2 reviewer juga diperbaiki: sekali terminal yang diedit ke masa depan (`window_state` lama tidak direset `scheduler.Update`) kini dinilai dari `next_run_at`/start masa depan sebelum keadaan terminal, jadi aktif kembali punya Nonaktifkan dan nonaktif kembali punya Aktifkan; terminal murni tetap tanpa toggle. Jadwal "Selesai" dan "Dihentikan manual"
   masih menampilkan Nonaktifkan; kontrol itu tidak berguna untuk
   jadwal yang sudah lewat. Bukti: `qa-jadwal-hp.png`,
   `qa-jadwal-akhir-desktop.png`.
6. **Pesan ulangi password janggal — DIPERBAIKI.** Kini "Password yang diulangi tidak sama. Periksa lagi." (setup + ganti password). "Ulangi password tidak sama
   dengan password." (`internal/web/server.go:648`) — maksudnya
   password baru; tampil di setup dan ganti password.
7. **Error upload melebihi batas memakai byte mentah — DIPERBAIKI.** Satuan manusiawi format panel, mis. "file 1.5 MiB, batasnya 1.0 MiB". "file
   melebihi batas ukuran upload: file 1618512 byte, batasnya
   1073742 byte" — bukan satuan manusia seperti tampilan lain
   (MiB/GiB). Bukti: `qa-aset-batas-upload-desktop.png`.

### Minor lama terkonfirmasi (rujukan, bukan temuan baru)
- Badge READY juga untuk audio/gambar (progress.md Task 4).
- Snapshot nama stream basi: pesan bentrok tujuan menyebut nama
  lama "Siaran Utama" sesudah stream diganti nama saat live
  (progress.md Task 6).
- Daftar aset/playlist tanpa pagination; riwayat sudah pagination
  50/halaman (progress.md Task 4–8).

## Tidak sempat / tidak teruji di QA ini
- Tombol "Periksa ulang" probe: tidak terpicu (butuh kegagalan
  probe transien, mis. ffprobe hilang saat upload).
- Tujuan RTMP platform asli (YouTube dll): hanya listener lokal.
- Jadwal harian run sungguhan pada jamnya: pola/run berikutnya
  terverifikasi, run hariannya tidak ditunggu (perilaku harian
  dibuktikan suite scheduler).
- Resume upload putus di tengah dan file sangat besar: tidak
  diulang di QA browser ini (dibuktikan suite assets).
- CI: belum ada repo/CI (Task 12); suite lokal hijau penuh.
- Visual belum dinilai user; screenshot `qa-*.png` siap dinilai.
