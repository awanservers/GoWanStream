package web

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/awanservers/GoWanStream/internal/assets"
	"github.com/awanservers/GoWanStream/internal/destinations"
	"github.com/awanservers/GoWanStream/internal/playlists"
)

// Halaman Koleksi (fase Playlist paritas panel acuan): menu
// Playlist langsung Koleksi, pill tab 4 jenis (Video/Muxing/
// Judul/Thumbnail Playlist), toolbar search/sort/grid-list, modal
// buat/edit gaya panel acuan, detail grup judul + thumbnail.
// Menu Playlist sidebar tetap mengarah ke sini.
// Semua POST wajib auth + CSRF; guard dipakai + validasi tipe per
// sisi ditegakkan server (paket playlists), bukan hanya UI.

func (s *Server) registerPlaylistRoutes(mux *http.ServeMux) {
	auth := func(h http.HandlerFunc) http.Handler { return s.requireAuth(h) }
	mux.Handle("GET /playlist", auth(s.playlistPage))
	mux.Handle("POST /playlist", auth(s.playlistCreateLegacy))
	mux.Handle("POST /playlist/buat", auth(s.koleksiCreate))
	mux.Handle("POST /playlist/{id}/ubah", auth(s.koleksiUpdate))
	mux.Handle("POST /playlist/{id}/hapus", auth(s.koleksiDelete))
	mux.Handle("POST /playlist/{id}/item", auth(s.playlistAddItem))
	mux.Handle("POST /playlist/{id}/item/{item}/hapus", auth(s.playlistRemoveItem))
	mux.Handle("POST /playlist/{id}/item/{item}/naik", auth(s.playlistMoveItem(-1)))
	mux.Handle("POST /playlist/{id}/item/{item}/turun", auth(s.playlistMoveItem(1)))
	mux.Handle("POST /playlist/{id}/urutan", auth(s.playlistReorder))
	mux.Handle("POST /playlist/{id}/judul", auth(s.judulAdd))
	mux.Handle("POST /playlist/{id}/judul/{item}/ubah", auth(s.judulUpdate))
	mux.Handle("POST /playlist/{id}/judul/{item}/hapus", auth(s.judulDelete))
	mux.Handle("POST /playlist/{id}/judul/impor", auth(s.judulImport))
	mux.Handle("GET /playlist/{id}/judul/ekspor", auth(s.judulExport))
	mux.Handle("GET /playlist/{id}/judul/template", auth(s.judulTemplate))
	mux.Handle("POST /playlist/{id}/thumbnail/folder", auth(s.thumbnailFromFolder))
	mux.Handle("POST /playlist/{id}/thumbnail/file", auth(s.thumbnailFromFile))
	mux.Handle("POST /playlist/{id}/thumbnail/upload", auth(s.thumbnailUpload))
	mux.Handle("POST /playlist/{id}/thumbnail/hapus", auth(s.thumbnailBulkDelete))
	mux.Handle("POST /playlist/{id}/rotasi-berikutnya", auth(s.rotasiBerikutnya))
}

// userErrorMessage pesan error yang aman tampil ke user.
func userErrorMessage(err error) string {
	var pv *playlists.ErrValidation
	var pu *playlists.ErrInUse
	var dv *destinations.ErrValidation
	var du *destinations.ErrInUse
	var av *assets.ErrValidation
	switch {
	case errors.As(err, &pv), errors.As(err, &pu),
		errors.As(err, &dv), errors.As(err, &du), errors.As(err, &av):
		return err.Error()
	case errors.Is(err, playlists.ErrNotFound),
		errors.Is(err, destinations.ErrNotFound),
		errors.Is(err, assets.ErrNotFound):
		return "Data tidak ditemukan. Muat ulang halaman lalu coba lagi."
	default:
		log.Printf("error koleksi/tujuan: %v", err)
		return "Terjadi kesalahan di server. Coba lagi."
	}
}

// ---------- view model Koleksi ----------

type koleksiTab struct {
	Kind   string
	Label  string
	Count  int
	Active bool
}

type collectionView struct {
	ID         int64
	Name       string
	Kind       string
	Meta       string
	DateLabel  string
	Warnings   []string
	Used       bool
	UsedLabel  string
	ActiveUsed bool
	VideoIDs   string
	AudioIDs   string
}

type pickerAsset struct {
	ID       int64
	Name     string
	Meta     string
	ThumbURL string
	FolderID int64
	Used     bool
}

type titleView struct {
	ID          int64
	Position    int
	Title       string
	Description string
	Tags        string
	TagList     []string
}

type thumbView struct {
	ItemID   int64
	AssetID  int64
	Position int
	Name     string
	Meta     string
	ImgURL   string
}

type detailView struct {
	ID         int64
	Name       string
	Kind       string
	Meta       string
	DateLabel  string
	Used       bool
	Titles     []titleView
	Thumbs     []thumbView
	Search     string
	ImgFolders []asetFolderView
	ImgFiles   []pickerAsset
	// Rotasi YouTube API grup ini: item berikutnya + tombol ambil
	// berikutnya manual. Kosong bila grup belum ada isinya.
	RotationLabel string
	// Pagination item detail (judul/thumbnail).
	Page       int
	TotalPages int
	Total      int
	PrevHref   string
	NextHref   string
}

type playlistPageData struct {
	Kind         string
	Tabs         []koleksiTab
	Search       string
	Sort         string
	View         string
	Collections  []collectionView
	Detail       *detailView
	Videos       []pickerAsset
	Audios       []pickerAsset
	VideoFolders []asetFolderView
	AudioFolders []asetFolderView
	CreateLabel  string
	SearchLabel  string
	OpenModal    string
	// Pagination daftar koleksi.
	Page       int
	TotalPages int
	Total      int
	PrevHref   string
	NextHref   string
}

// koleksiPerPage batas kartu/item per halaman Koleksi + detail
// (juga daftar Live/Tujuan/Channel lewat paginateSlice), supaya
// daftar panjang tidak memanjang di HP.
const koleksiPerPage = 12

// paginateSlice memotong daftar ke halaman diminta (dijepit ke
// halaman terakhir bila kelewat) dan mengembalikan potongan,
// halaman efektif, dan total halaman.
func paginateSlice[T any](list []T, halaman int) ([]T, int, int) {
	totalPages := (len(list) + koleksiPerPage - 1) / koleksiPerPage
	if totalPages < 1 {
		totalPages = 1
	}
	if halaman < 1 {
		halaman = 1
	}
	if halaman > totalPages {
		halaman = totalPages
	}
	start := (halaman - 1) * koleksiPerPage
	end := start + koleksiPerPage
	if end > len(list) {
		end = len(list)
	}
	if start > len(list) {
		start = len(list)
	}
	return list[start:end], halaman, totalPages
}

func halamanParam(q url.Values) int {
	return halamanParamNama(q, "halaman")
}

// halamanParamNama membaca parameter halaman bernama lain (mis.
// halaman_tujuan) supaya pager sub-daftar tidak menimpa pager
// daftar utama di halaman yang sama.
func halamanParamNama(q url.Values, nama string) int {
	if n, err := strconv.Atoi(q.Get(nama)); err == nil && n > 0 {
		return n
	}
	return 1
}

func kindKoleksiLabel(kind string) string {
	switch kind {
	case playlists.KindMuxing:
		return "Muxing Playlist"
	case playlists.KindJudul:
		return "Judul Playlist"
	case playlists.KindThumbnail:
		return "Thumbnail Playlist"
	default:
		return "Video Playlist"
	}
}

func formatKoleksiDate(rfc3339 string, loc *time.Location) string {
	t, err := time.Parse(time.RFC3339, rfc3339)
	if err != nil {
		return rfc3339
	}
	t = t.In(loc)
	return fmt.Sprintf("%d %s %d", t.Day(), bulanID[t.Month()-1], t.Year())
}

func idsCSV(items []playlists.Item) string {
	parts := make([]string, len(items))
	for i, it := range items {
		parts[i] = strconv.FormatInt(it.AssetID, 10)
	}
	return strings.Join(parts, ",")
}

func toCollectionView(p playlists.Playlist, loc *time.Location) collectionView {
	v := collectionView{
		ID: p.ID, Name: p.Name, Kind: p.Kind,
		DateLabel:  formatKoleksiDate(p.CreatedAt, loc),
		Warnings:   p.Warnings,
		Used:       p.Used,
		UsedLabel:  p.UsedLabel,
		ActiveUsed: p.ActiveUsed,
		VideoIDs:   idsCSV(p.Items),
		AudioIDs:   idsCSV(p.AudioItems),
	}
	switch p.Kind {
	case playlists.KindMuxing:
		v.Meta = fmt.Sprintf("%d Video • %d Audio", len(p.Items), len(p.AudioItems))
	case playlists.KindJudul:
		v.Meta = fmt.Sprintf("%d Judul", len(p.Titles))
	case playlists.KindThumbnail:
		v.Meta = fmt.Sprintf("%d Thumbnail", len(p.ImageItems))
	default:
		v.Meta = fmt.Sprintf("%d video · %s total", len(p.Items),
			humanDuration(p.TotalDuration))
	}
	return v
}

func (s *Server) appLocation() *time.Location {
	if tz, err := s.settings.Timezone(); err == nil {
		if loc, err := time.LoadLocation(tz); err == nil {
			return loc
		}
	}
	return time.UTC
}

func pickerMetaVideo(a assets.Asset) string {
	var parts []string
	if a.Width != nil && a.Height != nil {
		parts = append(parts, fmt.Sprintf("%d×%d", *a.Width, *a.Height))
	}
	parts = append(parts, humanBytes(a.SizeBytes))
	if a.Bitrate != nil && *a.Bitrate > 0 {
		parts = append(parts, fmt.Sprintf("%d kbps", *a.Bitrate/1000))
	}
	if a.DurationSeconds != nil {
		parts = append(parts, humanDuration(*a.DurationSeconds))
	}
	return strings.Join(parts, " · ")
}

func (s *Server) pickerAssets(kind string, used map[int64]bool) ([]pickerAsset, []asetFolderView, error) {
	list, err := s.assets.ListAssets(kind, nil, false)
	if err != nil {
		return nil, nil, err
	}
	folders, err := s.assets.ListFolders(kind)
	if err != nil {
		return nil, nil, err
	}
	var out []pickerAsset
	for _, a := range list {
		pa := pickerAsset{ID: a.ID, Name: a.Name, Used: used[a.ID]}
		if a.FolderID != nil {
			pa.FolderID = *a.FolderID
		}
		switch kind {
		case assets.KindVideo:
			pa.Meta = pickerMetaVideo(a)
			if a.ThumbnailPath != "" {
				pa.ThumbURL = fmt.Sprintf("/aset/%d/thumbnail", a.ID)
			}
		case assets.KindAudio:
			pa.Meta = humanBytes(a.SizeBytes)
			if a.DurationSeconds != nil {
				pa.Meta += " · " + humanDuration(*a.DurationSeconds)
			}
		case assets.KindGambar:
			pa.Meta = humanBytes(a.SizeBytes)
			if a.Width != nil && a.Height != nil {
				pa.Meta = fmt.Sprintf("%d×%d · %s", *a.Width, *a.Height, pa.Meta)
			}
			pa.ThumbURL = fmt.Sprintf("/aset/%d/gambar", a.ID)
		}
		out = append(out, pa)
	}
	var fv []asetFolderView
	for _, f := range folders {
		fv = append(fv, asetFolderView{ID: f.ID, Name: f.Name, Count: f.Count})
	}
	return out, fv, nil
}

func (s *Server) playlistPage(w http.ResponseWriter, r *http.Request) {
	// Bookmark lama segmented: ?view=file/media membuka menu Aset.
	if v := r.URL.Query().Get("view"); v == "file" || v == "media" || v == "file-media" {
		http.Redirect(w, r, "/aset", http.StatusSeeOther)
		return
	}
	sess := sessionFrom(r)
	q := r.URL.Query()
	kind := q.Get("jenis")
	if !playlists.ValidKind(kind) {
		kind = playlists.KindVideo
	}
	search := strings.TrimSpace(q.Get("cari"))
	sortBy := q.Get("urut")
	switch sortBy {
	case "az", "za", "terbaru", "terlama":
	default:
		sortBy = "az"
	}
	view := q.Get("tampilan")
	if view != "list" {
		view = "grid"
	}
	counts, err := s.playlists.Counts()
	if err != nil {
		s.serverError(w, err)
		return
	}
	loc := s.appLocation()
	page := &playlistPageData{
		Kind: kind, Search: search, Sort: sortBy, View: view,
		OpenModal: q.Get("modal"),
	}
	for _, k := range []string{playlists.KindVideo, playlists.KindMuxing,
		playlists.KindJudul, playlists.KindThumbnail} {
		page.Tabs = append(page.Tabs, koleksiTab{
			Kind: k, Label: kindKoleksiLabel(k), Count: counts[k], Active: k == kind,
		})
	}
	switch kind {
	case playlists.KindMuxing:
		page.CreateLabel = "BUAT MUXING"
		page.SearchLabel = "Cari nama playlist..."
	case playlists.KindJudul:
		page.CreateLabel = "BUAT GRUP JUDUL"
		page.SearchLabel = "Cari grup judul..."
	case playlists.KindThumbnail:
		page.CreateLabel = "BUAT GRUP THUMBNAIL"
		page.SearchLabel = "Cari grup thumbnail..."
	default:
		page.CreateLabel = "BUAT PLAYLIST"
		page.SearchLabel = "Cari nama playlist..."
	}

	if detailID, err := strconv.ParseInt(q.Get("detail"), 10, 64); err == nil && detailID > 0 &&
		(kind == playlists.KindJudul || kind == playlists.KindThumbnail) {
		detail, err := s.buildDetail(detailID, kind, search, halamanParam(q), loc)
		if err != nil {
			if errors.Is(err, playlists.ErrNotFound) {
				http.Redirect(w, r, "/playlist?jenis="+kind, http.StatusSeeOther)
				return
			}
			s.serverError(w, err)
			return
		}
		page.Detail = detail
	} else {
		list, err := s.playlists.ListKind(kind)
		if err != nil {
			s.serverError(w, err)
			return
		}
		lower := strings.ToLower(search)
		var filtered []playlists.Playlist
		for _, p := range list {
			if lower != "" && !strings.Contains(strings.ToLower(p.Name), lower) {
				continue
			}
			filtered = append(filtered, p)
		}
		sort.SliceStable(filtered, func(i, j int) bool {
			switch sortBy {
			case "za":
				return strings.ToLower(filtered[i].Name) > strings.ToLower(filtered[j].Name)
			case "terbaru":
				return filtered[i].CreatedAt > filtered[j].CreatedAt
			case "terlama":
				return filtered[i].CreatedAt < filtered[j].CreatedAt
			default:
				return strings.ToLower(filtered[i].Name) < strings.ToLower(filtered[j].Name)
			}
		})
		page.Total = len(filtered)
		var potong []playlists.Playlist
		potong, page.Page, page.TotalPages = paginateSlice(filtered, halamanParam(q))
		for _, p := range potong {
			page.Collections = append(page.Collections, toCollectionView(p, loc))
		}
		href := func(halaman int) string {
			v := url.Values{}
			v.Set("jenis", kind)
			if search != "" {
				v.Set("cari", search)
			}
			v.Set("urut", sortBy)
			v.Set("tampilan", view)
			if halaman > 1 {
				v.Set("halaman", strconv.Itoa(halaman))
			}
			return "/playlist?" + v.Encode()
		}
		if page.Page > 1 {
			page.PrevHref = href(page.Page - 1)
		}
		if page.Page < page.TotalPages {
			page.NextHref = href(page.Page + 1)
		}
	}

	used, err := s.playlists.UsedAssetIDs()
	if err != nil {
		s.serverError(w, err)
		return
	}
	if page.Videos, page.VideoFolders, err = s.pickerAssets(assets.KindVideo, used); err != nil {
		s.serverError(w, err)
		return
	}
	if page.Audios, page.AudioFolders, err = s.pickerAssets(assets.KindAudio, used); err != nil {
		s.serverError(w, err)
		return
	}

	data := s.baseData("playlist", sess)
	data.Title = "Playlist"
	data.Heading = "Playlist"
	data.Description = "Video, muxing, judul, dan thumbnail playlist untuk live."
	data.DescriptionHelp = "Koleksi playlist untuk live: video, muxing (video berputar + audio berurutan), grup judul, dan grup thumbnail. Mode putar dipilih di stream/jadwal."
	data.Playlist = page
	if msg := q.Get("pesan"); msg != "" {
		data.Notice = truncateRunes(msg, 900)
	}
	if msg := q.Get("galat"); msg != "" {
		data.Error = truncateRunes(msg, 900)
	}
	s.render(w, http.StatusOK, "playlist", "layout", data)
}

func (s *Server) buildDetail(id int64, kind, search string, halaman int, loc *time.Location) (*detailView, error) {
	p, err := s.playlists.Get(id)
	if err != nil {
		return nil, err
	}
	if p.Kind != kind {
		return nil, playlists.ErrNotFound
	}
	d := &detailView{
		ID: p.ID, Name: p.Name, Kind: p.Kind, Used: p.Used,
		DateLabel: formatKoleksiDate(p.CreatedAt, loc), Search: search,
	}
	if info, err := s.youtube.RotationInfo(id, kind); err == nil && info.Count > 0 {
		d.RotationLabel = fmt.Sprintf("Rotasi YouTube API: berikutnya item %d dari %d — “%s”. Indeks lanjut sesudah restart dan berputar urut per slot/run.",
			info.NextIndex+1, info.Count, info.NextLabel)
	}
	lower := strings.ToLower(search)
	if kind == playlists.KindJudul {
		d.Meta = fmt.Sprintf("%d Judul • Dibuat %s", len(p.Titles), d.DateLabel)
		for _, t := range p.Titles {
			if lower != "" &&
				!strings.Contains(strings.ToLower(t.Title), lower) &&
				!strings.Contains(strings.ToLower(t.Description), lower) &&
				!strings.Contains(strings.ToLower(t.Tags), lower) {
				continue
			}
			tv := titleView{ID: t.ID, Position: t.Position, Title: t.Title,
				Description: t.Description, Tags: t.Tags}
			for _, tag := range strings.Split(t.Tags, ",") {
				if tag = strings.TrimSpace(tag); tag != "" {
					tv.TagList = append(tv.TagList, tag)
				}
			}
			d.Titles = append(d.Titles, tv)
		}
	} else {
		d.Meta = fmt.Sprintf("%d Thumbnail • Dibuat %s", len(p.ImageItems), d.DateLabel)
		inGroup := map[int64]bool{}
		for _, it := range p.ImageItems {
			inGroup[it.AssetID] = true
			d.Thumbs = append(d.Thumbs, thumbView{
				ItemID: it.ID, AssetID: it.AssetID, Position: it.Position,
				Name: it.AssetName, Meta: humanBytes(it.SizeBytes),
				ImgURL: fmt.Sprintf("/aset/%d/gambar", it.AssetID),
			})
		}
		used, err := s.playlists.UsedAssetIDs()
		if err != nil {
			return nil, err
		}
		files, folders, err := s.pickerAssets(assets.KindGambar, used)
		if err != nil {
			return nil, err
		}
		d.ImgFolders = folders
		for _, f := range files {
			if !inGroup[f.ID] {
				d.ImgFiles = append(d.ImgFiles, f)
			}
		}
	}
	if kind == playlists.KindJudul {
		d.Total = len(d.Titles)
		d.Titles, d.Page, d.TotalPages = paginateSlice(d.Titles, halaman)
	} else {
		d.Total = len(d.Thumbs)
		d.Thumbs, d.Page, d.TotalPages = paginateSlice(d.Thumbs, halaman)
	}
	href := func(h int) string {
		v := url.Values{}
		v.Set("jenis", kind)
		v.Set("detail", strconv.FormatInt(id, 10))
		if search != "" {
			v.Set("cari", search)
		}
		if h > 1 {
			v.Set("halaman", strconv.Itoa(h))
		}
		return "/playlist?" + v.Encode()
	}
	if d.Page > 1 {
		d.PrevHref = href(d.Page - 1)
	}
	if d.Page < d.TotalPages {
		d.NextHref = href(d.Page + 1)
	}
	return d, nil
}

func redirectKoleksi(w http.ResponseWriter, r *http.Request, kind string, detail int64, pesan, galat string) {
	q := url.Values{}
	if playlists.ValidKind(kind) {
		q.Set("jenis", kind)
	}
	if detail > 0 {
		q.Set("detail", strconv.FormatInt(detail, 10))
	}
	if pesan != "" {
		q.Set("pesan", pesan)
	}
	if galat != "" {
		q.Set("galat", galat)
	}
	http.Redirect(w, r, "/playlist?"+q.Encode(), http.StatusSeeOther)
}

func formIDs(r *http.Request, field string) []int64 {
	var out []int64
	for _, v := range r.PostForm[field] {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			out = append(out, n)
		}
	}
	return out
}

func (s *Server) koleksiCreate(w http.ResponseWriter, r *http.Request) {
	if !s.formPanelLimit(w, r, maxKoleksiFormBytes) {
		return
	}
	kind := r.PostFormValue("jenis")
	name := r.PostFormValue("nama")
	var pl playlists.Playlist
	var err error
	switch kind {
	case playlists.KindVideo, playlists.KindMuxing:
		pl, err = s.playlists.CreateWithItems(name, kind,
			formIDs(r, "video_id"), formIDs(r, "audio_id"))
	case playlists.KindJudul, playlists.KindThumbnail:
		pl, err = s.playlists.CreateKind(name, kind)
	default:
		redirectKoleksi(w, r, kind, 0, "", "Jenis koleksi tidak dikenal.")
		return
	}
	if err != nil {
		redirectKoleksi(w, r, kind, 0, "", userErrorMessage(err))
		return
	}
	detail := int64(0)
	if kind == playlists.KindJudul || kind == playlists.KindThumbnail {
		detail = pl.ID
	}
	redirectKoleksi(w, r, kind, detail,
		fmt.Sprintf("%s “%s” dibuat.", kindKoleksiLabel(kind), pl.Name), "")
}

func (s *Server) koleksiUpdate(w http.ResponseWriter, r *http.Request) {
	if !s.formPanelLimit(w, r, maxKoleksiFormBytes) {
		return
	}
	id, ok := pathID(r)
	kind := r.PostFormValue("jenis")
	if !ok {
		redirectKoleksi(w, r, kind, 0, "", "Koleksi tidak ditemukan.")
		return
	}
	pl, err := s.playlists.Get(id)
	if err != nil {
		redirectKoleksi(w, r, kind, 0, "", userErrorMessage(err))
		return
	}
	kind = pl.Kind
	name := r.PostFormValue("nama")
	if kind == playlists.KindVideo || kind == playlists.KindMuxing {
		err = s.playlists.UpdateWithItems(id, name,
			formIDs(r, "video_id"), formIDs(r, "audio_id"))
	} else {
		err = s.playlists.Rename(id, name)
	}
	if err != nil {
		redirectKoleksi(w, r, kind, 0, "", userErrorMessage(err))
		return
	}
	redirectKoleksi(w, r, kind, 0,
		"Perubahan disimpan. Isi terbaru dipakai saat stream/jadwal start berikutnya.", "")
}

func (s *Server) koleksiDelete(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	id, ok := pathID(r)
	kind := r.PostFormValue("jenis")
	if !ok {
		redirectKoleksi(w, r, kind, 0, "", "Koleksi tidak ditemukan.")
		return
	}
	pl, err := s.playlists.Get(id)
	if err != nil {
		redirectKoleksi(w, r, kind, 0, "", userErrorMessage(err))
		return
	}
	kind = pl.Kind
	if err := s.playlists.Delete(id); err != nil {
		redirectKoleksi(w, r, kind, 0, "", userErrorMessage(err))
		return
	}
	redirectKoleksi(w, r, kind, 0,
		fmt.Sprintf("%s “%s” dihapus. Aset di dalamnya tetap ada di Aset.",
			kindKoleksiLabel(kind), pl.Name), "")
}

// ---------- jalur lama (kompatibilitas) ----------

func redirectPlaylist(w http.ResponseWriter, r *http.Request, pesan, galat string) {
	redirectKoleksi(w, r, playlists.KindVideo, 0, pesan, galat)
}

func (s *Server) playlistCreateLegacy(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	pl, err := s.playlists.Create(r.PostFormValue("nama"),
		r.PostFormValue("mode"), r.PostFormValue("loop") == "1")
	if err != nil {
		redirectPlaylist(w, r, "", userErrorMessage(err))
		return
	}
	redirectPlaylist(w, r, fmt.Sprintf(
		"Playlist “%s” dibuat. Isi video lewat tombol Edit.", pl.Name), "")
}

func (s *Server) playlistAddItem(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	id, ok := pathID(r)
	assetID, aerr := strconv.ParseInt(r.PostFormValue("aset_id"), 10, 64)
	if !ok || aerr != nil || assetID <= 0 {
		redirectPlaylist(w, r, "", "Pilih video dulu dari daftar, lalu klik Tambah.")
		return
	}
	if _, err := s.playlists.AddItem(id, assetID); err != nil {
		redirectPlaylist(w, r, "", userErrorMessage(err))
		return
	}
	redirectPlaylist(w, r, "Video ditambahkan ke playlist.", "")
}

func itemPathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("item"), 10, 64)
	return id, err == nil && id > 0
}

func (s *Server) playlistRemoveItem(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	id, ok1 := pathID(r)
	itemID, ok2 := itemPathID(r)
	if !ok1 || !ok2 {
		redirectPlaylist(w, r, "", "Item tidak ditemukan.")
		return
	}
	if err := s.playlists.RemoveItem(id, itemID); err != nil {
		redirectPlaylist(w, r, "", userErrorMessage(err))
		return
	}
	redirectPlaylist(w, r, "Video dikeluarkan dari playlist. File aslinya tetap ada di Aset.", "")
}

func (s *Server) playlistMoveItem(dir int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.formPanel(w, r) {
			return
		}
		id, ok1 := pathID(r)
		itemID, ok2 := itemPathID(r)
		if !ok1 || !ok2 {
			redirectPlaylist(w, r, "", "Item tidak ditemukan.")
			return
		}
		if err := s.playlists.MoveItem(id, itemID, dir); err != nil {
			redirectPlaylist(w, r, "", userErrorMessage(err))
			return
		}
		redirectPlaylist(w, r, "", "")
	}
}

func (s *Server) playlistReorder(w http.ResponseWriter, r *http.Request) {
	if !s.formPanelLimit(w, r, maxKoleksiFormBytes) {
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "Playlist tidak ditemukan.")
		return
	}
	var ids []int64
	for _, v := range r.PostForm["item_id"] {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			writeJSONError(w, http.StatusBadRequest, "Urutan baru tidak valid.")
			return
		}
		ids = append(ids, n)
	}
	if err := s.playlists.Reorder(id, ids); err != nil {
		writeJSONError(w, http.StatusBadRequest, userErrorMessage(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---------- Judul Playlist ----------

func (s *Server) judulAdd(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	id, ok := pathID(r)
	if !ok {
		redirectKoleksi(w, r, playlists.KindJudul, 0, "", "Grup judul tidak ditemukan.")
		return
	}
	if _, err := s.playlists.AddTitle(id, r.PostFormValue("judul"),
		r.PostFormValue("deskripsi"), r.PostFormValue("tag")); err != nil {
		redirectKoleksi(w, r, playlists.KindJudul, id, "", userErrorMessage(err))
		return
	}
	redirectKoleksi(w, r, playlists.KindJudul, id, "Judul ditambahkan.", "")
}

func (s *Server) judulUpdate(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	id, ok1 := pathID(r)
	itemID, ok2 := itemPathID(r)
	if !ok1 || !ok2 {
		redirectKoleksi(w, r, playlists.KindJudul, id, "", "Judul tidak ditemukan.")
		return
	}
	if err := s.playlists.UpdateTitle(id, itemID, r.PostFormValue("judul"),
		r.PostFormValue("deskripsi"), r.PostFormValue("tag")); err != nil {
		redirectKoleksi(w, r, playlists.KindJudul, id, "", userErrorMessage(err))
		return
	}
	redirectKoleksi(w, r, playlists.KindJudul, id, "Judul disimpan.", "")
}

func (s *Server) judulDelete(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	id, ok1 := pathID(r)
	itemID, ok2 := itemPathID(r)
	if !ok1 || !ok2 {
		redirectKoleksi(w, r, playlists.KindJudul, id, "", "Judul tidak ditemukan.")
		return
	}
	if err := s.playlists.DeleteTitle(id, itemID); err != nil {
		redirectKoleksi(w, r, playlists.KindJudul, id, "", userErrorMessage(err))
		return
	}
	redirectKoleksi(w, r, playlists.KindJudul, id, "Judul dihapus.", "")
}

// multipartUpload hasil parse multipart streaming: satu file di
// temp file milik kita. cleanup menutup + menghapus temp itu;
// pemanggil WAJIB defer cleanup() begitu multipartPanel sukses.
type multipartUpload struct {
	filename string
	file     *os.File // nil bila tidak ada part file
}

func (u *multipartUpload) cleanup() {
	if u != nil && u.file != nil {
		name := u.file.Name()
		u.file.Close()
		os.Remove(name)
		u.file = nil
	}
}

// multipartPanel parse multipart STREAMING (impor CSV/TXT, upload
// gambar) dengan CSRF dicek sedini mungkin: part pertama wajib
// csrf_token (form panel memang menaruhnya pertama) dan token
// divalidasi SEBELUM part file dibaca/disimpan ke temp. Request
// tanpa CSRF valid, atau file mendahului CSRF, ditolak 403 tanpa
// menyentuh disk. Tidak memakai ParseMultipartForm, jadi tidak ada
// temp file stdlib yang tertinggal; satu-satunya temp adalah
// milik kita dan dibersihkan cleanup() pemanggil (defer) serta di
// semua jalur gagal di sini. Batas body ditegakkan MaxBytesReader.
func (s *Server) multipartPanel(w http.ResponseWriter, r *http.Request,
	maxBytes int64) (*multipartUpload, bool) {
	return s.multipartPanelField(w, r, maxBytes, "file")
}

// multipartPanelField seperti multipartPanel dengan nama field file
// tertentu (mis. client_secret_json upload kredensial).
func (s *Server) multipartPanelField(w http.ResponseWriter, r *http.Request,
	maxBytes int64, fileField string) (*multipartUpload, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	mr, err := r.MultipartReader()
	if err != nil {
		http.Error(w, "Form tidak valid atau file terlalu besar.", http.StatusBadRequest)
		return nil, false
	}
	// Part pertama: csrf_token.
	part, err := mr.NextPart()
	if err != nil || part.FormName() != "csrf_token" || part.FileName() != "" {
		http.Error(w, "Token CSRF tidak valid. Muat ulang halaman lalu coba lagi.",
			http.StatusForbidden)
		return nil, false
	}
	token, err := io.ReadAll(io.LimitReader(part, 4096))
	part.Close()
	sess := sessionFrom(r)
	if err != nil || len(token) == 0 ||
		subtle.ConstantTimeCompare(token, []byte(sess.CSRFToken)) != 1 {
		http.Error(w, "Token CSRF tidak valid. Muat ulang halaman lalu coba lagi.",
			http.StatusForbidden)
		return nil, false
	}
	up := &multipartUpload{}
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			up.cleanup()
			http.Error(w, "Form tidak valid atau file terlalu besar.", http.StatusBadRequest)
			return nil, false
		}
		if part.FormName() == fileField && part.FileName() != "" && up.file == nil {
			tmp, err := os.CreateTemp("", "gowanstream-upload-*")
			if err != nil {
				part.Close()
				up.cleanup()
				s.serverError(w, err)
				return nil, false
			}
			up.file = tmp
			up.filename = part.FileName()
			if _, err := io.Copy(tmp, part); err != nil {
				part.Close()
				up.cleanup()
				http.Error(w, "Form tidak valid atau file terlalu besar.", http.StatusBadRequest)
				return nil, false
			}
			if _, err := tmp.Seek(0, io.SeekStart); err != nil {
				part.Close()
				up.cleanup()
				s.serverError(w, err)
				return nil, false
			}
		} else {
			// Part lain dibuang (tetap dibatasi MaxBytesReader).
			if _, err := io.Copy(io.Discard, part); err != nil {
				part.Close()
				up.cleanup()
				http.Error(w, "Form tidak valid atau file terlalu besar.", http.StatusBadRequest)
				return nil, false
			}
		}
		part.Close()
	}
	return up, true
}

func (s *Server) judulImport(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	up, mok := s.multipartPanel(w, r, playlists.MaxImportBytes+(1<<20))
	if !mok {
		return
	}
	defer up.cleanup()
	if !ok {
		redirectKoleksi(w, r, playlists.KindJudul, 0, "", "Grup judul tidak ditemukan.")
		return
	}
	if up.file == nil {
		redirectKoleksi(w, r, playlists.KindJudul, id, "",
			"Pilih file CSV atau TXT dulu.")
		return
	}
	n, err := s.playlists.ImportTitles(id, up.filename, up.file)
	if err != nil {
		redirectKoleksi(w, r, playlists.KindJudul, id, "", userErrorMessage(err))
		return
	}
	redirectKoleksi(w, r, playlists.KindJudul, id,
		fmt.Sprintf("%d judul diimpor.", n), "")
}

func (s *Server) judulExport(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	pl, err := s.playlists.Get(id)
	if err != nil || pl.Kind != playlists.KindJudul {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition",
		`attachment; filename="judul-playlist.csv"`)
	if err := s.playlists.ExportTitlesCSV(id, w); err != nil {
		log.Printf("ekspor judul %d: %v", id, err)
	}
}

func (s *Server) judulTemplate(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	pl, err := s.playlists.Get(id)
	if err != nil || pl.Kind != playlists.KindJudul {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition",
		`attachment; filename="template-judul.csv"`)
	_, _ = w.Write([]byte("judul,deskripsi,tag\n" +
		"\"Contoh Judul Live\",\"Deskripsi contoh\",\"tag1, tag2\"\n"))
}

// ---------- Thumbnail Playlist ----------

func (s *Server) thumbnailFromFolder(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	id, ok := pathID(r)
	if !ok {
		redirectKoleksi(w, r, playlists.KindThumbnail, 0, "", "Grup thumbnail tidak ditemukan.")
		return
	}
	folderID, ferr := strconv.ParseInt(r.PostFormValue("folder_id"), 10, 64)
	if ferr != nil || folderID < 0 {
		redirectKoleksi(w, r, playlists.KindThumbnail, id, "",
			"Folder gambar tidak valid. Pilih folder dari daftar.")
		return
	}
	n, err := s.playlists.AddImagesFromFolder(id, folderID)
	if err != nil {
		redirectKoleksi(w, r, playlists.KindThumbnail, id, "", userErrorMessage(err))
		return
	}
	redirectKoleksi(w, r, playlists.KindThumbnail, id,
		fmt.Sprintf("%d thumbnail ditarik dari folder.", n), "")
}

func (s *Server) thumbnailFromFile(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	id, ok := pathID(r)
	assetID, aerr := strconv.ParseInt(r.PostFormValue("aset_id"), 10, 64)
	if !ok || aerr != nil || assetID <= 0 {
		redirectKoleksi(w, r, playlists.KindThumbnail, id, "", "Pilih file gambar dulu.")
		return
	}
	n, err := s.playlists.AddImages(id, []int64{assetID})
	if err != nil {
		redirectKoleksi(w, r, playlists.KindThumbnail, id, "", userErrorMessage(err))
		return
	}
	if n == 0 {
		redirectKoleksi(w, r, playlists.KindThumbnail, id, "Gambar itu sudah ada di grup ini.", "")
		return
	}
	redirectKoleksi(w, r, playlists.KindThumbnail, id, "Thumbnail ditambahkan.", "")
}

func (s *Server) thumbnailUpload(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	up, mok := s.multipartPanel(w, r, assets.MaxDirectImageBytes+(1<<20))
	if !mok {
		return
	}
	defer up.cleanup()
	if !ok {
		redirectKoleksi(w, r, playlists.KindThumbnail, 0, "", "Grup thumbnail tidak ditemukan.")
		return
	}
	pl, err := s.playlists.Get(id)
	if err != nil || pl.Kind != playlists.KindThumbnail {
		redirectKoleksi(w, r, playlists.KindThumbnail, 0, "", "Grup thumbnail tidak ditemukan.")
		return
	}
	if up.file == nil {
		redirectKoleksi(w, r, playlists.KindThumbnail, id, "", "Pilih file gambar dulu.")
		return
	}
	asset, err := s.assets.CreateGambarUpload(up.filename, up.file)
	if err != nil {
		redirectKoleksi(w, r, playlists.KindThumbnail, id, "", userErrorMessage(err))
		return
	}
	if _, err := s.playlists.AddImages(id, []int64{asset.ID}); err != nil {
		redirectKoleksi(w, r, playlists.KindThumbnail, id, "",
			"Gambar terupload ke Aset tapi gagal masuk grup: "+userErrorMessage(err))
		return
	}
	redirectKoleksi(w, r, playlists.KindThumbnail, id,
		fmt.Sprintf("Thumbnail “%s” diupload dan ditambahkan.", asset.Name), "")
}

func (s *Server) thumbnailBulkDelete(w http.ResponseWriter, r *http.Request) {
	if !s.formPanelLimit(w, r, maxKoleksiFormBytes) {
		return
	}
	id, ok := pathID(r)
	if !ok {
		redirectKoleksi(w, r, playlists.KindThumbnail, 0, "", "Grup thumbnail tidak ditemukan.")
		return
	}
	n, err := s.playlists.RemoveImages(id, formIDs(r, "item_id"))
	if err != nil {
		redirectKoleksi(w, r, playlists.KindThumbnail, id, "", userErrorMessage(err))
		return
	}
	redirectKoleksi(w, r, playlists.KindThumbnail, id,
		fmt.Sprintf("%d thumbnail dikeluarkan dari grup. File gambarnya tetap ada di Aset.", n), "")
}

// rotasiBerikutnya memajukan rotasi grup judul/thumbnail manual satu
// item (melewati item berikutnya) untuk run YouTube API selanjutnya.
func (s *Server) rotasiBerikutnya(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	id, ok := pathID(r)
	if !ok {
		redirectKoleksi(w, r, "", 0, "", "Grup tidak ditemukan.")
		return
	}
	p, err := s.playlists.Get(id)
	if err != nil {
		redirectKoleksi(w, r, "", 0, "", userErrorMessage(err))
		return
	}
	if p.Kind != playlists.KindJudul && p.Kind != playlists.KindThumbnail {
		redirectKoleksi(w, r, p.Kind, 0, "",
			"Rotasi hanya untuk grup Judul dan grup Thumbnail.")
		return
	}
	info, err := s.youtube.AdvanceRotation(id, p.Kind)
	if err != nil {
		redirectKoleksi(w, r, p.Kind, id, "", err.Error())
		return
	}
	redirectKoleksi(w, r, p.Kind, id, fmt.Sprintf(
		"Rotasi dimajukan. Berikutnya item %d dari %d — “%s” untuk run YouTube API selanjutnya.",
		info.NextIndex+1, info.Count, info.NextLabel), "")
}
