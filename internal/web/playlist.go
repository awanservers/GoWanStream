package web

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/awanservers/GoWanStream/internal/assets"
	"github.com/awanservers/GoWanStream/internal/destinations"
	"github.com/awanservers/GoWanStream/internal/playlists"
)

// Halaman Playlist (Task 5). Semua POST wajib auth + CSRF form.
// Halaman Live (stream + tujuan) ada di live.go (Task 7). Stream key
// tidak pernah dirender utuh: hanya bentuk masked dari destinations.

func (s *Server) registerPlaylistRoutes(mux *http.ServeMux) {
	auth := func(h http.HandlerFunc) http.Handler { return s.requireAuth(h) }
	mux.Handle("GET /playlist", auth(s.playlistPage))
	mux.Handle("POST /playlist", auth(s.playlistCreate))
	mux.Handle("POST /playlist/{id}/ubah", auth(s.playlistUpdate))
	mux.Handle("POST /playlist/{id}/hapus", auth(s.playlistDelete))
	mux.Handle("POST /playlist/{id}/item", auth(s.playlistAddItem))
	mux.Handle("POST /playlist/{id}/item/{item}/hapus", auth(s.playlistRemoveItem))
	mux.Handle("POST /playlist/{id}/item/{item}/naik", auth(s.playlistMoveItem(-1)))
	mux.Handle("POST /playlist/{id}/item/{item}/turun", auth(s.playlistMoveItem(1)))
	mux.Handle("POST /playlist/{id}/urutan", auth(s.playlistReorder))
}

// userErrorMessage pesan error yang aman tampil ke user: validasi,
// guard dipakai, dan tidak-ditemukan apa adanya; error lain generik
// (detailnya ke log server, bukan ke halaman — bisa memuat path/SQL).
func userErrorMessage(err error) string {
	var pv *playlists.ErrValidation
	var pu *playlists.ErrInUse
	var dv *destinations.ErrValidation
	var du *destinations.ErrInUse
	switch {
	case errors.As(err, &pv), errors.As(err, &pu),
		errors.As(err, &dv), errors.As(err, &du):
		return err.Error()
	case errors.Is(err, playlists.ErrNotFound),
		errors.Is(err, destinations.ErrNotFound):
		return "Data tidak ditemukan. Muat ulang halaman lalu coba lagi."
	default:
		log.Printf("error playlist/tujuan: %v", err)
		return "Terjadi kesalahan di server. Coba lagi."
	}
}

// ---------- view model playlist ----------

type playlistItemView struct {
	ID         int64
	AssetID    int64
	Position   int
	Name       string
	Meta       string
	Badge      string
	BadgeClass string
	ThumbURL   string
}

type playlistView struct {
	ID        int64
	Name      string
	OrderMode string
	Loop      bool
	Meta      string // "12 video · 1:24:00 total · urut · loop"
	Warnings  []string
	Items     []playlistItemView
}

type videoOption struct {
	ID   int64
	Name string
	Meta string
}

type playlistPageData struct {
	Playlists    []playlistView
	Videos       []videoOption
	Folders      []asetFolderView
	FolderFilter string
	Search       string
}

func playlistItemMeta(it playlists.Item) string {
	var parts []string
	if it.DurationSeconds != nil {
		parts = append(parts, humanDuration(*it.DurationSeconds))
	}
	if it.Width != nil && it.Height != nil {
		parts = append(parts, fmt.Sprintf("%d×%d", *it.Width, *it.Height))
	}
	codecs := it.VideoCodec
	if it.AudioCodec != "" {
		if codecs != "" {
			codecs += " + "
		}
		codecs += it.AudioCodec
	}
	if codecs != "" {
		parts = append(parts, codecs)
	}
	if it.FPS != nil {
		parts = append(parts, fmt.Sprintf("%s fps",
			strings.TrimRight(strings.TrimRight(
				fmt.Sprintf("%.3f", *it.FPS), "0"), ".")))
	}
	return strings.Join(parts, " · ")
}

func toPlaylistView(p playlists.Playlist) playlistView {
	mode := "diputar berurutan"
	if p.OrderMode == playlists.ModeAcak {
		mode = "diputar acak"
	}
	loop := "berhenti di akhir"
	if p.Loop {
		loop = "loop mengulang terus"
	}
	v := playlistView{
		ID: p.ID, Name: p.Name, OrderMode: p.OrderMode, Loop: p.Loop,
		Warnings: p.Warnings,
		Meta: fmt.Sprintf("%d video · %s total · %s · %s",
			len(p.Items), humanDuration(p.TotalDuration), mode, loop),
	}
	for _, it := range p.Items {
		row := playlistItemView{
			ID: it.ID, AssetID: it.AssetID, Position: it.Position,
			Name: it.AssetName, Meta: playlistItemMeta(it),
		}
		switch {
		case it.ProbeStatus == "memproses":
			row.Badge, row.BadgeClass = "MEMPROSES", "badge-proses"
		case it.Readiness == "ready":
			row.Badge, row.BadgeClass = "READY", "badge-ready"
		default:
			row.Badge, row.BadgeClass = "BELUM READY", "badge-belum"
		}
		if it.ThumbnailPath != "" {
			row.ThumbURL = fmt.Sprintf("/aset/%d/thumbnail", it.AssetID)
		}
		v.Items = append(v.Items, row)
	}
	return v
}

func (s *Server) playlistPage(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	list, err := s.playlists.List()
	if err != nil {
		s.serverError(w, err)
		return
	}
	// Pemilih video: filter folder + pencarian nama.
	search := strings.TrimSpace(r.URL.Query().Get("cari"))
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
	folders, err := s.assets.ListFolders(assets.KindVideo)
	if err != nil {
		s.serverError(w, err)
		return
	}
	if folderID != nil {
		found := false
		for _, f := range folders {
			if f.ID == *folderID {
				found = true
			}
		}
		if !found {
			folderID, filter, folderParam = nil, false, ""
		}
	}
	videos, err := s.assets.ListAssets(assets.KindVideo, folderID, filter)
	if err != nil {
		s.serverError(w, err)
		return
	}

	page := &playlistPageData{FolderFilter: folderParam, Search: search}
	for _, f := range folders {
		page.Folders = append(page.Folders, asetFolderView{
			ID: f.ID, Name: f.Name, Count: f.Count,
			Active: folderID != nil && *folderID == f.ID,
		})
	}
	lower := strings.ToLower(search)
	for _, a := range videos {
		if lower != "" && !strings.Contains(strings.ToLower(a.Name), lower) {
			continue
		}
		page.Videos = append(page.Videos, videoOption{
			ID: a.ID, Name: a.Name, Meta: assetMeta(a),
		})
	}
	for _, p := range list {
		page.Playlists = append(page.Playlists, toPlaylistView(p))
	}

	data := s.baseData("playlist", sess)
	data.Title = "Playlist"
	data.Heading = "Playlist"
	data.Description = "Daftar video yang diputar berurutan atau acak saat live. Satu video boleh masuk berkali-kali. Mengubah playlist yang sedang live tidak mengganggu siaran; perubahan berlaku saat stream di-start atau di-restart berikutnya."
	data.Playlist = page
	if msg := r.URL.Query().Get("pesan"); msg != "" {
		data.Notice = truncateRunes(msg, 500)
	}
	if msg := r.URL.Query().Get("galat"); msg != "" {
		data.Error = truncateRunes(msg, 500)
	}
	s.render(w, http.StatusOK, "playlist", "layout", data)
}

func redirectPlaylist(w http.ResponseWriter, r *http.Request, pesan, galat string) {
	q := url.Values{}
	if v := r.PostFormValue("cari"); v != "" {
		q.Set("cari", v)
	}
	if v := r.PostFormValue("folder"); v != "" {
		q.Set("folder", v)
	}
	if pesan != "" {
		q.Set("pesan", pesan)
	}
	if galat != "" {
		q.Set("galat", galat)
	}
	http.Redirect(w, r, "/playlist?"+q.Encode(), http.StatusSeeOther)
}

func playlistFormValues(r *http.Request) (name, mode string, loop bool) {
	return r.PostFormValue("nama"), r.PostFormValue("mode"),
		r.PostFormValue("loop") == "1"
}

func (s *Server) playlistCreate(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	name, mode, loop := playlistFormValues(r)
	pl, err := s.playlists.Create(name, mode, loop)
	if err != nil {
		redirectPlaylist(w, r, "", userErrorMessage(err))
		return
	}
	redirectPlaylist(w, r, fmt.Sprintf(
		"Playlist “%s” dibuat. Tambahkan video dari daftar pilihan di playlist itu.", pl.Name), "")
}

func (s *Server) playlistUpdate(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	id, ok := pathID(r)
	if !ok {
		redirectPlaylist(w, r, "", "Playlist tidak ditemukan.")
		return
	}
	name, mode, loop := playlistFormValues(r)
	if err := s.playlists.Update(id, name, mode, loop); err != nil {
		redirectPlaylist(w, r, "", userErrorMessage(err))
		return
	}
	redirectPlaylist(w, r, "Playlist disimpan.", "")
}

func (s *Server) playlistDelete(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	id, ok := pathID(r)
	if !ok {
		redirectPlaylist(w, r, "", "Playlist tidak ditemukan.")
		return
	}
	pl, err := s.playlists.Get(id)
	if err != nil {
		redirectPlaylist(w, r, "", userErrorMessage(err))
		return
	}
	if err := s.playlists.Delete(id); err != nil {
		redirectPlaylist(w, r, "", userErrorMessage(err))
		return
	}
	redirectPlaylist(w, r, fmt.Sprintf(
		"Playlist “%s” dihapus. Video di dalamnya tetap ada di Aset.", pl.Name), "")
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

// playlistReorder urutan penuh dari drag JS: respons JSON, bukan
// redirect. Tanpa JS urutan tetap bisa diatur tombol naik/turun.
func (s *Server) playlistReorder(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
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
