# Audit Visual Semua Menu (2026-12-27)

Perintah user: audit semua menu, pastikan tampilan rapi, ber-tab, dan
tidak memanjang ke bawah.

## Metode

Server lokal dengan data contoh padat: 340 aset (140 video/100
audio/100 gambar, folder terisi 65-75 file), 105 koleksi (30 video,
25 muxing, 25 judul, 25 thumbnail; detail judul 85 item, detail
thumbnail 85 item), 130 sesi (70 manual, 60 terjadwal), 60 jadwal,
130 riwayat, 8 folder live, 12 tujuan, 8 channel YouTube tertaut,
pengaturan terisi. Screenshot + ukur `document.scrollHeight` dan
overflow horizontal di desktop 1440x900 dan HP 390x844 untuk tiap
menu, tab, folder, detail, dan modal besar. Screenshot:
`docs/screenshots/audit-sebelum-*.png` dan
`docs/screenshots/audit-sesudah-*.png` (viewport, bukan full-page).

## Tinggi halaman sebelum (px, desktop / HP)

| Menu | Desktop | HP | Overflow X HP |
|---|---:|---:|---:|
| Beranda | 2685 | 3851 | 0 |
| Aset Video | 3906 | 7137 | 0 |
| Aset Video (dalam folder) | 7404 | 15125 | 27 |
| Aset Audio | 2426 | 4290 | 0 |
| Aset Audio (dalam folder) | 6607 | 12038 | 27 |
| Aset Gambar | 2528 | 4580 | 27 |
| Koleksi Video | 4096 | 11580 | 0 |
| Koleksi Muxing | 3734 | 9770 | 0 |
| Koleksi Judul | 3734 | 9770 | 0 |
| Koleksi Thumbnail | 3734 | 9770 | 0 |
| Koleksi detail Judul (85) | 9967 | 19215 | 0 |
| Koleksi detail Thumbnail (85) | 6337 | 9923 | 0 |
| Live Sesi Aktif | 13269 | 27919 | 0 |
| Live (folder) | 2438 | 4437 | 0 |
| Live Terjadwal / Jadwal | 21248 | 44347 | 0 |
| Live Riwayat | 6647 | 16968 | 0 |
| YouTube API | 1857 | 3250 | 0 |
| Pengaturan | 1470 | 1763 | 0 |
| Login | 900 | 844 | 0 |
| Setup | 900 | 844 | 0 |

Tinggi modal (scrollHeight dialog, desktop / HP): Live Manual
1503/1832, Jadwalkan 1646/2256, Edit Jadwal 1532/2192, Upload
494/522, Import 557/661, Muxing 987/1700, Video Playlist 988/997.

## Temuan sebelum

- Beranda: 7 kartu bagian bertumpuk (status, sedang live, akses
  cepat, jadwal, aset, disk, riwayat, server); daftar sedang live
  tanpa batas.
- Aset: sudah ber-tab 3 jenis + load-more chunk 60. Badge
  "TERKUNCI SEDANG DIPAKAI" meluber 27px di HP (overflow X).
  Tab jenis di HP membungkus ke baris kedua. Folder banyak
  memanjang grid ke bawah. Search belum auto-apply.
- Koleksi: sudah ber-tab 4 jenis, tapi daftar koleksi dan detail
  judul/thumbnail tanpa pagination (85 item = 19 ribu px di HP).
  Tombol "Terapkan"/"Cari" pada filter (search belum auto-apply).
- Live: sudah ber-tab 3, tapi Sesi Aktif dan Terjadwal tanpa
  pagination; Riwayat 50/halaman masih sangat panjang di HP.
  Bagian Tujuan tersimpan bertumpuk di bawah daftar sesi.
  Kartu folder banyak memanjang. Tombol "Cari" pada filter.
- YouTube API: kredensial + channel bertumpuk satu halaman.
- Pengaturan: pill Aplikasi/Password hanya anchor, kedua bagian
  tetap bertumpuk.
- Modal Live Manual/Jadwalkan/Edit Jadwal/Jadwal Ulang: semua
  bagian (sumber, tujuan, YouTube API, jadwal) bertumpuk satu
  gulungan panjang. Modal Muxing: picker video+audio bertumpuk
  di HP.
- Login/Setup: rapi, satu layar, tidak diubah.

## Perbaikan per menu

Tab tampilan generik di `shell.js` (`data-tab-root`/`data-tab-btn`/
`data-tab-panel`): semua panel tetap di DOM sehingga form/route/POST
lama utuh, panel nonaktif disembunyikan, tab halaman menyinkronkan
`?tab=`, dan field wajib tidak valid di panel tersembunyi membuka
panelnya dulu saat submit (tidak macet diam-diam). Filter pencarian
auto-apply (debounce 600 ms, `data-auto-search`), tombol
Cari/Terapkan dihapus. Daftar panjang ber-pagination 24/halaman
(`halaman=`), halaman kelewat jatuh ke halaman terakhir.

- Beranda: tab Ringkasan / Jadwal / Aset & Disk / Riwayat & Server.
  Daftar sedang live dibatasi 8 + tautan "Lihat semua di Live".
- Aset File Media: tab 3 jenis + load-more chunk 60 dipertahankan.
  Badge terkunci tidak lagi meluber di HP (overflow 27 -> 0), tab
  jenis satu baris geser horizontal, kartu folder satu baris geser
  horizontal, search auto-apply.
- Koleksi: tab 4 jenis dipertahankan, daftar koleksi dan detail
  judul/thumbnail ber-pagination 24, search auto-apply.
- Live/Jadwal/Riwayat: tab 3 dipertahankan, Sesi Aktif dan
  Terjadwal ber-pagination 24, Riwayat 50 -> 24 per halaman,
  sub-tab Sesi / Tujuan Tersimpan di tab Aktif, kartu folder satu
  baris geser horizontal, search auto-apply.
- YouTube API: tab Kredensial / Channel Tertaut (jumlah channel di
  tab), aksi channel kembali ke tab Channel.
- Pengaturan: pill Aplikasi/Password jadi tab nyata (submit per
  tab), galat password membuka tab Password, `?ok=` lama tetap.
- Modal Live Manual: tab Sumber / Tujuan / YouTube API.
  Jadwalkan + Edit Jadwal: tab Sumber / Tujuan / YouTube API /
  Jadwal. Jadwal Ulang: tab Mode / Jadwal. Muxing: tab Video /
  Audio. Submit tetap di kaki modal (tab akhir tidak wajib dibuka).
- Modal Upload/Import/Video Playlist: sudah terbatas (picker list
  maks 320px), tidak diubah. Login/Setup tidak diubah.

## Tinggi halaman sesudah (px, desktop / HP, sebelum -> sesudah)

| Menu | Desktop | HP | Overflow X HP |
|---|---:|---:|---:|
| Beranda | 2685 -> 1175 | 3851 -> 1838 | 0 |
| Aset Video | 3906 -> 3732 | 7137 -> 6809 | 0 |
| Aset Video (folder) | 7404 -> 3713 | 15125 -> 7300 | 0 |
| Aset Audio | 2426 -> 2342 | 4290 -> 4048 | 0 |
| Aset Audio (folder) | 6607 -> 3394 | 12038 -> 6039 | 0 |
| Aset Gambar | 2528 -> 2444 | 4580 -> 4338 | 0 |
| Koleksi Video | 4096 -> 2015 | 11580 -> 5154 | 0 |
| Koleksi Muxing | 3734 -> 2015 | 9770 -> 5154 | 0 |
| Koleksi Judul | 3734 -> 2015 | 9770 -> 5154 | 0 |
| Koleksi Thumbnail | 3734 -> 2015 | 9770 -> 5154 | 0 |
| Detail Judul | 9967 -> 2173 | 19215 -> 3811 | 0 |
| Detail Thumbnail | 6337 -> 1690 | 9923 -> 2543 | 0 |
| Live Sesi Aktif | 13269 -> 2767 | 27919 -> 5372 | 0 |
| Live (folder) | 2438 -> 1022 | 4437 -> 1497 | 0 |
| Live Terjadwal / Jadwal | 21248 -> 4903 | 44347 -> 8423 | 0 |
| Live Riwayat | 6647 -> 2234 | 16968 -> 4931 | 0 |
| YouTube API | 1857 -> 1146 | 3250 -> 1780 | 0 |
| Pengaturan | 1470 -> 972 | 1763 -> 1241 | 0 |
| Login | 900 -> 900 | 844 -> 844 | 0 |
| Setup | 900 -> 900 | 844 -> 844 | 0 |

Tinggi modal sesudah (sebelum -> sesudah, desktop / HP): Live
Manual 1503->1109 / 1832->1377, Jadwalkan 1646->624 / 2256->752,
Edit Jadwal 1532->634 / 2192->893, Upload 494 / 522, Import 557 /
661, Muxing 987->1031 / 1700->1099 (desktop naik sedikit karena
picker tidak lagi dua kolom, HP turun banyak), Video Playlist
988 / 997.

Catatan jujur: halaman daftar 12 kartu di HP tetap beberapa ribu
px karena kartu sesi/koleksi tinggi di satu kolom; yang diperbaiki
adalah batasnya (pagination), bukan tinggi kartunya. Aset chunk
load-more 24 (root aset tidak berubah: file di luar folder pada
data contoh di bawah 24).

Verifikasi: click-through tab Beranda/Pengaturan/YouTube/modal
Jadwalkan (termasuk submit tidak valid membuka tab Sumber),
auto-search Live, pager Koleksi, tanpa console error. Tes regresi
`TestAuditVisualTabDanPagination`.

## Fixer reviewer (sesudah audit pertama)

Reviewer menemukan sisa: tab YouTube API modal kosong saat
platform Facebook/Custom, daftar HP masih memanjang (24/halaman,
chunk aset 60, thumb kosong terjadwal kotak 16:9), Tujuan
Tersimpan + Channel Tertaut tanpa pagination, auto-search
membuang fokus. Perbaikan:

- Tab YouTube API modal (Manual/Jadwalkan/Edit Jadwal) ikut
  sembunyi+nonaktif saat section-nya disembunyikan; bila tab itu
  sedang aktif, pindah ke tab Tujuan. Akar masalah sekalian:
  `option[data-platform]` tujuan tersimpan membayangi
  `select[data-platform]` di querySelector, jadi platform terbaca
  ID tujuan dan section YouTube API selalu sembunyi bila ada
  tujuan tersimpan; selector diperbaiki ke `select[...]`.
- Pagination Koleksi+Live 24 -> 12/halaman, chunk Aset 60 -> 24
  (load-more tetap), thumb kosong kartu Terjadwal strip kecil
  56px di HP (desktop tetap 16:9, badge DIJEDA overlay tetap
  terlihat dan kini satu-satunya badge DIJEDA).
- Tujuan Tersimpan + Channel Tertaut pagination 12/halaman
  (parameter `halaman_tujuan`/`halaman_channel`, pager
  mempertahankan tab/sub-tab; select tujuan modal tetap utuh).
  Sub-tab Sesi/Tujuan kini parameter URL `?sub=`; aksi tujuan
  redirect kembali ke sub-tab Tujuan. Data ukur ulang ditambah
  tujuan 12 -> 30 dan channel 8 -> 26 supaya pager terbukti:
  sub-tab Tujuan HP 3824px, tab Channel HP 2769px, halaman 2
  keduanya terjangkau.
- Auto-search memulihkan fokus+kursor sesudah reload (penanda
  form+input+posisi di sessionStorage, sekali pakai).
- Minor: padding pill tab HP dikecilkan (4 tab modal muat
  390px: lebar tab 316 = lebar tersedia 316, tanpa geser),
  sukses upload JSON kredensial langsung tab Channel (cabang
  peringatan redirect URI tetap tab Kredensial supaya
  peringatannya terlihat), ARIA tab (`aria-controls`, panel
  `role=tabpanel` + `aria-labelledby` + id).

Tinggi HP contoh audit -> fixer: Terjadwal 18398 -> 8423, Aset
Video folder 15049 -> 7300, Koleksi 9500 -> 5154, Sesi Aktif
9450 -> 5372, Riwayat 8547 -> 4931 (tabel sesudah di atas sudah
nilai fixer; overflow X HP 0 semua). Screenshot
`audit-sesudah-*` terkait diperbarui, ditambah
`audit-sesudah-live-tujuan-*.png` dan
`audit-sesudah-youtube-channel-*.png`. Verifikasi click-through:
platform Facebook/Custom menyembunyikan tab YouTube API, ganti
platform saat tab itu aktif pindah ke Tujuan, auto-search fokus
+kursor pulih, pager tujuan/channel halaman 2, tanpa error JS
(404 thumbnail/avatar data contoh saja). Tes regresi
`TestAuditVisualFixTujuanChannelPagination` + JS live/shell.
