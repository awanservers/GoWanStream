# Changelog

Semua perubahan penting GoWanStream dicatat di sini. Bagian per versi
(`## vX.Y.Z`) dipakai workflow rilis sebagai GitHub Release notes.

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
