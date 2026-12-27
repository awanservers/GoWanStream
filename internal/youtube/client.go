package youtube

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/awanservers/GoWanStream/internal/destinations"
)

func queryEscape(s string) string { return url.QueryEscape(s) }

// apiError error Google yang sudah diterjemahkan jujur untuk user.
// Reason kode Google (quotaExceeded, invalid_grant, dst) dipertahankan
// untuk keputusan kode; Message siap tampil dan bebas secret.
type apiError struct {
	Status  int
	Reason  string
	Message string
}

func (e *apiError) Error() string { return e.Message }

// isQuota true bila kuota proyek habis.
func (e *apiError) isQuota() bool {
	return e.Reason == "quotaExceeded" || e.Reason == "dailyLimitExceeded" ||
		e.Reason == "rateLimitExceeded"
}

// parseGoogleError membaca bentuk error Google:
// {"error":{"code":403,"message":"...","errors":[{"reason":"..."}]}}
// atau OAuth {"error":"invalid_grant","error_description":"..."}.
// Pesan mentah Google tidak diteruskan mentah-mentah bila ada
// terjemahan yang lebih jujur/jelas; tidak ada secret di dalamnya
// (request kita tidak menaruh secret di URL).
func parseGoogleError(status int, body []byte) *apiError {
	var envelope struct {
		Error json.RawMessage `json:"error"`
	}
	_ = json.Unmarshal(body, &envelope)
	var oauth struct {
		Code string
	}
	// Bentuk OAuth: error string.
	var oauthStr string
	if json.Unmarshal(envelope.Error, &oauthStr) == nil && oauthStr != "" {
		oauth.Code = oauthStr
		var desc struct {
			Description string `json:"error_description"`
		}
		_ = json.Unmarshal(body, &desc)
		return &apiError{Status: status, Reason: oauth.Code,
			Message: oauthMessage(oauth.Code, desc.Description)}
	}
	var api struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Errors  []struct {
			Reason  string `json:"reason"`
			Message string `json:"message"`
		} `json:"errors"`
		Status string `json:"status"`
	}
	_ = json.Unmarshal(envelope.Error, &api)
	reason := ""
	if len(api.Errors) > 0 {
		reason = api.Errors[0].Reason
	}
	return &apiError{Status: status, Reason: reason,
		Message: apiMessage(status, reason, api.Message)}
}

func oauthMessage(code, desc string) string {
	switch code {
	case "invalid_grant":
		return "Token channel kedaluwarsa atau sudah dicabut di akun Google. Tautkan ulang channel di menu YouTube API."
	case "invalid_client", "unauthorized_client":
		return "Client ID/secret Google ditolak. Periksa kredensial di menu YouTube API dan Google Cloud Console."
	case "redirect_uri_mismatch":
		return "Redirect URI panel belum terdaftar persis di OAuth client Google Cloud. Salin redirect URI dari menu YouTube API ke Authorized redirect URIs client Web application."
	case "access_denied":
		return "Izin OAuth ditolak di halaman Google. Coba tautkan lagi dan setujui izin YouTube-nya."
	}
	if desc != "" {
		return "Google menolak permintaan OAuth (" + code + "): " + desc
	}
	return "Google menolak permintaan OAuth (" + code + ")."
}

func apiMessage(status int, reason, googleMsg string) string {
	switch reason {
	case "quotaExceeded", "dailyLimitExceeded":
		return "Kuota YouTube Data API proyek Google ini habis untuk hari ini. Kuota reset tengah malam Pacific Time; coba lagi sesudah reset, atau naikkan kuota proyek di Google Cloud Console."
	case "rateLimitExceeded", "userRateLimitExceeded":
		return "YouTube API membatasi laju permintaan (rate limit). Tunggu sebentar lalu coba lagi."
	case "insufficientPermissions", "forbidden", "youtubeSignupRequired":
		return "Channel belum eligible live streaming atau izinnya kurang. Aktifkan live streaming channel di YouTube Studio (butuh verifikasi nomor telepon), lalu coba lagi." +
			googleSuffix(googleMsg)
	case "liveStreamingNotEnabled":
		return "Live streaming belum aktif untuk channel ini. Aktifkan di YouTube Studio lalu coba lagi."
	case "monetizationDetailsModificationNotAllowed",
		"videoNotEligibleForAdsMonetization",
		"adsMonetizationNotAllowed":
		return "Iklan berkala ditolak: channel belum eligible monetisasi YouTube Partner Program (YPP). Matikan pilihan iklan, atau pakai channel YPP."
	case "invalidBroadcastStatus", "invalidTransition":
		return "YouTube menolak perubahan status broadcast (" + reason + ")." +
			googleSuffix(googleMsg)
	case "broadcastNotFound", "videoNotFound", "streamNotFound":
		return "Broadcast/video YouTube tidak ditemukan (mungkin sudah dihapus di YouTube Studio)."
	case "authError", "unauthorized":
		return "Otorisasi YouTube ditolak. Tautkan ulang channel di menu YouTube API."
	}
	if googleMsg != "" {
		return fmt.Sprintf("YouTube API menolak permintaan (HTTP %d): %s",
			status, googleMsg)
	}
	return fmt.Sprintf("YouTube API menolak permintaan (HTTP %d).", status)
}

func googleSuffix(msg string) string {
	if strings.TrimSpace(msg) == "" {
		return ""
	}
	return " Pesan Google: " + msg
}

// doJSON satu panggilan API JSON dengan access token. Body request
// tidak pernah memuat secret selain token header.
func (s *Service) doJSON(ctx context.Context, method, rawURL, accessToken string,
	payload any, out any) error {
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return err
	}
	if accessToken != "" {
		req.Header.Set("Authorization", "Bearer "+accessToken)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return fmt.Errorf("tidak bisa menghubungi YouTube API: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return parseGoogleError(resp.StatusCode, raw)
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("respons YouTube API tidak terbaca: %w", err)
		}
	}
	return nil
}

// tokenResponse respons endpoint token Google.
type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	Scope        string `json:"scope"`
	TokenType    string `json:"token_type"`
}

// postToken POST form ke endpoint token/revoke.
func (s *Service) postForm(ctx context.Context, rawURL string,
	form url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL,
		strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := s.http.Do(req)
	if err != nil {
		return fmt.Errorf("tidak bisa menghubungi Google: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return parseGoogleError(resp.StatusCode, raw)
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("respons Google tidak terbaca: %w", err)
		}
	}
	return nil
}

func (s *Service) revokeToken(ctx context.Context, refreshToken string) error {
	return s.postForm(ctx, s.RevokeURL,
		url.Values{"token": {refreshToken}}, nil)
}

// exchangeCode menukar authorization code jadi access+refresh token.
func (s *Service) exchangeCode(ctx context.Context, code, redirectURI string) (tokenResponse, error) {
	clientID, secret, err := s.credentials()
	if err != nil {
		return tokenResponse{}, err
	}
	var tok tokenResponse
	err = s.postForm(ctx, s.TokenURL, url.Values{
		"code":          {code},
		"client_id":     {clientID},
		"client_secret": {secret},
		"redirect_uri":  {redirectURI},
		"grant_type":    {"authorization_code"},
	}, &tok)
	return tok, err
}

// refreshAccessToken menukar refresh token channel jadi access token
// segar. invalid_grant menandai channel kedaluwarsa/dicabut jujur.
func (s *Service) refreshAccessToken(ctx context.Context, channelDBID int64) (string, error) {
	var blob []byte
	err := s.db.QueryRow(`SELECT refresh_token_encrypted
		FROM youtube_channels WHERE id = ?`, channelDBID).Scan(&blob)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if len(blob) == 0 {
		return "", &ErrValidation{"Channel ini belum tertaut (atau tautannya sudah diputus). Tautkan channel di menu YouTube API dulu."}
	}
	refresh, err := s.cipher.DecryptAAD(blob,
		destinations.AADYouTubeRefreshToken)
	if err != nil {
		return "", fmt.Errorf("refresh token channel tersimpan tidak bisa dibaca; kunci enkripsi (GOWAN_SECRET/file kunci) mungkin berubah. Tautkan ulang channel di menu YouTube API")
	}
	clientID, secret, err := s.credentials()
	if err != nil {
		return "", err
	}
	var tok tokenResponse
	err = s.postForm(ctx, s.TokenURL, url.Values{
		"client_id":     {clientID},
		"client_secret": {secret},
		"refresh_token": {refresh},
		"grant_type":    {"refresh_token"},
	}, &tok)
	if err != nil {
		var ae *apiError
		if errors.As(err, &ae) && ae.Reason == "invalid_grant" {
			s.markChannelStatus(channelDBID, StatusKedaluwarsa,
				"Refresh token kedaluwarsa atau dicabut di akun Google.")
			s.mu.Lock()
			delete(s.tokens, channelDBID)
			s.mu.Unlock()
		}
		if errors.As(err, &ae) &&
			(ae.Reason == "invalid_client" ||
				ae.Reason == "unauthorized_client") {
			s.markChannelStatus(channelDBID, StatusKedaluwarsa,
				"Client ID/secret Google ditolak ("+ae.Reason+"); refresh token channel ini milik client lain atau secret-nya salah. Perbaiki kredensial lalu tautkan ulang channel ini.")
			s.mu.Lock()
			delete(s.tokens, channelDBID)
			s.mu.Unlock()
		}
		return "", err
	}
	if tok.AccessToken == "" {
		return "", fmt.Errorf("Google tidak mengembalikan access token")
	}
	expires := s.now().Add(time.Duration(tok.ExpiresIn) * time.Second)
	if tok.ExpiresIn <= 0 {
		expires = s.now().Add(30 * time.Minute)
	}
	s.mu.Lock()
	s.tokens[channelDBID] = cachedToken{token: tok.AccessToken, expires: expires}
	s.mu.Unlock()
	s.markChannelStatus(channelDBID, StatusTerhubung, "")
	return tok.AccessToken, nil
}

// accessToken access token channel dari cache, refresh bila
// kedaluwarsa/hampir. forceRefresh melewati cache (sesudah 401).
func (s *Service) accessToken(ctx context.Context, channelDBID int64,
	forceRefresh bool) (string, error) {
	if !forceRefresh {
		s.mu.Lock()
		cached, ok := s.tokens[channelDBID]
		s.mu.Unlock()
		if ok && s.now().Before(cached.expires.Add(-60*time.Second)) {
			return cached.token, nil
		}
	}
	return s.refreshAccessToken(ctx, channelDBID)
}

// apiCall panggilan API terautentikasi channel dengan satu kali
// refresh+ulang sesudah 401 (access token basi di cache). Kuota dan
// error lain tidak di-retry membabi buta.
func (s *Service) apiCall(ctx context.Context, channelDBID int64,
	method, rawURL string, payload, out any) error {
	token, err := s.accessToken(ctx, channelDBID, false)
	if err != nil {
		return err
	}
	err = s.doJSON(ctx, method, rawURL, token, payload, out)
	var ae *apiError
	if errors.As(err, &ae) && ae.Status == http.StatusUnauthorized {
		token, rerr := s.accessToken(ctx, channelDBID, true)
		if rerr != nil {
			return rerr
		}
		return s.doJSON(ctx, method, rawURL, token, payload, out)
	}
	return err
}

// LinkChannel menyelesaikan callback OAuth: tukar code, ambil
// channel milik akun (channels.list mine=true), simpan refresh token
// terenkripsi, dan siapkan tujuan placeholder per channel.
// Mengembalikan channel yang tertaut.
func (s *Service) LinkChannel(ctx context.Context, code, redirectURI string) ([]Channel, error) {
	tok, err := s.exchangeCode(ctx, code, redirectURI)
	if err != nil {
		return nil, err
	}
	if tok.RefreshToken == "" {
		return nil, &ErrValidation{"Google tidak menerbitkan refresh token. Cabut akses aplikasi ini di myaccount.google.com/permissions lalu tautkan lagi, supaya izin offline diterbitkan ulang."}
	}
	// Scope consent yang benar-benar diberikan harus menutup yang
	// diminta; consent sebagian (mis. hanya readonly) ditolak
	// sekarang, bukan gagal membingungkan saat siaran dibuat.
	granted := map[string]bool{}
	for _, sc := range strings.Fields(tok.Scope) {
		granted[sc] = true
	}
	for _, want := range strings.Fields(Scope) {
		if !granted[want] {
			return nil, &ErrValidation{"Izin yang diberikan di halaman Google tidak lengkap (scope " + want + " tidak diberikan). Tautkan lagi dan setujui semua izin YouTube yang diminta panel."}
		}
	}
	var list struct {
		Items []struct {
			ID      string `json:"id"`
			Snippet struct {
				Title      string `json:"title"`
				Thumbnails struct {
					Default struct {
						URL string `json:"url"`
					} `json:"default"`
					Medium struct {
						URL string `json:"url"`
					} `json:"medium"`
					High struct {
						URL string `json:"url"`
					} `json:"high"`
				} `json:"thumbnails"`
			} `json:"snippet"`
		} `json:"items"`
	}
	if err := s.doJSON(ctx, http.MethodGet,
		s.APIBase+"/channels?part=snippet&mine=true",
		tok.AccessToken, nil, &list); err != nil {
		return nil, err
	}
	if len(list.Items) == 0 {
		return nil, &ErrValidation{"Akun Google yang dipilih tidak punya channel YouTube. Buat channel dulu di YouTube, lalu tautkan lagi."}
	}
	blob, err := s.cipher.EncryptAAD(tok.RefreshToken,
		destinations.AADYouTubeRefreshToken)
	if err != nil {
		return nil, err
	}
	var out []Channel
	for _, item := range list.Items {
		avatar := item.Snippet.Thumbnails.Medium.URL
		if avatar == "" {
			avatar = item.Snippet.Thumbnails.Default.URL
		}
		if avatar == "" {
			avatar = item.Snippet.Thumbnails.High.URL
		}
		now := nowStr(s.now())
		if _, err := s.db.Exec(`INSERT INTO youtube_channels
			(channel_id, title, avatar_url, refresh_token_encrypted,
			 status, status_detail, connected_at, last_checked_at, updated_at)
			VALUES (?, ?, ?, ?, ?, '', ?, ?, ?)
			ON CONFLICT(channel_id) DO UPDATE SET
				title = excluded.title, avatar_url = excluded.avatar_url,
				refresh_token_encrypted = excluded.refresh_token_encrypted,
				status = excluded.status, status_detail = '',
				connected_at = excluded.connected_at,
				last_checked_at = excluded.last_checked_at,
				updated_at = excluded.updated_at`,
			item.ID, item.Snippet.Title, avatar, blob,
			StatusTerhubung, now, now, now); err != nil {
			return nil, err
		}
		var id int64
		if err := s.db.QueryRow(`SELECT id FROM youtube_channels
			WHERE channel_id = ?`, item.ID).Scan(&id); err != nil {
			return nil, err
		}
		// Tujuan placeholder per channel (FK/klaim sesi API).
		if _, err := s.dests.EnsureYouTubeDestination(id, item.Snippet.Title); err != nil {
			return nil, err
		}
		// Cache access token hasil tukar code.
		expires := s.now().Add(time.Duration(tok.ExpiresIn) * time.Second)
		if tok.ExpiresIn <= 0 {
			expires = s.now().Add(30 * time.Minute)
		}
		s.mu.Lock()
		s.tokens[id] = cachedToken{token: tok.AccessToken, expires: expires}
		s.mu.Unlock()
		ch, err := s.GetChannel(id)
		if err != nil {
			return nil, err
		}
		out = append(out, ch)
	}
	return out, nil
}

// CheckChannel memeriksa tautan channel sekarang (refresh token):
// status diperbarui jujur, error dikembalikan apa adanya.
func (s *Service) CheckChannel(ctx context.Context, id int64) error {
	if _, err := s.GetChannel(id); err != nil {
		return err
	}
	_, err := s.refreshAccessToken(ctx, id)
	return err
}
