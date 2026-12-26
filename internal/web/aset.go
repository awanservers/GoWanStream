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
	ID     int64
	Name   string
	Count  int
	Active bool
}

type asetRow struct {
	ID         int64
	Name       string
	Meta       string
	Badge      string // "MEMPROSES" | "READY" | "BELUM READY"
	BadgeClass string
	Reason     string
	ThumbURL   string
	FolderID   int64 // 0 = tanpa folder
	ProbeUlang bool  // masih memproses: tombol Periksa ulang tampil
}

type noticeView struct {
	ID      int64
	Name    string
	Message string
	Date    string // tanggal+jam zona aplikasi
}

type asetPageData struct {
	Kind          string
	Tabs          []asetTab
	Folders       []asetFolderView
	FolderFilter  string // "" semua | "0" tanpa folder | id
	FolderName    string // nama folder terpilih (untuk rename/hapus)
	SelectedID    int64
	Assets        []asetRow
	Notices       []noticeView
	MaxUploadText string
	Accept        string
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
	switch kind {
	case assets.KindVideo:
		return ".mp4,.mkv,.mov,.webm,.avi,.ts,.m4v,.mpg,.mpeg"
	case assets.KindAudio:
		return ".mp3,.aac,.m4a,.ogg,.opus,.wav,.flac"
	default:
		return ".jpg,.jpeg,.png,.webp,.gif,.bmp"
	}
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

func assetMeta(a assets.Asset) string {
	parts := []string{humanBytes(a.SizeBytes)}
	if a.DurationSeconds != nil {
		parts = append(parts, humanDuration(*a.DurationSeconds))
	}
	if a.Width != nil && a.Height != nil {
		parts = append(parts, fmt.Sprintf("%d×%d", *a.Width, *a.Height))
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
	return strings.Join(parts, " · ")
}

func (s *Server) assetPage(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	kind := r.URL.Query().Get("jenis")
	if !assets.ValidKind(kind) {
		kind = assets.KindVideo
	}
	folderParam := r.URL.Query().Get("folder")
	var folderID *int64
	filter := false
	if folderParam == "0" {
		filter = true
	} else if folderParam != "" {
		if id, err := strconv.ParseInt(folderParam, 10, 64); err == nil && id > 0 {
			folderID = &id
			filter = true
		} else {
			folderParam = ""
		}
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
	if folderID != nil {
		// Folder beda jenis / tidak ada: tampilkan semua aset jenis
		// ini, bukan daftar kosong yang membingungkan.
		found := false
		for _, f := range folders {
			if f.ID == *folderID {
				found = true
				break
			}
		}
		if !found {
			folderID, filter, folderParam = nil, false, ""
		}
	}
	list, err := s.assets.ListAssets(kind, folderID, filter)
	if err != nil {
		s.serverError(w, err)
		return
	}
	notices, err := s.assets.Notices(5)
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
		Kind:          kind,
		FolderFilter:  folderParam,
		MaxUploadText: humanBytes(maxUpload),
		Accept:        acceptFor(kind),
	}
	loc := time.UTC
	if tz, err := s.settings.Timezone(); err == nil {
		if l, err := time.LoadLocation(tz); err == nil {
			loc = l
		}
	}
	for _, n := range notices {
		page.Notices = append(page.Notices, noticeView{
			ID: n.ID, Name: n.Name, Message: n.Message,
			Date: formatNoticeDate(n.CreatedAt, loc),
		})
	}
	for _, k := range []string{assets.KindVideo, assets.KindAudio, assets.KindGambar} {
		page.Tabs = append(page.Tabs, asetTab{
			Kind: k, Label: kindLabel(k), Count: counts[k], Active: k == kind,
		})
	}
	for _, f := range folders {
		active := folderID != nil && *folderID == f.ID
		page.Folders = append(page.Folders, asetFolderView{
			ID: f.ID, Name: f.Name, Count: f.Count, Active: active,
		})
		if active {
			page.FolderName = f.Name
			page.SelectedID = f.ID
		}
	}
	for _, a := range list {
		row := asetRow{ID: a.ID, Name: a.Name, Meta: assetMeta(a)}
		if a.FolderID != nil {
			row.FolderID = *a.FolderID
		}
		switch {
		case a.ProbeStatus == "memproses":
			row.Badge, row.BadgeClass = "MEMPROSES", "badge-proses"
			row.ProbeUlang = true
			if a.ReadinessReason != "" {
				// Gagal probe transien: alasan + jalan keluarnya.
				row.Reason = a.ReadinessReason
			} else {
				row.Reason = "Sedang diperiksa isinya. Muat ulang halaman sebentar lagi."
			}
		case a.Readiness == "ready":
			row.Badge, row.BadgeClass = "READY", "badge-ready"
		default:
			row.Badge, row.BadgeClass = "BELUM READY", "badge-belum"
			row.Reason = a.ReadinessReason
		}
		if a.ThumbnailPath != "" {
			row.ThumbURL = fmt.Sprintf("/aset/%d/thumbnail", a.ID)
		} else if a.Kind == assets.KindGambar {
			row.ThumbURL = fmt.Sprintf("/aset/%d/gambar", a.ID)
		}
		page.Assets = append(page.Assets, row)
	}

	data := s.baseData("aset", sess)
	data.Title = "Aset"
	data.Heading = "Aset"
	data.Description = "Tempat menyimpan file video, audio, dan gambar untuk live."
	data.Aset = page
	if msg := r.URL.Query().Get("pesan"); msg != "" {
		data.Notice = truncateRunes(msg, 500)
	}
	if msg := r.URL.Query().Get("galat"); msg != "" {
		data.Error = truncateRunes(msg, 500)
	}
	s.render(w, http.StatusOK, "aset", "layout", data)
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

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) > max {
		return string(r[:max])
	}
	return s
}

// redirectAset kembali ke halaman aset dengan pesan hasil aksi.
func redirectAset(w http.ResponseWriter, r *http.Request, kind, folder, pesan, galat string) {
	q := url.Values{}
	if assets.ValidKind(kind) {
		q.Set("jenis", kind)
	}
	if folder != "" {
		q.Set("folder", folder)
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
	redirectAset(w, r, kind, strconv.FormatInt(folder.ID, 10),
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
	redirectAset(w, r, kind, "",
		"Folder dihapus. Aset di dalamnya pindah ke tanpa folder, tidak ikut terhapus.", "")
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
