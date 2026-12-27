package web

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/awanservers/GoWanStream/internal/destinations"
	"github.com/awanservers/GoWanStream/internal/engine"
	"github.com/awanservers/GoWanStream/internal/playlists"
	"github.com/awanservers/GoWanStream/internal/scheduler"
	"github.com/awanservers/GoWanStream/internal/streams"
)

// Handler fase Streaming tahap 1: modal Mulai Live Manual,
// Jadwalkan Live (termasuk multi-slot), folder live, Ubah Stop,
// edit/duplikat jadwal sesi, Reaktivasi berkonfirmasi, Jadwal
// Ulang, hapus riwayat. Semua POST auth + CSRF (formPanelLimit
// untuk pilihan video banyak). Stream key tidak pernah
// dipantulkan: pesan hanya masked ••••+4.

func parseFormIDs(r *http.Request, field string) []int64 {
	var out []int64
	for _, v := range r.PostForm[field] {
		if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil && n > 0 {
			out = append(out, n)
		}
	}
	return out
}

func parseFormID(r *http.Request, field string) int64 {
	n, err := strconv.ParseInt(r.PostFormValue(field), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// resolveDestination tujuan dari form modal: tujuan tersimpan
// terpilih dipakai apa adanya (tujuan lama tetap terpakai), selain
// itu platform preset/custom + stream key baru (find-or-create
// supaya key sama tidak menumpuk baris tujuan).
func (s *Server) resolveDestination(r *http.Request, nameHint string) (destinations.Destination, error) {
	if id := parseFormID(r, "tujuan_id"); id > 0 {
		return s.destinations.Get(id)
	}
	platform := r.PostFormValue("platform")
	if platform == "" {
		platform = destinations.PlatformCustom
	}
	name := strings.TrimSpace(nameHint)
	if name == "" {
		name = destinations.PlatformLabel(platform)
	}
	name = destinations.PlatformLabel(platform) + " — " + name
	if len([]rune(name)) > 80 {
		name = string([]rune(name)[:80])
	}
	return s.destinations.FindOrCreate(name, platform,
		r.PostFormValue("url"), r.PostFormValue("stream_key"))
}

func autoSessionName(prefix string, loc *time.Location, now time.Time) string {
	t := now.In(loc)
	return fmt.Sprintf("%s %d %s %02d.%02d", prefix, t.Day(),
		bulanID[t.Month()-1], t.Hour(), t.Minute())
}

// manualCreate modal Mulai Live Manual: buat sesi lalu langsung
// live. Sumber berperingatan kesiapan tidak langsung live (§12.7):
// sesi dibuat berhenti, user mengonfirmasi spesifik di kartunya.
func (s *Server) manualCreate(w http.ResponseWriter, r *http.Request) {
	if !s.formPanelLimit(w, r, maxKoleksiFormBytes) {
		return
	}
	loc, _, err := s.scheduler.Location()
	if err != nil {
		s.serverError(w, err)
		return
	}
	nama := strings.TrimSpace(r.PostFormValue("nama"))
	mode := r.PostFormValue("mode_putar")
	if mode == "" {
		mode = streams.PlayLoopUrut
	}
	sumber := r.PostFormValue("sumber")
	var videoIDs []int64
	var playlistID int64
	if sumber == "playlist" {
		playlistID = parseFormID(r, "playlist_id")
		if playlistID <= 0 {
			redirectLiveTab(w, r, tabAktif, "", "Pilih playlist dulu untuk sumber Gunakan Playlist.")
			return
		}
	} else {
		videoIDs = parseFormIDs(r, "video_id")
		if len(videoIDs) == 0 {
			redirectLiveTab(w, r, tabAktif, "", "Pilih minimal satu video untuk sumber Manual Video.")
			return
		}
	}
	if nama == "" {
		nama = autoSessionName("Live Manual", loc, s.scheduler.Now())
	}
	ytCfg := parseYouTubeForm(r)
	var dest destinations.Destination
	if ytCfg.Enabled {
		if err := s.checkYouTubePlatform(r); err != nil {
			redirectLiveTab(w, r, tabAktif, "", err.Error())
			return
		}
		dest, err = s.resolveYouTubeDestination(ytCfg)
	} else {
		dest, err = s.resolveDestination(r, nama)
	}
	if err != nil {
		redirectLiveTab(w, r, tabAktif, "", userErrorMessage(err))
		return
	}
	var st streams.Stream
	if sumber == "playlist" {
		st, err = s.streams.CreateMode(nama, 0, playlistID, dest.ID, mode)
	} else {
		st, err = s.streams.CreateManual(nama, videoIDs, dest.ID, mode)
	}
	if err != nil {
		redirectLiveTab(w, r, tabAktif, "", streamErrorMessage(err))
		return
	}
	if ytCfg.Enabled {
		if err := s.streams.SetYouTubeConfig(st.ID, ytCfg); err != nil {
			_ = s.streams.Delete(st.ID)
			redirectLiveTab(w, r, tabAktif, "", streamErrorMessage(err))
			return
		}
	}
	warnings, err := s.streams.Warnings(st.ID)
	if err != nil {
		redirectLiveTab(w, r, tabAktif, "", streamErrorMessage(err))
		return
	}
	if len(warnings) > 0 {
		redirectLiveTab(w, r, tabAktif, "", fmt.Sprintf(
			"Sesi “%s” dibuat tapi belum live karena ada peringatan: %s Centang “Saya paham risikonya, tetap live” pada kartu sesi itu lalu klik Start bila memang mau jalan.",
			st.Name, strings.Join(warnings, " ")))
		return
	}
	unlock := s.streamLock(st.ID)
	err = s.engine.Start(st.ID, engine.OwnerManual)
	unlock()
	if err != nil {
		redirectLiveTab(w, r, tabAktif, "", fmt.Sprintf(
			"Sesi “%s” dibuat tapi belum live: %s Perbaiki lalu klik Start pada kartunya.",
			st.Name, streamErrorMessage(err)))
		return
	}
	if ytCfg.Enabled {
		redirectLiveTab(w, r, tabAktif, fmt.Sprintf(
			"Sesi “%s” sedang disiapkan lewat YouTube API ke channel %s. Status dan tautan videonya terlihat di kartu sesi; bila persiapan gagal, alasannya tercatat di kartu dan Riwayat.",
			st.Name, dest.Name), "")
		return
	}
	redirectLiveTab(w, r, tabAktif, fmt.Sprintf(
		"Sesi “%s” mulai live ke %s (key %s). Timer dan statusnya terlihat di kartu sesi.",
		st.Name, destinations.PlatformLabel(dest.Platform), dest.KeyMasked), "")
}

// jadwalSesiInput nilai modal Jadwalkan/Edit/Jadwal Ulang.
type jadwalSesiInput struct {
	Nama       string
	PlaylistID int64
	Mode       string // loop | loop-urut | loop-acak | tanpa-loop
	Tipe       string // setiap-hari | sekali | hari-tertentu
	Clock      string
	OnceAt     time.Time
	Days       int
	Duration   int
	TitleID    int64
	ThumbID    int64
	// Title/ThumbDisabled pilihan eksplisit "tidak pakai grup"
	// (value "tidak"); kosong = ikut grup sesi. Title/ThumbSet
	// false bila field tidak terkirim sama sekali (form lama):
	// edit mempertahankan pilihan jadwal yang ada.
	TitleDisabled bool
	ThumbDisabled bool
	TitleSet      bool
	ThumbSet      bool
	Jumlah        int
	Jeda          int
	Multi         bool
}

func (s *Server) parseJadwalSesi(r *http.Request, needPlaylist bool) (jadwalSesiInput, error) {
	loc, _, err := s.scheduler.Location()
	if err != nil {
		return jadwalSesiInput{}, err
	}
	in := jadwalSesiInput{
		Nama:       strings.TrimSpace(r.PostFormValue("nama")),
		PlaylistID: parseFormID(r, "playlist_id"),
		Mode:       r.PostFormValue("mode_putar"),
		Tipe:       r.PostFormValue("tipe"),
		Clock:      strings.TrimSpace(r.PostFormValue("jam")),
		Multi:      r.PostFormValue("multi_slot") == "1",
	}
	if vals, ok := r.PostForm["judul_playlist_id"]; ok && len(vals) > 0 {
		in.TitleSet = true
		if strings.TrimSpace(vals[0]) == "tidak" {
			in.TitleDisabled = true
		} else {
			in.TitleID = parseFormID(r, "judul_playlist_id")
		}
	}
	if vals, ok := r.PostForm["thumbnail_playlist_id"]; ok && len(vals) > 0 {
		in.ThumbSet = true
		if strings.TrimSpace(vals[0]) == "tidak" {
			in.ThumbDisabled = true
		} else {
			in.ThumbID = parseFormID(r, "thumbnail_playlist_id")
		}
	}
	if needPlaylist && in.PlaylistID <= 0 {
		return in, &scheduler.ErrValidation{Message: "Pilih playlist dulu. Jadwalkan Live hanya memakai playlist (Video/Muxing)."}
	}
	switch in.Mode {
	case "loop", "loop-urut", "loop-acak", "tanpa-loop":
	default:
		in.Mode = "loop"
	}
	// Durasi chip atau custom menit. Chip kosong (mis. halaman
	// lama durasi custom non-chip) memakai nilai custom yang
	// terkirim apa adanya, baru field menit form lama.
	if chip := r.PostFormValue("durasi_chip"); chip == "custom" {
		in.Duration, _ = strconv.Atoi(strings.TrimSpace(r.PostFormValue("durasi_custom")))
	} else if chip != "" {
		in.Duration, _ = strconv.Atoi(chip)
	} else if custom := strings.TrimSpace(r.PostFormValue("durasi_custom")); custom != "" {
		in.Duration, _ = strconv.Atoi(custom)
	} else {
		in.Duration, _ = strconv.Atoi(strings.TrimSpace(r.PostFormValue("durasi_menit")))
	}
	if in.Duration <= 0 {
		return in, &scheduler.ErrValidation{Message: "Durasi live harus lebih dari 0 menit. Pilih chip durasi atau isi menit custom."}
	}
	for _, v := range r.PostForm["hari"] {
		if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= 64 && n&(n-1) == 0 {
			in.Days |= n
		}
	}
	switch in.Tipe {
	case "sekali":
		raw := strings.TrimSpace(r.PostFormValue("tanggal_jam"))
		once, err := time.ParseInLocation("2006-01-02T15:04", raw, loc)
		if err != nil {
			once, err = time.ParseInLocation("2006-01-02T15:04:05", raw, loc)
		}
		if err != nil {
			return in, &scheduler.ErrValidation{Message: "Isi tanggal dan jam mulai jadwal Sekali Jalan."}
		}
		in.OnceAt = once
	case "hari-tertentu":
		if in.Days == 0 {
			return in, &scheduler.ErrValidation{Message: "Pilih minimal satu hari Senin sampai Minggu untuk tipe Hari Tertentu."}
		}
		if _, err := time.Parse("15:04", in.Clock); err != nil {
			return in, &scheduler.ErrValidation{Message: "Isi waktu mulai format 24 jam, contoh 19:30."}
		}
	default:
		in.Tipe = "setiap-hari"
		in.Days = 127
		if _, err := time.Parse("15:04", in.Clock); err != nil {
			return in, &scheduler.ErrValidation{Message: "Isi waktu mulai format 24 jam, contoh 19:30."}
		}
	}
	in.Jumlah = 1
	if in.Multi {
		in.Jumlah, _ = strconv.Atoi(strings.TrimSpace(r.PostFormValue("jumlah_sesi")))
		in.Jeda, _ = strconv.Atoi(strings.TrimSpace(r.PostFormValue("jeda_menit")))
		if in.Jumlah < 2 || in.Jumlah > 24 {
			return in, &scheduler.ErrValidation{Message: "Jumlah sesi multi-slot harus 2 sampai 24."}
		}
		if in.Jeda < 0 || in.Jeda > 1440 {
			return in, &scheduler.ErrValidation{Message: "Jeda antar sesi harus 0 sampai 1440 menit."}
		}
	}
	return in, nil
}

func (in jadwalSesiInput) playMode() string {
	switch in.Mode {
	case "tanpa-loop":
		return streams.PlayTanpaLoop
	case "loop-acak":
		return streams.PlayLoopAcak
	default:
		return streams.PlayLoopUrut
	}
}

// slotInput jadwal slot ke-i (0-based): mulai berurutan sesudah
// durasi + jeda slot sebelumnya. Harian yang menyeberang tengah
// malam menggeser pola harinya sejumlah hari yang dilewati.
func (in jadwalSesiInput) slotInput(streamID int64, i int) scheduler.Input {
	offset := i * (in.Duration + in.Jeda)
	out := scheduler.Input{
		StreamID: streamID, DurationMinutes: in.Duration,
		Enabled: true, PlayMode: in.playMode(),
		TitlePlaylistID: in.TitleID, ThumbnailPlaylistID: in.ThumbID,
		TitleGroupDisabled:     in.TitleDisabled,
		ThumbnailGroupDisabled: in.ThumbDisabled,
		FolderID:               -1,
	}
	if in.Tipe == "sekali" {
		out.Kind = scheduler.KindSekali
		out.OnceAt = in.OnceAt.Add(time.Duration(offset) * time.Minute)
		out.Days = 127
		return out
	}
	out.Kind = scheduler.KindHarian
	clock, _ := time.Parse("15:04", in.Clock)
	total := clock.Hour()*60 + clock.Minute() + offset
	out.Clock = fmt.Sprintf("%02d:%02d", (total/60)%24, total%60)
	shift := (total / 1440) % 7
	days := 0
	for bit := 0; bit < 7; bit++ {
		if in.Days&(1<<bit) != 0 {
			days |= 1 << ((bit + shift) % 7)
		}
	}
	out.Days = days
	return out
}

// jadwalkanCreate modal Jadwalkan Live: playlist saja, platform +
// key, tipe Setiap Hari/Sekali Jalan/Hari Tertentu, durasi chip/
// custom, multi-slot berurutan anti tumpang tindih (antar slot dan
// jadwal lain satu tujuan dicek scheduler). Gagal sebagian
// dilaporkan apa adanya per slot.
func (s *Server) jadwalkanCreate(w http.ResponseWriter, r *http.Request) {
	if !s.formPanelLimit(w, r, maxKoleksiFormBytes) {
		return
	}
	in, err := s.parseJadwalSesi(r, true)
	if err != nil {
		redirectLiveTab(w, r, tabTerjadwal, "", jadwalErrorMessage(err))
		return
	}
	loc, _, err := s.scheduler.Location()
	if err != nil {
		s.serverError(w, err)
		return
	}
	nama := in.Nama
	if nama == "" {
		nama = autoSessionName("Live Terjadwal", loc, s.scheduler.Now())
	}
	ytCfg := parseYouTubeForm(r)
	// Grup judul/thumbnail jadwal adalah grup rotasi sesi API;
	// field grup di bawah multi-slot tetap sumbernya.
	if ytCfg.Enabled {
		ytCfg.TitlePlaylistID = in.TitleID
		ytCfg.ThumbnailPlaylistID = in.ThumbID
		if err := s.checkYouTubePlatform(r); err != nil {
			redirectLiveTab(w, r, tabTerjadwal, "", err.Error())
			return
		}
	}
	var dest destinations.Destination
	if ytCfg.Enabled {
		dest, err = s.resolveYouTubeDestination(ytCfg)
	} else {
		dest, err = s.resolveDestination(r, nama)
	}
	if err != nil {
		redirectLiveTab(w, r, tabTerjadwal, "", userErrorMessage(err))
		return
	}
	var made []scheduler.Schedule
	var gagal []string
	for i := 0; i < in.Jumlah; i++ {
		slotNama := nama
		if in.Jumlah > 1 {
			slotNama = fmt.Sprintf("%s · Slot %d", nama, i+1)
		}
		st, err := s.streams.CreateMode(slotNama, 0, in.PlaylistID, dest.ID, in.playMode())
		if err != nil {
			gagal = append(gagal, fmt.Sprintf("slot %d: %s", i+1, streamErrorMessage(err)))
			continue
		}
		if ytCfg.Enabled {
			if err := s.streams.SetYouTubeConfig(st.ID, ytCfg); err != nil {
				_ = s.streams.Delete(st.ID)
				gagal = append(gagal, fmt.Sprintf("slot %d: %s", i+1, streamErrorMessage(err)))
				continue
			}
		}
		slot := in.slotInput(st.ID, i)
		// Slot tidak boleh tumpang tindih jadwal lain (atau slot
		// sebelumnya) di tujuan yang sama.
		slot.CheckDestination = true
		sch, err := s.scheduler.Create(slot)
		if err != nil {
			// Slot gagal tidak meninggalkan sesi yatim.
			_ = s.streams.Delete(st.ID)
			gagal = append(gagal, fmt.Sprintf("slot %d: %s", i+1, jadwalErrorMessage(err)))
			continue
		}
		made = append(made, sch)
	}
	if len(made) == 0 {
		redirectLiveTab(w, r, tabTerjadwal, "", "Jadwal tidak dibuat. "+strings.Join(gagal, " "))
		return
	}
	msg := s.jadwalPesan("Jadwal dibuat", made[0])
	if ytCfg.Enabled {
		msg += " Siaran YouTube dibuat otomatis tiap run lewat API" +
			" (judul/thumbnail grup berputar urut per slot)."
	}
	if in.Jumlah > 1 && ytCfg.Enabled {
		msg = fmt.Sprintf("%d dari %d slot jadwal “%s” dibuat berurutan (durasi %s, jeda %d menit) lewat YouTube API ke %s. Judul/thumbnail grup berputar urut per slot.",
			len(made), in.Jumlah, nama, scheduler.DurationLabel(in.Duration),
			in.Jeda, dest.Name)
	} else if in.Jumlah > 1 {
		msg = fmt.Sprintf("%d dari %d slot jadwal “%s” dibuat berurutan (durasi %s, jeda %d menit) ke %s (key %s).",
			len(made), in.Jumlah, nama, scheduler.DurationLabel(in.Duration),
			in.Jeda, destinations.PlatformLabel(dest.Platform), dest.KeyMasked)
	}
	if warnings, err := s.streams.Warnings(made[0].StreamID); err == nil && len(warnings) > 0 {
		msg += " Peringatan kesiapan: " + strings.Join(warnings, " ") +
			" Jadwal tetap jalan tanpa konfirmasi manual dan peringatan ini dicatat di Riwayat."
	}
	if len(gagal) > 0 {
		redirectLiveTab(w, r, tabTerjadwal, "", msg+" Yang gagal: "+strings.Join(gagal, " "))
		return
	}
	redirectLiveTab(w, r, tabTerjadwal, msg, "")
}

// restoreStream mengembalikan definisi stream ke snapshot lama
// (nama, sumber, tujuan, mode) sesudah edit jadwal gagal di
// tengah jalan.
func (s *Server) restoreStream(st streams.Stream) error {
	var err error
	if len(st.ManualVideoIDs) > 0 {
		err = s.streams.UpdateManual(st.ID, st.Name,
			st.ManualVideoIDs, st.DestinationID, st.PlayMode)
	} else {
		var assetID, playlistID int64
		if st.AssetID != nil {
			assetID = *st.AssetID
		}
		if st.PlaylistID != nil {
			playlistID = *st.PlaylistID
		}
		err = s.streams.UpdateMode(st.ID, st.Name, assetID, playlistID,
			st.DestinationID, st.PlayMode)
	}
	if err != nil {
		return err
	}
	return s.streams.SetYouTubeConfig(st.ID, st.YouTube)
}

// jadwalSesiUpdate Edit jadwal sesi dari kartu Terjadwal: nama,
// sumber sekarang apa adanya (playlist bisa diganti eksplisit;
// Manual Video/video tunggal tidak dipaksa playlist), mode
// Loop/Urut, Loop/Acak, atau Tanpa Loop, platform+key, tipe,
// waktu, durasi, grup judul/thumbnail. Jeda dipertahankan; edit
// saat live berlaku run berikutnya (§12.6). Anti-overlap satu
// tujuan dicek sebelum stream diubah, jadi penolakan tidak
// meninggalkan perubahan sebagian.
func (s *Server) jadwalSesiUpdate(w http.ResponseWriter, r *http.Request) {
	if !s.formPanelLimit(w, r, maxKoleksiFormBytes) {
		return
	}
	id, ok := pathID(r)
	if !ok {
		redirectLiveTab(w, r, tabTerjadwal, "", "Jadwal tidak ditemukan.")
		return
	}
	sch, err := s.scheduler.Get(id)
	if err != nil {
		redirectLiveTab(w, r, tabTerjadwal, "", jadwalErrorMessage(err))
		return
	}
	st, err := s.streams.Get(sch.StreamID)
	if err != nil {
		redirectLiveTab(w, r, tabTerjadwal, "", streamErrorMessage(err))
		return
	}
	// Playlist tidak wajib: kosong berarti sumber sekarang
	// dipertahankan apa adanya.
	in, err := s.parseJadwalSesi(r, false)
	if err != nil {
		redirectLiveTab(w, r, tabTerjadwal, "", jadwalErrorMessage(err))
		return
	}
	nama := in.Nama
	if nama == "" {
		nama = st.Name
	}
	if !in.TitleSet {
		in.TitleID = sch.TitlePlaylistID
		in.TitleDisabled = sch.TitleGroupDisabled
	}
	if !in.ThumbSet {
		in.ThumbID = sch.ThumbnailPlaylistID
		in.ThumbDisabled = sch.ThumbnailGroupDisabled
	}
	ytCfg := parseYouTubeForm(r)
	// Grup jadwal adalah pilihan jadwal ini saja: grup sesi
	// (Live Manual) tidak ditimpa/dihapus diam-diam oleh edit.
	ytCfg.TitlePlaylistID = st.YouTube.TitlePlaylistID
	ytCfg.ThumbnailPlaylistID = st.YouTube.ThumbnailPlaylistID
	// Tujuan: terpilih / key baru / tetap yang lama. Platform atau
	// Sesi API: tujuan placeholder channel, stream key manual tidak
	// dipakai. Mematikan API pada sesi yang tujuannya placeholder
	// wajib memilih tujuan tersimpan / isi key baru di bawah.
	// URL diganti tanpa key baru ditolak jelas (key lama milik
	// platform/URL lama).
	destID := st.DestinationID
	if ytCfg.Enabled {
		if err := s.checkYouTubePlatform(r); err != nil {
			redirectLiveTab(w, r, tabTerjadwal, "", err.Error())
			return
		}
		dest, err := s.resolveYouTubeDestination(ytCfg)
		if err != nil {
			redirectLiveTab(w, r, tabTerjadwal, "", userErrorMessage(err))
			return
		}
		destID = dest.ID
	} else if st.YouTube.Enabled && parseFormID(r, "tujuan_id") == 0 &&
		strings.TrimSpace(r.PostFormValue("stream_key")) == "" {
		redirectLiveTab(w, r, tabTerjadwal, "",
			"Siaran YouTube otomatis dimatikan: pilih tujuan tersimpan atau isi stream key manual untuk sesi ini.")
		return
	} else if parseFormID(r, "tujuan_id") > 0 || strings.TrimSpace(r.PostFormValue("stream_key")) != "" {
		dest, err := s.resolveDestination(r, nama)
		if err != nil {
			redirectLiveTab(w, r, tabTerjadwal, "", userErrorMessage(err))
			return
		}
		destID = dest.ID
	} else if platform := r.PostFormValue("platform"); platform != "" && platform != st.Platform {
		redirectLiveTab(w, r, tabTerjadwal, "", "Platform diganti ke "+
			destinations.PlatformLabel(platform)+
			": isi stream key platform baru itu, atau pilih tujuan tersimpan.")
		return
	} else if platform == destinations.PlatformCustom {
		if urlBaru := strings.TrimSpace(r.PostFormValue("url")); urlBaru != "" {
			if cur, err := s.destinations.Get(st.DestinationID); err == nil &&
				urlBaru != cur.RTMPURL {
				redirectLiveTab(w, r, tabTerjadwal, "", "URL Custom RTMP diganti: isi stream key untuk URL baru itu, atau pilih tujuan tersimpan.")
				return
			}
		}
	}
	// Ganti sumber hanya bila playlist lain dipilih eksplisit;
	// selain itu sumber sekarang dipertahankan apa adanya.
	switchPlaylist := in.PlaylistID > 0 &&
		(st.PlaylistID == nil || *st.PlaylistID != in.PlaylistID)
	slot := in.slotInput(st.ID, 0)
	slot.Enabled = sch.Enabled
	slot.CheckDestination = true
	slot.CheckDestinationID = destID
	unlock := s.streamLock(st.ID)
	defer unlock()
	// Preflight sebelum stream diubah: overlap satu tujuan atau
	// input tidak valid ditolak tanpa perubahan sebagian.
	if err := s.scheduler.CheckInput(id, slot); err != nil {
		redirectLiveTab(w, r, tabTerjadwal, "", jadwalErrorMessage(err))
		return
	}
	if switchPlaylist {
		err = s.streams.UpdateMode(st.ID, nama, 0, in.PlaylistID, destID, in.playMode())
	} else {
		err = s.streams.UpdateKeepSource(st.ID, nama, destID, in.playMode())
	}
	if err != nil {
		redirectLiveTab(w, r, tabTerjadwal, "", streamErrorMessage(err))
		return
	}
	effectiveTitleGroup := in.TitleID
	if effectiveTitleGroup == 0 && !in.TitleDisabled {
		effectiveTitleGroup = st.YouTube.TitlePlaylistID
	}
	if err := s.streams.SetYouTubeConfigForSchedule(st.ID, ytCfg,
		effectiveTitleGroup, in.TitleDisabled); err != nil {
		_ = s.restoreStream(st)
		redirectLiveTab(w, r, tabTerjadwal, "", streamErrorMessage(err))
		return
	}
	updated, err := s.scheduler.Update(id, slot)
	if err != nil {
		// Balapan sesudah preflight: kembalikan stream seperti
		// semula supaya edit yang gagal tidak setengah jalan.
		if rbErr := s.restoreStream(st); rbErr == nil {
			redirectLiveTab(w, r, tabTerjadwal, "",
				"Jadwal belum berubah dan sesi dikembalikan seperti semula: "+
					jadwalErrorMessage(err))
			return
		}
		redirectLiveTab(w, r, tabTerjadwal, "", "Sesi disimpan, tapi jadwalnya belum berubah: "+jadwalErrorMessage(err))
		return
	}
	msg := s.jadwalPesan("Jadwal disimpan", updated)
	if sch.WindowState == scheduler.WindowBerjalan {
		msg += " Perubahan berlaku run berikutnya; yang sedang live tidak berubah, termasuk akhir jendelanya."
	}
	redirectLiveTab(w, r, tabTerjadwal, msg, "")
}

// jadwalDuplikat menyalin jadwal + sesinya dalam keadaan DIJEDA,
// supaya salinan jam yang sama tidak langsung bertabrakan: edit
// jamnya lalu Lanjutkan.
func (s *Server) jadwalDuplikat(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	id, ok := pathID(r)
	if !ok {
		redirectLiveTab(w, r, tabTerjadwal, "", "Jadwal tidak ditemukan.")
		return
	}
	sch, err := s.scheduler.Get(id)
	if err != nil {
		redirectLiveTab(w, r, tabTerjadwal, "", jadwalErrorMessage(err))
		return
	}
	clone, err := s.streams.CloneForSchedule(sch.StreamID, sch.StreamName+" (salinan)")
	if err != nil {
		redirectLiveTab(w, r, tabTerjadwal, "", streamErrorMessage(err))
		return
	}
	in := scheduler.Input{
		StreamID: clone.ID, Kind: sch.Kind, Clock: sch.StartTime,
		DurationMinutes: sch.DurationMinutes, Days: sch.Days,
		Enabled: false, PlayMode: sch.PlayMode,
		TitlePlaylistID:        sch.TitlePlaylistID,
		ThumbnailPlaylistID:    sch.ThumbnailPlaylistID,
		TitleGroupDisabled:     sch.TitleGroupDisabled,
		ThumbnailGroupDisabled: sch.ThumbnailGroupDisabled,
		FolderID:               sch.FolderID,
	}
	if sch.Kind == scheduler.KindSekali {
		if t, err := time.Parse(time.RFC3339, sch.StartTime); err == nil {
			in.OnceAt = t
		}
	}
	if _, err := s.scheduler.Create(in); err != nil {
		_ = s.streams.Delete(clone.ID)
		redirectLiveTab(w, r, tabTerjadwal, "", jadwalErrorMessage(err))
		return
	}
	redirectLiveTab(w, r, tabTerjadwal, fmt.Sprintf(
		"Jadwal “%s” diduplikat dalam keadaan DIJEDA. Edit jamnya bila perlu, lalu klik Lanjutkan supaya jalan.",
		clone.Name), "")
}

// ---------- folder live ----------

func (s *Server) liveFolderCreate(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	tab := validTab(r.PostFormValue("tab"))
	f, err := s.streams.CreateLiveFolder(r.PostFormValue("nama"))
	if err != nil {
		redirectLiveTab(w, r, tab, "", streamErrorMessage(err))
		return
	}
	redirectLiveTab(w, r, tab, fmt.Sprintf("Folder “%s” dibuat. Masukkan sesi lewat tombol Folder pada kartunya.", f.Name), "")
}

func (s *Server) liveFolderRename(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	tab := validTab(r.PostFormValue("tab"))
	id, ok := pathID(r)
	if !ok {
		redirectLiveTab(w, r, tab, "", "Folder tidak ditemukan.")
		return
	}
	if err := s.streams.RenameLiveFolder(id, r.PostFormValue("nama")); err != nil {
		redirectLiveTab(w, r, tab, "", streamErrorMessage(err))
		return
	}
	redirectLiveTab(w, r, tab, "Nama folder disimpan.", "")
}

func (s *Server) liveFolderDelete(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	tab := validTab(r.PostFormValue("tab"))
	id, ok := pathID(r)
	if !ok {
		redirectLiveTab(w, r, tab, "", "Folder tidak ditemukan.")
		return
	}
	if err := s.streams.DeleteLiveFolder(id); err != nil {
		redirectLiveTab(w, r, tab, "", streamErrorMessage(err))
		return
	}
	redirectLiveTab(w, r, tab, "Folder dihapus.", "")
}

// liveFolderMove modal Masukkan ke Folder untuk sesi/jadwal/riwayat.
func (s *Server) liveFolderMove(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	tab := validTab(r.PostFormValue("tab"))
	jenis := r.PostFormValue("jenis")
	id := parseFormID(r, "id")
	folderID := parseFormID(r, "folder_id")
	var err error
	var apa string
	switch jenis {
	case "sesi":
		err = s.streams.SetStreamFolder(id, folderID)
		apa = "Sesi"
	case "jadwal":
		err = s.streams.SetScheduleFolder(id, folderID)
		apa = "Jadwal"
	case "riwayat":
		err = s.streams.SetRunFolder(id, folderID)
		apa = "Riwayat"
	default:
		redirectLiveTab(w, r, tab, "", "Jenis yang mau dipindah tidak dikenal.")
		return
	}
	if err != nil {
		redirectLiveTab(w, r, tab, "", streamErrorMessage(err))
		return
	}
	if folderID <= 0 {
		redirectLiveTab(w, r, tab, apa+" dikeluarkan dari folder.", "")
		return
	}
	redirectLiveTab(w, r, tab, apa+" dimasukkan ke folder.", "")
}

// ---------- ubah stop ----------

// streamUbahStop modal Ubah Stop kartu aktif: waktu stop baru
// untuk run yang sedang berjalan (zona aplikasi). Run jadwal:
// akhir jendelanya ikut digeser; run manual: scheduler
// menghentikannya saat waktunya tiba.
func (s *Server) streamUbahStop(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	id, ok := pathID(r)
	if !ok {
		redirectLiveTab(w, r, tabAktif, "", "Sesi tidak ditemukan.")
		return
	}
	loc, _, err := s.scheduler.Location()
	if err != nil {
		s.serverError(w, err)
		return
	}
	raw := strings.TrimSpace(r.PostFormValue("stop_pada"))
	stopAt, err := time.ParseInLocation("2006-01-02T15:04", raw, loc)
	if err != nil {
		stopAt, err = time.ParseInLocation("2006-01-02T15:04:05", raw, loc)
	}
	if err != nil {
		redirectLiveTab(w, r, tabAktif, "", "Isi tanggal dan jam stop yang baru.")
		return
	}
	if !stopAt.After(s.scheduler.Now()) {
		redirectLiveTab(w, r, tabAktif, "", "Waktu stop baru harus di masa depan. Untuk berhenti sekarang pakai tombol STOP.")
		return
	}
	unlock := s.streamLock(id)
	defer unlock()
	snap, err := s.engine.Snapshot(id)
	if err != nil || !snap.Status.Active() {
		redirectLiveTab(w, r, tabAktif, "", "Sesi ini tidak sedang live, jadi waktu stop-nya tidak bisa diubah.")
		return
	}
	if err := s.streams.SetStopAt(id, snap.RunID, stopAt); err != nil {
		redirectLiveTab(w, r, tabAktif, "", streamErrorMessage(err))
		return
	}
	if snap.ScheduleID != nil {
		if err := s.scheduler.SetWindowEnd(*snap.ScheduleID, stopAt); err != nil {
			redirectLiveTab(w, r, tabAktif, "", jadwalErrorMessage(err))
			return
		}
	}
	redirectLiveTab(w, r, tabAktif, fmt.Sprintf(
		"Waktu stop sesi “%s” diubah ke %s. Siaran berhenti sendiri pada jam itu.",
		snap.Name, formatAppTimeT(stopAt, loc)), "")
}

// ---------- riwayat: reaktivasi / jadwal ulang / hapus ----------

// riwayatReaktivasi menghidupkan lagi sesi riwayat HANYA sesudah
// modal konfirmasi (konfirmasi=1 wajib di server, pelajaran
// insiden reaktivasi tanpa modal). Peringatan kesiapan tetap
// butuh centang + hash seperti Start biasa (§12.7).
func (s *Server) riwayatReaktivasi(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	id, ok := pathID(r)
	if !ok {
		redirectLiveTab(w, r, tabRiwayat, "", "Riwayat tidak ditemukan.")
		return
	}
	run, err := s.streams.GetRun(id)
	if err != nil {
		redirectLiveTab(w, r, tabRiwayat, "", streamErrorMessage(err))
		return
	}
	if r.PostFormValue("konfirmasi") != "1" {
		redirectLiveTab(w, r, tabRiwayat, "", fmt.Sprintf(
			"Sesi “%s” belum dijalankan. Reaktivasi wajib lewat modal konfirmasi dulu supaya tidak live tanpa sengaja.",
			run.StreamName))
		return
	}
	if run.Result == "" || run.StreamID == nil {
		redirectLiveTab(w, r, tabRiwayat, "", "Riwayat ini tidak bisa direaktivasi: sesinya sudah dihapus atau masih berjalan.")
		return
	}
	streamID := *run.StreamID
	unlock := s.streamLock(streamID)
	defer unlock()
	st, err := s.streams.Get(streamID)
	if err != nil {
		redirectLiveTab(w, r, tabRiwayat, "", streamErrorMessage(err))
		return
	}
	warnings, err := s.streams.Warnings(streamID)
	if err != nil {
		redirectLiveTab(w, r, tabRiwayat, "", streamErrorMessage(err))
		return
	}
	if len(warnings) > 0 && r.PostFormValue("konfirmasi_risiko") != "1" {
		redirectLiveTab(w, r, tabRiwayat, "", fmt.Sprintf(
			"Sesi “%s” belum dijalankan karena ada peringatan: %s Centang konfirmasi risiko di modal Reaktivasi lalu coba lagi.",
			st.Name, strings.Join(warnings, " ")))
		return
	}
	if len(warnings) > 0 &&
		r.PostFormValue("peringatan_hash") != warningsHash(warnings) {
		redirectLiveTab(w, r, tabRiwayat, "", fmt.Sprintf(
			"Sesi “%s” belum dijalankan karena peringatannya berubah sejak halaman dibuka. Peringatan terbaru: %s Muat ulang halaman, baca lagi, lalu reaktivasi ulang.",
			st.Name, strings.Join(warnings, " ")))
		return
	}
	if err := s.engine.Start(streamID, engine.OwnerManual); err != nil {
		redirectLiveTab(w, r, tabRiwayat, "", streamErrorMessage(err))
		return
	}
	redirectLiveTab(w, r, tabAktif, fmt.Sprintf(
		"Sesi “%s” direaktivasi dan mulai live lagi ke %s.", st.Name, st.DestinationName), "")
}

// riwayatJadwalUlang modal Jadwal Ulang: jadwal baru untuk sesi
// riwayat yang sama (tujuan/platform tetap punya sesi itu).
func (s *Server) riwayatJadwalUlang(w http.ResponseWriter, r *http.Request) {
	if !s.formPanelLimit(w, r, maxKoleksiFormBytes) {
		return
	}
	id, ok := pathID(r)
	if !ok {
		redirectLiveTab(w, r, tabRiwayat, "", "Riwayat tidak ditemukan.")
		return
	}
	run, err := s.streams.GetRun(id)
	if err != nil || run.StreamID == nil {
		redirectLiveTab(w, r, tabRiwayat, "", "Riwayat ini tidak bisa dijadwal ulang: sesinya sudah dihapus.")
		return
	}
	in, err := s.parseJadwalSesi(r, false)
	if err != nil {
		redirectLiveTab(w, r, tabRiwayat, "", jadwalErrorMessage(err))
		return
	}
	if st, err := s.streams.Get(*run.StreamID); err == nil && st.YouTube.Enabled {
		// Pilihan grup jadwal ulang dinilai apa adanya: tidak
		// pakai grup berarti judul manual wajib ada; ikut grup
		// sesi berarti item grup sesi divalidasi sekarang.
		effectiveTitle := in.TitleID
		if effectiveTitle == 0 && !in.TitleDisabled {
			effectiveTitle = st.YouTube.TitlePlaylistID
		}
		if st.YouTube.Title == "" && effectiveTitle == 0 {
			redirectLiveTab(w, r, tabRiwayat, "",
				"Jadwal ulang ini tidak pakai grup Judul dan sesi ini tidak punya judul manual. Isi judul manual lewat Edit Jadwal sesi ini, atau pilih grup Judul.")
			return
		}
		if effectiveTitle > 0 && in.TitleID == 0 {
			if err := playlists.ValidateGroupItems(s.db, effectiveTitle,
				playlists.KindJudul); err != nil {
				redirectLiveTab(w, r, tabRiwayat, "", err.Error())
				return
			}
		}
		effectiveThumb := in.ThumbID
		if effectiveThumb == 0 && !in.ThumbDisabled {
			effectiveThumb = st.YouTube.ThumbnailPlaylistID
		}
		if effectiveThumb > 0 && in.ThumbID == 0 {
			if err := playlists.ValidateGroupItems(s.db, effectiveThumb,
				playlists.KindThumbnail); err != nil {
				redirectLiveTab(w, r, tabRiwayat, "", err.Error())
				return
			}
		}
	}
	slot := in.slotInput(*run.StreamID, 0)
	slot.CheckDestination = true
	sch, err := s.scheduler.Create(slot)
	if err != nil {
		redirectLiveTab(w, r, tabRiwayat, "", jadwalErrorMessage(err))
		return
	}
	redirectLiveTab(w, r, tabTerjadwal, s.jadwalPesan("Jadwal ulang dibuat", sch), "")
}

func (s *Server) riwayatHapus(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	id, ok := pathID(r)
	if !ok {
		redirectLiveTab(w, r, tabRiwayat, "", "Riwayat tidak ditemukan.")
		return
	}
	if err := s.streams.DeleteRun(id); err != nil {
		if errors.Is(err, streams.ErrNotFound) {
			redirectLiveTab(w, r, tabRiwayat, "", "Riwayat tidak ditemukan.")
			return
		}
		redirectLiveTab(w, r, tabRiwayat, "", streamErrorMessage(err))
		return
	}
	redirectLiveTab(w, r, tabRiwayat, "Riwayat dihapus.", "")
}
