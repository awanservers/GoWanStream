# GoWanStream

Panel self-hosted ringan untuk live streaming video pre-recorded 24/7 ke
RTMP (YouTube, Facebook, atau server RTMP custom). Satu binary Go +
SQLite, tanpa env wajib, port bawaan 8080. Upload media, susun playlist,
lalu live manual atau terjadwal — engine ffmpeg diawasi supervisor dengan
retry otomatis bila koneksi putus.

Tech stack: Go (server-rendered, tanpa framework JS), SQLite murni Go
(`modernc.org/sqlite`), ffmpeg/ffprobe eksternal untuk probe dan live.

## Fitur per menu

### Beranda

- Statistik: stream live, total stream, jadwal aktif, total aset,
  playlist, riwayat, kegagalan 24 jam, lama server berjalan.
- Daftar sedang live, jadwal terdekat, ringkasan aset/playlist,
  penggunaan disk (total/terpakai/bebas), riwayat terakhir.
- Akses cepat: Upload Aset, Buat Playlist, Mulai Live, Buat Jadwal.
- Lonceng notifikasi: kegagalan 24 jam terakhir, stream yang live,
  jadwal terdekat.

### Aset

- Tab Video / Audio / Images, masing-masing dengan folder sendiri
  (buat, rename, hapus, breadcrumb, drag file masuk/keluar folder).
- Upload bulk per jenis: chunked dengan resume, probe ffprobe otomatis,
  badge READY / BELUM READY + alasan, badge resolusi/ukuran/bitrate,
  penanda TERKUNCI SEDANG DIPAKAI untuk file yang sedang dipakai.
- Cari, urutkan, tampilan grid/list/detail (persisten), load-more,
  preview player, rename, download, hapus/pindah massal.
- Import dari Google Drive (file/folder) atau link langsung https:
  antrean persisten dengan status antre/jalan/selesai/gagal, unduh
  streaming ke disk, perlindungan SSRF ketat. Link harus publik
  (anyone-with-link); lihat Batas saat ini.

### Playlist (Koleksi)

Empat jenis playlist, dengan pencarian, pengurutan, dan tampilan
grid/list. Playlist/grup yang sedang dipakai live atau jadwal terkunci
dari hapus, dan isinya dibaca segar tiap live mulai.

| Jenis | Isi |
|---|---|
| Video Playlist | Urutan video untuk diputar saat live. |
| Muxing Playlist | Satu video diputar berulang + audio berurutan, digabung dalam satu koneksi RTMP. |
| Judul Playlist | Grup judul/deskripsi/tag: tambah manual, impor CSV/TXT, ekspor CSV, unduh template. |
| Thumbnail Playlist | Grup gambar dari folder, file, atau upload baru; hapus massal. |

Grup Judul/Thumbnail berputar urut untuk siaran YouTube otomatis
(lihat menu YouTube API): indeksnya persisten per grup, lanjut sesudah
restart dan berputar per slot multi-slot. Detail grup menampilkan item
berikutnya dan tombol **Ambil Berikutnya** untuk melewati satu item
secara manual.

### Live

Tiga tab — **Sesi Aktif**, **Terjadwal**, **Riwayat** — dengan statistik
Total / Sedang Live / Terjadwal / Riwayat, pencarian, filter mode,
pengurutan, dan tampilan grid/list persisten. Jadwal dan Riwayat
adalah tab di menu ini, tanpa menu sidebar sendiri; alamat lama
`/jadwal` dan `/riwayat` tetap membuka tab terkait.

- **Folder live**: kelompokkan sesi aktif, jadwal, dan riwayat ke folder
  (buat/rename/hapus; folder berisi tidak bisa dihapus, entri dipindah
  lewat "Masukkan ke Folder").
- **Mulai Live Manual**: nama opsional; sumber *Manual Video* (pilih
  beberapa video, atur urutan naik/turun/hapus) atau *Gunakan Playlist*
  (Video/Muxing, berlabel jenisnya); mode putar Loop/Urut, Loop/Acak,
  atau Tanpa Loop.
- **Platform tujuan**: preset YouTube dan Facebook (URL RTMP terisi
  otomatis) atau Custom RTMP (URL bebas, mis. Twitch/server sendiri).
  Tujuan tersimpan bisa dipakai ulang; tujuan sama tidak menumpuk dobel.
- **Kartu sesi aktif**: timer jalan, badge platform/mode, sumber, jam
  mulai/stop, tombol Ubah Stop, dan STOP dengan modal konfirmasi.
  Sesi YouTube API ber-badge **YouTube API · nama channel** plus tautan
  video siarannya.

### Jadwal (tab Terjadwal)

- **Jadwalkan Live** memakai playlist (Video/Muxing), mode Loop atau
  Tanpa Loop, platform + stream key seperti live manual.
- **Tipe hari**: Setiap Hari, Sekali Jalan, atau Hari Tertentu
  (pilih Senin–Minggu). Jam mengikuti zona waktu aplikasi, berlabel
  WIB/WITA/WIT sesuai zona yang dipilih.
- **Durasi**: chip 1/2/3/6/12/24 jam atau Custom dalam menit, lengkap
  dengan estimasi jam berhenti.
- **Multi-slot**: buat beberapa slot sekaligus dengan jumlah dan jeda
  antar-slot; slot berurutan dan tidak tumpang tindih untuk tujuan yang
  sama. Bila sebagian slot gagal dibuat, yang gagal dilaporkan apa
  adanya — slot yang berhasil tetap tersimpan.
- **Siaran YouTube otomatis** (modal Live Manual, Jadwalkan, dan Edit
  Jadwal, hanya platform YouTube): centang untuk membuat siaran lewat
  YouTube API — channel tertaut, judul manual atau grup Judul,
  deskripsi, kategori, privasi (Publik/Unlisted/Pribadi), tag,
  thumbnail file gambar atau grup Thumbnail, pengungkapan AI/konten
  alterasi realistis, made for kids, dan iklan live berkala. Stream
  key dibuat YouTube tiap run dan tidak pernah tampil; tanpa centang,
  perilaku stream key manual seperti sebelumnya persis.
- Kartu jadwal: Jeda/Lanjutkan (badge DIJEDA; jeda juga menghentikan
  run yang sedang live dan jadwal tidak jalan sampai dilanjutkan),
  Edit, Duplikat, hapus. Jadwal yang tumpang tindih pada tujuan yang
  sama ditolak saat buat/edit/dilanjutkan, dengan pesan menyebut jadwal
  lawannya; tujuan berbeda boleh jam yang sama.

### Riwayat (tab Riwayat)

- Catatan tiap run: nama stream, platform, mode, sumber, jam mulai/
  berhenti, durasi, dan hasil (selesai, gagal, atau jadwal dilewati).
  Stream yang sudah dihapus tetap tercatat namanya. Run YouTube API
  menyimpan video ID + nama channel dan menampilkan tautan videonya.
- **Reaktivasi**: hidupkan lagi sesi dari riwayat — wajib lewat modal
  konfirmasi, server menolak tanpa konfirmasi.
- **Jadwal Ulang**: buat jadwal baru dari entri riwayat dengan tujuan
  yang sama; entri riwayat juga bisa dihapus.

### YouTube API

- Simpan kredensial OAuth client Google milikmu sendiri: upload JSON
  `client_secret` tipe **Web application** atau input manual client
  ID/secret. Secret terenkripsi AES-256-GCM dan hanya tampil `••••`.
- Redirect URI persis origin panel (`<origin>/youtube-api/callback`)
  ditampilkan untuk didaftarkan ke Authorized redirect URIs client di
  Google Cloud Console; YouTube Data API v3 harus diaktifkan di
  proyek itu.
- **Tautkan Channel** lewat OAuth Google (state anti-CSRF, refresh
  token terenkripsi). Daftar channel menampilkan nama, avatar, ID, dan
  status jujur (Terhubung / Kedaluwarsa-dicabut / Terputus) dengan
  tombol Cek tautan dan Putuskan.
- Saat run API mulai, panel membuat `liveBroadcast` + `liveStream`,
  mengikatnya, mengupload thumbnail, lalu ffmpeg jalan ke ingestion
  YouTube; broadcast dibuat live sesudah media diterima dan ditutup
  (complete) saat stop/selesai/gagal. Gagal API sebelum ffmpeg (kuota
  habis, token kedaluwarsa, channel belum eligible) tercatat sebagai
  run gagal dengan pesan jelas, tanpa retry membabi buta.

### Halaman publik

- `/about`, `/privacy`, dan `/terms` terbuka tanpa login untuk
  Branding Google Auth Platform saat Publish Production. Isi
  Branding dengan domain panelmu sendiri, contoh:
  - Application home page: `https://panel.contoh.id/about`
  - Privacy policy URL: `https://panel.contoh.id/privacy`
  - Terms of service URL: `https://panel.contoh.id/terms`
  - Authorized redirect URI: `https://panel.contoh.id/youtube-api/callback`
- Ganti `panel.contoh.id` dengan domain panelmu. Halaman publik
  memakai tautan relatif, jadi tidak perlu diubah saat domain
  berganti. Kontak pengelola di ketiga halaman masih placeholder;
  isi dengan alamat kontakmu sebelum Publish.

### Pengaturan

- Zona waktu aplikasi (nama zona IANA, mis. `Asia/Jakarta`) — dipakai
  tampilan jam dan jadwal.
- Batas upload per file (bawaan 10 GiB).
- Ganti password admin; versi aplikasi ditampilkan di halaman ini.

## Cara jalan

### Docker (disarankan, Linux amd64)

```bash
curl -fsSL https://raw.githubusercontent.com/<owner>/GoWanStream/main/install.sh | sh
```

Installer memasang Docker bila belum ada, membuat folder
`~/gowanstream` (ganti dengan `GOWANSTREAM_DIR=...`), menulis `.env`
dengan secret acak, lalu menjalankan image
`ghcr.io/<owner>/gowanstream:latest` (linux/amd64, ffmpeg sudah di
dalam). Idempotent: jalankan lagi untuk update — folder data dan `.env`
tidak diubah.

Manual tanpa installer: ambil `compose.yml` dari repo ini, lalu
`docker compose up -d` (update: `docker compose pull && docker compose up -d`).

Lalu buka <http://127.0.0.1:8080> dan **selesaikan setup admin pertama
segera**, sebelum membuka akses ke LAN/internet.

### Binary (linux/amd64 saja)

Unduh binary `gowanstream-<versi>-linux-amd64` dari halaman Releases
repo ini (cek `SHA256SUMS.txt`), pastikan `ffmpeg` dan `ffprobe` ada di
PATH, lalu jalankan:

```bash
chmod +x gowanstream-<versi>-linux-amd64
./gowanstream-<versi>-linux-amd64
```

Data tersimpan di `./data` di samping binary (atau `GOWAN_DATA`).

## Konfigurasi

Tidak ada env yang wajib. Semua opsional:

| Env | Bawaan | Keterangan |
|---|---|---|
| `GOWAN_ADDR` | `:8080` | Alamat dengar HTTP (`host:port`). Di Docker selalu `:8080` di dalam container. |
| `GOWAN_DATA` | `./data` | Folder data (database SQLite + media). Di Docker: `/data`, terpasang ke `./data` di host. |
| `GOWAN_SECRET` | kosong | Kunci enkripsi stream key. Kosong = file kunci acak dibuat di folder data. Bila diisi minimal 16 karakter dan **jangan diganti/dihapus** sesudah jalan pertama, atau stream key lama tidak terbaca. Backup bersama folder data. |
| `TZ` | `Asia/Jakarta` | Benih awal zona waktu saat database pertama dibuat. Sesudah itu pengaturan zona di panel yang menang; mengganti `TZ` tidak mengubahnya. |

Khusus Docker Compose (diatur di `.env`, bukan `compose.yml`):

| Env | Bawaan | Keterangan |
|---|---|---|
| `BIND` | `127.0.0.1` | Alamat host yang diikat. `0.0.0.0` membuka ke LAN/internet — selesaikan setup admin dulu dan pakai reverse proxy HTTPS. |
| `PORT` | `8080` | Port host panel; ganti bila bentrok, mis. `PORT=18080`. |

Zona waktu dan batas upload diatur di menu Pengaturan (bukan env).

## Keamanan

- Kunjungan pertama membuka `/setup` untuk membuat akun admin —
  selesaikan segera sebelum panel bisa diakses orang lain.
- Password di-hash argon2id; sesi server-side, semua form POST dilindungi
  token CSRF.
- Stream key terenkripsi AES-256-GCM di database dan hanya tampil
  masked (`••••` + 4 karakter terakhir). Client secret Google dan
  refresh token channel terenkripsi dengan mekanisme kunci yang sama;
  stream key dari YouTube API hanya hidup di memori run, tidak tampil
  dan tidak masuk log/riwayat.
- Jangan expose panel polos ke internet: ikat ke localhost atau taruh di
  belakang reverse proxy HTTPS.

## Batas saat ini

- **Iklan berkala hanya channel YouTube Partner Program (YPP)** dan
  intervalnya dibatasi API ke kelipatan 6 menit (6–60 menit). Channel
  non-YPP yang mengaktifkan iklan ditolak YouTube dan run-nya gagal
  tercatat sebelum live. Monetisasi lain (preroll/postroll, Content
  ID) tidak diatur panel — itu wilayah YouTube Studio.
- **Pengungkapan AI** dikirim ke YouTube (`containsSyntheticMedia`)
  tetapi statusnya tidak bisa dibaca balik dari API, jadi panel tidak
  menampilkan status AI siaran yang sudah jalan.
- **Kuota YouTube Data API** proyek bawaan 10.000 unit/hari (reset
  tengah malam Pacific Time). Satu run API kira-kira 5 unit, +50 bila
  tag/pengungkapan AI diatur, +50 bila thumbnail diupload. Kuota habis
  = run gagal tercatat sampai reset/kuota dinaikkan di Google Cloud.
- Channel harus sudah eligible live streaming di YouTube; API menolak
  channel yang belum, dengan pesan apa adanya di riwayat.
- Server crash/restart di tengah live API: panel mencoba menutup
  broadcast run basi saat boot (best-effort, known issue); bila
  gagal (mis. token dicabut atau Google tidak terjangkau), broadcast
  bisa masih live di YouTube dan perlu ditutup manual di YouTube
  Studio.
- Stream key yang sedang live terlihat di daftar proses server
  (`ps`) sebagai argumen ffmpeg (known issue): siapa pun yang bisa
  menjalankan `ps` di host yang sama bisa membacanya. Panel sendiri
  tidak pernah menampilkan/mencatat key utuh, tapi jangan beri akses
  shell host ke orang yang tidak dipercaya memegang stream key.
- Import Drive/link hanya untuk link publik (anyone-with-link atau link
  https langsung tanpa login); folder Drive dibatasi 100 file dan
  kedalaman subfolder 3, dan tunduk pada kuota unduh Drive.
- Rilis binary dan image Docker hanya linux/amd64.
- Anti-tumpang-tindih jadwal dihitung per tujuan tersimpan; dua tujuan
  dobel dengan URL+key sama tidak tertangkap saat buat jadwal (saat
  jalan tetap satu tujuan satu live, jadwal lain dilewati dan tercatat
  di Riwayat).

## Rilis (pengembang)

Satu workflow (`.github/workflows/ci.yml`) untuk CI dan rilis.
Push `main` menjalankan tes, scan Trivy, dan build binary+image
sekali. Untuk merilis: ubah `Version` di `cmd/gowanstream/main.go`
ke `X.Y.Z` (tanpa `-dev`), tambah bagian `## vX.Y.Z` di
`CHANGELOG.md`, lalu push `main` sekali — run yang sama membuat
tag `vX.Y.Z`, GitHub Release, dan image `:<versi>` + `latest`.
Push biasa tanpa bump versi hanya CI + image `sha-<commit>`.
Sesudah rilis, kembalikan `Version` ke `X.Y.(Z+1)-dev` pada commit
kerja berikutnya.

## Docs

- Perubahan per versi: `CHANGELOG.md`
- Desain: `docs/2026-12-20-gowanstream-design.md`
- Rencana: `docs/2026-12-20-gowanstream-plan.md`

## License

MIT — lihat `LICENSE`.
