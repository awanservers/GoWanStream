# GoWanStream

Panel self-hosted ringan untuk live streaming video pre-recorded 24/7 ke
RTMP (YouTube/Facebook/Twitch/custom). Satu binary Go + SQLite, tanpa
env wajib, port 8080.

## Fitur

- Setup admin + login (sesi server-side, CSRF)
- Aset video/audio/gambar: upload chunked resume, probe ffprobe,
  badge READY/BELUM READY + alasan, folder per jenis
- Playlist urut/acak/loop; tujuan RTMP, stream key terenkripsi
- Live start/stop/restart, retry otomatis, status + log real-time
- Jadwal sekali/harian pola hari, zona waktu aplikasi, riwayat run
- Beranda papan kendali + lonceng notifikasi kegagalan

## Tech stack

Go (server-rendered, tanpa framework JS), SQLite murni Go
(`modernc.org/sqlite`), ffmpeg/ffprobe eksternal untuk probe dan live.

## Jalan

Docker (disarankan, Linux):

```bash
curl -fsSL https://raw.githubusercontent.com/awanservers/GoWanStream/main/install.sh | sh
```

Lalu buka <http://127.0.0.1:8080>, selesaikan setup admin pertama
sebelum membuka akses ke LAN/internet. Image:
`ghcr.io/awanservers/gowanstream:latest` (amd64/arm64, ffmpeg di
dalam). Installer idempotent: jalankan lagi untuk update, data dan
`.env` tidak diubah.

Tanpa Docker: unduh binary dari
[Releases](https://github.com/awanservers/GoWanStream/releases)
(linux amd64/arm64, windows amd64), pastikan `ffmpeg` + `ffprobe` ada
di PATH, lalu jalankan binary-nya (data di `./data`).

Env opsional: `GOWAN_ADDR` (`:8080`), `GOWAN_DATA` (`./data`),
`GOWAN_SECRET` (kosong = kunci acak dibuat di folder data; jangan
diganti sesudah jalan pertama), `TZ` (benih zona awal, default
`Asia/Jakarta`).

## Docs

- Desain: `docs/2026-12-20-gowanstream-design.md`
- Rencana: `docs/2026-12-20-gowanstream-plan.md`
- QA v0.1: `docs/qa-v0.1.md`
- Perubahan: `CHANGELOG.md`

## License

MIT — lihat `LICENSE`.
