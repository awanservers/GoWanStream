package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/awanservers/GoWanStream/internal/assets"
)

// Halaman + API aset (Task 4). Semua POST wajib auth + CSRF (form:
// field csrf_token; API fetch: header X-CSRF-Token).

func (s *Server) registerAssetRoutes(mux *http.ServeMux) {
	auth := func(h http.HandlerFunc) http.Handler { return s.requireAuth(h) }
	api := func(h http.HandlerFunc) http.Handler { return s.requireAuthAPI(h) }
	mux.Handle("GET /aset", auth(s.assetPage))
	mux.Handle("GET /aset/{id}/thumbnail", auth(s.assetThumbnail))
	mux.Handle("GET /aset/{id}/gambar", auth(s.assetGambar))
	mux.Handle("GET /aset/{id}/file", auth(s.assetFile))
	mux.Handle("POST /aset/bulk", auth(s.assetBulk))
	mux.Handle("POST /aset/import", auth(s.assetImportCreate))
	mux.Handle("POST /aset/import/{id}/tutup", auth(s.importDismiss))
	mux.Handle("GET /api/aset/import", api(s.assetImportList))
	mux.Handle("POST /aset/folder", auth(s.folderCreate))
	mux.Handle("POST /aset/folder/{id}/rename", auth(s.folderRename))
	mux.Handle("POST /aset/folder/{id}/hapus", auth(s.folderDelete))
	mux.Handle("POST /aset/{id}/rename", auth(s.assetRename))
	mux.Handle("POST /aset/{id}/pindah", auth(s.assetMove))
	mux.Handle("POST /aset/{id}/hapus", auth(s.assetDelete))
	mux.Handle("POST /aset/{id}/probe-ulang", auth(s.assetReprobe))
	mux.Handle("POST /aset/pemberitahuan/{id}/tutup", auth(s.noticeDismiss))
	mux.Handle("POST /api/aset/upload/init", api(s.uploadInit))
	mux.Handle("GET /api/aset/upload/{id}", api(s.uploadStatus))
	mux.Handle("POST /api/aset/upload/{id}/chunk", api(s.uploadChunk))
	mux.Handle("POST /api/aset/upload/{id}/complete", api(s.uploadComplete))
	mux.Handle("POST /api/aset/upload/{id}/abort", api(s.uploadAbort))
	mux.Handle("GET /api/aset/{id}", api(s.assetStatus))
}

// ---------- view model ----------

type asetTab struct {
	Kind   string
	Label  string
	Count  int
	Active bool
}

type asetFolderView struct {
	ID       int64
	Name     string
	Count    int
	SizeText string
	DateText string
	Active   bool
}

type asetRow struct {
	ID          int64
	Name        string
	BaseName    string
	Ext         string
	Meta        string
	SizeText    string
	ResText     string
	BitrateText string
	DimText     string
	DateText    string
	Badge       string // "MEMPROSES" | "READY" | "BELUM READY"
	BadgeClass  string
	Reason      string
	ThumbURL    string
	FolderID    int64 // 0 = tanpa folder
	ProbeUlang  bool  // masih memproses: tombol Periksa ulang tampil
	Used        bool  // TERKUNCI SEDANG DIPAKAI
}

type noticeView struct {
	ID      int64
	Name    string
	Message string
	Date    string // tanggal+jam zona aplikasi
}

type importView struct {
	ID          int64
	URL         string
	Status      string
	StatusLabel string
	BadgeClass  string
	Message     string
	Date        string
	Active      bool // antre/jalan: JS polling status
}

type asetPageData struct {
	Kind            string
	Tabs            []asetTab
	Folders         []asetFolderView
	Mode            string // root | folder | luar | cari
	FolderFilter    string // "" root | "0" luar | id
	FolderName      string
	SelectedID      int64
	Assets          []asetRow
	Total           int
	Offset          int // mulai: posisi chunk ini di daftar
	Shown           int // Offset + jumlah kartu chunk ini
	HasMore         bool
	MoreURL         string
	Search          string
	Sort            string
	View            string // grid | list | detail
	Notices         []noticeView
	Imports         []importView
	HasActiveImport bool
	MaxUploadText   string
	Accept          string
	FormatsText     string
	KindLabel       string
}

func kindLabel(kind string) string {
	switch kind {
	case assets.KindVideo:
		return "Video"
	case assets.KindAudio:
		return "Audio"
	default:
		return "Gambar"
	}
}

func acceptFor(kind string) string {
	exts := assets.UploadExts(kind)
	for i, e := range exts {
		exts[i] = "." + e
	}
	return strings.Join(exts, ",")
}

func formatsText(kind string) string {
	exts := assets.UploadExts(kind)
	for i, e := range exts {
		exts[i] = strings.ToUpper(e)
	}
	return strings.Join(exts, ", ")
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

func humanDuration(sec float64) string {
	total := int64(sec + 0.5)
	h, m, s := total/3600, (total%3600)/60, total%60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}

const asetPageSize = 24

func (s *Server) assetPage(w http.ResponseWriter, r *http.Request) {
	// Bookmark lama segmented: ?view=koleksi membuka menu Playlist.
	if r.URL.Query().Get("view") == "koleksi" {
		http.Redirect(w, r, "/playlist", http.StatusSeeOther)
		return
	}
	sess := sessionFrom(r)
	q := r.URL.Query()
	kind := q.Get("jenis")
	if !assets.ValidKind(kind) {
		kind = assets.KindVideo
	}
	sortOrder := q.Get("urut")
	if !assets.ValidSort(sortOrder) {
		sortOrder = assets.SortTerbaru
	}
	view := q.Get("tampilan")
	if view != "grid" && view != "list" && view != "detail" {
		view = "grid"
	}
	if kind == assets.KindAudio && view == "detail" {
		view = "grid" // audio grid/list saja (audit panel acuan)
	}
	search := strings.TrimSpace(q.Get("cari"))
	if len([]rune(search)) > 100 {
		search = string([]rune(search)[:100])
	}
	// Pagination offset: tiap chunk asetPageSize kartu, load-more
	// mengambil chunk berikutnya (mulai=24, 48, ...) dan JS
	// menempelkannya ke daftar. Tanpa cap total: file ke-601 dan
	// seterusnya tetap terjangkau, render per chunk tetap ringan
	// berapa pun besar perpustakaannya. (Param lama batas= tidak
	// dipakai lagi; chunk pertama selalu asetPageSize.)
	offset := 0
	if n, err := strconv.Atoi(q.Get("mulai")); err == nil && n > 0 {
		offset = n
	}

	counts, err := s.assets.Counts()
	if err != nil {
		s.serverError(w, err)
		return
	}
	folders, err := s.assets.ListFolders(kind)
	if err != nil {
		s.serverError(w, err)
		return
	}
	used, err := s.assets.UsedAssetIDs()
	if err != nil {
		s.serverError(w, err)
		return
	}
	loc := time.UTC
	if tz, err := s.settings.Timezone(); err == nil {
		if l, err := time.LoadLocation(tz); err == nil {
			loc = l
		}
	}

	// Mode halaman: root (folder + file di luar folder), dalam
	// folder (breadcrumb), luar saja (folder=0 lama), atau hasil
	// pencarian lintas folder.
	mode := "root"
	folderParam := q.Get("folder")
	var folderID *int64
	filterFolder := true // root/luar: tanpa folder saja
	var selected *assets.Folder
	if search != "" {
		mode = "cari"
		filterFolder = false
		folderParam = ""
	} else if folderParam == "0" {
		mode = "luar"
	} else if folderParam != "" {
		if id, err := strconv.ParseInt(folderParam, 10, 64); err == nil && id > 0 {
			for i := range folders {
				if folders[i].ID == id {
					selected = &folders[i]
					folderID = &id
					mode = "folder"
					break
				}
			}
		}
		if selected == nil {
			// Folder beda jenis / tidak ada: kembali ke root,
			// bukan daftar kosong yang membingungkan.
			folderParam = ""
			mode = "root"
		}
	}
	list, total, err := s.assets.ListAssetsQuery(assets.ListQuery{
		Kind: kind, FolderID: folderID, FilterFolder: filterFolder,
		Search: search, Sort: sortOrder, Limit: asetPageSize, Offset: offset,
	})
	if err != nil {
		s.serverError(w, err)
		return
	}
	if total > 0 && offset >= total {
		// mulai melewati akhir (mis. file terhapus): mundur ke
		// chunk terakhir, bukan halaman kosong yang membingungkan.
		offset = (total - 1) / asetPageSize * asetPageSize
		list, total, err = s.assets.ListAssetsQuery(assets.ListQuery{
			Kind: kind, FolderID: folderID, FilterFolder: filterFolder,
			Search: search, Sort: sortOrder, Limit: asetPageSize, Offset: offset,
		})
		if err != nil {
			s.serverError(w, err)
			return
		}
	}
	notices, err := s.assets.Notices(5)
	if err != nil {
		s.serverError(w, err)
		return
	}
	imports, err := s.assets.ListImportJobsDisplay()
	if err != nil {
		s.serverError(w, err)
		return
	}
	maxUpload, err := s.settings.MaxUploadBytes()
	if err != nil {
		s.serverError(w, err)
		return
	}

	page := &asetPageData{
		Kind: kind, Mode: mode, FolderFilter: folderParam,
		Search: search, Sort: sortOrder, View: view,
		Total: total, Offset: offset, Shown: offset + len(list),
		HasMore:       total > offset+len(list),
		MaxUploadText: humanBytes(maxUpload),
		Accept:        acceptFor(kind),
		FormatsText:   formatsText(kind),
		KindLabel:     kindLabel(kind),
	}
	if page.HasMore {
		more := url.Values{}
		more.Set("jenis", kind)
		if folderParam != "" {
			more.Set("folder", folderParam)
		}
		if search != "" {
			more.Set("cari", search)
		}
		more.Set("urut", sortOrder)
		more.Set("tampilan", view)
		more.Set("mulai", strconv.Itoa(offset+asetPageSize))
		page.MoreURL = "/aset?" + more.Encode()
	}
	for _, n := range notices {
		page.Notices = append(page.Notices, noticeView{
			ID: n.ID, Name: n.Name, Message: n.Message,
			Date: formatNoticeDate(n.CreatedAt, loc),
		})
	}
	for _, j := range imports {
		iv := importView{
			ID: j.ID, URL: j.URL, Status: j.Status, Message: j.Message,
			Date: formatNoticeDate(j.CreatedAt, loc),
		}
		switch j.Status {
		case "antre":
			iv.StatusLabel, iv.BadgeClass, iv.Active = "ANTRE", "badge-proses", true
		case "jalan":
			iv.StatusLabel, iv.BadgeClass, iv.Active = "MENGUNDUH", "badge-proses", true
		case "selesai":
			iv.StatusLabel, iv.BadgeClass = "SELESAI", "badge-ready"
		default:
			iv.StatusLabel, iv.BadgeClass = "GAGAL", "badge-belum"
		}
		if iv.Active {
			page.HasActiveImport = true
		}
		page.Imports = append(page.Imports, iv)
	}
	for _, k := range []string{assets.KindVideo, assets.KindAudio, assets.KindGambar} {
		label := kindLabel(k)
		if k == assets.KindGambar {
			label = "Images"
		}
		page.Tabs = append(page.Tabs, asetTab{
			Kind: k, Label: label, Count: counts[k], Active: k == kind,
		})
	}
	for _, f := range folders {
		page.Folders = append(page.Folders, asetFolderView{
			ID: f.ID, Name: f.Name, Count: f.Count,
			SizeText: humanBytes(f.SizeBytes),
			DateText: formatDateShort(f.CreatedAt, loc),
			Active:   selected != nil && selected.ID == f.ID,
		})
	}
	if selected != nil {
		page.FolderName = selected.Name
		page.SelectedID = selected.ID
	}
	for _, a := range list {
		page.Assets = append(page.Assets, asetRowView(a, used[a.ID], loc))
	}

	data := s.baseData("aset", sess)
	data.Title = "Aset"
	data.Heading = "Aset"
	data.Description = "Tempat menyimpan file video, audio, dan gambar untuk live."
	data.Aset = page
	if q.Get("fragmen") == "1" {
		// Chunk load-more untuk ditempel JS ke daftar yang sudah
		// tampil: hanya kartu-kartunya, tanpa layout. Header
		// memberi tahu JS masih ada chunk berikutnya atau tidak.
		w.Header().Set("X-Aset-Shown", strconv.Itoa(page.Shown))
		w.Header().Set("X-Aset-Total", strconv.Itoa(page.Total))
		if page.HasMore {
			w.Header().Set("X-Aset-Has-More", "1")
			w.Header().Set("X-Aset-Next-Mulai", strconv.Itoa(offset+asetPageSize))
		} else {
			w.Header().Set("X-Aset-Has-More", "0")
		}
		s.render(w, http.StatusOK, "aset", "aset-cards", data)
		return
	}
	if msg := r.URL.Query().Get("pesan"); msg != "" {
		data.Notice = truncateRunes(msg, 500)
	}
	if msg := r.URL.Query().Get("galat"); msg != "" {
		data.Error = truncateRunes(msg, 500)
	}
	s.render(w, http.StatusOK, "aset", "layout", data)
}

func asetRowView(a assets.Asset, used bool, loc *time.Location) asetRow {
	row := asetRow{
		ID: a.ID, Name: a.Name, Used: used,
		SizeText: humanBytes(a.SizeBytes),
		DateText: formatNoticeDate(a.CreatedAt, loc),
	}
	{
		var parts []string
		if a.DurationSeconds != nil {
			parts = append(parts, humanDuration(*a.DurationSeconds))
		}
		codecs := a.VideoCodec
		if a.AudioCodec != "" {
			if codecs != "" {
				codecs += " + "
			}
			codecs += a.AudioCodec
		}
		if codecs != "" {
			parts = append(parts, codecs)
		}
		parts = append(parts, row.DateText)
		row.Meta = strings.Join(parts, " · ")
	}
	if ext := extOf(a.Name); ext != "" {
		row.Ext = ext
		row.BaseName = strings.TrimSuffix(a.Name, ext)
	} else {
		row.BaseName = a.Name
	}
	if a.FolderID != nil {
		row.FolderID = *a.FolderID
	}
	if a.Width != nil && a.Height != nil {
		row.ResText = fmt.Sprintf("%d×%d", *a.Width, *a.Height)
		row.DimText = row.ResText
	}
	if a.Bitrate != nil && *a.Bitrate > 0 {
		row.BitrateText = fmt.Sprintf("%.1f Mbps", float64(*a.Bitrate)/1_000_000)
	}
	switch {
	case a.ProbeStatus == "memproses":
		row.Badge, row.BadgeClass = "MEMPROSES", "badge-proses"
		row.ProbeUlang = true
		if a.ReadinessReason != "" {
			row.Reason = a.ReadinessReason
		} else {
			row.Reason = "Sedang diperiksa isinya. Muat ulang halaman sebentar lagi."
		}
	case a.Readiness == "ready":
		row.Badge, row.BadgeClass = "READY", "badge-ready"
	default:
		row.Badge, row.BadgeClass = "BELUM READY", "badge-proses"
		row.Reason = a.ReadinessReason
	}
	if a.ThumbnailPath != "" {
		row.ThumbURL = fmt.Sprintf("/aset/%d/thumbnail", a.ID)
	} else if a.Kind == assets.KindGambar {
		row.ThumbURL = fmt.Sprintf("/aset/%d/gambar", a.ID)
	}
	return row
}

func extOf(name string) string {
	if i := strings.LastIndex(name, "."); i > 0 {
		return name[i:]
	}
	return ""
}

var bulanID = []string{"Jan", "Feb", "Mar", "Apr", "Mei", "Jun",
	"Jul", "Agu", "Sep", "Okt", "Nov", "Des"}

// formatNoticeDate "20 Des 2026, 21.00" di zona aplikasi; timestamp
// DB RFC3339 UTC. Yang tidak terbaca ditampilkan apa adanya.
func formatNoticeDate(createdAt string, loc *time.Location) string {
	t, err := time.Parse(time.RFC3339, createdAt)
	if err != nil {
		return createdAt
	}
	t = t.In(loc)
	return fmt.Sprintf("%d %s %d, %02d.%02d",
		t.Day(), bulanID[t.Month()-1], t.Year(), t.Hour(), t.Minute())
}

// formatDateShort "20 Des 2026" untuk kartu folder.
func formatDateShort(createdAt string, loc *time.Location) string {
	t, err := time.Parse(time.RFC3339, createdAt)
	if err != nil {
		return createdAt
	}
	t = t.In(loc)
	return fmt.Sprintf("%d %s %d", t.Day(), bulanID[t.Month()-1], t.Year())
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) > max {
		return string(r[:max])
	}
	return s
}

// redirectAset kembali ke halaman aset dengan pesan hasil aksi,
// mempertahankan cari/urut/tampilan dari form supaya pilihan
// toolbar user tidak hilang sesudah aksi.
func redirectAset(w http.ResponseWriter, r *http.Request, kind, folder, pesan, galat string) {
	q := url.Values{}
	if assets.ValidKind(kind) {
		q.Set("jenis", kind)
	}
	if folder != "" {
		q.Set("folder", folder)
	}
	if cari := strings.TrimSpace(r.PostFormValue("cari")); cari != "" {
		q.Set("cari", cari)
	}
	if urut := r.PostFormValue("urut"); assets.ValidSort(urut) {
		q.Set("urut", urut)
	}
	if tampilan := r.PostFormValue("tampilan"); tampilan == "grid" ||
		tampilan == "list" || tampilan == "detail" {
		q.Set("tampilan", tampilan)
	}
	if pesan != "" {
		q.Set("pesan", pesan)
	}
	if galat != "" {
		q.Set("galat", galat)
	}
	http.Redirect(w, r, "/aset?"+q.Encode(), http.StatusSeeOther)
}

// formPanel mem-parse form + CSRF; mengembalikan false bila sudah dijawab.
func (s *Server) formPanel(w http.ResponseWriter, r *http.Request) bool {
	return s.formPanelLimit(w, r, maxFormBytes)
}

// formPanelLimit seperti formPanel dengan batas body sendiri
// (form koleksi/bulk beritem banyak).
func (s *Server) formPanelLimit(w http.ResponseWriter, r *http.Request, maxBytes int64) bool {
	if !parseFormLimit(w, r, maxBytes) {
		return false
	}
	return checkSessionCSRF(w, r, sessionFrom(r))
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

func (s *Server) folderCreate(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	kind := r.PostFormValue("jenis")
	folder, err := s.assets.CreateFolder(kind, r.PostFormValue("nama"))
	if err != nil {
		redirectAset(w, r, kind, "", "", err.Error())
		return
	}
	redirectAset(w, r, kind, "",
		fmt.Sprintf("Folder “%s” dibuat.", folder.Name), "")
}

func (s *Server) folderRename(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	kind := r.PostFormValue("jenis")
	id, ok := pathID(r)
	if !ok {
		redirectAset(w, r, kind, "", "", "Folder tidak ditemukan.")
		return
	}
	if err := s.assets.RenameFolder(id, r.PostFormValue("nama")); err != nil {
		redirectAset(w, r, kind, strconv.FormatInt(id, 10), "", err.Error())
		return
	}
	redirectAset(w, r, kind, strconv.FormatInt(id, 10), "Nama folder diganti.", "")
}

func (s *Server) folderDelete(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	kind := r.PostFormValue("jenis")
	id, ok := pathID(r)
	if !ok {
		redirectAset(w, r, kind, "", "", "Folder tidak ditemukan.")
		return
	}
	if err := s.assets.DeleteFolder(id); err != nil {
		redirectAset(w, r, kind, "", "", err.Error())
		return
	}
	redirectAset(w, r, kind, "", "Folder dihapus.", "")
}

func (s *Server) assetRename(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	kind, folder := r.PostFormValue("jenis"), r.PostFormValue("folder")
	id, ok := pathID(r)
	if !ok {
		redirectAset(w, r, kind, folder, "", "Aset tidak ditemukan.")
		return
	}
	if err := s.assets.RenameAsset(id, r.PostFormValue("nama")); err != nil {
		redirectAset(w, r, kind, folder, "", err.Error())
		return
	}
	redirectAset(w, r, kind, folder, "Nama aset diganti.", "")
}

func (s *Server) assetMove(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	kind, folder := r.PostFormValue("jenis"), r.PostFormValue("folder")
	id, ok := pathID(r)
	if !ok {
		redirectAset(w, r, kind, folder, "", "Aset tidak ditemukan.")
		return
	}
	var target *int64
	if v := r.PostFormValue("folder_id"); v != "" && v != "0" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			redirectAset(w, r, kind, folder, "", "Folder tujuan tidak valid.")
			return
		}
		target = &n
	}
	if err := s.assets.MoveAsset(id, target); err != nil {
		redirectAset(w, r, kind, folder, "", err.Error())
		return
	}
	redirectAset(w, r, kind, folder, "Aset dipindah.", "")
}

func (s *Server) assetDelete(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	kind, folder := r.PostFormValue("jenis"), r.PostFormValue("folder")
	id, ok := pathID(r)
	if !ok {
		redirectAset(w, r, kind, folder, "", "Aset tidak ditemukan.")
		return
	}
	asset, err := s.assets.GetAsset(id)
	if err != nil {
		redirectAset(w, r, kind, folder, "", "Aset tidak ditemukan.")
		return
	}
	if err := s.assets.DeleteAsset(id); err != nil {
		redirectAset(w, r, kind, folder, "", err.Error())
		return
	}
	redirectAset(w, r, kind, folder,
		fmt.Sprintf("Aset “%s” dihapus.", asset.Name), "")
}

// assetReprobe mengantrekan ulang probe aset yang masih memproses
// (jalan keluar sesudah error probe transien, mis. ffmpeg baru
// dipasang), tanpa upload ulang.
func (s *Server) assetReprobe(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	kind, folder := r.PostFormValue("jenis"), r.PostFormValue("folder")
	id, ok := pathID(r)
	if !ok {
		redirectAset(w, r, kind, folder, "", "Aset tidak ditemukan.")
		return
	}
	if err := s.assets.Reprobe(id); err != nil {
		redirectAset(w, r, kind, folder, "", err.Error())
		return
	}
	redirectAset(w, r, kind, folder,
		"Aset diantrekan untuk diperiksa ulang. Muat ulang halaman sebentar lagi.", "")
}

// noticeDismiss menutup satu pemberitahuan upload ditolak.
func (s *Server) noticeDismiss(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	kind := r.PostFormValue("jenis")
	id, ok := pathID(r)
	if !ok {
		redirectAset(w, r, kind, "", "", "Pemberitahuan tidak ditemukan.")
		return
	}
	if err := s.assets.DismissNotice(id); err != nil {
		redirectAset(w, r, kind, "", "", "Pemberitahuan tidak ditemukan.")
		return
	}
	redirectAset(w, r, kind, "", "", "")
}

// assetBulk aksi massal: hapus terpilih / pindah folder terpilih.
// Yang terkunci sedang dipakai dilewati dan dilaporkan namanya.
func (s *Server) assetBulk(w http.ResponseWriter, r *http.Request) {
	if !s.formPanelLimit(w, r, 256<<10) {
		return
	}
	kind, folder := r.PostFormValue("jenis"), r.PostFormValue("folder")
	var ids []int64
	for _, v := range r.PostForm["ids"] {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			ids = append(ids, n)
		}
	}
	var res assets.BulkResult
	var err error
	aksi := r.PostFormValue("aksi")
	switch aksi {
	case "hapus":
		res, err = s.assets.BulkDelete(ids)
	case "pindah":
		var target *int64
		if v := r.PostFormValue("folder_id"); v != "" && v != "0" {
			n, perr := strconv.ParseInt(v, 10, 64)
			if perr != nil || n <= 0 {
				redirectAset(w, r, kind, folder, "", "Folder tujuan tidak valid.")
				return
			}
			target = &n
		}
		res, err = s.assets.BulkMove(ids, target)
	default:
		redirectAset(w, r, kind, folder, "", "Aksi massal tidak dikenal.")
		return
	}
	if err != nil {
		redirectAset(w, r, kind, folder, "", err.Error())
		return
	}
	verb := "dihapus"
	if aksi == "pindah" {
		verb = "dipindah"
	}
	pesan := fmt.Sprintf("%d file %s.", res.Done, verb)
	if len(res.Failed) > 0 {
		galat := fmt.Sprintf("%d file tidak ikut %s: %s",
			len(res.Failed), verb, strings.Join(res.Failed, " "))
		if res.Done > 0 {
			redirectAset(w, r, kind, folder, pesan, galat)
		} else {
			redirectAset(w, r, kind, folder, "", galat)
		}
		return
	}
	redirectAset(w, r, kind, folder, pesan, "")
}

// assetImportCreate mengantrekan import GDrive/link langsung.
func (s *Server) assetImportCreate(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	kind, folder := r.PostFormValue("jenis"), r.PostFormValue("folder")
	var target *int64
	if v := r.PostFormValue("folder_id"); v != "" && v != "0" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			redirectAset(w, r, kind, folder, "", "Folder tujuan tidak valid.")
			return
		}
		target = &n
	}
	job, err := s.assets.StartImport(r.PostFormValue("link"), target)
	if err != nil {
		redirectAset(w, r, kind, folder, "", err.Error())
		return
	}
	_ = job
	redirectAset(w, r, kind, folder,
		"Import diantrekan. Statusnya tampil di bagian Import di halaman ini; "+
			"file yang masuk muncul di tab sesuai jenisnya.", "")
}

// assetImportList status import untuk polling JS.
func (s *Server) assetImportList(w http.ResponseWriter, r *http.Request) {
	jobs, err := s.assets.ListImportJobsDisplay()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Terjadi kesalahan di server.")
		return
	}
	out := make([]map[string]any, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, map[string]any{
			"id": j.ID, "status": j.Status, "pesan": j.Message,
			"total": j.TotalFiles, "selesai": j.DoneFiles,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"import": out})
}

// importDismiss menutup satu job import selesai/gagal dari kartu
// status Import (job aktif tidak bisa ditutup).
func (s *Server) importDismiss(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	kind, folder := r.PostFormValue("jenis"), r.PostFormValue("folder")
	id, ok := pathID(r)
	if !ok {
		redirectAset(w, r, kind, folder, "", "Status import tidak ditemukan.")
		return
	}
	if err := s.assets.DismissImportJob(id); err != nil {
		redirectAset(w, r, kind, folder, "",
			"Status import itu tidak bisa ditutup (masih berjalan atau sudah ditutup).")
		return
	}
	redirectAset(w, r, kind, folder, "", "")
}

// assetFile menyajikan file aset untuk preview player native
// (inline, Range didukung ServeContent untuk seek video/audio)
// atau download (?unduh=1, attachment nama asli). Auth wajib;
// path terverifikasi di folder aset, id tidak pernah jadi path.
func (s *Server) assetFile(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	asset, err := s.assets.GetAsset(id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	abs, err := s.assets.AssetAbs(asset)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(abs)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		http.NotFound(w, r)
		return
	}
	ext := strings.ToLower(strings.TrimPrefix(extOf(asset.Path), "."))
	ct := map[string]string{
		"mp4": "video/mp4", "mkv": "video/x-matroska", "webm": "video/webm",
		"mov": "video/quicktime", "avi": "video/x-msvideo", "ts": "video/mp2t",
		"m4v": "video/mp4", "mpg": "video/mpeg", "mpeg": "video/mpeg",
		"mp3": "audio/mpeg", "wav": "audio/wav", "m4a": "audio/mp4",
		"flac": "audio/flac", "ogg": "audio/ogg", "aac": "audio/aac",
		"opus": "audio/ogg",
		"jpg":  "image/jpeg", "jpeg": "image/jpeg", "png": "image/png",
		"webp": "image/webp", "gif": "image/gif", "bmp": "image/bmp",
	}[ext]
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	disposition := "inline"
	if r.URL.Query().Get("unduh") == "1" {
		disposition = "attachment"
	}
	w.Header().Set("Content-Disposition",
		disposition+"; filename*=UTF-8''"+url.PathEscape(asset.Name))
	http.ServeContent(w, r, asset.Name, st.ModTime(), f)
}

// assetThumbnail menyajikan thumbnail hanya untuk aset yang ada dan
// path-nya terverifikasi di dalam folder thumbs (auth wajib lewat
// route; id dari URL tidak pernah jadi path langsung).
func (s *Server) assetThumbnail(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	asset, err := s.assets.GetAsset(id)
	if err != nil || asset.ThumbnailPath == "" {
		http.NotFound(w, r)
		return
	}
	abs, err := s.assets.ThumbnailAbs(asset)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(abs)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	// Nama thumbnail acak dan tidak pernah berubah isinya.
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, "thumbnail.jpg", st.ModTime(), f)
}

// ---------- API upload ----------

// assetGambar menyajikan file gambar aset (kartu Thumbnail
// Playlist + baris gambar Aset). Auth wajib; hanya aset gambar,
// path terverifikasi di folder aset.
func (s *Server) assetGambar(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	asset, err := s.assets.GetAsset(id)
	if err != nil || asset.Kind != assets.KindGambar {
		http.NotFound(w, r)
		return
	}
	abs, err := s.assets.AssetAbs(asset)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(abs)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		http.NotFound(w, r)
		return
	}
	ext := strings.ToLower(asset.Path[strings.LastIndex(asset.Path, ".")+1:])
	ct := map[string]string{
		"jpg": "image/jpeg", "jpeg": "image/jpeg", "png": "image/png",
		"webp": "image/webp", "gif": "image/gif", "bmp": "image/bmp",
	}[ext]
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, "gambar."+ext, st.ModTime(), f)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

// uploadError memetakan error assets ke status + JSON untuk klien.
func uploadError(w http.ResponseWriter, err error) {
	var mismatch *assets.ErrOffsetMismatch
	var validation *assets.ErrValidation
	switch {
	case errors.As(err, &mismatch):
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": err.Error(), "offset": mismatch.Offset,
		})
	case errors.Is(err, assets.ErrNotFound):
		writeJSONError(w, http.StatusNotFound,
			"Sesi upload tidak ditemukan atau sudah kedaluwarsa. Mulai upload lagi.")
	case errors.Is(err, assets.ErrTooLarge):
		writeJSONError(w, http.StatusRequestEntityTooLarge, err.Error())
	case errors.Is(err, assets.ErrDiskFull):
		writeJSONError(w, http.StatusInsufficientStorage, err.Error())
	case errors.As(err, &validation):
		writeJSONError(w, http.StatusBadRequest, err.Error())
	default:
		writeJSONError(w, http.StatusInternalServerError,
			"Terjadi kesalahan di server. Coba lagi.")
	}
}

type uploadInitRequest struct {
	Jenis    string `json:"jenis"`
	Nama     string `json:"nama"`
	Ukuran   int64  `json:"ukuran"`
	FolderID *int64 `json:"folder_id"`
}

func (s *Server) uploadInit(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	if !checkSessionCSRFHeader(w, r, sess) {
		return
	}
	var req uploadInitRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxFormBytes))
	if err := dec.Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Permintaan upload tidak valid.")
		return
	}
	up, err := s.assets.InitUpload(sess.UserID, req.Jenis, req.FolderID, req.Nama, req.Ukuran)
	if err != nil {
		uploadError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id": up.ID, "offset": up.Offset, "ukuran": up.Size, "chunk": up.ChunkSize,
	})
}

func (s *Server) uploadStatus(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	up, err := s.assets.UploadStatus(r.PathValue("id"), sess.UserID)
	if err != nil {
		uploadError(w, err)
		return
	}
	out := map[string]any{
		"id": up.ID, "offset": up.Offset, "ukuran": up.Size, "chunk": up.ChunkSize,
	}
	if up.AssetID != 0 {
		out["aset_id"] = up.AssetID
	}
	if up.Completed {
		out["selesai"] = true
	}
	writeJSON(w, http.StatusOK, out)
}

// Batas waktu chunk; var supaya tes bisa mempersingkatnya.
var (
	chunkReadTimeout  = 3 * time.Minute
	chunkWriteTimeout = 30 * time.Second
)

// uploadChunk menerima satu chunk mentah. Deadline baca diperpanjang
// per chunk (bukan total upload): koneksi lambat tetap jalan selama
// satu chunk 4 MiB selesai dalam 3 menit, slow-drip tetap terputus.
// Deadline TULIS baru dipasang sesudah chunk selesai diproses:
// memasangnya sebelum body dibaca membuat respons chunk lambat
// (>30 detik) mati di tengah jalan padahal offsetnya tersimpan.
func (s *Server) uploadChunk(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	if !checkSessionCSRFHeader(w, r, sess) {
		return
	}
	offset, err := strconv.ParseInt(r.Header.Get("X-Upload-Offset"), 10, 64)
	if err != nil || offset < 0 {
		writeJSONError(w, http.StatusBadRequest, "Header X-Upload-Offset tidak valid.")
		return
	}
	if r.ContentLength > 16<<20 {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "Chunk terlalu besar.")
		return
	}
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(chunkReadTimeout))
	_ = rc.SetWriteDeadline(time.Time{}) // hapus deadline middleware selama body dibaca
	newOffset, err := s.assets.Chunk(r.PathValue("id"), sess.UserID, offset, r.Body)
	_ = rc.SetWriteDeadline(time.Now().Add(chunkWriteTimeout))
	if err != nil {
		uploadError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"offset": newOffset})
}

func (s *Server) uploadComplete(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	if !checkSessionCSRFHeader(w, r, sess) {
		return
	}
	asset, err := s.assets.Complete(r.PathValue("id"), sess.UserID)
	if err != nil {
		uploadError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"aset_id": asset.ID, "probe_status": asset.ProbeStatus,
	})
}

func (s *Server) uploadAbort(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	if !checkSessionCSRFHeader(w, r, sess) {
		return
	}
	if err := s.assets.Abort(r.PathValue("id"), sess.UserID); err != nil {
		uploadError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// assetStatus untuk JS menunggu hasil probe asinkron: 404 berarti
// aset ditolak probe dan sudah dibersihkan (alasan tampil sebagai
// pemberitahuan di halaman aset sesudah muat ulang).
func (s *Server) assetStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "Aset tidak ditemukan.")
		return
	}
	asset, err := s.assets.GetAsset(id)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "Aset tidak ditemukan.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id": asset.ID, "probe_status": asset.ProbeStatus,
		"readiness": asset.Readiness, "alasan": asset.ReadinessReason,
	})
}
