# Changelog

Semua perubahan penting GoWanStream dicatat di sini. Bagian per versi
(`## vX.Y.Z`) dipakai workflow rilis sebagai GitHub Release notes.

## v0.3.0

- File Media mengikuti StreamHib: tab Video/Audio/Images dengan aksen
  warna per jenis, pencarian, pengurutan, tampilan grid/list/detail
  yang persisten, dan toolbar GDRIVE/Folder Baru/UPLOAD.
- Folder kartu dengan breadcrumb, drag file masuk/keluar folder,
  load-more tanpa batas, kartu file badge resolusi/ukuran/bitrate +
  READY/BELUM READY + TERKUNCI SEDANG DIPAKAI, aksi massal
  hapus/pindah, preview player, rename, dan download.
- Upload modal bulk per jenis (chunked resume tetap) dan import
  Google Drive/link langsung: file/folder rekursif terbatas, status
  antre/jalan/selesai/gagal yang persisten, streaming ke disk, dan
  perlindungan SSRF ketat.

## v0.2.0

- Koleksi di dalam Aset mengikuti StreamHib: empat jenis playlist
  (Video, Muxing, Judul, Thumbnail) dengan pill tab, pencarian,
  pengurutan, dan tampilan grid/list.
- Muxing Playlist: modal dua kolom Pilih Video/Pilih Audio dan engine
  live satu koneksi RTMP, video diputar berulang dan audio berurutan
  (campuran codec audio terbukti bersih).
- Judul Playlist: grup judul/deskripsi/tag, tambah manual, impor
  CSV/TXT, ekspor CSV, unduh template. Thumbnail Playlist: grup
  gambar dari folder/file/upload baru dengan hapus massal.
- Live/Jadwal memilih playlist berlabel (Video)/(Muxing); mode putar
  Loop/Urut, Loop/Acak, Tanpa Loop pindah ke stream, jadwal bisa
  menimpa mode dan memilih grup judul/thumbnail. Playlist/grup yang
  dipakai terkunci dari hapus, dan isi dibaca segar tiap start.

## v0.1.1

- UI dirombak mengikuti StreamHib: topbar + sidebar bisa dikecilkan,
  warna aksen per menu, kartu flat, tab segmented/underline/pill,
  badge dan modal gaya StreamHib, login/setup gradasi biru-ungu.
  Fungsi tidak berubah.
- Beranda: tile Status Stream, Akses Cepat, Penggunaan Disk dengan
  total/terpakai/bebas.

## v0.1.0

Rilis pertama.

- Panel self-hosted satu binary Go + SQLite: setup admin, login,
  sesi server-side, CSRF.
- Aset: upload drag-drop chunked dengan resume, probe ffprobe,
  badge READY/BELUM READY + alasan, thumbnail, folder per jenis.
- Playlist, tujuan RTMP (stream key terenkripsi), engine live
  supervisor ffmpeg per stream, jadwal harian/sekali, riwayat run,
  pengaturan (zona waktu, batas upload, ganti password).
- Docker multi-arch (amd64/arm64) di GHCR + `compose.yml` +
  `install.sh` idempotent; binary rilis linux amd64/arm64 dan
  windows amd64.
