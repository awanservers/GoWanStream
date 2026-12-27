# Desain YouTube API + rotasi judul/thumbnail (fase streaming tahap 2)

Diverifikasi ke dokumentasi resmi Google/YouTube pada 2026-12-27
sebelum coding. Semua URL di bawah halaman resmi
developers.google.com yang dibaca saat verifikasi.

## Sumber resmi

- Otorisasi + scope + refresh token:
  https://developers.google.com/youtube/data/guides/authentication
- Siklus broadcast (insert stream/broadcast, bind, testing, live,
  complete, cuepoint):
  https://developers.google.com/youtube/data/live/life-of-a-broadcast
- Gambaran Live Streaming API + cuepoint:
  https://developers.google.com/youtube/data/live/getting-started
- Resource liveBroadcast (field snippet/status/contentDetails/
  monetizationDetails):
  https://developers.google.com/youtube/data/reference/rest/v3/liveBroadcasts
- liveBroadcasts.update (monetizationDetails hanya YPP):
  https://developers.google.com/youtube/data/live/reference/rest/v3/liveBroadcasts/update
- Resource liveStream (ingestionInfo, resolution/frameRate variable,
  isReusable):
  https://developers.google.com/youtube/data/live/reference/rest/v3/liveStreams
- Resource videos (tags, categoryId, selfDeclaredMadeForKids,
  containsSyntheticMedia):
  https://developers.google.com/youtube/data/reference/rest/v3/videos
- thumbnails.set (upload biner ke /upload, JPEG/PNG, maks 50 MiB):
  https://developers.google.com/youtube/data/reference/rest/v3/thumbnails/set
- channels.list mine=true + scope:
  https://developers.google.com/youtube/data/reference/rest/v3/channels/list
- videoCategories (list, assignable):
  https://developers.google.com/youtube/data/reference/rest/v3/videoCategories
- Kuota per metode:
  https://developers.google.com/youtube/data/determine_quota_cost

## Keputusan

### OAuth

- Alur web server (authorization code): redirect ke
  `https://accounts.google.com/o/oauth2/v2/auth` dengan
  `response_type=code`, `access_type=offline` (refresh token),
  `prompt=consent select_account` (refresh token diterbitkan lagi
  tiap tautan ulang + user bisa pilih akun/channel), `state` acak
  sekali pakai yang tersimpan ter-hash di DB dan terikat user sesi
  (anti-CSRF callback).
- Scope: `youtube.force-ssl` (liveBroadcasts/liveStreams/videos.update/
  thumbnails.set) + `youtube.readonly` (channels.list mine dengan
  snippet nama/avatar). Itu scope tersempit yang menutup semua metode
  yang dipakai; `youtube` penuh tidak diminta.
- Tukar code + refresh di `https://oauth2.googleapis.com/token`;
  putuskan tautan memanggil `https://oauth2.googleapis.com/revoke`
  best-effort lalu menghapus refresh token tersimpan.
- Client secret dan refresh token terenkripsi AES-256-GCM dengan
  mekanisme kunci existing (GOWAN_SECRET/file kunci), AAD berbeda per
  jenis secret. Tampilan hanya `••••`.
- Redirect URI persis `<origin panel>/youtube-api/callback`, origin
  dari request (skema TLS/X-Forwarded-Proto + Host). User mendaftarkan
  URI itu apa adanya sebagai Authorized redirect URI client Web
  application di Google Cloud. JSON client_secret tipe `installed`
  ditolak jelas (harus Web application).
- Refresh gagal `invalid_grant` = token kedaluwarsa atau dicabut;
  API tidak membedakan keduanya, jadi status channel ditulis jujur
  "kedaluwarsa/dicabut — tautkan ulang", bukan ditebak salah satu.

### Lifecycle broadcast

Urutan per run API (sebelum ffmpeg jalan, kecuali transition live):

1. `liveBroadcasts.insert` part=snippet,status,contentDetails:
   snippet.title (1–100), description (maks 5000), categoryId,
   scheduledStartTime=sekarang; status.privacyStatus
   (public/unlisted/private) + selfDeclaredMadeForKids bila diatur
   (hanya bisa diset saat insert, tidak bisa diubah update);
   contentDetails.monitorStream.enableMonitorStream=false,
   enableAutoStart=false, enableAutoStop=false, recordFromStart=true,
   enableDvr=true.
2. `videos.update` hanya bila perlu: tag (part=snippet, wajib
   title+categoryId ikut dikirim) dan/atau pengungkapan AI
   (part=status, status.containsSyntheticMedia + privacyStatus +
   embeddable/publicStatsViewable=true supaya tidak ter-reset false
   karena omitted). Broadcast dan video berbagi ID yang sama.
3. Iklan berkala bila diaktifkan: `liveBroadcasts.update`
   part=monetizationDetails (lihat bawah).
4. `thumbnails.set` bila thumbnail dipilih (lihat bawah).
5. `liveStreams.insert` part=snippet,cdn,contentDetails:
   snippet.title nama sesi, cdn.ingestionType=rtmp,
   cdn.resolution=variable, cdn.frameRate=variable,
   contentDetails.isReusable=false (satu stream untuk satu broadcast,
   stream key baru tiap run, tidak ada key persisten yang bisa bocor).
6. `liveBroadcasts.bind` id=broadcast, streamId=stream.
7. ffmpeg jalan ke `cdn.ingestionInfo.rtmpsIngestionAddress`
   (fallback ingestionAddress) + `/` + `streamName`. Stream key API
   hanya di memori run, tidak tampil, tidak masuk log/riwayat/error.
8. Sesudah frame pertama mengalir: poll `liveStreams.list`
   part=status sampai `status.streamStatus=active`, lalu
   `liveBroadcasts.transition` broadcastStatus=live. Fase testing
   tidak dipakai: monitor stream mati, dan dokumentasi resource
   menyatakan broadcast tanpa monitor stream bisa langsung ke live;
   testing hanya untuk pratinjau monitor stream. Retry ffmpeg dalam
   run yang sama memakai broadcast+key yang sama (tidak buat baru).
9. Stop/selesai/gagal final: `liveBroadcasts.transition`
   broadcastStatus=complete. Kegagalan persiapan sebelum ffmpeg
   (langkah 1–6) membersihkan broadcast yang terlanjur dibuat dengan
   `liveBroadcasts.delete`, run tercatat gagal, tanpa retry membabi
   buta. Transition live yang gagal = run gagal (ffmpeg dihentikan,
   broadcast di-complete), bukan live bisu tanpa penonton.

### Iklan live berkala — DIDUKUNG API, dengan syarat YPP

- `monetizationDetails` di liveBroadcast: adsMonetizationStatus
  on/off + cuepointSchedule.enabled +
  creatorCuepointConfig{scheduleStrategy: concurrent|nonConcurrent,
  repeatIntervalSecs: 360–3600, dibulatkan ke bawah kelipatan 360}.
  Jadi interval yang sah 6, 12, 18, …, 60 menit; UI hanya menawarkan
  pilihan itu, bukan menit bebas yang diam-diam diubah Google.
- Hanya channel YouTube Partner Program yang eligible; channel
  non-YPP ditolak API (403 monetizationDetailsModificationNotAllowed
  / videoNotEligibleForAdsMonetization). Karena user mengaktifkan
  iklan secara eksplisit, penolakan itu menggagalkan run sebelum
  ffmpeg dengan pesan jujur, bukan diam-diam live tanpa iklan.
- Strategi yang dipakai `concurrent` (cuepoint serentak semua
  penonton), sesuai makna "sisipkan tiap N menit".

### Pengungkapan AI — DIDUKUNG API

- `status.containsSyntheticMedia` di videos.update menyatakan konten
  Altered/Synthetic realistis. UI radio tiga pilihan: tidak diatur
  (field tidak dikirim), ya (true), tidak (false). Field ini tidak
  dikembalikan videos.list, jadi panel tidak mengklaim bisa membaca
  balik statusnya dari YouTube.
- madeForKids: `status.selfDeclaredMadeForKids` diset saat
  liveBroadcasts.insert; radio tidak diatur/ya/tidak. madeForKids
  hasil penetapan YouTube read-only, tidak ditulis panel.

### Thumbnail

- `thumbnails.set` POST biner ke
  `https://youtube.googleapis.com/upload/youtube/v3/thumbnails/set?videoId=…`,
  MIME JPEG/PNG (atau octet-stream), maks 50 MiB. Aset gambar
  WEBP/GIF dikonversi ffmpeg ke JPEG sementara sebelum upload;
  kegagalan upload menggagalkan run sebelum ffmpeg (thumbnail yang
  user pilih tidak diam-diam hilang).

### Kategori

- `snippet.categoryId` dari daftar kategori assignable
  videoCategories.list (1 Film & Animation, 2 Autos & Vehicles,
  10 Music, 15 Pets & Animals, 17 Sports, 19 Travel & Events,
  20 Gaming, 22 People & Blogs, 23 Comedy, 24 Entertainment,
  25 News & Politics, 26 Howto & Style, 27 Education,
  28 Science & Technology, 29 Nonprofits & Activism). Daftar statis
  di kode (ID stabil, hemat kuota; tidak memanggil videoCategories
  tiap halaman dibuka). Default 24 Entertainment, sama dengan
  default API bila categoryId diabaikan.

### Kuota (unit per panggilan, bucket umum 10.000/hari, reset
tengah malam Pacific Time)

- liveBroadcasts insert/bind/transition/update/delete: 1
- liveStreams insert/list: 1
- channels.list: 1, videoCategories.list: 1
- videos.update: 50, thumbnails.set: 50
- Satu run API lengkap kira-kira 5–110 unit tergantung tag/AI/
  thumbnail. Error kuota (quotaExceeded/dailyLimitExceeded)
  ditampilkan apa adanya sebagai kuota habis + jam reset, run gagal
  tercatat, tidak di-retry otomatis sampai besok.

### Rotasi judul/thumbnail

- Indeks berikutnya persisten per grup (playlists.rotation_next_index),
  diklaim atomik saat run API disiapkan, jadi multi-slot dan restart
  server melanjutkan urutan, bukan mulai dari item pertama lagi.
  Klaim dilepas lagi bila persiapan API gagal sebelum broadcast jadi,
  supaya item tidak terbakar oleh kegagalan kuota.
- Judul grup membawa deskripsi+tag itemnya (kosong = pakai isian
  manual modal). Thumbnail grup = aset gambar itemnya.
- Tombol "Ambil Berikutnya" di detail grup memajukan indeks manual
  (melewati item berikutnya) dan menampilkan item yang akan dipakai
  run selanjutnya.

### Yang tidak didukung / jujur di UI+README

- Monetisasi selain iklan midroll otomatis (preroll/postroll,
  Content ID claim) tidak diatur panel; itu wilayah YouTube Studio/
  Content ID API partner.
- Status pengungkapan AI tidak bisa dibaca balik dari API.
- Server crash/restart di tengah live: broadcast bisa masih live di
  YouTube; panel mencoba menutup broadcast run basi saat boot
  (best-effort), sisanya ditutup manual di YouTube Studio.
- Channel harus sudah eligible live streaming; API menolak
  insufficientPermissions bila belum, pesan itu ditampilkan apa adanya.
