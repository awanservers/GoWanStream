package web

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/awanservers/GoWanStream/internal/assets"
	"github.com/awanservers/GoWanStream/internal/engine"
	"github.com/awanservers/GoWanStream/internal/scheduler"
	"github.com/awanservers/GoWanStream/internal/streams"
)

// Beranda papan kendali + lonceng notifikasi + Pengaturan
// (Task 9, desain §8). Semua data server-render segar saat halaman
// dibuka (snapshot engine, jadwal, aset, riwayat dibaca saat itu
// juga); SSE beranda tidak dipakai, halaman Live yang real-time.
//
// Lonceng (topbar desktop di sidebar + HP di mobile-top, tanpa JS:
// <details> bawaan browser): badge angka HANYA kegagalan 24 jam
// terakhir (runs result 'gagal'). Jadwal dilewati 24 jam terakhir
// tampil di dropdown tanpa ikut berbadge — dilewati bukan
// kegagalan stream, tapi user tetap perlu tahu. Dropdown juga
// memuat stream yang sedang live dan jadwal terdekat berikutnya.

func (s *Server) registerBerandaRoutes(mux *http.ServeMux) {
	auth := func(h http.HandlerFunc) http.Handler { return s.requireAuth(h) }
	mux.Handle("GET /{$}", auth(s.berandaPage))
	mux.Handle("GET /pengaturan", auth(s.pengaturanPage))
	mux.Handle("POST /pengaturan/aplikasi", auth(s.pengaturanAplikasi))
	mux.Handle("POST /pengaturan/password", auth(s.changePassword))
}

// ---------- lonceng notifikasi ----------

type notifItem struct {
	Title  string
	Detail string
	Href   string
}

type notifData struct {
	// Badge jumlah gagal 24 jam terakhir; 0 = badge tidak tampil.
	Badge int
	Gagal []notifItem
	// GagalLain gagal 24 jam yang tidak muat di daftar dropdown.
	GagalLain int
	Dilewati  []notifItem
	Live      []notifItem
	Next      *notifItem
	Empty     bool
}

const notifListLimit = 5

// buildNotifications isi lonceng saat halaman dirender. Error baca
// dicatat log dan bagian itu dikosongkan: lonceng tidak boleh
// menggagalkan halaman panel mana pun.
func (s *Server) buildNotifications() notifData {
	now := s.scheduler.Now()
	loc, _, err := s.scheduler.Location()
	if err != nil {
		log.Printf("lonceng: zona aplikasi: %v", err)
		loc = time.UTC
	}
	var out notifData

	gagal, gagalTotal, dilewati, err := s.streams.RecentFailures(
		now.Add(-24*time.Hour), now, notifListLimit)
	if err != nil {
		log.Printf("lonceng: baca kegagalan: %v", err)
	} else {
		out.Badge = gagalTotal
		if gagalTotal > len(gagal) {
			out.GagalLain = gagalTotal - len(gagal)
		}
		for _, run := range gagal {
			out.Gagal = append(out.Gagal, runNotifItem(run, loc))
		}
		for _, run := range dilewati {
			out.Dilewati = append(out.Dilewati, runNotifItem(run, loc))
		}
	}

	if snaps, err := s.engine.Snapshots(); err != nil {
		log.Printf("lonceng: snapshot stream: %v", err)
	} else {
		for _, snap := range snaps {
			if !snap.Status.Active() {
				continue
			}
			label, _ := statusLabel(snap.Status)
			detail := label
			if meta := snapshotMeta(snap); meta != "" {
				detail += " · " + meta
			}
			out.Live = append(out.Live, notifItem{
				Title: snap.Name, Detail: detail, Href: "/live",
			})
		}
	}

	if next := s.nextSchedule(); next != nil {
		out.Next = &notifItem{
			Title: next.StreamName,
			Detail: fmt.Sprintf("%s · durasi %s",
				formatAppTimeT(*next.NextRunAt, loc),
				scheduler.DurationLabel(next.DurationMinutes)),
			Href: "/live?tab=terjadwal",
		}
	}

	out.Empty = len(out.Gagal) == 0 && len(out.Dilewati) == 0 &&
		len(out.Live) == 0 && out.Next == nil
	return out
}

func runNotifItem(run streams.Run, loc *time.Location) notifItem {
	name := run.StreamName
	if name == "" {
		name = "(tanpa nama)"
	}
	detail := formatAppTime(run.StartedAt, loc)
	if run.Reason != "" {
		detail += " · " + run.Reason
	}
	return notifItem{Title: name, Detail: detail, Href: "/live?tab=riwayat"}
}

// nextSchedule jadwal aktif dengan run berikutnya terdekat, atau
// nil. Jadwal yang jendelanya sedang berjalan next_run-nya adalah
// occurrence sesudahnya, jadi tetap sah sebagai "berikutnya".
func (s *Server) nextSchedule() *scheduler.Schedule {
	list, err := s.scheduler.List()
	if err != nil {
		log.Printf("jadwal terdekat: %v", err)
		return nil
	}
	return nearestSchedule(list)
}

func nearestSchedule(list []scheduler.Schedule) *scheduler.Schedule {
	var best *scheduler.Schedule
	for i := range list {
		sch := &list[i]
		if !sch.Enabled || sch.NextRunAt == nil {
			continue
		}
		if best == nil || sch.NextRunAt.Before(*best.NextRunAt) {
			best = sch
		}
	}
	return best
}

// upcomingSchedules jadwal aktif berikutnya terdekat dulu, maks limit.
func upcomingSchedules(list []scheduler.Schedule, limit int) []scheduler.Schedule {
	var out []scheduler.Schedule
	for _, sch := range list {
		if sch.Enabled && sch.NextRunAt != nil {
			out = append(out, sch)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].NextRunAt.Equal(*out[j].NextRunAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].NextRunAt.Before(*out[j].NextRunAt)
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// ---------- Beranda ----------

type berandaLive struct {
	Name        string
	StatusLabel string
	StatusClass string
	Meta        string
	OwnerLabel  string
}

type berandaJadwal struct {
	StreamName string
	Pattern    string
	NextRun    string
	Duration   string
}

type berandaRun struct {
	StreamName  string
	ResultLabel string
	ResultClass string
	Started     string
	Reason      string
}

type berandaPageData struct {
	Timezone string
	Live     []berandaLive
	// LiveMore sisa stream live di luar 8 pertama daftar Beranda.
	LiveMore int
	// StreamCount jumlah semua stream (untuk empty state jujur:
	// belum ada stream sama sekali vs ada tapi tidak live).
	StreamCount   int
	Jadwal        []berandaJadwal
	Video         int
	Audio         int
	Gambar        int
	BelumReady    int
	Memproses     int
	Playlist      int
	PlaylistItems int
	Runs          []berandaRun
	DiskFree      string // kosong bila tidak terbaca
	Uptime        string
	// Statistik tile + kartu disk gaya Dashboard panel acuan,
	// semua dari data yang sudah dibaca halaman ini.
	LiveCount   int
	AsetTotal   int
	JadwalAktif int
	Gagal24     int
	DiskTotal   string
	DiskUsed    string
	DiskPercent int // persen terpakai 0-100, -1 bila tidak terbaca
	DiskStatus  string
	DiskClass   string // badge-normal|badge-proses|badge-belum ikut DiskStatus
}

func (s *Server) berandaPage(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	page, err := s.buildBeranda()
	if err != nil {
		s.serverError(w, err)
		return
	}
	data := s.baseData("beranda", sess)
	data.Title = "Beranda"
	data.Heading = "Beranda"
	data.Description = "Papan kendali live streaming kamu."
	data.Beranda = page
	s.render(w, http.StatusOK, "beranda", "layout", data)
}

func (s *Server) buildBeranda() (*berandaPageData, error) {
	loc, tz, err := s.scheduler.Location()
	if err != nil {
		return nil, err
	}
	page := &berandaPageData{Timezone: tz, DiskPercent: -1}

	snaps, err := s.engine.Snapshots()
	if err != nil {
		return nil, err
	}
	page.StreamCount = len(snaps)
	for _, snap := range snaps {
		if snap.Status.Active() {
			page.LiveCount++
		}
	}
	for _, snap := range snaps {
		if !snap.Status.Active() {
			continue
		}
		if len(page.Live) >= 8 {
			page.LiveMore++
			continue
		}
		label, class := statusLabel(snap.Status)
		owner := "Manual"
		if snap.Owner == engine.OwnerJadwal {
			owner = "Jadwal"
		}
		page.Live = append(page.Live, berandaLive{
			Name: snap.Name, StatusLabel: label, StatusClass: class,
			Meta: snapshotMeta(snap), OwnerLabel: owner,
		})
	}

	schedules, err := s.scheduler.List()
	if err != nil {
		return nil, err
	}
	for _, sch := range schedules {
		if sch.Enabled {
			page.JadwalAktif++
		}
	}
	for _, sch := range upcomingSchedules(schedules, 3) {
		page.Jadwal = append(page.Jadwal, berandaJadwal{
			StreamName: sch.StreamName,
			Pattern:    sch.PatternLabel(loc),
			NextRun:    formatAppTimeT(*sch.NextRunAt, loc),
			Duration:   scheduler.DurationLabel(sch.DurationMinutes),
		})
	}

	counts, err := s.assets.Counts()
	if err != nil {
		return nil, err
	}
	page.Video = counts[assets.KindVideo]
	page.Audio = counts[assets.KindAudio]
	page.Gambar = counts[assets.KindGambar]
	page.AsetTotal = page.Video + page.Audio + page.Gambar
	belumReady, memproses, err := s.assets.ReadinessCounts()
	if err != nil {
		return nil, err
	}
	page.BelumReady = belumReady
	page.Memproses = memproses

	playlists, err := s.playlists.List()
	if err != nil {
		return nil, err
	}
	page.Playlist = len(playlists)
	for _, p := range playlists {
		page.PlaylistItems += len(p.Items) + len(p.AudioItems) + len(p.ImageItems) + len(p.Titles)
	}

	runs, _, err := s.streams.Runs(5, 0)
	if err != nil {
		return nil, err
	}
	for _, run := range runs {
		view := berandaRun{
			StreamName: run.StreamName,
			Started:    formatAppTime(run.StartedAt, loc),
			Reason:     run.Reason,
		}
		if view.StreamName == "" {
			view.StreamName = "(tanpa nama)"
		}
		switch run.Result {
		case "":
			view.ResultLabel, view.ResultClass = "Berjalan", "badge-ready"
		case "selesai":
			view.ResultLabel, view.ResultClass = "Selesai", "badge-ready"
		case "dihentikan":
			view.ResultLabel = "Dihentikan"
		case "gagal":
			view.ResultLabel, view.ResultClass = "Gagal", "badge-belum"
		case "dilewati":
			view.ResultLabel, view.ResultClass = "Dilewati", "badge-proses"
		default:
			view.ResultLabel = run.Result
		}
		page.Runs = append(page.Runs, view)
	}

	if total, free, err := s.diskUsageFn(s.dataDir); err == nil && total > 0 {
		used := total - free
		if free > total {
			used = 0
		}
		page.DiskFree = humanBytes(int64(free))
		page.DiskTotal = humanBytes(int64(total))
		page.DiskUsed = humanBytes(int64(used))
		page.DiskPercent = int(used * 100 / total)
		page.DiskStatus, page.DiskClass = "NORMAL", "badge-normal"
		if page.DiskPercent >= 90 {
			page.DiskStatus, page.DiskClass = "PENUH", "badge-belum"
		} else if page.DiskPercent >= 75 {
			page.DiskStatus, page.DiskClass = "WASPADA", "badge-proses"
		}
	} else if free, err := s.diskFreeFn(s.dataDir); err != nil {
		log.Printf("beranda: sisa disk %s: %v", s.dataDir, err)
	} else {
		page.DiskFree = humanBytes(int64(free))
	}
	if _, gagalTotal, _, err := s.streams.RecentFailures(
		s.scheduler.Now().Add(-24*time.Hour), s.scheduler.Now(), 0); err == nil {
		page.Gagal24 = gagalTotal
	}
	page.Uptime = humanUptime(time.Since(s.startedAt))
	return page, nil
}

// humanUptime "45 detik" / "12 menit" / "3 jam 5 menit" /
// "2 hari 3 jam" untuk uptime proses server.
func humanUptime(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	total := int64(d / time.Second)
	switch {
	case total < 60:
		return fmt.Sprintf("%d detik", total)
	case total < 3600:
		return fmt.Sprintf("%d menit", total/60)
	case total < 24*3600:
		if total%3600/60 == 0 {
			return fmt.Sprintf("%d jam", total/3600)
		}
		return fmt.Sprintf("%d jam %d menit", total/3600, total%3600/60)
	default:
		if total%(24*3600)/3600 == 0 {
			return fmt.Sprintf("%d hari", total/(24*3600))
		}
		return fmt.Sprintf("%d hari %d jam",
			total/(24*3600), total%(24*3600)/3600)
	}
}

// ---------- Pengaturan ----------

type zonaOption struct {
	Value    string
	Label    string
	Selected bool
}

type pengaturanPageData struct {
	// Tab aktif: aplikasi | password (tab tampilan, form per tab).
	Tab           string
	Timezone      string
	Zona          []zonaOption
	MaxUploadGB   string // nilai input, GB (1 GB = 1024 MB)
	MaxUploadText string
}

// zonaUmum pilihan zona di daftar Pengaturan: Indonesia dulu, lalu
// zona tetangga/umum. Zona lain tetap bisa diisi manual nama
// IANA-nya di input sebelahnya.
var zonaUmum = []string{
	"Asia/Jakarta", "Asia/Pontianak", "Asia/Makassar", "Asia/Jayapura",
	"Asia/Bangkok", "Asia/Singapore", "Asia/Kuala_Lumpur", "Asia/Manila",
	"Asia/Tokyo", "Asia/Shanghai", "Asia/Kolkata", "Asia/Dubai",
	"UTC", "Europe/London", "Europe/Berlin",
	"America/New_York", "America/Chicago", "America/Denver",
	"America/Los_Angeles", "Australia/Sydney", "Pacific/Auckland",
}

func zonaOptions(current string, now time.Time) []zonaOption {
	names := zonaUmum
	found := false
	for _, name := range names {
		if name == current {
			found = true
			break
		}
	}
	if !found && current != "" {
		// Zona aktif hasil isi manual tetap tampil terpilih di
		// daftar, bukan hilang diam-diam.
		names = append([]string{current}, names...)
	}
	out := make([]zonaOption, 0, len(names))
	for _, name := range names {
		label := name
		if loc, err := time.LoadLocation(name); err == nil {
			t := now.In(loc)
			_, offset := t.Zone()
			label = fmt.Sprintf("%s (%s, UTC%s)", name, t.Format("MST"),
				formatOffset(offset))
		}
		out = append(out, zonaOption{
			Value: name, Label: label, Selected: name == current,
		})
	}
	return out
}

func formatOffset(offsetSeconds int) string {
	sign := "+"
	if offsetSeconds < 0 {
		sign = "-"
		offsetSeconds = -offsetSeconds
	}
	h, m := offsetSeconds/3600, offsetSeconds%3600/60
	if m == 0 {
		return fmt.Sprintf("%s%d", sign, h)
	}
	return fmt.Sprintf("%s%d:%02d", sign, h, m)
}

func (s *Server) buildPengaturan() (*pengaturanPageData, error) {
	tz, err := s.settings.Timezone()
	if err != nil {
		return nil, err
	}
	maxUpload, err := s.settings.MaxUploadBytes()
	if err != nil {
		return nil, err
	}
	return &pengaturanPageData{
		Timezone:      tz,
		Zona:          zonaOptions(tz, s.scheduler.Now()),
		MaxUploadGB:   formatGB(maxUpload),
		MaxUploadText: humanBytes(maxUpload),
	}, nil
}

// formatGB byte -> GB untuk nilai input (1 GB = 1024^3 byte, sama
// dengan humanBytes GiB): maks 6 angka desimal tanpa nol ekor,
// jadi batas kecil tampil rapi (1 MiB "0.001", bukan
// "0.0009765625"). Nilai positif di bawah 0,001 GB ditampilkan
// "0.001" supaya simpan ulang tanpa mengubah apa pun tidak
// ditolak batas minimal input/server; nilai persisnya tetap
// tampil di keterangan batas upload (humanBytes).
func formatGB(n int64) string {
	gb := float64(n) / (1 << 30)
	out := strconv.FormatFloat(gb, 'f', 6, 64)
	out = strings.TrimRight(out, "0")
	out = strings.TrimRight(out, ".")
	if n > 0 && (out == "" || out == "0" || gb < 0.001) {
		return "0.001"
	}
	if out == "" {
		return "0"
	}
	return out
}

func (s *Server) pengaturanPage(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	data := s.baseData("pengaturan", sess)
	data.Title = "Pengaturan"
	data.Heading = "Pengaturan"
	data.Description = "Zona waktu aplikasi, batas upload, dan keamanan akun."
	page, err := s.buildPengaturan()
	if err != nil {
		s.serverError(w, err)
		return
	}
	page.Tab = "aplikasi"
	if r.URL.Query().Get("tab") == "password" || r.URL.Query().Get("ok") == "password" {
		page.Tab = "password"
	}
	data.Pengaturan = page
	data.Timezone = page.Timezone
	switch r.URL.Query().Get("ok") {
	case "password":
		data.Notice = "Password berhasil diganti. Sesi di perangkat lain sudah dicabut."
	case "aplikasi":
		data.Notice = fmt.Sprintf(
			"Pengaturan disimpan. Zona waktu sekarang %s; jadwal harian mengikuti jam dinding zona itu. Jendela jadwal yang sedang berjalan tidak diubah, dan jadwal yang hari ini sudah jalan/gagal/dihentikan tidak dijalankan lagi hari yang sama.",
			page.Timezone)
	}
	s.render(w, http.StatusOK, "pengaturan", "layout", data)
}

// renderPengaturanError halaman Pengaturan dengan pesan galat,
// nilai form dipertahankan sejauh bisa.
func (s *Server) renderPengaturanError(w http.ResponseWriter,
	data pageData, status int, msg string) {
	s.renderPengaturanErrorTab(w, data, status, msg, "aplikasi")
}

// renderPengaturanErrorTab sama, dengan tab yang dibuka kembali
// (galat password membuka tab Password, bukan Aplikasi).
func (s *Server) renderPengaturanErrorTab(w http.ResponseWriter,
	data pageData, status int, msg, tab string) {
	if status == http.StatusTooManyRequests {
		w.Header().Set("Retry-After", "1")
	}
	data.Error = msg
	if data.Pengaturan == nil {
		if page, err := s.buildPengaturan(); err == nil {
			data.Pengaturan = page
			data.Timezone = page.Timezone
		}
	}
	if data.Pengaturan != nil {
		data.Pengaturan.Tab = tab
	}
	s.render(w, status, "pengaturan", "layout", data)
}

// pengaturanAplikasi menyimpan zona waktu + batas upload. Zona
// diganti lewat scheduler.ChangeTimezone (zona sama = no-op,
// jadi simpan cuma batas upload tidak menghitung ulang next_run
// dan tidak membuang penyatuan DST) dalam serialisasi yang sama
// dengan tick; batas upload dibaca settings tiap upload dimulai,
// jadi langsung berlaku tanpa restart.
func (s *Server) pengaturanAplikasi(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	sess := sessionFrom(r)
	if !checkSessionCSRF(w, r, sess) {
		return
	}
	data := s.baseData("pengaturan", sess)
	data.Title = "Pengaturan"
	data.Heading = "Pengaturan"
	data.Description = "Zona waktu aplikasi, batas upload, dan keamanan akun."

	tz := strings.TrimSpace(r.PostFormValue("timezone_custom"))
	if tz == "" {
		tz = strings.TrimSpace(r.PostFormValue("timezone"))
	}
	maxUpload, msg := parseMaxUploadGB(r.PostFormValue("max_upload_gb"))
	if msg != "" {
		s.renderPengaturanError(w, data,
			http.StatusBadRequest, msg)
		return
	}
	if err := s.scheduler.ChangeTimezone(tz); err != nil {
		var ev *scheduler.ErrValidation
		if errors.As(err, &ev) {
			s.renderPengaturanError(w, data,
				http.StatusBadRequest, ev.Message)
			return
		}
		s.serverError(w, err)
		return
	}
	if err := s.settings.SetMaxUploadBytes(maxUpload); err != nil {
		s.serverError(w, err)
		return
	}
	http.Redirect(w, r, "/pengaturan?ok=aplikasi", http.StatusSeeOther)
}

// parseMaxUploadGB input batas upload dalam GB (koma desimal
// diterima, mis. "2,5"). Batas wajar 1 MB sampai 1 TB.
func parseMaxUploadGB(raw string) (int64, string) {
	raw = strings.TrimSpace(strings.ReplaceAll(raw, ",", "."))
	gb, err := strconv.ParseFloat(raw, 64)
	if err != nil || gb <= 0 {
		return 0, "Batas upload harus angka GB yang lebih dari 0, contoh 10 atau 2,5."
	}
	bytes := int64(gb*(1<<30) + 0.5)
	if bytes < 1<<20 {
		return 0, "Batas upload terlalu kecil, minimal 1 MB (0,001 GB)."
	}
	if bytes > 1<<40 {
		return 0, "Batas upload terlalu besar, maksimal 1024 GB."
	}
	return bytes, ""
}
