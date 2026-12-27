package youtube

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/awanservers/GoWanStream/internal/engine"
)

// ---------- rotasi grup Judul/Thumbnail ----------

// RotationInfo keadaan rotasi satu grup untuk UI: item berikutnya
// yang akan dipakai run API selanjutnya.
type RotationInfo struct {
	Count     int
	NextIndex int // 0-based di dalam grup
	NextLabel string
}

// rotationCount jumlah item grup (judul dari title_items, thumbnail
// dari playlist_items sisi gambar).
func (s *Service) rotationCount(playlistID int64, kind string) (int, error) {
	var n int
	var err error
	if kind == "judul" {
		err = s.db.QueryRow(`SELECT COUNT(*) FROM title_items
			WHERE playlist_id = ?`, playlistID).Scan(&n)
	} else {
		err = s.db.QueryRow(`SELECT COUNT(*) FROM playlist_items
			WHERE playlist_id = ? AND side = 'gambar'`, playlistID).Scan(&n)
	}
	return n, err
}

// nextRotationIndex indeks klaim berikutnya: indeks terkecil di
// pool rilis (klaim gagal yang belum terpakai lagi) bila ada, selain
// itu penghitung rotation_next_index.
func (s *Service) nextRotationIndex(playlistID int64) (int, error) {
	var pooled sql.NullInt64
	if err := s.db.QueryRow(`SELECT MIN(claim_index) FROM rotation_released
		WHERE playlist_id = ?`, playlistID).Scan(&pooled); err != nil {
		return 0, err
	}
	if pooled.Valid {
		return int(pooled.Int64), nil
	}
	var next int
	err := s.db.QueryRow(`SELECT rotation_next_index FROM playlists
		WHERE id = ?`, playlistID).Scan(&next)
	return next, err
}

// RotationInfo info rotasi grup; grup kosong Count=0.
func (s *Service) RotationInfo(playlistID int64, kind string) (RotationInfo, error) {
	count, err := s.rotationCount(playlistID, kind)
	if err != nil {
		return RotationInfo{}, err
	}
	if count == 0 {
		return RotationInfo{}, nil
	}
	next, err := s.nextRotationIndex(playlistID)
	if err != nil {
		return RotationInfo{}, err
	}
	idx := next % count
	label, err := s.rotationLabel(playlistID, kind, idx)
	if err != nil {
		return RotationInfo{}, err
	}
	return RotationInfo{Count: count, NextIndex: idx, NextLabel: label}, nil
}

func (s *Service) rotationLabel(playlistID int64, kind string, idx int) (string, error) {
	var label string
	var err error
	if kind == "judul" {
		err = s.db.QueryRow(`SELECT title FROM title_items
			WHERE playlist_id = ? ORDER BY position LIMIT 1 OFFSET ?`,
			playlistID, idx).Scan(&label)
	} else {
		err = s.db.QueryRow(`SELECT a.name FROM playlist_items pi
			JOIN assets a ON a.id = pi.asset_id
			WHERE pi.playlist_id = ? AND pi.side = 'gambar'
			ORDER BY pi.position LIMIT 1 OFFSET ?`,
			playlistID, idx).Scan(&label)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return label, err
}

// AdvanceRotation memajukan rotasi manual satu item (melewati item
// berikutnya) dan mengembalikan info sesudahnya. Indeks persisten:
// restart server tidak mengulang dari awal.
func (s *Service) AdvanceRotation(playlistID int64, kind string) (RotationInfo, error) {
	count, err := s.rotationCount(playlistID, kind)
	if err != nil {
		return RotationInfo{}, err
	}
	if count == 0 {
		return RotationInfo{}, &ErrValidation{"Grup ini masih kosong, belum ada item rotasi."}
	}
	// Melewati item berikutnya yang efektif: bila ada indeks rilis
	// di pool, item itulah yang dilewati (dihapus dari pool);
	// selain itu penghitung maju. Klaim yang sedang disiapkan
	// (penghitung sudah maju karenanya) tidak ikut terlewati.
	var skipped int
	err = s.db.QueryRow(`DELETE FROM rotation_released
		WHERE id = (SELECT id FROM rotation_released
			WHERE playlist_id = ? ORDER BY claim_index LIMIT 1)
		RETURNING claim_index`, playlistID).Scan(&skipped)
	if errors.Is(err, sql.ErrNoRows) {
		if _, err := s.db.Exec(`UPDATE playlists
			SET rotation_next_index = rotation_next_index + 1 WHERE id = ?`,
			playlistID); err != nil {
			return RotationInfo{}, err
		}
	} else if err != nil {
		return RotationInfo{}, err
	}
	return s.RotationInfo(playlistID, kind)
}

// rotationClaim satu klaim indeks rotasi untuk run yang disiapkan.
// Dilepas lagi bila persiapan gagal sebelum ffmpeg jalan, supaya
// item tidak terbakar kegagalan kuota/token.
type rotationClaim struct {
	playlistID int64
	index      int // nilai rotation_next_index yang diklaim (sebelum +1)
}

func (s *Service) claimRotation(playlistID int64, kind string) (int, *rotationClaim, error) {
	count, err := s.rotationCount(playlistID, kind)
	if err != nil {
		return 0, nil, err
	}
	if count == 0 {
		return 0, nil, &ErrValidation{"Grup rotasi yang dipilih masih kosong. Isi itemnya di menu Playlist atau pilih grup lain."}
	}
	// Klaim atomik, dua sumber: indeks rilis terkecil di pool
	// (klaim gagal sebelumnya) diambil dulu; bila pool kosong,
	// penghitung maju satu. DELETE/UPDATE ... RETURNING membuat
	// dua start bersamaan mendapat indeks berbeda.
	var claimed int
	err = s.db.QueryRow(`DELETE FROM rotation_released
		WHERE id = (SELECT id FROM rotation_released
			WHERE playlist_id = ? ORDER BY claim_index LIMIT 1)
		RETURNING claim_index`, playlistID).Scan(&claimed)
	if err == nil {
		return claimed % count,
			&rotationClaim{playlistID: playlistID, index: claimed}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, nil, err
	}
	var after int
	err = s.db.QueryRow(`UPDATE playlists
		SET rotation_next_index = rotation_next_index + 1
		WHERE id = ? RETURNING rotation_next_index`, playlistID).Scan(&after)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil, &ErrValidation{"Grup rotasi yang dipilih tidak ditemukan. Edit sesi/jadwal lalu pilih grup lain."}
	}
	if err != nil {
		return 0, nil, err
	}
	claimed = after - 1
	return claimed % count, &rotationClaim{playlistID: playlistID, index: claimed}, nil
}

// release mengembalikan indeks klaim ke pool rilis: klaim berikutnya
// mengambilnya lagi, berapa pun klaim/Advance lain yang bergerak
// sesudah klaim ini. Item tidak terbakar kegagalan persiapan.
func (c *rotationClaim) release(s *Service) {
	if c == nil {
		return
	}
	_, _ = s.db.Exec(`INSERT OR IGNORE INTO rotation_released
		(playlist_id, claim_index) VALUES (?, ?)`,
		c.playlistID, c.index)
}

// ---------- persiapan broadcast ----------

// session broadcast YouTube satu run (engine.YouTubeSession).
type session struct {
	svc         *Service
	channelDBID int64
	broadcastID string
	streamID    string
	channelName string
	rtmpURL     string
	streamKey   string

	mu        sync.Mutex
	completed bool
	removed   bool // broadcast dihapus (belum pernah live): tautan video basi
	// guardHeld kepemilikan sisi baca guardMu yang diteruskan
	// PrepareYouTube ke sesi ini: guard tidak lepas di akhir
	// persiapan, melainkan di GoLive (run terbuka + cek run aktif
	// mengambil alih perlindungan selama live) atau di akhir
	// Complete. Tanpa ini ada celah handoff Prepare -> Complete
	// sesi basi (persiapan selesai sesudah stop menang, run sudah
	// tertutup): disconnect/ganti kredensial bisa mendahului
	// penutupan broadcast dan menghapus token/client-nya, jadi
	// broadcast yatim tidak bisa ditutup panel.
	guardHeld bool
}

// releaseHandoffGuard melepas guard baca warisan persiapan, sekali
// saja. Dipanggil GoLive: sesudah itu run engine masih terbuka
// selama live, jadi cek run aktif yang menolak disconnect/ganti
// kredensial, dan Complete di penutupan run mengambil guard lagi.
func (sess *session) releaseHandoffGuard() {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if sess.guardHeld {
		sess.guardHeld = false
		sess.svc.guardMu.RUnlock()
	}
}

func (sess *session) VideoID() string     { return sess.broadcastID }
func (sess *session) ChannelName() string { return sess.channelName }
func (sess *session) RTMPURL() string     { return sess.rtmpURL }
func (sess *session) StreamKey() string   { return sess.streamKey }

// VideoRemoved true bila broadcast dihapus saat Complete (belum
// pernah live), jadi tautan videonya tidak boleh tampil lagi.
func (sess *session) VideoRemoved() bool {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	return sess.removed
}

// isTransientAPIError error yang layak dicoba lagi: jaringan putus,
// HTTP 429/5xx, rate limit, dan penolakan status broadcast yang
// masih bergerak (liveStarting). Kuota/token/eligibility tidak
// sembuh dengan retry dan langsung dikembalikan.
func isTransientAPIError(err error) bool {
	if err == nil {
		return false
	}
	var ae *apiError
	if !errors.As(err, &ae) {
		return true // jaringan/DNS/timeout HTTP client
	}
	if ae.Status == http.StatusTooManyRequests || ae.Status >= 500 {
		return true
	}
	switch ae.Reason {
	case "rateLimitExceeded", "userRateLimitExceeded",
		"invalidBroadcastStatus", "invalidTransition", "backendError":
		return true
	}
	return false
}

func (s *Service) waitRetry(ctx context.Context, attempt int) error {
	return s.waitRetryCap(ctx, attempt, 10*time.Second)
}

// waitRetryCap jeda retry bertingkat dengan batas atas; Complete
// memakai batas kecil supaya 6 percobaan muat di konteks penutupan
// run (20 detik) tanpa memblokir supervisor terlalu lama.
func (s *Service) waitRetryCap(ctx context.Context, attempt int,
	capDelay time.Duration) error {
	delay := s.PollInterval * time.Duration(attempt+1)
	if delay <= 0 {
		delay = time.Second
	}
	if delay > capDelay {
		delay = capDelay
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(delay):
		return nil
	}
}

// GoLive menunggu YouTube menerima media (streamStatus active) lalu
// transition live. Monitor stream mati, jadi tidak ada fase testing:
// dokumentasi resource mengizinkan langsung live tanpa monitor.
// Error transien poll/transition (jaringan, 5xx, broadcast masih
// liveStarting) dicoba lagi sampai PollTimeout, bukan langsung
// membunuh run yang medianya sudah mengalir.
func (sess *session) GoLive(ctx context.Context) error {
	// Sesi terpasang di run yang masih terbuka: perlindungan
	// disconnect/ganti kredensial berpindah ke cek run aktif,
	// guard handoff persiapan lepas supaya tidak bocor selama
	// live (Complete penutupan run mengambilnya lagi).
	sess.releaseHandoffGuard()
	s := sess.svc
	deadline := time.Now().Add(s.PollTimeout)
	lastStatus := ""
	var lastErr error
	attempt := 0
	for {
		var list struct {
			Items []struct {
				Status struct {
					StreamStatus string `json:"streamStatus"`
				} `json:"status"`
			} `json:"items"`
		}
		err := s.apiCall(ctx, sess.channelDBID, http.MethodGet,
			s.APIBase+"/liveStreams?part=status&id="+url.QueryEscape(sess.streamID),
			nil, &list)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if !isTransientAPIError(err) {
				return err
			}
			lastErr = err
		} else {
			lastErr = nil
			if len(list.Items) > 0 {
				lastStatus = list.Items[0].Status.StreamStatus
			}
			if lastStatus == "active" {
				break
			}
		}
		if time.Now().After(deadline) {
			if lastErr != nil {
				return fmt.Errorf("status stream YouTube tidak terbaca dalam %s sesudah dicoba berulang: %w",
					s.PollTimeout.Round(time.Second), lastErr)
			}
			return fmt.Errorf("media tidak diterima YouTube dalam %s (status stream terakhir %q). Periksa koneksi encoder, lalu start lagi",
				s.PollTimeout.Round(time.Second), lastStatus)
		}
		attempt++
		if err := s.waitRetry(ctx, attempt); err != nil {
			return err
		}
	}
	for {
		err := s.transition(ctx, sess.channelDBID, sess.broadcastID, "live")
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// Mungkin sudah live (transition balapan/auto) atau masih
		// liveStarting: cek status broadcast sebelum menyatakan
		// gagal, dan coba lagi selama belum lewat PollTimeout.
		status, serr := s.broadcastStatus(ctx, sess.channelDBID,
			sess.broadcastID)
		if serr == nil && status == "live" {
			return nil
		}
		retryable := isTransientAPIError(err) ||
			(serr == nil && (status == "liveStarting" ||
				status == "testStarting" || status == "testing" ||
				status == "ready"))
		if !retryable {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("broadcast YouTube belum bisa dibuat live dalam %s (status terakhir %q) sesudah dicoba berulang: %w",
				s.PollTimeout.Round(time.Second), status, err)
		}
		attempt++
		if err := s.waitRetry(ctx, attempt); err != nil {
			return err
		}
	}
}

// completeAttempts batas percobaan Complete (transition/delete)
// untuk error transien/status yang masih bergerak.
const completeAttempts = 6

// Complete transition complete broadcast, idempoten. Broadcast yang
// belum pernah live (ready/created) dihapus, karena complete hanya
// sah sesudah live. Error transien dan status liveStarting/live
// yang belum bisa di-complete dicoba lagi terbatas; kegagalan akhir
// dikembalikan jujur dengan jumlah percobaannya.
func (sess *session) Complete(ctx context.Context) error {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if sess.completed {
		return nil
	}
	s := sess.svc
	// Sisi baca kunci bersama yang sama seperti persiapan:
	// penutupan broadcast basi (stop/restart/shutdown/cleanup
	// boot) tidak balapan dengan disconnect/ganti kredensial yang
	// menghapus token di tengah Complete. Sesi dari persiapan
	// sudah memegang guard warisan handoff (guardHeld) sejak
	// PrepareYouTube, jadi tidak ada celah sebelum Complete ini
	// mulai; sesi lain (live yang guard-nya lepas di GoLive)
	// mengambilnya di sini. Yang kalah gagal jujur dan disebut
	// di alasan run untuk cleanup boot/manual.
	if sess.guardHeld {
		defer func() {
			sess.guardHeld = false
			s.guardMu.RUnlock()
		}()
	} else if !s.guardMu.TryRLock() {
		return &ErrValidation{"broadcast tidak bisa ditutup selagi tautan channel diputus atau kredensial Google diganti"}
	} else {
		defer s.guardMu.RUnlock()
	}
	return sess.completeLocked(ctx)
}

// completeLocked isi Complete; pemanggil memegang sess.mu dan sisi
// baca guardMu (warisan persiapan, diambil Complete, atau dipegang
// CompleteStaleBroadcasts melintasi seluruh daftar basi).
func (sess *session) completeLocked(ctx context.Context) error {
	s := sess.svc
	var lastErr error
	for attempt := 0; attempt < completeAttempts; attempt++ {
		if attempt > 0 {
			if err := s.waitRetryCap(ctx, attempt, 3*time.Second); err != nil {
				return err
			}
		}
		err := s.transition(ctx, sess.channelDBID, sess.broadcastID, "complete")
		if err == nil {
			sess.completed = true
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		lastErr = err
		status, serr := s.broadcastStatus(ctx, sess.channelDBID, sess.broadcastID)
		if serr != nil {
			if isTransientAPIError(err) || isTransientAPIError(serr) {
				lastErr = err
				continue
			}
			return err
		}
		switch status {
		case "complete", "revoked":
			sess.completed = true
			return nil
		case "ready", "created", "testStarting", "testing":
			derr := s.deleteBroadcast(ctx, sess.channelDBID,
				sess.broadcastID)
			if derr == nil {
				sess.completed = true
				sess.removed = true
				return nil
			}
			lastErr = fmt.Errorf("menghapus broadcast yang belum live: %w", derr)
			if isTransientAPIError(derr) {
				continue
			}
			return lastErr
		case "live", "liveStarting":
			// Transition complete ditolak sesaat (mis. baru saja
			// liveStarting): coba lagi, jangan tinggalkan siaran
			// menggantung hanya karena satu penolakan.
			continue
		default:
			if isTransientAPIError(err) {
				continue
			}
			return err
		}
	}
	return fmt.Errorf("broadcast YouTube gagal ditutup sesudah %d percobaan: %w",
		completeAttempts, lastErr)
}

func (s *Service) transition(ctx context.Context, channelDBID int64,
	broadcastID, status string) error {
	u := s.APIBase + "/liveBroadcasts/transition?part=status" +
		"&broadcastStatus=" + url.QueryEscape(status) +
		"&id=" + url.QueryEscape(broadcastID)
	return s.apiCall(ctx, channelDBID, http.MethodPost, u, nil, nil)
}

func (s *Service) broadcastStatus(ctx context.Context, channelDBID int64,
	broadcastID string) (string, error) {
	var list struct {
		Items []struct {
			Status struct {
				LifeCycleStatus string `json:"lifeCycleStatus"`
			} `json:"status"`
		} `json:"items"`
	}
	err := s.apiCall(ctx, channelDBID, http.MethodGet,
		s.APIBase+"/liveBroadcasts?part=status&id="+url.QueryEscape(broadcastID),
		nil, &list)
	if err != nil {
		return "", err
	}
	if len(list.Items) == 0 {
		return "", fmt.Errorf("broadcast tidak ditemukan")
	}
	return list.Items[0].Status.LifeCycleStatus, nil
}

func (s *Service) deleteBroadcast(ctx context.Context, channelDBID int64,
	broadcastID string) error {
	return s.apiCall(ctx, channelDBID, http.MethodDelete,
		s.APIBase+"/liveBroadcasts?id="+url.QueryEscape(broadcastID), nil, nil)
}

func (s *Service) deleteStream(ctx context.Context, channelDBID int64,
	streamID string) error {
	return s.apiCall(ctx, channelDBID, http.MethodDelete,
		s.APIBase+"/liveStreams?id="+url.QueryEscape(streamID), nil, nil)
}

// PrepareYouTube membuat broadcast+stream untuk satu run engine:
// klaim rotasi, liveBroadcasts.insert, videos.update (tag/AI bila
// diatur), monetizationDetails (iklan bila diaktifkan),
// thumbnails.set (bila dipilih), liveStreams.insert, bind.
// Kegagalan di tengah membersihkan broadcast + melepas klaim rotasi;
// error jujur apa adanya (kuota/token/eligibility), bebas stream key.
func (s *Service) PrepareYouTube(ctx context.Context,
	req engine.YouTubeRunRequest) (engine.YouTubeSession, error) {
	// Kunci bersama disconnect/ganti kredensial (lihat guardMu di
	// youtube.go) selama seluruh persiapan: yang kalah gagal
	// jujur di sini sebagai run gagal tercatat, bukan broadcast
	// live yang token/kredensialnya dicabut di tengah jalan.
	// Sukses: kepemilikan sisi baca diteruskan ke sesi (guardHeld)
	// sampai GoLive/Complete, menutup celah handoff sesi basi;
	// gagal: guard lepas di sini.
	if !s.guardMu.TryRLock() {
		return nil, &ErrValidation{"Siaran YouTube tidak bisa disiapkan selagi tautan channel diputus atau kredensial Google diganti. Tunggu proses itu selesai, tautkan channel bila perlu di menu YouTube API, lalu start lagi."}
	}
	guardTransferred := false
	defer func() {
		if !guardTransferred {
			s.guardMu.RUnlock()
		}
	}()
	title, description, tags := req.Title, req.Description, req.Tags
	var claims []*rotationClaim
	releaseAll := func() {
		for _, c := range claims {
			c.release(s)
		}
	}
	if req.TitlePlaylistID > 0 {
		idx, claim, err := s.claimRotation(req.TitlePlaylistID, "judul")
		if err != nil {
			return nil, err
		}
		claims = append(claims, claim)
		var itemTitle, itemDesc, itemTags string
		err = s.db.QueryRow(`SELECT title, description, tags FROM title_items
			WHERE playlist_id = ? ORDER BY position LIMIT 1 OFFSET ?`,
			req.TitlePlaylistID, idx).Scan(&itemTitle, &itemDesc, &itemTags)
		if err != nil {
			releaseAll()
			return nil, fmt.Errorf("baca item grup Judul: %w", err)
		}
		if strings.TrimSpace(itemTitle) != "" {
			title = itemTitle
		}
		if strings.TrimSpace(itemDesc) != "" {
			description = itemDesc
		}
		if strings.TrimSpace(itemTags) != "" {
			tags = itemTags
		}
	}
	thumbnailAssetID := req.ThumbnailAssetID
	if req.ThumbnailPlaylistID > 0 {
		idx, claim, err := s.claimRotation(req.ThumbnailPlaylistID, "thumbnail")
		if err != nil {
			releaseAll()
			return nil, err
		}
		claims = append(claims, claim)
		err = s.db.QueryRow(`SELECT asset_id FROM playlist_items
			WHERE playlist_id = ? AND side = 'gambar'
			ORDER BY position LIMIT 1 OFFSET ?`,
			req.ThumbnailPlaylistID, idx).Scan(&thumbnailAssetID)
		if err != nil {
			releaseAll()
			return nil, fmt.Errorf("baca item grup Thumbnail: %w", err)
		}
	}
	title = strings.TrimSpace(title)
	if title == "" {
		releaseAll()
		return nil, &ErrValidation{"Judul siaran YouTube kosong. Isi judul manual atau grup Judul di sesi/jadwal ini."}
	}
	if utf8.RuneCountInString(title) > 100 {
		releaseAll()
		return nil, &ErrValidation{"Judul siaran YouTube maksimal 100 karakter; judul terpilih lebih panjang dari itu. Pendekkan judul/grup Judulnya."}
	}
	if strings.ContainsAny(title, "<>") {
		releaseAll()
		return nil, &ErrValidation{"Judul siaran YouTube tidak boleh mengandung < atau >; judul terpilih mengandungnya. Perbaiki judul/grup Judulnya."}
	}
	categoryID := req.CategoryID
	if !ValidCategory(categoryID) {
		categoryID = "24"
	}
	privacy := req.Privacy
	switch privacy {
	case "public", "unlisted", "private":
	default:
		privacy = "public"
	}

	// 1. liveBroadcasts.insert. Monitor stream mati + auto-start
	// mati: engine yang mengendalikan transition live sesudah media
	// mengalir. selfDeclaredMadeForKids hanya bisa diset di sini.
	status := map[string]any{"privacyStatus": privacy}
	if req.MadeForKids != nil {
		status["selfDeclaredMadeForKids"] = *req.MadeForKids
	}
	var broadcast struct {
		ID string `json:"id"`
	}
	err := s.apiCall(ctx, req.ChannelDBID, http.MethodPost,
		s.APIBase+"/liveBroadcasts?part=snippet,status,contentDetails",
		map[string]any{
			"snippet": map[string]any{
				"title":              title,
				"description":        description,
				"categoryId":         categoryID,
				"scheduledStartTime": nowStr(s.now()),
			},
			"status": status,
			"contentDetails": map[string]any{
				"monitorStream": map[string]any{
					"enableMonitorStream": false,
				},
				"enableAutoStart": false,
				"enableAutoStop":  false,
				"recordFromStart": true,
				"enableDvr":       true,
			},
		}, &broadcast)
	if err != nil {
		releaseAll()
		return nil, fmt.Errorf("membuat siaran YouTube: %w", err)
	}
	broadcastID := broadcast.ID
	// Catat video id ke run SEKARANG, sebelum langkah lain yang
	// bisa gagal/terbatalkan stop/shutdown: cleanup boot menemukan
	// broadcast yatim ini dari runs.yt_video_id.
	if req.OnBroadcastCreated != nil {
		req.OnBroadcastCreated(broadcastID, req.ChannelName)
	}
	streamID := ""
	// Kegagalan sesudah broadcast jadi: hapus broadcast (dan
	// liveStream bila sudah terbuat) + lepas klaim, supaya tidak
	// ada siaran/stream yatim/judul terbakar. Cleanup memakai
	// konteks sendiri: konteks persiapan mungkin sudah dibatalkan
	// stop/shutdown, penghapusan tetap harus jalan. Kegagalan
	// cleanup dicatat log + disebut di error, bukan ditelan.
	fail := func(err error) (engine.YouTubeSession, error) {
		cleanupCtx, cancel := context.WithTimeout(
			context.Background(), 15*time.Second)
		defer cancel()
		if derr := s.deleteBroadcast(cleanupCtx, req.ChannelDBID,
			broadcastID); derr != nil {
			log.Printf("youtube: hapus broadcast %s sesudah persiapan gagal: %v",
				broadcastID, derr)
			err = fmt.Errorf("%w (broadcast %s gagal dihapus otomatis: %v; hapus manual di YouTube Studio)",
				err, broadcastID, derr)
		} else if req.OnBroadcastRemoved != nil {
			req.OnBroadcastRemoved()
		}
		if streamID != "" {
			if derr := s.deleteStream(cleanupCtx, req.ChannelDBID,
				streamID); derr != nil {
				log.Printf("youtube: hapus liveStream %s sesudah persiapan gagal: %v",
					streamID, derr)
			}
		}
		releaseAll()
		return nil, err
	}

	// 2. videos.update untuk tag dan/atau pengungkapan AI
	// (containsSyntheticMedia). Bagian status selalu membawa
	// embeddable/publicStatsViewable true supaya tidak ter-reset
	// false karena omitted.
	tagList := splitTags(tags)
	if len(tagList) > 0 || req.AIDisclosure != "" {
		parts := []string{}
		payload := map[string]any{"id": broadcastID}
		if len(tagList) > 0 {
			parts = append(parts, "snippet")
			payload["snippet"] = map[string]any{
				"title":       title,
				"description": description,
				"categoryId":  categoryID,
				"tags":        tagList,
			}
		}
		if req.AIDisclosure != "" {
			parts = append(parts, "status")
			payload["status"] = map[string]any{
				"privacyStatus":          privacy,
				"embeddable":             true,
				"publicStatsViewable":    true,
				"containsSyntheticMedia": req.AIDisclosure == "ya",
			}
		}
		if err := s.apiCall(ctx, req.ChannelDBID, http.MethodPut,
			s.APIBase+"/videos?part="+strings.Join(parts, ","),
			payload, nil); err != nil {
			return fail(fmt.Errorf("mengatur tag/pengungkapan AI siaran YouTube: %w", err))
		}
	}

	// 3. Iklan berkala (monetizationDetails, hanya YPP). Interval
	// sudah divalidasi kelipatan 6 menit di simpan konfigurasi.
	if req.AdsEnabled {
		if err := s.apiCall(ctx, req.ChannelDBID, http.MethodPut,
			s.APIBase+"/liveBroadcasts?part=monetizationDetails",
			map[string]any{
				"id": broadcastID,
				"monetizationDetails": map[string]any{
					"adsMonetizationStatus": "on",
					"cuepointSchedule": map[string]any{
						"enabled": true,
						"creatorCuepointConfig": map[string]any{
							"scheduleStrategy":   "concurrent",
							"repeatIntervalSecs": req.AdsIntervalMinutes * 60,
						},
					},
				},
			}, nil); err != nil {
			return fail(fmt.Errorf("mengaktifkan iklan berkala YouTube: %w", err))
		}
	}

	// 4. Thumbnail.
	if thumbnailAssetID > 0 {
		if err := s.uploadThumbnail(ctx, req.ChannelDBID, broadcastID,
			thumbnailAssetID); err != nil {
			return fail(err)
		}
	}

	// 5. liveStreams.insert RTMP variable, tidak reusable: stream
	// key baru tiap run, tidak ada key persisten.
	var stream struct {
		ID  string `json:"id"`
		CDN struct {
			IngestionInfo struct {
				StreamName            string `json:"streamName"`
				IngestionAddress      string `json:"ingestionAddress"`
				RTMPSIngestionAddress string `json:"rtmpsIngestionAddress"`
			} `json:"ingestionInfo"`
		} `json:"cdn"`
	}
	streamTitle := strings.TrimSpace(req.StreamName)
	if utf8.RuneCountInString(streamTitle) > 128 {
		streamTitle = string([]rune(streamTitle)[:128])
	}
	if streamTitle == "" {
		streamTitle = title
	}
	if err := s.apiCall(ctx, req.ChannelDBID, http.MethodPost,
		s.APIBase+"/liveStreams?part=snippet,cdn,contentDetails",
		map[string]any{
			"snippet": map[string]any{"title": streamTitle},
			"cdn": map[string]any{
				"ingestionType": "rtmp",
				"resolution":    "variable",
				"frameRate":     "variable",
			},
			"contentDetails": map[string]any{"isReusable": false},
		}, &stream); err != nil {
		return fail(fmt.Errorf("membuat stream YouTube: %w", err))
	}
	streamID = stream.ID
	ingestion := stream.CDN.IngestionInfo.RTMPSIngestionAddress
	if ingestion == "" {
		ingestion = stream.CDN.IngestionInfo.IngestionAddress
	}
	if ingestion == "" || stream.CDN.IngestionInfo.StreamName == "" {
		return fail(fmt.Errorf("YouTube tidak mengembalikan alamat ingestion/stream key untuk siaran ini"))
	}

	// 6. Bind broadcast ke stream.
	if err := s.apiCall(ctx, req.ChannelDBID, http.MethodPost,
		s.APIBase+"/liveBroadcasts/bind?part=id,contentDetails"+
			"&id="+url.QueryEscape(broadcastID)+
			"&streamId="+url.QueryEscape(stream.ID),
		nil, nil); err != nil {
		return fail(fmt.Errorf("mengikat siaran ke stream YouTube: %w", err))
	}

	guardTransferred = true
	return &session{
		svc:         s,
		channelDBID: req.ChannelDBID,
		broadcastID: broadcastID,
		streamID:    stream.ID,
		channelName: req.ChannelName,
		rtmpURL:     ingestion,
		streamKey:   stream.CDN.IngestionInfo.StreamName,
		guardHeld:   true,
	}, nil
}

func splitTags(tags string) []string {
	var out []string
	for _, t := range strings.Split(tags, ",") {
		if t = strings.TrimSpace(t); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// uploadThumbnail thumbnails.set biner. JPEG/PNG dikirim apa adanya;
// WEBP/GIF dikonversi ffmpeg ke JPEG sementara (API hanya menerima
// JPEG/PNG). Batas API 50 MiB.
func (s *Service) uploadThumbnail(ctx context.Context, channelDBID int64,
	videoID string, assetID int64) error {
	var kind, name, rel string
	err := s.db.QueryRow(`SELECT kind, name, path FROM assets WHERE id = ?`,
		assetID).Scan(&kind, &name, &rel)
	if errors.Is(err, sql.ErrNoRows) {
		return &ErrValidation{"File thumbnail tidak ditemukan. Pilih thumbnail lain di sesi/jadwal ini."}
	}
	if err != nil {
		return err
	}
	if kind != "gambar" {
		return &ErrValidation{"Thumbnail harus file gambar dari Aset."}
	}
	abs, err := s.assetAbs(rel)
	if err != nil {
		return err
	}
	ext := strings.ToLower(filepath.Ext(abs))
	mime := ""
	path := abs
	switch ext {
	case ".jpg", ".jpeg":
		mime = "image/jpeg"
	case ".png":
		mime = "image/png"
	case ".webp", ".gif":
		converted, cleanup, cerr := s.convertThumbnail(ctx, abs)
		if cerr != nil {
			return cerr
		}
		defer cleanup()
		path, mime = converted, "image/jpeg"
	default:
		return &ErrValidation{fmt.Sprintf(
			"Format thumbnail “%s” tidak diterima YouTube (JPEG/PNG). Pilih file JPEG/PNG/WebP/GIF.", name)}
	}
	// Cek ukuran dari stat SEBELUM membaca penuh: file raksasa
	// tidak dimuat ke memori hanya untuk ditolak batas 50 MiB.
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("baca file thumbnail “%s”: %w", name, err)
	}
	if info.Size() == 0 {
		return &ErrValidation{fmt.Sprintf("File thumbnail “%s” kosong.", name)}
	}
	if info.Size() > 50<<20 {
		return &ErrValidation{fmt.Sprintf(
			"File thumbnail “%s” lebih besar dari batas YouTube 50 MiB.", name)}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("baca file thumbnail “%s”: %w", name, err)
	}
	if len(raw) == 0 {
		return &ErrValidation{fmt.Sprintf("File thumbnail “%s” kosong.", name)}
	}
	if len(raw) > 50<<20 {
		return &ErrValidation{fmt.Sprintf(
			"File thumbnail “%s” lebih besar dari batas YouTube 50 MiB.", name)}
	}
	u := s.UploadBase + "/thumbnails/set?videoId=" +
		url.QueryEscape(videoID) + "&uploadType=media"
	token, err := s.accessToken(ctx, channelDBID, false)
	if err != nil {
		return err
	}
	err = s.doUpload(ctx, u, token, mime, raw)
	var ae *apiError
	if errors.As(err, &ae) && ae.Status == http.StatusUnauthorized {
		token, rerr := s.accessToken(ctx, channelDBID, true)
		if rerr != nil {
			return rerr
		}
		err = s.doUpload(ctx, u, token, mime, raw)
	}
	if err != nil {
		return fmt.Errorf("mengupload thumbnail YouTube: %w", err)
	}
	return nil
}

func (s *Service) doUpload(ctx context.Context, rawURL, token, mime string,
	raw []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL,
		bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", mime)
	resp, err := s.http.Do(req)
	if err != nil {
		return fmt.Errorf("tidak bisa menghubungi YouTube API: %w", err)
	}
	defer resp.Body.Close()
	body := make([]byte, 0, 4096)
	buf := make([]byte, 4096)
	for {
		n, rerr := resp.Body.Read(buf)
		body = append(body, buf[:n]...)
		if rerr != nil || len(body) > 1<<20 {
			break
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return parseGoogleError(resp.StatusCode, body)
	}
	return nil
}

// assetAbs path absolut aset tervalidasi di dalam <dataDir>/assets.
func (s *Service) assetAbs(rel string) (string, error) {
	if rel == "" || filepath.IsAbs(rel) {
		return "", fmt.Errorf("path aset thumbnail tidak valid")
	}
	base := filepath.Join(s.dataDir, "assets")
	abs := filepath.Join(s.dataDir, filepath.FromSlash(rel))
	if abs != base && !strings.HasPrefix(abs, base+string(filepath.Separator)) {
		return "", fmt.Errorf("path aset thumbnail keluar folder assets")
	}
	return abs, nil
}

// convertThumbnail WEBP/GIF -> JPEG sementara lewat ffmpeg.
func (s *Service) convertThumbnail(ctx context.Context, src string) (string, func(), error) {
	tmp, err := os.CreateTemp("", "gowanstream-thumb-*.jpg")
	if err != nil {
		return "", nil, err
	}
	out := tmp.Name()
	tmp.Close()
	cleanup := func() { _ = os.Remove(out) }
	cmd := exec.CommandContext(ctx, s.ffmpeg, "-y", "-v", "error",
		"-i", src, "-frames:v", "1", "-q:v", "2", out)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("konversi thumbnail ke JPEG gagal: %v", err)
	}
	return out, cleanup, nil
}

// CompleteStaleBroadcasts menutup broadcast run yang terputus
// server berhenti (crash/restart di tengah live) best-effort saat
// boot. Broadcast yang sudah complete/dihapus di Studio diabaikan
// (Complete idempoten terhadap status complete/revoked).
//
// Cakupan run-nya sengaja selebar mungkin: SEMUA run dihentikan
// ber-video-id, apa pun alasan stop-nya — crash di tengah stop
// manual/restart/scheduler (jadwal dinonaktifkan/dihapus, waktu
// stop, durasi jadwal selesai, alasan polos/kosong) sama-sama
// bisa meninggalkan broadcast belum tertutup, dan menyaring per
// teks alasan terbukti melewatkan alasan scheduler. Complete
// idempoten terhadap broadcast yang sudah tertutup/dihapus, jadi
// run yang penutupannya dulu berhasil hanya kena cek status.
// Penutupan/penghapusan yang gagal tercatat ikut. Run selesai
// normal dan gagal biasa tanpa catatan itu tidak disentuh.
// Jendela 48 jam membatasi panggilan API tiap boot.
//
// Guard baca dipegang melintasi query + seluruh daftar: run basi
// sudah tertutup, jadi cek run aktif tidak melindungi penutupan
// ini dari disconnect/ganti kredensial yang mendahului di antara
// item (atau sebelum item pertama) dan menghapus token/client
// broadcast berikutnya. Yang kalah ditolak jelas sampai cleanup
// selesai; cleanup yang kalah dari disconnect yang sudah jalan
// dicatat log dan dicoba lagi boot berikutnya.
func (s *Service) CompleteStaleBroadcasts(ctx context.Context) {
	if !s.guardMu.TryRLock() {
		log.Printf("youtube: cleanup broadcast basi boot dilewati selagi tautan channel diputus atau kredensial Google diganti; dicoba lagi boot berikutnya")
		return
	}
	defer s.guardMu.RUnlock()
	rows, err := s.db.Query(`SELECT yt_video_id, yt_channel_id FROM runs
		WHERE yt_video_id <> '' AND yt_channel_id IS NOT NULL
		  AND (result = 'dihentikan'
		       OR error_message LIKE '%gagal ditutup otomatis%'
		       OR (result = 'gagal'
		           AND error_message LIKE '%gagal dihapus otomatis%'))
		  AND finished_at >= ?`,
		nowStr(s.now().Add(-48*time.Hour)))
	if err != nil {
		return
	}
	type stale struct {
		videoID   string
		channelID int64
	}
	var list []stale
	for rows.Next() {
		var st stale
		if err := rows.Scan(&st.videoID, &st.channelID); err == nil {
			list = append(list, st)
		}
	}
	rows.Close()
	for _, st := range list {
		sess := &session{svc: s, channelDBID: st.channelID,
			broadcastID: st.videoID}
		// Guard sudah dipegang fungsi ini melintasi daftar;
		// completeLocked tidak mengambilnya lagi (RWMutex tidak
		// rekursif).
		sess.mu.Lock()
		err := sess.completeLocked(ctx)
		sess.mu.Unlock()
		if err != nil {
			log.Printf("youtube: tutup broadcast basi %s saat boot: %v",
				st.videoID, err)
		}
	}
}
