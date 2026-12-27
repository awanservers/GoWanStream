package assets

// Import aset dari link Google Drive (file/folder anyone-with-link,
// tanpa OAuth) dan link langsung https.
//
// Keamanan SSRF (ketat, produksi tanpa pengecualian):
//   - Hanya https, tanpa userinfo, host publik berdomain.
//   - Hostname di-resolve dulu; SEMUA IP hasil resolve wajib publik
//     (bukan privat/loopback/link-local/CGNAT/metadata/reserved).
//     Satu IP privat saja = ditolak seluruhnya.
//   - Dial langsung ke IP hasil resolve yang sudah dicek (pin IP),
//     jadi DNS tidak di-resolve ulang saat konek (anti rebinding /
//     TOCTOU). TLS tetap memverifikasi sertifikat untuk hostname
//     aslinya (ServerName dari URL).
//   - Redirect maksimal 5 dan tiap tujuan redirect divalidasi ulang
//     dengan aturan yang sama; dial-nya pun resolve+cek+pin lagi.
//   - Timeout dial/header/total per file, batas ukuran per file
//     (settings max upload) dan cek sisa disk selama unduh.
//   - Unduh streaming ke file parsial di disk, tidak ditampung RAM.
//
// Seam tes internal: Store.importAllowHosts / importDriveBase hanya
// bisa diisi dari kode dalam paket (tes server lokal). Tidak ada
// env/UI yang mengeksposnya; produksi selalu kosong = guard penuh.

import (
	"context"
	"crypto/tls"
	"database/sql"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	maxImportRedirects = 5
	maxImportFiles     = 100 // per job (folder Drive rekursif)
	maxImportDepth     = 3   // kedalaman subfolder Drive
	maxImportFolders   = 50
	importHTMLLimit    = 2 << 20 // halaman konfirmasi/login Drive
)

// ImportJob satu permintaan import persisten.
type ImportJob struct {
	ID         int64
	URL        string
	FolderID   *int64
	Status     string // antre | jalan | selesai | gagal
	Message    string
	TotalFiles int
	DoneFiles  int
	CreatedAt  string
	UpdatedAt  string
}

// StartImport memvalidasi link lalu mengantrekan job import.
// Validasi SSRF awal (termasuk resolve hostname) dilakukan di sini
// supaya link privat langsung ditolak jelas; worker tetap
// memvalidasi ulang tiap fetch + redirect.
func (s *Store) StartImport(rawURL string, folderID *int64) (ImportJob, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return ImportJob{}, &ErrValidation{"Link import tidak boleh kosong."}
	}
	if len(rawURL) > 2048 {
		return ImportJob{}, &ErrValidation{"Link import terlalu panjang."}
	}
	u, err := s.validateImportURL(rawURL)
	if err != nil {
		return ImportJob{}, err
	}
	if isDriveHost(u.Hostname()) {
		if _, _, err := parseDriveLink(u); err != nil {
			return ImportJob{}, err
		}
	} else if !s.importAllowed(u) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := s.resolvePublic(ctx, u.Hostname()); err != nil {
			return ImportJob{}, err
		}
	}
	if folderID != nil {
		if _, err := s.GetFolder(*folderID); err != nil {
			if errors.Is(err, ErrNotFound) {
				return ImportJob{}, &ErrValidation{"Folder tujuan tidak ditemukan."}
			}
			return ImportJob{}, err
		}
	}
	now := s.now().Format(time.RFC3339)
	res, err := s.db.Exec(
		`INSERT INTO import_jobs (url, folder_id, status, created_at, updated_at)
		 VALUES (?, ?, 'antre', ?, ?)`, rawURL, folderID, now, now)
	if err != nil {
		return ImportJob{}, err
	}
	id, _ := res.LastInsertId()
	s.enqueueImport(id)
	return s.GetImportJob(id)
}

func (s *Store) GetImportJob(id int64) (ImportJob, error) {
	var j ImportJob
	var folderID sql.NullInt64
	err := s.db.QueryRow(
		`SELECT id, url, folder_id, status, message, total_files, done_files,
		        created_at, updated_at FROM import_jobs WHERE id = ?`, id).
		Scan(&j.ID, &j.URL, &folderID, &j.Status, &j.Message,
			&j.TotalFiles, &j.DoneFiles, &j.CreatedAt, &j.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return ImportJob{}, ErrNotFound
	}
	if err != nil {
		return ImportJob{}, err
	}
	if folderID.Valid {
		j.FolderID = &folderID.Int64
	}
	return j, nil
}

// ListImportJobs job import terbaru (status terlihat di halaman Aset).
func (s *Store) ListImportJobs(limit int) ([]ImportJob, error) {
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	return s.queryImportJobs(
		`SELECT id, url, folder_id, status, message, total_files, done_files,
		        created_at, updated_at FROM import_jobs ORDER BY id DESC LIMIT ?`, limit)
}

// ListImportJobsDisplay job untuk kartu status Import + polling:
// SEMUA job aktif (antre/jalan, berapa pun umurnya — job aktif yang
// tertimbun 5 job lebih baru tetap harus terpantau polling sampai
// selesai) ditambah job selesai/gagal terbaru yang belum ditutup
// user (maksimal 5). Job aktif selalu di depan.
func (s *Store) ListImportJobsDisplay() ([]ImportJob, error) {
	return s.queryImportJobs(
		`SELECT id, url, folder_id, status, message, total_files, done_files,
		        created_at, updated_at FROM import_jobs
		  WHERE status IN ('antre', 'jalan')
		     OR id IN (SELECT id FROM import_jobs
		                WHERE status IN ('selesai', 'gagal') AND dismissed_at = ''
		                ORDER BY id DESC LIMIT 5)
		  ORDER BY CASE WHEN status IN ('antre', 'jalan') THEN 0 ELSE 1 END,
		           id DESC`)
}

// DismissImportJob menutup satu job selesai/gagal dari kartu status
// Import. Job antre/jalan tidak bisa ditutup (statusnya harus tetap
// terlihat); menutup yang sudah tertutup/tidak ada = ErrNotFound.
func (s *Store) DismissImportJob(id int64) error {
	res, err := s.db.Exec(
		`UPDATE import_jobs SET dismissed_at = ?
		  WHERE id = ? AND status IN ('selesai', 'gagal') AND dismissed_at = ''`,
		s.now().Format(time.RFC3339), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) queryImportJobs(query string, args ...any) ([]ImportJob, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ImportJob
	for rows.Next() {
		var j ImportJob
		var folderID sql.NullInt64
		if err := rows.Scan(&j.ID, &j.URL, &folderID, &j.Status, &j.Message,
			&j.TotalFiles, &j.DoneFiles, &j.CreatedAt, &j.UpdatedAt); err != nil {
			return nil, err
		}
		if folderID.Valid {
			j.FolderID = &folderID.Int64
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

func (s *Store) enqueueImport(id int64) {
	s.importPending.Add(1)
	select {
	case s.importQueue <- id:
	default:
		go func() {
			select {
			case s.importQueue <- id:
			case <-s.ctx.Done():
				s.importPending.Add(-1)
			}
		}()
	}
}

func (s *Store) importWorker() {
	defer s.workers.Done()
	for {
		select {
		case <-s.ctx.Done():
			return
		case id := <-s.importQueue:
			s.processImport(id)
			s.importPending.Add(-1)
		}
	}
}

func (s *Store) setImportJob(id int64, status, message string, total, done int) {
	if _, err := s.db.Exec(
		`UPDATE import_jobs SET status = ?, message = ?, total_files = ?,
		 done_files = ?, updated_at = ? WHERE id = ?`,
		status, message, total, done, s.now().Format(time.RFC3339), id); err != nil {
		log.Printf("aset: simpan status import %d: %v", id, err)
	}
}

func (s *Store) processImport(id int64) {
	job, err := s.GetImportJob(id)
	if err != nil {
		return
	}
	s.setImportJob(id, "jalan", "Mengunduh…", 0, 0)
	done, total, notes, err := s.runImport(job)
	if s.ctx.Err() != nil {
		s.setImportJob(id, "gagal",
			"Import terputus karena server berhenti. Import ulang link-nya.", total, done)
		return
	}
	if err != nil {
		msg := err.Error()
		if len(notes) > 0 {
			msg += " " + strings.Join(notes, " ")
		}
		s.setImportJob(id, "gagal", msg, total, done)
		return
	}
	msg := fmt.Sprintf("Selesai: %d file masuk.", done)
	if total > done {
		msg = fmt.Sprintf("Selesai: %d dari %d file masuk.", done, total)
	}
	if len(notes) > 0 {
		msg += " " + strings.Join(notes, " ")
	}
	s.setImportJob(id, "selesai", msg, total, done)
}

// runImport menjalankan satu job; mengembalikan file masuk, total
// file yang dicoba, catatan per file yang dilewati/gagal.
func (s *Store) runImport(job ImportJob) (int, int, []string, error) {
	u, err := s.validateImportURL(job.URL)
	if err != nil {
		return 0, 0, nil, err
	}
	if isDriveHost(u.Hostname()) || s.importDriveBase != "" && isDrivePath(u) {
		kind, driveID, err := parseDriveLink(u)
		if err != nil {
			return 0, 0, nil, err
		}
		if kind == "folder" {
			return s.importDriveFolder(job, driveID)
		}
		name, note, err := s.importDriveFile(job, driveID, "")
		if err != nil {
			return 0, 1, nil, err
		}
		notes := []string{fmt.Sprintf("“%s” masuk, sedang diperiksa isinya.", name)}
		if note != "" {
			notes = append(notes, note)
		}
		return 1, 1, notes, nil
	}
	name, note, err := s.importDirectFile(job, u.String(), "")
	if err != nil {
		return 0, 1, nil, err
	}
	notes := []string{fmt.Sprintf("“%s” masuk, sedang diperiksa isinya.", name)}
	if note != "" {
		notes = append(notes, note)
	}
	return 1, 1, notes, nil
}

// ---------- validasi SSRF ----------

// importAllowed true hanya untuk host seam tes internal.
func (s *Store) importAllowed(u *url.URL) bool {
	if len(s.importAllowHosts) == 0 {
		return false
	}
	return s.importAllowHosts[u.Host] || s.importAllowHosts[u.Hostname()]
}

func (s *Store) validateImportURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, &ErrValidation{"Link import tidak valid. Tempel link file/folder Drive atau link langsung https."}
	}
	if u.User != nil {
		return nil, &ErrValidation{"Link import tidak boleh mengandung username/password."}
	}
	host := u.Hostname()
	if host == "" {
		return nil, &ErrValidation{"Link import tidak valid: host kosong."}
	}
	if s.importAllowed(u) {
		if u.Scheme != "https" && u.Scheme != "http" {
			return nil, &ErrValidation{"Link import harus https."}
		}
		return u, nil
	}
	if u.Scheme != "https" {
		return nil, &ErrValidation{"Link import harus https (http tidak diterima demi keamanan)."}
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return nil, &ErrValidation{"Port di link import tidak valid."}
		}
	}
	lower := strings.ToLower(host)
	if lower == "localhost" || strings.HasSuffix(lower, ".localhost") ||
		strings.HasSuffix(lower, ".local") || strings.HasSuffix(lower, ".internal") ||
		strings.HasSuffix(lower, ".lan") || strings.HasSuffix(lower, ".home") ||
		!strings.Contains(lower, ".") && net.ParseIP(host) == nil {
		return nil, &ErrValidation{"Link import menunjuk alamat lokal/internal, ditolak demi keamanan."}
	}
	if ip := net.ParseIP(host); ip != nil && !isPublicIP(ip) {
		return nil, &ErrValidation{"Link import menunjuk alamat IP privat/lokal, ditolak demi keamanan (SSRF)."}
	}
	return u, nil
}

// isPublicIP hanya IP publik global yang boleh dihubungi import.
func isPublicIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	blocked := []string{
		"0.0.0.0/8",       // "this host" / software scope
		"100.64.0.0/10",   // CGNAT
		"192.0.0.0/24",    // IETF special (termasuk metadata sebagian cloud)
		"192.0.2.0/24",    // TEST-NET-1
		"198.51.100.0/24", // TEST-NET-2
		"203.0.113.0/24",  // TEST-NET-3
		"198.18.0.0/15",   // benchmarking
		"240.0.0.0/4",     // reserved (termasuk broadcast)
		"169.254.0.0/16",  // link-local / metadata 169.254.169.254
		"::1/128", "fc00::/7", "fe80::/10", "ff00::/8",
		"2001:db8::/32", // dokumentasi
		"2001::/32",     // Teredo (membungkus IPv4)
		"2002::/16",     // 6to4 (membungkus IPv4)
		"100::/64",      // discard-only
		"2001:2::/48",   // benchmarking IPv6
		"64:ff9b::/96",  // NAT64 bisa membungkus IPv4 privat
		"64:ff9b:1::/48",
	}
	for _, cidr := range blocked {
		_, netw, err := net.ParseCIDR(cidr)
		if err == nil && netw.Contains(ip) {
			return false
		}
	}
	return true
}

// resolvePublic me-resolve hostname dan memastikan semua IP publik.
func (s *Store) resolvePublic(ctx context.Context, host string) ([]net.IP, error) {
	if ip := net.ParseIP(host); ip != nil {
		if !isPublicIP(ip) {
			return nil, &ErrValidation{"Link import menunjuk alamat IP privat/lokal, ditolak demi keamanan (SSRF)."}
		}
		return []net.IP{ip}, nil
	}
	lookup := s.importLookupIP
	if lookup == nil {
		lookup = func(ctx context.Context, host string) ([]net.IP, error) {
			addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			ips := make([]net.IP, len(addrs))
			for i, a := range addrs {
				ips[i] = a.IP
			}
			return ips, nil
		}
	}
	ips, err := lookup(ctx, host)
	if err != nil {
		return nil, &ErrValidation{fmt.Sprintf("Host link import tidak bisa di-resolve (%s). Periksa link-nya.", host)}
	}
	if len(ips) == 0 {
		return nil, &ErrValidation{fmt.Sprintf("Host link import tidak punya alamat IP (%s).", host)}
	}
	for _, ip := range ips {
		if !isPublicIP(ip) {
			return nil, &ErrValidation{"Link import menunjuk alamat privat/lokal, ditolak demi keamanan (SSRF)."}
		}
	}
	return ips, nil
}

// importClient HTTP client import: dial pin IP tercek, redirect
// divalidasi ulang, timeout header/TLS/dial.
func (s *Store) importClient() *http.Client {
	dialer := &net.Dialer{Timeout: 15 * time.Second}
	transport := &http.Transport{
		Proxy: nil, // proxy env tidak boleh membelokkan cek SSRF
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			if len(s.importAllowHosts) > 0 &&
				(s.importAllowHosts[addr] || s.importAllowHosts[host]) {
				return dialer.DialContext(ctx, network, addr)
			}
			ips, err := s.resolvePublic(ctx, host)
			if err != nil {
				return nil, err
			}
			var lastErr error
			for _, ip := range ips {
				conn, err := dialer.DialContext(ctx, network,
					net.JoinHostPort(ip.String(), port))
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			return nil, lastErr
		},
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		ExpectContinueTimeout: 5 * time.Second,
		IdleConnTimeout:       30 * time.Second,
		MaxIdleConns:          4,
		DisableCompression:    false,
		ForceAttemptHTTP2:     true,
	}
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxImportRedirects {
				return &ErrValidation{"Link import redirect terlalu banyak, dihentikan."}
			}
			// Tiap redirect dicek ulang persis seperti link awal;
			// dial-nya resolve+cek IP+pin lagi.
			if _, err := s.validateImportURL(req.URL.String()); err != nil {
				return err
			}
			return nil
		},
	}
}

// importGet GET satu URL import (sudah/akan divalidasi). Pemanggil
// wajib menutup body.
func (s *Store) importGet(ctx context.Context, rawURL string) (*http.Response, error) {
	if _, err := s.validateImportURL(rawURL); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, &ErrValidation{"Link import tidak valid."}
	}
	req.Header.Set("User-Agent", "GoWanStream/1.0 (+import aset)")
	req.Header.Set("Accept", "*/*")
	resp, err := s.importClient().Do(req)
	if err != nil {
		var v *ErrValidation
		if errors.As(err, &v) {
			return nil, v
		}
		// url.Error membungkus error validasi redirect juga.
		var ue *url.Error
		if errors.As(err, &ue) && errors.As(ue.Err, &v) {
			return nil, v
		}
		return nil, &ErrValidation{fmt.Sprintf(
			"Gagal mengunduh link import: %s", shortNetError(err))}
	}
	return resp, nil
}

func shortNetError(err error) string {
	msg := err.Error()
	var ue *url.Error
	if errors.As(err, &ue) {
		msg = ue.Err.Error()
	}
	if len(msg) > 220 {
		msg = msg[:220] + "…"
	}
	return msg
}

// ---------- unduh satu file ----------

var extByContentType = map[string]string{
	"video/mp4": "mp4", "video/x-matroska": "mkv", "video/webm": "webm",
	"video/quicktime": "mov", "video/x-msvideo": "avi", "video/mp2t": "ts",
	"audio/mpeg": "mp3", "audio/wav": "wav", "audio/x-wav": "wav",
	"audio/mp4": "m4a", "audio/x-m4a": "m4a", "audio/flac": "flac",
	"audio/ogg": "ogg", "audio/aac": "aac", "audio/opus": "opus",
	"image/jpeg": "jpg", "image/png": "png", "image/webp": "webp",
	"image/gif": "gif", "image/bmp": "bmp",
}

func filenameFromResponse(resp *http.Response, fallback string) string {
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		if _, params, err := mime.ParseMediaType(cd); err == nil {
			if name := params["filename"]; name != "" {
				return cleanDisplayName(name)
			}
		}
		// filename*=UTF-8''... yang tidak terbaca ParseMediaType.
		if m := regexp.MustCompile(`filename\*=(?:UTF-8'')?([^;]+)`).FindStringSubmatch(cd); m != nil {
			if dec, err := url.PathUnescape(strings.Trim(m[1], `"`)); err == nil {
				return cleanDisplayName(dec)
			}
		}
	}
	if fallback != "" {
		return cleanDisplayName(fallback)
	}
	if resp.Request != nil && resp.Request.URL != nil {
		base := filepath.Base(resp.Request.URL.Path)
		if base != "." && base != "/" && strings.Contains(base, ".") {
			if dec, err := url.PathUnescape(base); err == nil {
				return cleanDisplayName(dec)
			}
			return cleanDisplayName(base)
		}
	}
	return ""
}

// downloadToTemp streaming body ke file parsial dengan batas ukuran
// + cek disk. Mengembalikan path temp + ukuran.
func (s *Store) downloadToTemp(ctx context.Context, resp *http.Response) (string, int64, error) {
	maxUpload, err := s.settings.MaxUploadBytes()
	if err != nil {
		return "", 0, err
	}
	if resp.ContentLength > maxUpload {
		return "", 0, &ErrValidation{fmt.Sprintf(
			"File import %s melebihi batas ukuran %s, ditolak.",
			humanBytes(resp.ContentLength), humanBytes(maxUpload))}
	}
	if resp.ContentLength > 0 {
		if err := s.checkDisk(resp.ContentLength); err != nil {
			return "", 0, &ErrValidation{"Sisa disk tidak cukup untuk file import ini."}
		}
	}
	id, err := randomID()
	if err != nil {
		return "", 0, err
	}
	tmp := filepath.Join(s.dataDir, "uploads", "import-"+id+".part")
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", 0, err
	}
	var written int64
	buf := make([]byte, 256<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			written += int64(n)
			if written > maxUpload {
				f.Close()
				_ = os.Remove(tmp)
				return "", 0, &ErrValidation{fmt.Sprintf(
					"File import melebihi batas ukuran %s, dihentikan.",
					humanBytes(maxUpload))}
			}
			if _, werr := f.Write(buf[:n]); werr != nil {
				f.Close()
				_ = os.Remove(tmp)
				return "", 0, fmt.Errorf("tulis file import: %w", werr)
			}
			// Cek disk berkala: ukuran total tidak selalu diketahui.
			if written%(32<<20) < int64(n) {
				if err := s.checkDisk(0); err != nil {
					f.Close()
					_ = os.Remove(tmp)
					return "", 0, &ErrValidation{"Sisa disk tidak cukup, import dihentikan."}
				}
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			_ = os.Remove(tmp)
			if ctx.Err() != nil {
				return "", 0, ctx.Err()
			}
			return "", 0, &ErrValidation{fmt.Sprintf(
				"Unduhan import terputus di tengah jalan: %s", shortNetError(rerr))}
		}
	}
	if err := f.Sync(); err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return "", 0, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return "", 0, err
	}
	if written == 0 {
		_ = os.Remove(tmp)
		return "", 0, &ErrValidation{"File import kosong (0 byte), ditolak."}
	}
	return tmp, written, nil
}

// saveImportedFile probe file temp untuk menentukan jenis, lalu
// simpan sebagai aset + antre probe penuh (thumbnail/kesiapan).
// Mengembalikan nama tampil + catatan folder (bila jenis beda
// dengan folder tujuan).
func (s *Store) saveImportedFile(job ImportJob, tmp string, size int64, name, contentType string) (string, string, error) {
	ctx, cancel := context.WithTimeout(s.ctx, 2*time.Minute)
	defer cancel()
	info, err := s.probeFn(ctx, tmp)
	if err != nil {
		_ = os.Remove(tmp)
		if isNotMedia(err) {
			return "", "", &ErrValidation{
				"Isi file import bukan media yang valid (video/audio/gambar), ditolak. " +
					"Pastikan link-nya link file media, bukan halaman web."}
		}
		return "", "", &ErrValidation{fmt.Sprintf(
			"File import tidak bisa diperiksa isinya: %v", err)}
	}
	kind := info.Kind
	if kind == KindGambar && (info.Width <= 0 || info.Height <= 0) {
		_ = os.Remove(tmp)
		return "", "", &ErrValidation{"Isi file import bukan gambar yang valid, ditolak."}
	}
	// Ekstensi: dari nama bila cocok jenisnya, selain itu dari
	// content-type, selain itu bawaan per jenis/codec gambar.
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	if !extByKind[kind][ext] {
		ct := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
		if e := extByContentType[ct]; extByKind[kind][e] {
			ext = e
		} else if kind == KindGambar {
			ext = map[string]string{
				"mjpeg": "jpg", "png": "png", "webp": "webp",
				"gif": "gif", "bmp": "bmp",
			}[info.VideoCodec]
			if ext == "" {
				ext = "jpg"
			}
		} else if kind == KindAudio {
			ext = "mp3"
		} else {
			ext = "mp4"
		}
	}
	base := strings.TrimSpace(strings.TrimSuffix(name, filepath.Ext(name)))
	if base == "" {
		base = "Import " + s.now().Format("2006-01-02 15.04")
	}
	display := cleanDisplayName(base + "." + ext)
	if display == "" {
		display = "import." + ext
	}

	// Folder tujuan hanya dipakai bila sejenis dengan hasil deteksi.
	var folderID *int64
	note := ""
	if job.FolderID != nil {
		folder, err := s.GetFolder(*job.FolderID)
		if err == nil && folder.Kind == kind {
			folderID = job.FolderID
		} else if err == nil {
			note = fmt.Sprintf("“%s” masuk tanpa folder karena folder tujuan untuk %s, "+
				"file-nya terdeteksi %s.", display, kindLabel(folder.Kind), kindLabel(kind))
		}
	}

	diskID, err := randomID()
	if err != nil {
		_ = os.Remove(tmp)
		return "", "", err
	}
	rel := filepath.ToSlash(filepath.Join("assets", kind, diskID+"."+ext))
	abs := filepath.Join(s.dataDir, filepath.FromSlash(rel))
	if err := os.Rename(tmp, abs); err != nil {
		_ = os.Remove(tmp)
		return "", "", fmt.Errorf("simpan file import: %w", err)
	}
	now := s.now().Format(time.RFC3339)
	res, err := s.db.Exec(
		`INSERT INTO assets (folder_id, kind, name, path, size_bytes,
		 probe_status, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, 'memproses', ?, ?)`,
		folderID, kind, display, rel, size, now, now)
	if err != nil {
		_ = os.Remove(abs)
		return "", "", err
	}
	assetID, _ := res.LastInsertId()
	s.enqueueProbe(assetID)
	return display, note, nil
}

// importDirectFile unduh satu link langsung (bukan Drive).
func (s *Store) importDirectFile(job ImportJob, rawURL, fallbackName string) (string, string, error) {
	ctx, cancel := context.WithTimeout(s.ctx, s.importTimeout())
	defer cancel()
	resp, err := s.importGet(ctx, rawURL)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", &ErrValidation{fmt.Sprintf(
			"Link import menjawab HTTP %d, file tidak bisa diunduh. "+
				"Pastikan link-nya publik dan masih hidup.", resp.StatusCode)}
	}
	if isHTML(resp) {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, importHTMLLimit))
		return "", "", htmlImportError(body, resp)
	}
	name := filenameFromResponse(resp, fallbackName)
	tmp, size, err := s.downloadToTemp(ctx, resp)
	if err != nil {
		return "", "", err
	}
	display, note, err := s.saveImportedFile(job, tmp, size, name, resp.Header.Get("Content-Type"))
	if err != nil {
		return "", "", err
	}
	return display, note, nil
}

func (s *Store) importTimeout() time.Duration {
	if s.importFileTimeout > 0 {
		return s.importFileTimeout
	}
	return 60 * time.Minute
}

func isHTML(resp *http.Response) bool {
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	return strings.Contains(ct, "text/html")
}

// driveQuotaError mengenali halaman kuota unduh Drive ("too many
// users have viewed or downloaded this file recently"), yang bisa
// datang sebagai HTML 200 maupun 403. Nil bila bukan halaman kuota.
func driveQuotaError(body []byte) error {
	text := strings.ToLower(string(body))
	if strings.Contains(text, "too many users") ||
		strings.Contains(text, "download quota") ||
		strings.Contains(text, "quota exceeded") ||
		strings.Contains(text, "terlalu banyak pengguna") ||
		strings.Contains(text, "kuota unduh") {
		return &ErrValidation{
			"Kuota unduh Google Drive untuk file ini habis hari ini " +
				"(“too many users have viewed or downloaded this file”). " +
				"Coba import lagi besok, atau unduh manual lalu upload."}
	}
	return nil
}

func htmlImportError(body []byte, resp *http.Response) error {
	text := strings.ToLower(string(body))
	finalHost := ""
	if resp.Request != nil && resp.Request.URL != nil {
		finalHost = resp.Request.URL.Hostname()
	}
	if err := driveQuotaError(body); err != nil {
		return err
	}
	if finalHost == "accounts.google.com" ||
		strings.Contains(text, "sign in to continue") ||
		strings.Contains(text, "request access") ||
		strings.Contains(text, "you need access") ||
		strings.Contains(text, "minta akses") {
		return &ErrValidation{
			"Link ini butuh login / tidak publik, jadi tidak bisa diimport. " +
				"Ubah sharing-nya menjadi “Anyone with the link” (siapa saja yang punya link), lalu import lagi."}
	}
	return &ErrValidation{
		"Link ini mengembalikan halaman web, bukan file media. " +
			"Pakai link file langsung (berakhiran .mp4/.mp3/.jpg dan sejenisnya) " +
			"atau link file/folder Google Drive yang publik."}
}

// ---------- Google Drive ----------

func isDriveHost(host string) bool {
	switch strings.ToLower(host) {
	case "drive.google.com", "docs.google.com", "drive.usercontent.google.com":
		return true
	}
	return false
}

func isDrivePath(u *url.URL) bool {
	return strings.HasPrefix(u.Path, "/file/d/") ||
		strings.HasPrefix(u.Path, "/drive/folders/") ||
		strings.Contains(u.Path, "/folders/")
}

var driveIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{10,}$`)

// parseDriveLink mengenali link file/folder Drive anyone-with-link.
// Mengembalikan ("file"|"folder", id).
func parseDriveLink(u *url.URL) (string, string, error) {
	path := u.Path
	// File native Google Docs/Sheets/Slides: bukan file media.
	for _, p := range []string{"/document/d/", "/spreadsheets/d/", "/presentation/d/", "/forms/d/"} {
		if strings.HasPrefix(path, p) {
			return "", "", &ErrValidation{
				"Itu file Google Docs/Sheets/Slides, bukan file media. " +
					"Unduh dulu sebagai file biasa, lalu upload/import file-nya."}
		}
	}
	if m := regexp.MustCompile(`^/file/d/([A-Za-z0-9_-]+)`).FindStringSubmatch(path); m != nil {
		return "file", m[1], nil
	}
	if m := regexp.MustCompile(`(?:^|/)folders/([A-Za-z0-9_-]+)`).FindStringSubmatch(path); m != nil {
		return "folder", m[1], nil
	}
	if id := u.Query().Get("id"); driveIDRe.MatchString(id) {
		// /open?id=, /uc?id=, /drive/folders?id= (jarang)
		if strings.Contains(path, "folder") {
			return "folder", id, nil
		}
		return "file", id, nil
	}
	return "", "", &ErrValidation{
		"Link Google Drive tidak dikenali. Pakai link file " +
			"(drive.google.com/file/d/…) atau folder (drive.google.com/drive/folders/…) " +
			"yang sharing-nya “Anyone with the link”."}
}

// driveURL membangun URL unduh/listing Drive. importDriveBase hanya
// seam tes internal (server Drive palsu lokal).
func (s *Store) driveURL(path string, q url.Values) string {
	base := "https://drive.google.com"
	if s.importDriveBase != "" {
		base = strings.TrimSuffix(s.importDriveBase, "/")
	}
	u := base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	return u
}

// importDriveFile unduh satu file Drive, menangani halaman
// konfirmasi virus-scan (file besar) dan halaman login (tidak publik).
func (s *Store) importDriveFile(job ImportJob, fileID, fallbackName string) (string, string, error) {
	ctx, cancel := context.WithTimeout(s.ctx, s.importTimeout())
	defer cancel()
	rawURL := s.driveURL("/uc", url.Values{
		"export": {"download"}, "id": {fileID},
	})
	for hop := 0; hop < 3; hop++ {
		resp, err := s.importGet(ctx, rawURL)
		if err != nil {
			return "", "", err
		}
		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, importHTMLLimit))
			resp.Body.Close()
			if err := driveQuotaError(body); err != nil {
				return "", "", err
			}
			return "", "", &ErrValidation{fmt.Sprintf(
				"Google Drive menjawab HTTP %d. Pastikan file-nya publik "+
					"(Anyone with the link) dan link-nya benar.", resp.StatusCode)}
		}
		if isHTML(resp) {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, importHTMLLimit))
			resp.Body.Close()
			if next, ok := driveConfirmURL(body, resp); ok {
				rawURL = next
				continue
			}
			return "", "", htmlImportError(body, resp)
		}
		name := filenameFromResponse(resp, fallbackName)
		tmp, size, err := s.downloadToTemp(ctx, resp)
		resp.Body.Close()
		if err != nil {
			return "", "", err
		}
		display, note, err := s.saveImportedFile(job, tmp, size, name, resp.Header.Get("Content-Type"))
		return display, note, err
	}
	return "", "", &ErrValidation{
		"Google Drive terus meminta konfirmasi unduhan. Coba import lagi sebentar lagi, " +
			"atau unduh manual lalu upload."}
}

// driveConfirmURL mengekstrak URL konfirmasi virus-scan Drive dari
// halaman HTML: form download-form (drive.usercontent.google.com)
// atau link lama /uc?export=download&confirm=…&id=….
func driveConfirmURL(body []byte, resp *http.Response) (string, bool) {
	text := string(body)
	// Form baru: action + input tersembunyi id/export/confirm/uuid.
	if m := regexp.MustCompile(`(?is)<form[^>]+action="([^"]+)"[^>]*>(.*?)</form>`).
		FindStringSubmatch(text); m != nil && strings.Contains(text, "download") {
		action := html.UnescapeString(m[1])
		inputs := regexp.MustCompile(`(?is)<input[^>]+name="([^"]+)"[^>]+value="([^"]*)"`).
			FindAllStringSubmatch(m[2], -1)
		q := url.Values{}
		for _, in := range inputs {
			q.Set(html.UnescapeString(in[1]), html.UnescapeString(in[2]))
		}
		if q.Get("confirm") != "" && q.Get("id") != "" {
			if strings.HasPrefix(action, "/") && resp.Request != nil && resp.Request.URL != nil {
				action = resp.Request.URL.Scheme + "://" + resp.Request.URL.Host + action
			}
			return action + "?" + q.Encode(), true
		}
	}
	// Link lama.
	if m := regexp.MustCompile(`href="([^"]*(?:confirm=)[^"]*)"`).FindStringSubmatch(text); m != nil {
		href := html.UnescapeString(m[1])
		if strings.HasPrefix(href, "/") && resp.Request != nil && resp.Request.URL != nil {
			href = resp.Request.URL.Scheme + "://" + resp.Request.URL.Host + href
		}
		if strings.Contains(href, "drive") || strings.Contains(href, "usercontent") ||
			(resp.Request != nil && strings.HasPrefix(href, resp.Request.URL.Scheme+"://"+resp.Request.URL.Host)) {
			return href, true
		}
	}
	return "", false
}

type driveEntry struct {
	id     string
	name   string
	folder bool
}

// importDriveFolder listing folder publik (embeddedfolderview),
// rekursif terbatas kedalaman/jumlah file. File yang gagal/dilewati
// dicatat, sisanya tetap jalan.
func (s *Store) importDriveFolder(job ImportJob, rootID string) (int, int, []string, error) {
	type queueItem struct {
		id    string
		depth int
	}
	queue := []queueItem{{rootID, 0}}
	seenFolders := map[string]bool{rootID: true}
	seenFiles := map[string]bool{}
	var files []driveEntry
	var notes []string
	foldersVisited := 0
	for len(queue) > 0 {
		item := queue[0]
		queue = queue[1:]
		foldersVisited++
		if foldersVisited > maxImportFolders {
			notes = append(notes, fmt.Sprintf(
				"Folder Drive terlalu banyak, berhenti di %d folder.", maxImportFolders))
			break
		}
		entries, err := s.listDriveFolder(item.id)
		if err != nil {
			if foldersVisited == 1 {
				return 0, 0, nil, err
			}
			notes = append(notes, "Satu subfolder Drive tidak bisa dibaca, dilewati.")
			continue
		}
		for _, e := range entries {
			if e.folder {
				if item.depth+1 > maxImportDepth {
					notes = append(notes, fmt.Sprintf(
						"Subfolder “%s” lebih dalam dari %d tingkat, dilewati.",
						e.name, maxImportDepth))
					continue
				}
				if !seenFolders[e.id] {
					seenFolders[e.id] = true
					queue = append(queue, queueItem{e.id, item.depth + 1})
				}
				continue
			}
			if seenFiles[e.id] {
				continue
			}
			seenFiles[e.id] = true
			files = append(files, e)
		}
		if len(files) >= maxImportFiles {
			notes = append(notes, fmt.Sprintf(
				"File di folder Drive lebih dari %d, hanya %d pertama yang diimport.",
				maxImportFiles, maxImportFiles))
			files = files[:maxImportFiles]
			break
		}
	}
	if len(files) == 0 {
		return 0, 0, notes, &ErrValidation{
			"Folder Drive ini kosong atau tidak ada file media yang bisa dibaca. " +
				"Pastikan sharing folder-nya “Anyone with the link”."}
	}
	s.setImportJob(job.ID, "jalan",
		fmt.Sprintf("Mengunduh %d file dari folder Drive…", len(files)), len(files), 0)
	done := 0
	for _, f := range files {
		if s.ctx.Err() != nil {
			return done, len(files), notes, s.ctx.Err()
		}
		if _, _, err := s.importDriveFile(job, f.id, f.name); err != nil {
			notes = append(notes, fmt.Sprintf("“%s” dilewati: %s", f.name, err.Error()))
			continue
		}
		done++
		s.setImportJob(job.ID, "jalan",
			fmt.Sprintf("Mengunduh file %d dari %d…", done, len(files)), len(files), done)
	}
	if done == 0 {
		return 0, len(files), notes, &ErrValidation{
			"Tidak ada file dari folder Drive yang berhasil diimport."}
	}
	return done, len(files), notes, nil
}

// listDriveFolder membaca listing publik satu folder Drive.
func (s *Store) listDriveFolder(folderID string) ([]driveEntry, error) {
	ctx, cancel := context.WithTimeout(s.ctx, 60*time.Second)
	defer cancel()
	rawURL := s.driveURL("/embeddedfolderview", url.Values{"id": {folderID}})
	resp, err := s.importGet(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, importHTMLLimit))
		if err := driveQuotaError(body); err != nil {
			return nil, err
		}
		return nil, &ErrValidation{fmt.Sprintf(
			"Google Drive menjawab HTTP %d untuk folder ini. Pastikan folder-nya publik "+
				"(Anyone with the link).", resp.StatusCode)}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, importHTMLLimit))
	if err != nil {
		return nil, err
	}
	entries := parseDriveFolderListing(body)
	if len(entries) == 0 {
		// Halaman login / minta akses / folder kosong: bedakan jujur.
		if err := htmlImportError(body, resp); err != nil &&
			strings.Contains(err.Error(), "butuh login") {
			return nil, err
		}
	}
	return entries, nil
}

// parseDriveFolderListing mem-parse embeddedfolderview: tiap entri
// <div class="flip-entry" id="entry-ID"> berisi link file/folder +
// <div class="flip-entry-title">Nama</div>.
func parseDriveFolderListing(body []byte) []driveEntry {
	text := string(body)
	var out []driveEntry
	seen := map[string]bool{}
	entryRe := regexp.MustCompile(
		`(?is)id="entry-([A-Za-z0-9_-]+)".{0,900}?href="([^"]+)".{0,900}?flip-entry-title"[^>]*>([^<]+)<`)
	for _, m := range entryRe.FindAllStringSubmatch(text, -1) {
		id, href, name := m[1], html.UnescapeString(m[2]), strings.TrimSpace(html.UnescapeString(m[3]))
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, driveEntry{
			id:     id,
			name:   cleanDisplayName(name),
			folder: strings.Contains(href, "/folders/"),
		})
	}
	if len(out) > 0 {
		return out
	}
	// Cadangan: link file/folder apa pun di halaman, nama dari teks link.
	linkRe := regexp.MustCompile(
		`(?is)href="https://drive\.google\.com/(?:file/d/|drive/folders/)([A-Za-z0-9_-]+)[^"]*"[^>]*>([^<]{1,200})<`)
	for _, m := range linkRe.FindAllStringSubmatch(text, -1) {
		if seen[m[1]] {
			continue
		}
		seen[m[1]] = true
		name := cleanDisplayName(strings.TrimSpace(html.UnescapeString(m[2])))
		out = append(out, driveEntry{
			id:     m[1],
			name:   name,
			folder: strings.Contains(m[0], "/folders/"),
		})
	}
	return out
}
