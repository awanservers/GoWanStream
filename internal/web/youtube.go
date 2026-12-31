package web

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/awanservers/GoWanStream/internal/destinations"
	"github.com/awanservers/GoWanStream/internal/streams"
	"github.com/awanservers/GoWanStream/internal/youtube"
)

// Menu YouTube API (fase streaming tahap 2): kredensial OAuth client
// Google (upload JSON client_secret atau input manual, secret
// terenkripsi tampil ••••), redirect URI persis origin panel, tautkan
// channel OAuth (state anti-CSRF), daftar channel nama/avatar/id +
// status jujur, putuskan tautan. Avatar diproksi panel supaya CSP
// img-src 'self' tidak perlu dilonggarkan ke domain Google.

type youtubePageData struct {
	// Tab aktif: kredensial | channel (tab tampilan).
	Tab      string
	Config   youtube.Config
	Channels []youtube.Channel
	// Pagination Channel Tertaut (Channels utuh untuk hitungan;
	// yang dirender daftar hanya ChannelsPage).
	ChannelsPage      []youtube.Channel
	ChannelPage       int
	ChannelTotalPages int
	ChannelTotal      int
	ChannelPrevHref   string
	ChannelNextHref   string
	RedirectURI       string
	// RedirectWarning peringatan redirect URI JSON belum memuat URI
	// panel (dari query sesudah upload JSON).
	RedirectWarning string
}

func (s *Server) registerYouTubeRoutes(mux *http.ServeMux) {
	auth := func(h http.HandlerFunc) http.Handler { return s.requireAuth(h) }
	mux.Handle("GET /youtube-api", auth(s.youtubePage))
	mux.Handle("POST /youtube-api/kredensial", auth(s.youtubeSaveManual))
	mux.Handle("POST /youtube-api/kredensial-json", auth(s.youtubeSaveJSON))
	mux.Handle("GET /youtube-api/tautkan", auth(s.youtubeLinkStart))
	mux.Handle("GET /youtube-api/callback", auth(s.youtubeCallback))
	mux.Handle("POST /youtube-api/channel/{id}/putuskan", auth(s.youtubeDisconnect))
	mux.Handle("POST /youtube-api/channel/{id}/cek", auth(s.youtubeCheck))
	mux.Handle("GET /youtube-api/channel/{id}/avatar", auth(s.youtubeAvatar))
}

// youtubeRedirectURI redirect URI OAuth persis origin panel saat ini.
func youtubeRedirectURI(r *http.Request) string {
	scheme := "http"
	if isHTTPS(r) {
		scheme = "https"
	}
	return scheme + "://" + r.Host + "/youtube-api/callback"
}

func redirectYouTube(w http.ResponseWriter, r *http.Request, pesan, galat string) {
	redirectYouTubeTab(w, r, "", pesan, galat)
}

// redirectYouTubeTab kembali ke tab tertentu (aksi channel membuka
// tab Channel, bukan Kredensial).
func redirectYouTubeTab(w http.ResponseWriter, r *http.Request, tab, pesan, galat string) {
	q := url.Values{}
	if tab != "" {
		q.Set("tab", tab)
	}
	if pesan != "" {
		q.Set("pesan", pesan)
	}
	if galat != "" {
		q.Set("galat", galat)
	}
	target := "/youtube-api"
	if len(q) > 0 {
		target += "?" + q.Encode()
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (s *Server) youtubePage(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	cfg, err := s.youtube.GetConfig()
	if err != nil {
		s.serverError(w, err)
		return
	}
	channels, err := s.youtube.ListChannels()
	if err != nil {
		s.serverError(w, err)
		return
	}
	data := s.baseData("youtube-api", sess)
	data.Title = "YouTube API"
	data.Heading = "YouTube API"
	data.Description = "Tautkan channel untuk siaran YouTube otomatis."
	data.DescriptionHelp = "Tautkan channel YouTube supaya siaran dibuat otomatis dari modal Live Manual/Jadwal: judul, deskripsi, kategori, privasi, tag, thumbnail, pengungkapan AI, dan iklan berkala diatur panel, stream key dibuat YouTube tiap run dan tidak pernah tampil."
	tab := "kredensial"
	if r.URL.Query().Get("tab") == "channel" {
		tab = "channel"
	}
	yt := &youtubePageData{
		Tab:             tab,
		Config:          cfg,
		Channels:        channels,
		ChannelTotal:    len(channels),
		RedirectURI:     youtubeRedirectURI(r),
		RedirectWarning: truncateRunes(r.URL.Query().Get("peringatan"), 600),
	}
	yt.ChannelsPage, yt.ChannelPage, yt.ChannelTotalPages =
		paginateSlice(channels, halamanParamNama(r.URL.Query(), "halaman_channel"))
	channelHref := func(halaman int) string {
		return "/youtube-api?tab=channel&halaman_channel=" +
			strconv.Itoa(halaman)
	}
	if yt.ChannelPage > 1 {
		yt.ChannelPrevHref = channelHref(yt.ChannelPage - 1)
	}
	if yt.ChannelPage < yt.ChannelTotalPages {
		yt.ChannelNextHref = channelHref(yt.ChannelPage + 1)
	}
	data.YouTube = yt
	if msg := r.URL.Query().Get("pesan"); msg != "" {
		data.Notice = truncateRunes(msg, 1200)
	}
	if msg := r.URL.Query().Get("galat"); msg != "" {
		data.Error = truncateRunes(msg, 1200)
	}
	s.render(w, http.StatusOK, "youtube-api", "layout", data)
}

func (s *Server) youtubeSaveManual(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	err := s.youtube.SaveConfig(r.PostFormValue("client_id"),
		r.PostFormValue("client_secret"))
	if err != nil {
		redirectYouTube(w, r, "", err.Error())
		return
	}
	redirectYouTube(w, r,
		"Kredensial Google disimpan. Client secret terenkripsi dan tidak ditampilkan lagi; sekarang daftarkan redirect URI di bawah ke OAuth client, lalu tautkan channel.", "")
}

func (s *Server) youtubeSaveJSON(w http.ResponseWriter, r *http.Request) {
	// Parse multipart streaming dengan CSRF divalidasi sebelum part
	// file dibaca (multipartPanelField), bukan ParseMultipartForm
	// yang memproses seluruh body sebelum CSRF dicek.
	up, ok := s.multipartPanelField(w, r, 128<<10, "client_secret_json")
	if !ok {
		return
	}
	defer up.cleanup()
	if up.file == nil {
		redirectYouTube(w, r, "",
			"Pilih file JSON client_secret dulu, lalu klik Upload JSON.")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(up.file, 64*1024+1))
	if err != nil {
		redirectYouTube(w, r, "", "File JSON gagal dibaca. Coba upload lagi.")
		return
	}
	redirectURIs, err := s.youtube.SaveConfigJSON(raw)
	if err != nil {
		redirectYouTube(w, r, "", err.Error())
		return
	}
	want := youtubeRedirectURI(r)
	found := false
	for _, uri := range redirectURIs {
		if uri == want {
			found = true
		}
	}
	pesan := "Kredensial Google dari JSON disimpan. Client secret terenkripsi dan tidak ditampilkan lagi."
	if !found {
		q := url.Values{}
		q.Set("pesan", pesan)
		q.Set("peringatan", fmt.Sprintf(
			"Redirect URI panel %s belum ada di daftar redirect URI file JSON itu. Tambahkan URI persis itu ke Authorized redirect URIs OAuth client Web application di Google Cloud Console sebelum menautkan channel, atau Google menolak dengan redirect_uri_mismatch.",
			want))
		http.Redirect(w, r, "/youtube-api?"+q.Encode(), http.StatusSeeOther)
		return
	}
	// Sukses bersih: langsung tab Channel untuk tautkan channel.
	// (Cabang peringatan di atas tetap tab Kredensial supaya
	// peringatan redirect URI-nya terlihat.)
	redirectYouTubeTab(w, r, "channel", pesan+" Redirect URI panel sudah terdaftar di client itu; sekarang tautkan channel.", "")
}

// youtubeLinkStart mulai OAuth: buat state anti-CSRF terikat user
// sesi, redirect ke halaman otorisasi Google.
func (s *Server) youtubeLinkStart(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	state, err := s.youtube.NewOAuthState(sess.UserID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	authURL, err := s.youtube.AuthURLFor(youtubeRedirectURI(r), state)
	if err != nil {
		redirectYouTube(w, r, "", err.Error())
		return
	}
	http.Redirect(w, r, authURL, http.StatusSeeOther)
}

// youtubeCallback selesai OAuth: validasi state sekali pakai, tukar
// code, simpan channel + refresh token terenkripsi.
func (s *Server) youtubeCallback(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	q := r.URL.Query()
	if oauthErr := q.Get("error"); oauthErr != "" {
		// State tetap dihabiskan supaya tidak bisa dipakai ulang.
		_ = s.youtube.ConsumeOAuthState(q.Get("state"), sess.UserID)
		redirectYouTube(w, r, "",
			"Penautan channel dibatalkan/ditolak di Google ("+oauthErr+"). Tidak ada channel yang ditautkan.")
		return
	}
	if err := s.youtube.ConsumeOAuthState(q.Get("state"), sess.UserID); err != nil {
		redirectYouTube(w, r, "", err.Error())
		return
	}
	code := q.Get("code")
	if code == "" {
		redirectYouTube(w, r, "",
			"Google tidak mengembalikan code OAuth. Mulai lagi dari tombol Tautkan Channel.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	channels, err := s.youtube.LinkChannel(ctx, code, youtubeRedirectURI(r))
	if err != nil {
		redirectYouTube(w, r, "", err.Error())
		return
	}
	names := make([]string, 0, len(channels))
	for _, ch := range channels {
		names = append(names, "“"+ch.Title+"”")
	}
	redirectYouTubeTab(w, r, "channel", fmt.Sprintf(
		"Channel %s tertaut. Sekarang centang “Buat siaran YouTube otomatis” di modal Live Manual/Jadwal untuk memakainya.",
		strings.Join(names, ", ")), "")
}

func (s *Server) youtubeDisconnect(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	id, ok := pathID(r)
	if !ok {
		redirectYouTubeTab(w, r, "channel", "", "Channel tidak ditemukan.")
		return
	}
	ch, err := s.youtube.GetChannel(id)
	if err != nil {
		redirectYouTubeTab(w, r, "channel", "", "Channel tidak ditemukan.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := s.youtube.Disconnect(ctx, id); err != nil {
		redirectYouTubeTab(w, r, "channel", "", err.Error())
		return
	}
	redirectYouTubeTab(w, r, "channel", fmt.Sprintf(
		"Tautan channel “%s” diputus dan refresh tokennya dihapus dari panel. Sesi/jadwal yang memakai channel ini gagal start dengan pesan jelas sampai channel ditautkan ulang.",
		ch.Title), "")
}

func (s *Server) youtubeCheck(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	id, ok := pathID(r)
	if !ok {
		redirectYouTubeTab(w, r, "channel", "", "Channel tidak ditemukan.")
		return
	}
	ch, err := s.youtube.GetChannel(id)
	if err != nil {
		redirectYouTubeTab(w, r, "channel", "", "Channel tidak ditemukan.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := s.youtube.CheckChannel(ctx, id); err != nil {
		redirectYouTubeTab(w, r, "channel", "", fmt.Sprintf("Channel “%s”: %s", ch.Title, err.Error()))
		return
	}
	redirectYouTubeTab(w, r, "channel", fmt.Sprintf(
		"Channel “%s” terhubung, refresh token masih berlaku.", ch.Title), "")
}

// youtubeAvatar proksi avatar channel dari domain gambar Google
// (CSP img-src 'self' tetap ketat). Host divalidasi ketat supaya
// bukan proksi terbuka.
func (s *Server) youtubeAvatar(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	ch, err := s.youtube.GetChannel(id)
	if err != nil || ch.AvatarURL == "" {
		http.NotFound(w, r)
		return
	}
	if !avatarHostAllowed(ch.AvatarURL) {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ch.AvatarURL, nil)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	// Redirect hanya ke host gambar Google yang sama-sama
	// diizinkan: avatar tidak boleh jadi proksi terbuka lewat
	// redirect ke host lain.
	client := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 || !avatarHostAllowed(req.URL.String()) {
				return fmt.Errorf("redirect avatar tidak diizinkan")
			}
			return nil
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer resp.Body.Close()
	ct := resp.Header.Get("Content-Type")
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(ct, "image/") {
		http.NotFound(w, r)
		return
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	_, _ = w.Write(raw)
}

// ---------- form blok YouTube API modal live/jadwal ----------

// parseYouTubeForm membaca blok API modal (prefix field yt_).
// Checkbox yt_enabled tidak tercentang = konfigurasi mati, isian
// lain diabaikan (perilaku tahap 1 persis). Grup judul/thumbnail
// jadwal dibaca terpisah handler jadwal (field lama), jadi di sini
// grup hanya dari field yt_title_playlist_id/yt_thumbnail_playlist_id
// bila ada.
func parseYouTubeForm(r *http.Request) streams.YouTubeConfig {
	cfg := streams.YouTubeConfig{
		Enabled:             r.PostFormValue("yt_enabled") == "1",
		ChannelID:           formInt64(r, "yt_channel_id"),
		Title:               r.PostFormValue("yt_title"),
		Description:         r.PostFormValue("yt_description"),
		CategoryID:          r.PostFormValue("yt_category_id"),
		Privacy:             r.PostFormValue("yt_privacy"),
		Tags:                r.PostFormValue("yt_tags"),
		ThumbnailAssetID:    formInt64(r, "yt_thumbnail_asset_id"),
		TitlePlaylistID:     formInt64(r, "yt_title_playlist_id"),
		ThumbnailPlaylistID: formInt64(r, "yt_thumbnail_playlist_id"),
		AIDisclosure:        r.PostFormValue("yt_ai_disclosure"),
		AdsEnabled:          r.PostFormValue("yt_ads_enabled") == "1",
		AdsIntervalMinutes:  int(formInt64(r, "yt_ads_interval_minutes")),
	}
	switch r.PostFormValue("yt_made_for_kids") {
	case "ya":
		kids := true
		cfg.MadeForKids = &kids
	case "tidak":
		kids := false
		cfg.MadeForKids = &kids
	}
	if cfg.CategoryID != "" && !youtube.ValidCategory(cfg.CategoryID) {
		cfg.CategoryID = "24"
	}
	return cfg
}

func formInt64(r *http.Request, name string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(r.PostFormValue(name)), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// resolveYouTubeDestination tujuan placeholder channel untuk sesi
// API. Channel wajib ada; status terputus/kedaluwarsa tidak menolak
// simpan (start gagal jujur tercatat, jadwal bisa jalan sesudah
// tautan ulang).
func (s *Server) resolveYouTubeDestination(cfg streams.YouTubeConfig) (destinations.Destination, error) {
	if cfg.ChannelID <= 0 {
		return destinations.Destination{},
			&streams.ErrValidation{Message: "Pilih channel YouTube yang sudah ditautkan di menu YouTube API."}
	}
	ch, err := s.youtube.GetChannel(cfg.ChannelID)
	if err != nil {
		return destinations.Destination{},
			&streams.ErrValidation{Message: "Channel YouTube yang dipilih tidak ditemukan. Tautkan channel dulu di menu YouTube API."}
	}
	return s.destinations.EnsureYouTubeDestination(ch.ID, ch.Title)
}

// checkYouTubePlatform blok API hanya untuk platform YouTube:
// tujuan tersimpan terpilih harus YouTube, platform form harus
// YouTube. Tanpa checkbox API perilaku tahap 1 tidak berubah.
func (s *Server) checkYouTubePlatform(r *http.Request) error {
	if id := parseFormID(r, "tujuan_id"); id > 0 {
		dest, err := s.destinations.Get(id)
		if err != nil {
			return &streams.ErrValidation{Message: "Tujuan tersimpan yang dipilih tidak ditemukan. Muat ulang halaman lalu coba lagi."}
		}
		if dest.Platform != destinations.PlatformYouTube {
			return &streams.ErrValidation{Message: "Siaran YouTube otomatis hanya untuk platform YouTube. Tujuan tersimpan yang dipilih bukan YouTube; kosongkan tujuan tersimpan atau matikan pilihan otomatisnya."}
		}
		return nil
	}
	if platform := r.PostFormValue("platform"); platform != "" &&
		platform != destinations.PlatformYouTube {
		return &streams.ErrValidation{Message: "Siaran YouTube otomatis hanya untuk platform YouTube. Ganti platform ke YouTube atau matikan pilihan otomatisnya."}
	}
	return nil
}

// avatarHostAllowed URL https host gambar Google saja.
func avatarHostAllowed(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" {
		return false
	}
	host := u.Hostname()
	return host == "googleusercontent.com" || host == "ggpht.com" ||
		strings.HasSuffix(host, ".googleusercontent.com") ||
		strings.HasSuffix(host, ".ggpht.com")
}
