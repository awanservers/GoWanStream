# Changelog

Semua perubahan penting GoWanStream dicatat di sini. Bagian per versi
(`## vX.Y.Z`) dipakai workflow rilis sebagai GitHub Release notes.

## v0.6.9

- Modal playlist jadi wizard dua langkah. Muxing Playlist: tab
  Pilih berisi dua kolom berdampingan (kiri Video, kanan Audio;
  tiap kolom berjudul dengan baris folder, cari, dan Pilih
  Semua sejajar satu baris; di HP kolom bertumpuk video dulu
  dan select folder baris sendiri selebar kolom supaya label
  "Semua Folder" terbaca utuh, cari + Pilih Semua di bawahnya),
  lalu tab Urutan ber-count "n video • m audio" dengan dua
  daftar urutan. Kaki tab Pilih Batal + Lanjut (video dan audio
  wajib terpilih; bila belum, pesan jelas tampil dan kolom yang
  kosong ditandai serta difokuskan), kaki tab Urutan Batal +
  Simpan Muxing. Video Playlist: tab Pilih Video, Lanjut, tab
  Urutan, lalu Simpan (minimal satu video). Klik tab Urutan
  manual setara tombol Lanjut dengan validasi yang sama, Simpan
  hanya tampil di tab Urutan, count berubah langsung, dan edit
  playlist terisi benar termasuk urutannya.
- Menu Live disederhanakan satu lapis tab: Sesi Aktif,
  Terjadwal, Riwayat, dan Tujuan Tersimpan sejajar (sub-tab
  Sesi/Tujuan dihapus; bookmark lama ?sub=tujuan tetap membuka
  tab Tujuan). Statistik 4 kartu yang count-nya dobel dengan
  tab jadi ringkas sebaris "Total sesi", dan kartu folder
  Semua Sesi jadi dropdown filter folder di toolbar (Rename/
  Hapus Folder tampil saat folder terpilih, fungsi folder dan
  tujuan tetap jalan).
- Judul halaman (H1 dan title) semua menu cocok nama menu
  sidebar: Playlist tidak lagi tertulis Aset, route lama
  /jadwal dan /riwayat berjudul Live. QA pondasi UI/UX menu
  lain: tab Aset "Images" jadi "Gambar", toolbar HP Aset dan
  Playlist cari|urut satu baris sejajar tanpa meluber, tombol
  input file target sentuh minimal 40px, judul kartu
  Pengaturan yang dobel tab dihapus dan form-nya tidak
  melebar sepenuh kartu.
- Perbaikan Live: membuka ?folder= dengan id folder yang sudah
  tidak ada (mis. bookmark lama sesudah folder dihapus) kini
  kembali ke Semua Sesi apa adanya — dropdown tidak lagi
  menampilkan Semua Sesi sambil menyembunyikan daftar. Di HP
  empat tab Live muat satu baris (label rapat Aktif/Terjadwal/
  Riwayat/Tujuan, nama penuh tetap untuk pembaca layar) dan
  tab aktif digeser masuk bila layar lebih sempit, jadi tab
  Tujuan aktif selalu terlihat. Tombol Hapus Folder kembali
  berpenanda bahaya, dan count dropdown folder dijelaskan
  sebagai entri campuran ("Semua Sesi (n entri)", sama arti
  dengan rincian entri tiap folder).

## v0.6.8

- Picker Video/Audio Playlist: filter folder, cari, dan Pilih
  Semua kini satu baris sejajar, tidak lagi bertumpuk tiga
  baris penuh.
- CI jauh lebih cepat: cache Go dinyalakan, tes dipecah 5
  shard paralel, scan image paralel, dan Release tidak
  mengulang tes commit yang sudah hijau di CI (verify-ci).
  CI terukur 415 detik menjadi 151 detik.

## v0.6.7

- Popover bantuan (?) tidak lagi meluber: posisinya dihitung
  saat dibuka dan di-clamp ke layar (dan ke kotak modal bila di
  dalam modal), berbalik rata-kanan ikon atau ke atas ikon
  bila tidak muat, dan isinya bisa discroll bila lebih tinggi
  dari ruang yang ada — termasuk bantuan dekat bawah layar HP
  dan bantuan import di modal. Menekan Escape saat bantuan
  terbuka kini hanya menutup bantuan (fokus kembali ke ikon
  ?); modal di belakangnya tetap terbuka dan isian tidak
  hilang, Escape berikutnya menutup modal seperti biasa.
  Simpan playlist tanpa pilihan juga memindahkan fokus ke tab
  yang kosong.
- Modal Video Playlist dan Muxing Playlist kini ber-tab: nama
  playlist tetap di atas, lalu tab Pilih Video (filter folder,
  cari, pilih semua, daftar checkbox) dan tab Urutan ber-badge
  jumlah terpilih yang berubah langsung saat memilih/menghapus;
  muxing punya tab Pilih Audio di tengah dan badge Urutan
  "n video • m audio" dengan dua daftar urutan berdampingan di
  desktop dan bertumpuk di HP. Naik/turun/hapus ada di tab
  Urutan, tombol Simpan tetap di kaki modal dan mengirim semua
  field dari semua tab (pindah tab tidak menghilangkan pilihan),
  edit playlist terisi benar di semua tab. Simpan tanpa video
  atau audio terpilih menampilkan pesan di modal dan membuka tab
  yang kosong, tanpa menutup modal.
- Keterangan panjang di panel disembunyikan di balik ikon
  bantuan (?) yang bisa diklik/diketuk dan dibuka-tutup dengan
  keyboard (Enter/Escape): langkah dan penjelasan kredensial,
  redirect URI, dan kuota di menu YouTube API, keterangan zona
  waktu di Pengaturan, import/upload di Aset, mode muxing di
  modal playlist, serta penjelasan tujuan, siaran YouTube
  otomatis, rotasi grup, jeda, dan multi-slot di Live. Isi
  keterangan tidak dibuang, hanya tampil saat bantuan dibuka;
  keterangan pendek sebaris, status, peringatan, dan konfirmasi
  tetap tampil. Deskripsi halaman YouTube API, Live, dan
  Playlist dipendekkan sebaris dengan versi penuhnya di bantuan
  samping judul.
- Sidebar dirampingkan: lebar 240px (tablet 208px, collapsed
  72px), item nav 44px dengan ikon 20px, label dan nama profil
  ellipsis. Menu profil collapsed tampil di kanan sidebar sempit
  dan tidak lagi terpotong.
- Menu Pengaturan tidak lagi dobel: dihapus dari sidebar dan
  bottom nav HP, tinggal di menu profil bawah sidebar (avatar
  topbar di HP) bersama Keluar. Halaman Pengaturan tetap bisa
  dibuka dan menu profil tampil aktif saat berada di sana.

## v0.6.6

- Warna panel disatukan jadi satu aksen biru di tema dark slate,
  tidak lagi berganti warna per menu/jenis file/koleksi: aksen
  terang untuk tautan/fokus/logo/teks di latar gelap, isian
  tombol utama dan tab aktif biru lebih dalam dan teks menu
  aktif (sidebar + bottom-nav HP) biru lebih terang supaya
  semuanya memenuhi kontras WCAG AA, hover isian digelapkan
  (kontras naik, bukan turun). Warna lain hanya semantic
  status: hijau jalan/sukses/ready, merah stop/LIVE/error,
  oranye peringatan/paused/proses/dipakai-terkunci (badge
  DIGUNAKAN/SEDANG DIPAKAI/TERKUNCI satu rupa oranye, BELUM
  READY dan Belum disimpan oranye, kotak peringatan oranye,
  error sungguhan tetap merah); badge disk beranda ikut status
  (NORMAL hijau, WASPADA oranye, PENUH merah), badge LIVE satu
  rupa di sesi/jadwal/beranda, Start/Stop solid hijau/merah
  lebih dalam berteks putih AA. Badge jenis file, koleksi,
  platform, dan tag netral slate; toolbar Aset satu tombol
  utama biru (UPLOAD), GDRIVE dan Folder Baru slate netral.
  Garis aksen kiri warna-warni pada kartu/baris dihapus.
- Halaman login dan setup awal kini dark theme memakai token
  panel yang sama (latar, kartu, dan input gelap slate), bukan
  lagi kartu putih di atas gradasi terang. Pesan error/sukses
  tetap tint gelap yang terbaca, dan semua teksnya memenuhi
  kontras WCAG AA, termasuk hover tombol login yang digelapkan
  (bukan diterangkan).
- Ukuran komponen disatukan satu tangga token: tombol, input,
  select, kotak cari, dan grup ikon tampilan (grid/list/detail)
  sama-sama 48px sehingga toolbar Aset (GDRIVE, Folder Baru,
  UPLOAD, grup ikon) satu baris sama tinggi sejajar; tombol
  kecil, pagination, dan tombol ikon 40px; tab dan chip 44px;
  badge 26px. Target sentuh kontrol, tautan kepala seksi, dan
  item notifikasi di HP minimal 40px (tautan inline di dalam
  paragraf tetap mengikuti teks); radius memakai token (82
  deklarasi, lingkaran 50% tetap) dan ukuran ikon satu tangga
  token 18/20/22/26/30/34/40px (logo 44/36px).

## v0.6.5

- Warna panel disatukan jadi token semantic di `:root`: hijau
  sukses/aktif, merah/coral bahaya/gagal, oranye/kuning
  peringatan, biru info/aksi, aksen per menu tetap. Warna lepas
  di luar token (termasuk varian hijau/biru/abu yang mirip-mirip
  antarhalaman) dipetakan ke token terdekat, tint/alpha memakai
  `color-mix` dari token yang sama. Alert login/setup tidak lagi
  berlatar terang dengan teks pucat: sekarang tint gelap semantic
  yang terbaca. Logo dan favicon memakai nilai token yang sama.
  Layout tidak diubah.

## v0.6.4

- Pondasi UI/UX dirapikan tanpa mengubah warna/layout: spacing
  memakai token `--space-*` (kelipatan 4px + setengah langkah,
  nilai visual sama persis), ukuran huruf memakai tangga tetap
  `--text-*` (11/12/13/15/16/18/20/24/28/32px), dan
  micro-interaction halus ditambah (transisi hover/active/fokus
  tombol, menu, tab, dan kartu klik; modal dan pesan sukses/error
  masuk fade; fokus keyboard terlihat) dengan
  `prefers-reduced-motion` mematikan animasi/transisi. Nav halaman
  publik di HP padding-nya dikecilkan supaya empat tautan tetap
  satu baris di lebar 390px (desktop tidak berubah).

## v0.6.3

- Halaman publik `/about`, `/privacy`, dan `/terms` tanpa login
  untuk Branding Google Auth Platform (Publish Production),
  saling bertaut dan ditautkan dari halaman login. Isinya jujur:
  fungsi panel, data YouTube yang diakses per scope, token
  terenkripsi lokal, cara memutus tautan dan menghapus data.

## v0.6.2

- Profil bawah sidebar dirapikan (avatar, username, versi dua
  baris, chevron) dan aset CSS/JS kini ber-penanda versi supaya
  browser tidak memakai gaya rilis sebelumnya sesudah update.

## v0.6.1

- Menu Jadwal dan Riwayat dihapus dari sidebar (sudah jadi tab di
  menu Live); alamat lama `/jadwal` dan `/riwayat` tetap membuka
  tab terkait dengan aksen Live.
- Tombol segmented File Media/Koleksi dihapus: menu Aset langsung
  file media, menu Playlist langsung koleksi; alamat lama
  `?view=koleksi`/`?view=file` tetap mengarah menu yang benar.
- Tombol Keluar pindah dari topbar ke profil bawah sidebar
  (avatar + username + versi, klik untuk Pengaturan/Keluar).

## v0.6.0

- Audit visual semua menu: halaman panjang dipecah ber-tab —
  Beranda, YouTube API (Kredensial/Channel), Pengaturan
  (Aplikasi/Password), serta modal Live Manual, Jadwalkan, Edit
  Jadwal, dan Muxing.
- Daftar panjang ber-pagination 12 per halaman: Koleksi, Live
  (Aktif/Terjadwal/Riwayat), detail grup Judul/Thumbnail, Tujuan
  Tersimpan, dan Channel Tertaut; Aset tampil per chunk 24 dengan
  tombol muat lagi.
- Filter dan pencarian otomatis begitu dipilih/diketik, tanpa
  tombol Cari/Terapkan; fokus dan posisi kursor pulih sesudah
  halaman dimuat ulang.
- Tampilan HP dirapikan: tidak ada overflow mendatar, halaman
  jauh lebih pendek.

## v0.5.0

- Menu YouTube API: upload JSON `client_secret` tipe Web atau input
  manual client ID/secret (secret terenkripsi, hanya tampil
  ter-mask), redirect URI persis origin panel dengan tombol Salin,
  tautkan/putuskan channel lewat OAuth, daftar channel tertaut
  dengan status token jujur.
- Siaran YouTube otomatis dari modal Live Manual/Jadwal: pilih
  channel, judul manual atau grup Judul, deskripsi, kategori,
  privasi, tag, thumbnail file/grup, pengungkapan konten AI,
  made for kids, dan iklan live berkala 6–60 menit (syarat channel
  YPP; non-YPP run gagal tercatat, tidak live diam-diam tanpa
  iklan). Tanpa checkbox, perilaku RTMP manual tidak berubah.
- Rotasi judul/thumbnail grup Koleksi berurutan per slot jadwal
  multi-slot, indeks persisten sesudah restart.
- Engine: broadcast/stream dibuat dan di-bind otomatis, stream key
  dari API tidak pernah tampil atau masuk log, cleanup broadcast
  yatim termasuk sesudah crash, gagal API tercatat sebagai satu run
  gagal dengan pesan jujur (kuota/token).
- Kartu sesi badge YouTube API + tautan video; riwayat menyimpan
  video ID. README diperbarui.

## v0.4.0

- Live tiga tab Sesi Aktif/Terjadwal/Riwayat mengikuti panel acuan:
  statistik, pencarian, filter mode otomatis, pengurutan, tampilan
  grid/list persisten, dan folder live untuk sesi/jadwal/riwayat.
- Modal Mulai Live Manual: sumber Manual Video atau Playlist
  (Video/Muxing), mode Loop/Urut, Loop/Acak, Tanpa Loop, platform
  preset YouTube/Facebook/Custom RTMP, stream key tetap terenkripsi
  dan hanya tampil ter-mask.
- Modal Jadwalkan Live: playlist, mode Loop/Tanpa Loop, tipe Setiap
  Hari/Sekali Jalan/Hari Tertentu, durasi chip/Custom dengan estimasi
  berhenti, multi-slot berurutan anti tumpang tindih satu tujuan,
  serta pilihan grup judul/thumbnail tersimpan untuk rotasi tahap
  berikutnya.
- Kartu sesi: Ubah Stop dan STOP berkonfirmasi; jadwal
  Jeda/Lanjutkan/Edit/Duplikat; riwayat Reaktivasi wajib konfirmasi
  dan Jadwal Ulang.
- README diperbarui mendetail: fitur per menu, cara jalan
  Docker/binary, konfigurasi, keamanan, dan batas yang belum ada.
- CI/rilis dikecilkan ke linux/amd64 saja: binary dan image GHCR
  tidak lagi dibangun untuk arm64/windows (Trivy tetap).

## v0.3.0

- File Media mengikuti panel acuan: tab Video/Audio/Images dengan aksen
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

- Koleksi di dalam Aset mengikuti panel acuan: empat jenis playlist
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

- UI dirombak mengikuti panel acuan: topbar + sidebar bisa dikecilkan,
  warna aksen per menu, kartu flat, tab segmented/underline/pill,
  badge dan modal gaya panel acuan, login/setup gradasi biru-ungu.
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
