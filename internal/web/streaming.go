package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/awanservers/GoWanStream/internal/assets"
	"github.com/awanservers/GoWanStream/internal/destinations"
	"github.com/awanservers/GoWanStream/internal/engine"
	"github.com/awanservers/GoWanStream/internal/scheduler"
	"github.com/awanservers/GoWanStream/internal/streams"
	"github.com/awanservers/GoWanStream/internal/youtube"
)

// Halaman Live fase Streaming tahap 1 (paritas panel acuan, tanpa
// YouTube API): tab Sesi Aktif / Terjadwal / Riwayat dalam satu
// halaman, statistik, folder live, modal Mulai Live Manual dan
// Jadwalkan Live (multi-slot), kartu aktif dengan Ubah Stop +
// konfirmasi STOP, terjadwal Jeda/Lanjutkan/Edit/Duplikat, riwayat
// Reaktivasi berkonfirmasi modal + Jadwal Ulang.
//
// Model lama dipertahankan: sesi = stream, terjadwal = schedule,
// riwayat = runs, tujuan = destinations (platform preset + key
// terenkripsi tampil ••••+4). Jadwal/Riwayat hanya tab di menu
// Live (tanpa menu sidebar sendiri); route lama /jadwal dan
// /riwayat tetap membuka tab yang sama dengan aksen Live. Keputusan perilaku §12 tidak diubah: stop manual
// menang, start manual tidak diambil alih, failed tidak dihidupkan
// scheduler, edit saat live berlaku berikutnya, satu tujuan satu
// live, jadwal terlewat >10 menit dilewati tercatat.

const (
	tabAktif     = "aktif"
	tabTerjadwal = "terjadwal"
	tabRiwayat   = "riwayat"
	tabTujuan    = "tujuan"
)

func validTab(tab string) string {
	switch tab {
	case tabTerjadwal, tabRiwayat, tabTujuan:
		return tab
	default:
		return tabAktif
	}
}

// redirectLiveTujuan kembali ke tab Tujuan Tersimpan (aksi
// tujuan tidak mendarat di tab Sesi Aktif).
func redirectLiveTujuan(w http.ResponseWriter, r *http.Request, pesan, galat string) {
	q := url.Values{}
	q.Set("tab", tabTujuan)
	if pesan != "" {
		q.Set("pesan", pesan)
	}
	if galat != "" {
		q.Set("galat", galat)
	}
	http.Redirect(w, r, "/live?"+q.Encode(), http.StatusSeeOther)
}

func redirectLiveTab(w http.ResponseWriter, r *http.Request, tab, pesan, galat string) {
	q := url.Values{}
	q.Set("tab", validTab(tab))
	if pesan != "" {
		q.Set("pesan", pesan)
	}
	if galat != "" {
		q.Set("galat", galat)
	}
	http.Redirect(w, r, "/live?"+q.Encode(), http.StatusSeeOther)
}

// ---------- view model ----------

type liveStats struct {
	Total     int
	Sedang    int
	Terjadwal int
	Riwayat   int
}

type folderView struct {
	streams.LiveFolder
	Active bool
	Href   string
}

type videoOption struct {
	ID         int64
	Name       string
	FolderID   int64
	FolderName string
	ThumbURL   string
	Meta       string
	Used       bool
}

type playlistOption struct {
	ID    int64
	Label string
	Kind  string
}

type jadwalCard struct {
	jadwalView
	StreamName    string
	SourceLabel   string
	PlatformLabel string
	KeyMasked     string
	ThumbURL      string
	FolderID      int64
	Paused        bool
	Recurrence    string
	NextLabel     string
	// Nilai form Edit (modal sesi).
	EditNama     string
	EditPlaylist int64
	// Sumber sekarang apa adanya: playlist | manual | video.
	EditSourceKind  string
	EditSourceLabel string
	EditMode        string // loop-urut | loop-acak | tanpa-loop
	EditTipe        string // setiap-hari | sekali | hari-tertentu
	EditClock       string
	EditOnce        string
	EditDays        []dayOptionFull
	EditDuration    int
	// EditDurationCustom durasi lama bukan chip (60/120/180/360/
	// 720/1440): chip Custom ter-centang + nilai lama tampil.
	EditDurationCustom bool
	EditPlatform       string
	EditURL            string
	EditTitleID        int64
	EditThumbID        int64
	EditTitleDisabled  bool
	EditThumbDisabled  bool
	EditDestLabel      string
	// Badge + konfigurasi YouTube API sesi jadwal ini (modal Edit).
	YouTube        bool
	YouTubeChannel string
	EditYT         streams.YouTubeConfig
	EditYTKids     string // "" | ya | tidak (radio modal Edit)
}

type dayOptionFull struct {
	Value   int
	Label   string
	Checked bool
}

func dayOptionsFull(days int) []dayOptionFull {
	labels := []string{"Senin", "Selasa", "Rabu", "Kamis", "Jumat", "Sabtu", "Minggu"}
	out := make([]dayOptionFull, 7)
	for i, label := range labels {
		out[i] = dayOptionFull{Value: 1 << i, Label: label, Checked: days&(1<<i) != 0}
	}
	return out
}

type livePageData struct {
	Tab       string
	Stats     liveStats
	Search    string
	Mode      string
	Sort      string
	View      string // grid | list
	FolderID  int64  // 0 = Semua Sesi
	Folders   []folderView
	TotalSesi int // opsi Semua Sesi dropdown folder: entri campuran
	// Href navigasi yang membawa filter/view/folder sekarang
	// supaya ganti tab/view/folder tidak membuang filter.
	TabAktifHref     string
	TabTerjadwalHref string
	TabRiwayatHref   string
	TabTujuanHref    string
	ViewGridHref     string
	ViewListHref     string
	SemuaFolderHref  string
	PrevPageHref     string
	NextPageHref     string

	Streams   []streamView
	Schedules []jadwalCard
	Runs      []runView

	// Pagination tab aktif (sesi/terjadwal/riwayat).
	Page       int
	TotalPages int
	TotalRuns  int
	TotalItems int
	PrevPage   int
	NextPage   int

	// Pagination Tujuan Tersimpan (Destinations utuh untuk select
	// modal/Kelola; yang dirender daftar hanya DestinationsPage).
	DestinationsPage []destinations.Destination
	DestPage         int
	DestTotalPages   int
	DestTotal        int
	DestPrevHref     string
	DestNextHref     string

	Videos       []videoOption
	VideoFolders []streamOption
	Playlists    []playlistOption
	Destinations []destinations.Destination
	TitleOpts    []streamOption
	ThumbOpts    []streamOption
	// Blok YouTube API modal manual/jadwal/edit.
	YTChannels     []youtube.Channel
	YTCategories   []youtube.Category
	YTAdsIntervals []int
	ImageOpts      []streamOption

	Timezone    string
	TZLabel     string
	DefaultOnce string // datetime-local besok jam yang sama
	DefaultStop string // datetime-local +1 jam (Ubah Stop)
	DaysFull    []dayOptionFull
}

// streamView tambahan fase streaming diisi di buildStreamingPage.
func (s *Server) streamingPage(w http.ResponseWriter, r *http.Request, tab, activeKey, heading string) {
	sess := sessionFrom(r)
	q := r.URL.Query()
	if q.Get("tab") != "" {
		tab = validTab(q.Get("tab"))
	}
	page, err := s.buildStreamingPage(sess.CSRFToken, tab, q)
	if err != nil {
		s.serverError(w, err)
		return
	}
	data := s.baseData(activeKey, sess)
	data.Title = heading
	data.Heading = heading
	data.Description = fmt.Sprintf(
		"Sesi live, jadwal, riwayat, dan tujuan tersimpan. Jam zona aplikasi %s (%s).",
		page.Timezone, page.TZLabel)
	data.DescriptionHelp = fmt.Sprintf(
		"Sesi live, jadwal, riwayat, dan tujuan tersimpan dalam satu halaman, satu lapis tab. Semua jam zona waktu aplikasi %s (%s). Stream key tersimpan terenkripsi dan hanya tampil 4 karakter terakhirnya.",
		page.Timezone, page.TZLabel)
	data.Live = page
	if msg := q.Get("pesan"); msg != "" {
		data.Notice = truncateRunes(msg, 1200)
	}
	if msg := q.Get("galat"); msg != "" {
		data.Error = truncateRunes(msg, 1200)
	}
	s.render(w, http.StatusOK, "live", "layout", data)
}

func parseFolderParam(q url.Values) int64 {
	n, err := strconv.ParseInt(q.Get("folder"), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func (s *Server) buildStreamingPage(csrf, tab string, q url.Values) (*livePageData, error) {
	loc, tz, err := s.scheduler.Location()
	if err != nil {
		return nil, err
	}
	now := s.scheduler.Now()
	page := &livePageData{
		Tab: tab, Timezone: tz, TZLabel: timezoneLabel(tz),
		Search:   strings.TrimSpace(q.Get("cari")),
		Mode:     q.Get("mode"),
		Sort:     q.Get("urut"),
		View:     q.Get("tampilan"),
		FolderID: parseFolderParam(q),
		DaysFull: dayOptionsFull(127),
	}
	if !streams.ValidPlayMode(page.Mode) {
		page.Mode = ""
	}
	switch page.Sort {
	case "terbaru", "terlama", "nama-az", "nama-za":
	default:
		page.Sort = "terbaru"
	}
	if page.View != "grid" && page.View != "list" {
		page.View = "grid"
	}
	page.DefaultOnce = now.In(loc).AddDate(0, 0, 1).Format("2006-01-02T15:04")
	page.DefaultStop = now.In(loc).Add(time.Hour).Format("2006-01-02T15:04")

	streamList, err := s.streams.List()
	if err != nil {
		return nil, err
	}
	dests, err := s.destinations.List()
	if err != nil {
		return nil, err
	}
	page.Destinations = dests
	// Bookmark lama ?tab=aktif&sub=tujuan membuka tab Tujuan.
	if q.Get("sub") == "tujuan" && tab == tabAktif {
		tab = tabTujuan
		page.Tab = tab
	}
	page.DestTotal = len(dests)
	folders, err := s.streams.ListLiveFolders()
	if err != nil {
		return nil, err
	}
	// Folder tak dikenal (bookmark lama/folder sudah terhapus)
	// direset ke Semua Sesi: tanpa ini dropdown menampilkan
	// Semua Sesi padahal daftar terfilter folder hantu dan
	// memilih Semua Sesi lagi tidak memicu change (terjebak).
	if page.FolderID > 0 {
		dikenal := false
		for _, f := range folders {
			if f.ID == page.FolderID {
				dikenal = true
				break
			}
		}
		if !dikenal {
			page.FolderID = 0
		}
	}
	totalEntries, err := s.streams.TotalLiveEntries()
	if err != nil {
		return nil, err
	}
	page.TotalSesi = totalEntries
	for _, f := range folders {
		page.Folders = append(page.Folders, folderView{
			LiveFolder: f,
			Active:     page.FolderID == f.ID,
			Href:       liveTabURL(tab, page, f.ID),
		})
	}
	page.DestinationsPage, page.DestPage, page.DestTotalPages =
		paginateSlice(dests, halamanParamNama(q, "halaman_tujuan"))
	destHref := func(halaman int) string {
		return liveURL(tabTujuan, page, page.FolderID, page.View, 0) +
			"&halaman_tujuan=" + strconv.Itoa(halaman)
	}
	if page.DestPage > 1 {
		page.DestPrevHref = destHref(page.DestPage - 1)
	}
	if page.DestPage < page.DestTotalPages {
		page.DestNextHref = destHref(page.DestPage + 1)
	}
	destByID := map[int64]destinations.Destination{}
	for _, d := range dests {
		destByID[d.ID] = d
	}
	scheduleList, err := s.scheduler.List()
	if err != nil {
		return nil, err
	}
	runsTotal, err := s.streams.CountRuns()
	if err != nil {
		return nil, err
	}

	// Video + folder video untuk picker Manual Video.
	videos, err := s.assets.ListAssets(assets.KindVideo, nil, false)
	if err != nil {
		return nil, err
	}
	videoFolders, err := s.assets.ListFolders(assets.KindVideo)
	if err != nil {
		return nil, err
	}
	folderName := map[int64]string{}
	for _, f := range videoFolders {
		folderName[f.ID] = f.Name
		page.VideoFolders = append(page.VideoFolders,
			streamOption{ID: f.ID, Label: f.Name})
	}
	usedAssets, err := s.assets.UsedAssetIDs()
	if err != nil {
		return nil, err
	}
	thumbByAsset := map[int64]string{}
	for _, a := range videos {
		if a.ThumbnailPath != "" {
			thumbByAsset[a.ID] = fmt.Sprintf("/aset/%d/thumbnail", a.ID)
		}
		meta := ""
		switch {
		case a.ProbeStatus == "memproses":
			meta = "MEMPROSES"
		case a.Readiness != "ready":
			meta = "BELUM READY"
		default:
			meta = "READY"
		}
		if a.Width != nil && a.Height != nil {
			meta += fmt.Sprintf(" · %d×%d", *a.Width, *a.Height)
		}
		var fid int64
		if a.FolderID != nil {
			fid = *a.FolderID
		}
		page.Videos = append(page.Videos, videoOption{
			ID: a.ID, Name: a.Name, FolderID: fid,
			FolderName: folderName[fid], ThumbURL: thumbByAsset[a.ID],
			Meta: meta, Used: usedAssets[a.ID],
		})
	}
	playlists, err := s.playlists.List()
	if err != nil {
		return nil, err
	}
	thumbByPlaylist := map[int64]string{}
	for _, p := range playlists {
		for _, it := range p.Items {
			if it.ThumbnailPath != "" {
				thumbByPlaylist[p.ID] = fmt.Sprintf("/aset/%d/thumbnail", it.AssetID)
				break
			}
		}
		if p.Kind != "video" && p.Kind != "muxing" {
			continue
		}
		kindLabel := "Video"
		isi := fmt.Sprintf("%d video", len(p.Items))
		if p.Kind == "muxing" {
			kindLabel = "Muxing"
			isi = fmt.Sprintf("%d Video • %d Audio", len(p.Items), len(p.AudioItems))
		}
		page.Playlists = append(page.Playlists, playlistOption{
			ID: p.ID, Kind: p.Kind,
			Label: fmt.Sprintf("%s (%s) — %s", p.Name, kindLabel, isi),
		})
	}
	if page.TitleOpts, err = s.grupOptions("judul"); err != nil {
		return nil, err
	}
	if page.ThumbOpts, err = s.grupOptions("thumbnail"); err != nil {
		return nil, err
	}
	if page.YTChannels, err = s.youtube.ListChannels(); err != nil {
		return nil, err
	}
	page.YTCategories = youtube.Categories
	page.YTAdsIntervals = youtube.AdsIntervals
	images, err := s.assets.ListAssets(assets.KindGambar, nil, false)
	if err != nil {
		return nil, err
	}
	for _, a := range images {
		page.ImageOpts = append(page.ImageOpts,
			streamOption{ID: a.ID, Label: a.Name})
	}

	hasSchedule := map[int64]bool{}
	for _, sch := range scheduleList {
		hasSchedule[sch.StreamID] = true
	}
	streamByID := map[int64]streams.Stream{}
	for _, st := range streamList {
		streamByID[st.ID] = st
	}

	// Kartu sesi (tab Aktif): yang aktif/gagal selalu tampil;
	// yang berhenti hanya bila tidak punya jadwal (sesi manual),
	// sesi terjadwal tempatnya di tab Terjadwal sampai live.
	search := strings.ToLower(page.Search)
	matchSearch := func(texts ...string) bool {
		if search == "" {
			return true
		}
		for _, t := range texts {
			if strings.Contains(strings.ToLower(t), search) {
				return true
			}
		}
		return false
	}
	liveCount := 0
	for _, st := range streamList {
		snap, err := s.engine.Snapshot(st.ID)
		if err != nil && !errors.Is(err, engine.ErrNotFound) {
			return nil, err
		}
		if snap.Status.Active() {
			liveCount++
		}
		if !snap.Status.Active() && snap.Status != engine.StatusFailed && hasSchedule[st.ID] {
			continue
		}
		if page.FolderID > 0 && st.FolderID != page.FolderID {
			continue
		}
		if page.Mode != "" && st.PlayMode != page.Mode {
			continue
		}
		if !matchSearch(st.Name, st.SourceLabel, st.DestinationName) {
			continue
		}
		label, class := statusLabel(snap.Status)
		view := streamView{
			Stream: st, Status: string(snap.Status),
			StatusLabel: label, StatusClass: class,
			Active: snap.Status.Active(), Meta: snapshotMeta(snap),
			LastError: snap.LastError, Log: logTail(snap),
			PlatformLabel: destinations.PlatformLabel(st.Platform),
			HasSchedule:   hasSchedule[st.ID],
			OwnerLabel:    "Manual",
		}
		if d, ok := destByID[st.DestinationID]; ok {
			view.KeyMasked = d.KeyMasked
		}
		view.YouTube = st.YouTube.Enabled
		view.YouTubeChannel = st.YouTubeChannelName
		view.YouTubeVideoID = snap.YouTubeVideoID
		if view.YouTube && view.KeyMasked == "" {
			view.KeyMasked = "API"
		}
		if snap.Owner == engine.OwnerJadwal {
			view.OwnerLabel = "Jadwal"
		}
		if snap.StartedAt != nil && snap.Status.Active() {
			view.StartedLabel = formatAppTimeT(*snap.StartedAt, loc)
			view.TimerSeconds = int64(snap.Uptime / time.Second)
		}
		view.StopLabel = stopLabel(st, snap, scheduleList, loc)
		if st.AssetID != nil {
			view.AssetIDVal = *st.AssetID
			view.ThumbURL = thumbByAsset[*st.AssetID]
		}
		if len(st.ManualVideoIDs) > 0 {
			view.ThumbURL = thumbByAsset[st.ManualVideoIDs[0]]
		}
		if st.PlaylistID != nil {
			view.PlaylistVal = *st.PlaylistID
			view.ThumbURL = thumbByPlaylist[*st.PlaylistID]
		}
		warnings, err := s.streams.Warnings(st.ID)
		if err != nil {
			return nil, err
		}
		view.Warnings = warnings
		view.WarningsHash = warningsHash(warnings)
		page.Streams = append(page.Streams, view)
	}
	sortStreamViews(page.Streams, page.Sort)
	halaman := halamanParam(q)
	totalAktif := len(page.Streams)
	if tab == tabAktif {
		page.Streams, page.Page, page.TotalPages = paginateSlice(page.Streams, halaman)
		page.TotalItems = totalAktif
	}

	// Kartu terjadwal.
	jadwalPage, err := s.buildJadwalPage(csrf)
	if err != nil {
		return nil, err
	}
	jadwalByID := map[int64]jadwalView{}
	for _, jv := range jadwalPage.Schedules {
		jadwalByID[jv.ID] = jv
	}
	for _, sch := range scheduleList {
		st := streamByID[sch.StreamID]
		effectiveMode := sch.PlayMode
		if effectiveMode == "" {
			effectiveMode = st.PlayMode
		}
		if page.FolderID > 0 && sch.FolderID != page.FolderID {
			continue
		}
		if page.Mode != "" && effectiveMode != page.Mode {
			continue
		}
		if !matchSearch(sch.StreamName, st.SourceLabel, st.DestinationName) {
			continue
		}
		jv := jadwalByID[sch.ID]
		card := jadwalCard{
			jadwalView: jv, StreamName: sch.StreamName,
			SourceLabel:   st.SourceLabel,
			PlatformLabel: destinations.PlatformLabel(st.Platform),
			FolderID:      sch.FolderID,
			Paused:        !sch.Enabled,
			NextLabel:     jv.NextRun,
		}
		if d, ok := destByID[st.DestinationID]; ok {
			card.KeyMasked = d.KeyMasked
			card.EditPlatform = d.Platform
			card.EditURL = d.RTMPURL
			card.EditDestLabel = fmt.Sprintf("%s (%s, key %s)",
				d.Name, destinations.PlatformLabel(d.Platform), d.KeyMasked)
		}
		card.EditSourceLabel = st.SourceLabel
		switch {
		case len(st.ManualVideoIDs) > 0:
			card.EditSourceKind = "manual"
		case st.PlaylistID != nil:
			card.EditSourceKind = "playlist"
		default:
			card.EditSourceKind = "video"
		}
		if st.PlaylistID != nil {
			card.ThumbURL = thumbByPlaylist[*st.PlaylistID]
			card.EditPlaylist = *st.PlaylistID
		}
		if st.AssetID != nil && card.ThumbURL == "" {
			card.ThumbURL = thumbByAsset[*st.AssetID]
		}
		switch {
		case sch.Kind == scheduler.KindSekali:
			card.Recurrence = "Sekali Jalan"
			card.EditTipe = "sekali"
			card.EditOnce = jv.Form.OnceValue
		case sch.Days == 127:
			card.Recurrence = "Setiap Hari"
			card.EditTipe = "setiap-hari"
			card.EditClock = sch.StartTime
		default:
			card.Recurrence = scheduler.DaysLabel(sch.Days)
			card.EditTipe = "hari-tertentu"
			card.EditClock = sch.StartTime
		}
		card.EditNama = st.Name
		card.EditDays = dayOptionsFull(sch.Days)
		card.EditDuration = sch.DurationMinutes
		switch sch.DurationMinutes {
		case 60, 120, 180, 360, 720, 1440:
		default:
			card.EditDurationCustom = true
		}
		card.EditTitleID = sch.TitlePlaylistID
		card.EditThumbID = sch.ThumbnailPlaylistID
		card.EditTitleDisabled = sch.TitleGroupDisabled
		card.EditThumbDisabled = sch.ThumbnailGroupDisabled
		card.YouTube = st.YouTube.Enabled
		card.YouTubeChannel = st.YouTubeChannelName
		card.EditYT = st.YouTube
		if st.YouTube.MadeForKids != nil {
			if *st.YouTube.MadeForKids {
				card.EditYTKids = "ya"
			} else {
				card.EditYTKids = "tidak"
			}
		}
		if card.YouTube {
			card.KeyMasked = "API"
			card.EditPlatform = destinations.PlatformYouTube
			card.EditDestLabel = "YouTube API · " + st.YouTubeChannelName
		}
		// Mode efektif apa adanya, termasuk Loop/Acak: edit
		// jadwal tidak menurunkannya jadi Loop/Urut.
		card.EditMode = effectiveMode
		page.Schedules = append(page.Schedules, card)
	}
	sortJadwalCards(page.Schedules, page.Sort)
	if tab == tabTerjadwal {
		page.TotalItems = len(page.Schedules)
		page.Schedules, page.Page, page.TotalPages = paginateSlice(page.Schedules, halaman)
	}

	// Riwayat berfilter + pagination.
	riwayatPage := halaman
	if tab == tabRiwayat {
		page.Page = riwayatPage
	}
	runs, total, err := s.streams.RunsFiltered(streams.RunsQuery{
		Search: page.Search, PlayMode: page.Mode,
		FolderID: page.FolderID, Sort: page.Sort,
		Limit: riwayatPerPage, Offset: (riwayatPage - 1) * riwayatPerPage,
	})
	if err != nil {
		return nil, err
	}
	page.TotalRuns = total
	if tab == tabRiwayat {
		page.TotalItems = total
		page.TotalPages = (total + riwayatPerPage - 1) / riwayatPerPage
		if page.TotalPages < 1 {
			page.TotalPages = 1
		}
		if page.Page > page.TotalPages && total > 0 {
			page.Page = page.TotalPages
			runs, total, err = s.streams.RunsFiltered(streams.RunsQuery{
				Search: page.Search, PlayMode: page.Mode,
				FolderID: page.FolderID, Sort: page.Sort,
				Limit: riwayatPerPage, Offset: (page.Page - 1) * riwayatPerPage,
			})
			if err != nil {
				return nil, err
			}
			page.TotalRuns = total
			page.TotalItems = total
		}
	}
	if page.Page > 1 {
		page.PrevPage = page.Page - 1
	}
	if page.Page < page.TotalPages {
		page.NextPage = page.Page + 1
	}
	for _, run := range runs {
		page.Runs = append(page.Runs, s.runCard(run, loc, now, streamByID))
	}

	page.TabAktifHref = liveURL(tabAktif, page, page.FolderID, page.View, 0)
	page.TabTerjadwalHref = liveURL(tabTerjadwal, page, page.FolderID, page.View, 0)
	page.TabRiwayatHref = liveURL(tabRiwayat, page, page.FolderID, page.View, 0)
	page.TabTujuanHref = liveURL(tabTujuan, page, page.FolderID, page.View, 0)
	page.ViewGridHref = liveURL(tab, page, page.FolderID, "grid", 0)
	page.ViewListHref = liveURL(tab, page, page.FolderID, "list", 0)
	page.SemuaFolderHref = liveURL(tab, page, 0, page.View, 0)
	if page.PrevPage > 0 {
		page.PrevPageHref = liveURL(tab, page, page.FolderID, page.View, page.PrevPage)
	}
	if page.NextPage > 0 {
		page.NextPageHref = liveURL(tab, page, page.FolderID, page.View, page.NextPage)
	}
	page.Stats = liveStats{
		Total: len(streamList), Sedang: liveCount,
		Terjadwal: len(scheduleList), Riwayat: runsTotal,
	}
	return page, nil
}

func liveTabURL(tab string, page *livePageData, folderID int64) string {
	return liveURL(tab, page, folderID, page.View, 0)
}

// liveURL URL halaman Live yang membawa filter (cari/mode/urut),
// tampilan, dan folder sekarang. tampilan selalu ditulis eksplisit
// supaya pilihan grid/list yang tersimpan tidak menimpa navigasi
// ini; halaman 0 = halaman pertama (tanpa parameter).
func liveURL(tab string, page *livePageData, folderID int64,
	view string, halaman int) string {
	q := url.Values{}
	q.Set("tab", tab)
	if page.Search != "" {
		q.Set("cari", page.Search)
	}
	if page.Mode != "" {
		q.Set("mode", page.Mode)
	}
	if page.Sort != "" && page.Sort != "terbaru" {
		q.Set("urut", page.Sort)
	}
	if view != "" {
		q.Set("tampilan", view)
	}
	if folderID > 0 {
		q.Set("folder", strconv.FormatInt(folderID, 10))
	}
	if halaman > 1 {
		q.Set("halaman", strconv.Itoa(halaman))
	}
	return "/live?" + q.Encode()
}

// stopLabel keterangan stop kartu aktif: manual, akhir jendela
// jadwal, atau waktu Ubah Stop yang sudah diatur.
func stopLabel(st streams.Stream, snap engine.Snapshot,
	schedules []scheduler.Schedule, loc *time.Location) string {
	if !snap.Status.Active() {
		return ""
	}
	if st.StopAt != "" && st.StopRunID == snap.RunID {
		if t, err := time.Parse(time.RFC3339, st.StopAt); err == nil {
			return "Stop diubah ke " + formatAppTimeT(t, loc)
		}
	}
	if snap.ScheduleID != nil {
		for _, sch := range schedules {
			if sch.ID == *snap.ScheduleID && sch.WindowEndAt != nil {
				return "Stop jadwal " + formatAppTimeT(*sch.WindowEndAt, loc)
			}
		}
		return "Stop jadwal"
	}
	return "Stop manual"
}

func sortStreamViews(list []streamView, sortMode string) {
	less := func(i, j int) bool {
		a, b := list[i], list[j]
		if a.Active != b.Active {
			return a.Active // yang live selalu di atas
		}
		switch sortMode {
		case "terlama":
			return a.CreatedAt < b.CreatedAt
		case "nama-az":
			return strings.ToLower(a.Name) < strings.ToLower(b.Name)
		case "nama-za":
			return strings.ToLower(a.Name) > strings.ToLower(b.Name)
		default:
			return a.CreatedAt > b.CreatedAt
		}
	}
	sort.SliceStable(list, less)
}

func sortJadwalCards(list []jadwalCard, sortMode string) {
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		switch sortMode {
		case "nama-az":
			return strings.ToLower(a.StreamName) < strings.ToLower(b.StreamName)
		case "nama-za":
			return strings.ToLower(a.StreamName) > strings.ToLower(b.StreamName)
		case "terlama":
			// Run berikutnya paling jauh / tidak ada di atas.
			if (a.NextRunAt == nil) != (b.NextRunAt == nil) {
				return a.NextRunAt == nil
			}
			if a.NextRunAt != nil && b.NextRunAt != nil {
				return a.NextRunAt.After(*b.NextRunAt)
			}
			return a.ID < b.ID
		default: // terbaru: run berikutnya terdekat dulu
			if (a.NextRunAt == nil) != (b.NextRunAt == nil) {
				return a.NextRunAt != nil
			}
			if a.NextRunAt != nil && b.NextRunAt != nil {
				return a.NextRunAt.Before(*b.NextRunAt)
			}
			return a.ID > b.ID
		}
	})
}

// runCard satu kartu riwayat dari baris runs.
func (s *Server) runCard(run streams.Run, loc *time.Location, now time.Time,
	streamByID map[int64]streams.Stream) runView {
	view := runView{
		ID: run.ID, StreamName: run.StreamName,
		Deleted: run.StreamID == nil, FolderID: run.FolderID,
		Started: formatAppTime(run.StartedAt, loc),
		Reason:  run.Reason, Warning: run.Warning,
		Result: run.Result, SourceLabel: run.SourceLabel,
	}
	if view.StreamName == "" {
		view.StreamName = "(tanpa nama)"
	}
	if run.StreamID != nil {
		view.StreamIDVal = *run.StreamID
	}
	if run.Platform != "" {
		view.PlatformLabel = destinations.PlatformLabel(run.Platform)
	}
	view.YouTubeVideoID = run.YouTubeVideoID
	view.YouTubeChannel = run.YouTubeChannelName
	if run.PlayMode != "" {
		view.ModeLabel = streams.PlayModeLabel(run.PlayMode)
	}
	if run.Owner == engine.OwnerJadwal {
		view.OwnerLabel = "Jadwal"
	} else {
		view.OwnerLabel = "Manual"
	}
	started, _ := time.Parse(time.RFC3339, run.StartedAt)
	switch run.Result {
	case "":
		view.ResultLabel = "Berjalan"
		view.ResultClass = "badge-ready"
		view.Finished = "—"
		view.Duration = "berjalan " + humanClock(now.Sub(started))
	case "selesai":
		view.ResultLabel = "Selesai"
		view.ResultClass = "badge-ready"
	case "dihentikan":
		view.ResultLabel = "Dihentikan"
	case "gagal":
		view.ResultLabel = "Gagal"
		view.ResultClass = "badge-belum"
	case "dilewati":
		view.ResultLabel = "Dilewati"
		view.ResultClass = "badge-proses"
	default:
		view.ResultLabel = run.Result
	}
	if run.FinishedAt != "" {
		view.Finished = formatAppTime(run.FinishedAt, loc)
		if finished, err := time.Parse(time.RFC3339, run.FinishedAt); err == nil {
			view.Duration = humanClock(finished.Sub(started))
		}
	}
	// Reaktivasi/Jadwal Ulang hanya untuk run selesai yang sesinya
	// masih ada.
	if run.Result != "" && run.StreamID != nil {
		if st, ok := streamByID[*run.StreamID]; ok {
			view.CanReactivate = true
			view.ModeVal = st.PlayMode
			view.DestLabel = st.DestinationName
			if warnings, err := s.streams.Warnings(st.ID); err == nil {
				view.Warnings = warnings
				view.WarningsHash = warningsHash(warnings)
			}
		}
	}
	return view
}
