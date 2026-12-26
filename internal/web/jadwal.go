package web

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/awanservers/GoWanStream/internal/engine"
	"github.com/awanservers/GoWanStream/internal/scheduler"
)

// Halaman Jadwal (Task 8): daftar jadwal lebar ringkas + form
// buat/edit. Semua POST wajib auth + CSRF form.
//
// Keputusan perilaku yang dinyatakan apa adanya di UI:
//   - Jam selalu di zona waktu aplikasi dan tampil berlabel zona.
//   - Edit berlaku run berikutnya; yang sedang live tidak berubah,
//     termasuk akhir jendelanya.
//   - Nonaktif/hapus jadwal yang sedang live menghentikan stream
//     run itu juga.
//   - Sumber BELUM READY / playlist tidak kompatibel diperingatkan
//     di daftar dan sesudah simpan, tapi jadwal tetap jalan tanpa
//     konfirmasi manual; peringatannya dicatat scheduler di
//     Riwayat (runs.warning).
//   - Stop manual menang dan start manual membuat run jadwal
//     dilewati; status terakhir jujur tampil di daftar.

func (s *Server) registerJadwalRoutes(mux *http.ServeMux) {
	auth := func(h http.HandlerFunc) http.Handler { return s.requireAuth(h) }
	mux.Handle("GET /jadwal", auth(s.jadwalPage))
	mux.Handle("POST /jadwal", auth(s.jadwalCreate))
	mux.Handle("POST /jadwal/{id}/ubah", auth(s.jadwalUpdate))
	mux.Handle("POST /jadwal/{id}/aktif", auth(s.jadwalSetEnabled))
	mux.Handle("POST /jadwal/{id}/hapus", auth(s.jadwalDelete))
}

// ---------- view model ----------

type dayOption struct {
	Value   int
	Label   string
	Checked bool
}

func dayOptions(days int) []dayOption {
	labels := []string{"Sen", "Sel", "Rab", "Kam", "Jum", "Sab", "Min"}
	out := make([]dayOption, 7)
	for i, label := range labels {
		out[i] = dayOption{
			Value: 1 << i, Label: label, Checked: days&(1<<i) != 0,
		}
	}
	return out
}

type jadwalView struct {
	scheduler.Schedule
	ModeLabel   string
	Pattern     string
	Duration    string
	NextRun     string
	StatusLabel string
	StatusClass string
	LastLabel   string
	ShowToggle  bool // false untuk jadwal sekali terminal
	Warnings    []string
	Form        jadwalFormView
}

// jadwalFormView nilai form buat/edit jadwal (satu sub-template
// untuk keduanya).
type jadwalFormView struct {
	CSRF       string
	Streams    []streamOption
	StreamID   int64
	Kind       string
	OnceValue  string // datetime-local di zona aplikasi
	ClockValue string
	Days       []dayOption
	Duration   int
	Enabled    bool
	IDPrefix   string
	PlayMode   string
	TitleID    int64
	ThumbID    int64
	TitleOpts  []streamOption
	ThumbOpts  []streamOption
}

type jadwalPageData struct {
	Schedules  []jadwalView
	Streams    []streamOption
	Timezone   string
	CreateForm jadwalFormView
}

// windowStateLabel label jujur keadaan jendela terakhir.
func windowStateLabel(state string) string {
	switch state {
	case scheduler.WindowBerjalan:
		return "berjalan"
	case scheduler.WindowSelesai:
		return "selesai"
	case scheduler.WindowDilewati:
		return "dilewati"
	case scheduler.WindowGagal:
		return "gagal"
	case scheduler.WindowDihentikanManual:
		return "dihentikan manual"
	default:
		return ""
	}
}

// grupOptions pilihan grup judul/thumbnail untuk form jadwal.
func (s *Server) grupOptions(kind string) ([]streamOption, error) {
	list, err := s.playlists.ListKind(kind)
	if err != nil {
		return nil, err
	}
	var out []streamOption
	for _, p := range list {
		n := len(p.Titles)
		satuan := "judul"
		if kind == "thumbnail" {
			n = len(p.ImageItems)
			satuan = "thumbnail"
		}
		label := fmt.Sprintf("“%s” (%d %s)", p.Name, n, satuan)
		if n == 0 {
			label += " — kosong, isi dulu sebelum dipilih"
		}
		out = append(out, streamOption{ID: p.ID, Label: label})
	}
	return out, nil
}

func (s *Server) buildJadwalPage(csrf string) (*jadwalPageData, error) {
	loc, tz, err := s.scheduler.Location()
	if err != nil {
		return nil, err
	}
	list, err := s.scheduler.List()
	if err != nil {
		return nil, err
	}
	streamList, err := s.streams.List()
	if err != nil {
		return nil, err
	}
	page := &jadwalPageData{Timezone: tz, CreateForm: jadwalFormView{
		CSRF: csrf, Kind: scheduler.KindHarian, Days: dayOptions(127),
		Duration: 60, Enabled: true, IDPrefix: "buat",
	}}
	warningsByStream := map[int64][]string{}
	for _, st := range streamList {
		warnings, err := s.streams.Warnings(st.ID)
		if err != nil {
			return nil, err
		}
		warningsByStream[st.ID] = warnings
		label := st.Name + " — " + st.SourceLabel
		if len(warnings) > 0 {
			label += " (ada peringatan kesiapan)"
		}
		page.Streams = append(page.Streams,
			streamOption{ID: st.ID, Label: label})
	}
	page.CreateForm.Streams = page.Streams
	judulOpts, err := s.grupOptions("judul")
	if err != nil {
		return nil, err
	}
	thumbOpts, err := s.grupOptions("thumbnail")
	if err != nil {
		return nil, err
	}
	page.CreateForm.TitleOpts = judulOpts
	page.CreateForm.ThumbOpts = thumbOpts
	for _, sch := range list {
		view := jadwalView{
			Schedule: sch,
			Pattern:  sch.PatternLabel(loc),
			Duration: scheduler.DurationLabel(sch.DurationMinutes),
			Warnings: warningsByStream[sch.StreamID],
			Form: jadwalFormView{
				CSRF: csrf, StreamID: sch.StreamID, Kind: sch.Kind,
				Days: dayOptions(sch.Days), Duration: sch.DurationMinutes,
				Enabled: sch.Enabled, IDPrefix: fmt.Sprintf("edit-%d", sch.ID),
				PlayMode: sch.PlayMode, TitleID: sch.TitlePlaylistID,
				ThumbID:   sch.ThumbnailPlaylistID,
				TitleOpts: judulOpts, ThumbOpts: thumbOpts,
			},
		}
		view.ShowToggle = !jadwalSekaliTerminal(sch, s.scheduler.Now())
		switch sch.PlayMode {
		case "loop-acak":
			view.ModeLabel = "Mode Loop/Acak"
		case "tanpa-loop":
			view.ModeLabel = "Mode Tanpa Loop"
		case "loop-urut":
			view.ModeLabel = "Mode Loop/Urut"
		default:
			view.ModeLabel = "Mode ikut stream"
		}
		for _, o := range judulOpts {
			if o.ID == sch.TitlePlaylistID {
				view.ModeLabel += " · Judul dari " + o.Label
			}
		}
		for _, o := range thumbOpts {
			if o.ID == sch.ThumbnailPlaylistID {
				view.ModeLabel += " · Thumbnail dari " + o.Label
			}
		}
		if sch.Kind == scheduler.KindSekali {
			if t, err := time.Parse(time.RFC3339, sch.StartTime); err == nil {
				// Detik dipertahankan bila ada (step=1 di form);
				// tanpa detik format menit biasa.
				format := "2006-01-02T15:04"
				if t.Second() != 0 {
					format = "2006-01-02T15:04:05"
				}
				view.Form.OnceValue = t.In(loc).Format(format)
			}
		} else {
			view.Form.ClockValue = sch.StartTime
		}
		switch {
		case !sch.Enabled:
			view.StatusLabel = "Nonaktif"
			view.NextRun = "— (nonaktif)"
		case sch.WindowState == scheduler.WindowBerjalan:
			live := false
			if snap, err := s.engine.Snapshot(sch.WindowStreamID); err == nil &&
				snap.Status.Active() && snap.Owner == engine.OwnerJadwal &&
				snap.ScheduleID != nil && *snap.ScheduleID == sch.ID {
				live = true
			}
			if live {
				view.StatusLabel = "Live"
				view.StatusClass = "badge-ready"
			} else {
				view.StatusLabel = "Berjalan"
				view.StatusClass = "badge-proses"
			}
		case sch.NextRunAt != nil:
			view.StatusLabel = "Menunggu"
		default:
			// Jadwal sekali yang sudah lewat: status = hasil terakhir.
			label := windowStateLabel(sch.WindowState)
			if label == "" {
				label = "selesai"
			}
			view.StatusLabel = strings.ToUpper(label[:1]) + label[1:]
			if sch.WindowState == scheduler.WindowGagal {
				view.StatusClass = "badge-belum"
			}
			if sch.WindowState == scheduler.WindowDilewati {
				view.StatusClass = "badge-proses"
			}
		}
		if sch.Enabled {
			if sch.NextRunAt != nil {
				view.NextRun = formatAppTimeT(*sch.NextRunAt, loc)
			} else if sch.WindowState != scheduler.WindowBerjalan {
				view.NextRun = "— (sudah lewat)"
			} else {
				view.NextRun = "—"
			}
		}
		if sch.WindowStartAt != nil && sch.WindowState != "" {
			if sch.WindowState == scheduler.WindowBerjalan &&
				sch.WindowEndAt != nil {
				view.LastLabel = fmt.Sprintf(
					"Jendela ini %s sampai %s.",
					formatAppTimeT(*sch.WindowStartAt, loc),
					formatAppTimeT(*sch.WindowEndAt, loc))
			} else {
				view.LastLabel = fmt.Sprintf("Terakhir %s: %s.",
					windowStateLabel(sch.WindowState),
					formatAppTimeT(*sch.WindowStartAt, loc))
			}
		}
		view.Form.Streams = page.Streams
		page.Schedules = append(page.Schedules, view)
	}
	return page, nil
}

// jadwalSekaliTerminal true bila jadwal sekali sudah tidak akan
// jalan lagi: jendela terakhir selesai/dilewati/gagal/dihentikan
// manual, atau jam mulainya sudah lewat tanpa run berikutnya
// (mis. nonaktif sesudah jamnya). Toggle Aktifkan/Nonaktifkan
// untuknya tidak berguna, jadi disembunyikan; Hapus tetap ada.
// Jadwal harian tidak pernah terminal, sekali masa depan dan yang
// jendelanya berjalan tetap punya toggle.
//
// Run berikutnya / start masa depan dinilai SEBELUM keadaan
// terminal: jadwal terminal yang diedit ke masa depan masih
// membawa window_state jendela lamanya (scheduler.Update tidak
// meresetnya, dan label "Terakhir …" memang riwayat itu), tapi
// ia akan jalan lagi — aktif punya next_run_at, nonaktif start-nya
// sesudah now — jadi toggle-nya wajib kembali.
func jadwalSekaliTerminal(sch scheduler.Schedule, now time.Time) bool {
	if sch.Kind != scheduler.KindSekali ||
		sch.WindowState == scheduler.WindowBerjalan {
		return false
	}
	if sch.NextRunAt != nil {
		return false
	}
	start, err := time.Parse(time.RFC3339, sch.StartTime)
	if err == nil && start.After(now) {
		return false
	}
	switch sch.WindowState {
	case scheduler.WindowSelesai, scheduler.WindowDilewati,
		scheduler.WindowGagal, scheduler.WindowDihentikanManual:
		return true
	}
	return err == nil && !start.After(now)
}

// formatAppTimeT seperti formatAppTime tapi dari time.Time.
func formatAppTimeT(t time.Time, loc *time.Location) string {
	return formatAppTime(t.UTC().Format(time.RFC3339), loc)
}

func (s *Server) jadwalPage(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	page, err := s.buildJadwalPage(sess.CSRFToken)
	if err != nil {
		s.serverError(w, err)
		return
	}
	data := s.baseData("jadwal", sess)
	data.Title = "Jadwal"
	data.Heading = "Jadwal"
	data.Description = fmt.Sprintf(
		"Jadwal mulai dan berhenti live secara otomatis. Semua jam dalam zona waktu aplikasi %s.",
		page.Timezone)
	data.Jadwal = page
	if msg := r.URL.Query().Get("pesan"); msg != "" {
		data.Notice = truncateRunes(msg, 900)
	}
	if msg := r.URL.Query().Get("galat"); msg != "" {
		data.Error = truncateRunes(msg, 900)
	}
	s.render(w, http.StatusOK, "jadwal", "layout", data)
}

func redirectJadwal(w http.ResponseWriter, r *http.Request, pesan, galat string) {
	q := url.Values{}
	if pesan != "" {
		q.Set("pesan", pesan)
	}
	if galat != "" {
		q.Set("galat", galat)
	}
	http.Redirect(w, r, "/jadwal?"+q.Encode(), http.StatusSeeOther)
}

// jadwalErrorMessage pesan error jadwal yang aman tampil.
func jadwalErrorMessage(err error) string {
	var sv *scheduler.ErrValidation
	switch {
	case errors.As(err, &sv):
		return sv.Message
	case errors.Is(err, scheduler.ErrNotFound):
		return "Jadwal tidak ditemukan. Muat ulang halaman lalu coba lagi."
	default:
		log.Printf("error jadwal: %v", err)
		return "Terjadi kesalahan di server. Coba lagi."
	}
}

// jadwalFormValues membaca form buat/edit. Tanggal+jam sekali
// di-parse di zona aplikasi; kesalahan format jadi pesan jelas.
func (s *Server) jadwalFormValues(r *http.Request) (scheduler.Input, error) {
	loc, _, err := s.scheduler.Location()
	if err != nil {
		return scheduler.Input{}, err
	}
	parseID := func(field string) int64 {
		n, err := strconv.ParseInt(r.PostFormValue(field), 10, 64)
		if err != nil || n < 0 {
			return 0
		}
		return n
	}
	in := scheduler.Input{
		StreamID:            parseID("stream_id"),
		Kind:                r.PostFormValue("jenis"),
		Clock:               strings.TrimSpace(r.PostFormValue("jam")),
		Enabled:             r.PostFormValue("aktif") == "1",
		PlayMode:            r.PostFormValue("mode_putar"),
		TitlePlaylistID:     parseID("judul_playlist_id"),
		ThumbnailPlaylistID: parseID("thumbnail_playlist_id"),
	}
	if n, err := strconv.Atoi(strings.TrimSpace(
		r.PostFormValue("durasi_menit"))); err == nil {
		in.DurationMinutes = n
	}
	for _, v := range r.PostForm["hari"] {
		if n, err := strconv.Atoi(v); err == nil &&
			n >= 1 && n <= 64 && n&(n-1) == 0 {
			in.Days |= n
		}
	}
	if in.Kind == scheduler.KindSekali {
		raw := strings.TrimSpace(r.PostFormValue("tanggal_jam"))
		once, err := time.ParseInLocation("2006-01-02T15:04", raw, loc)
		if err != nil {
			once, err = time.ParseInLocation(
				"2006-01-02T15:04:05", raw, loc)
		}
		if err != nil {
			return scheduler.Input{}, &scheduler.ErrValidation{
				Message: "Isi tanggal dan jam mulai jadwal sekali."}
		}
		in.OnceAt = once
	}
	return in, nil
}

// jadwalPesan hasil simpan: pola + run berikutnya + peringatan
// kesiapan bila ada (jadwal tetap jalan, dicatat di Riwayat).
func (s *Server) jadwalPesan(verb string, sch scheduler.Schedule) string {
	loc, _, err := s.scheduler.Location()
	if err != nil {
		return verb + "."
	}
	msg := fmt.Sprintf("%s untuk stream “%s”: %s, durasi %s.",
		verb, sch.StreamName, sch.PatternLabel(loc),
		scheduler.DurationLabel(sch.DurationMinutes))
	now := s.scheduler.Now()
	switch {
	case !sch.Enabled:
		msg += " Jadwal nonaktif, tidak akan jalan sampai diaktifkan."
	case sch.NextRunAt != nil && !sch.NextRunAt.After(now) &&
		now.Sub(*sch.NextRunAt) <= scheduler.LateTolerance:
		// Dibuat/diaktifkan ≤10 menit sesudah jam mulai: mulai
		// segera dengan sisa durasi, bukan menunggu besok —
		// kecuali stream sedang live manual/jadwal lain, run ini
		// akan dilewati tercatat dan siaran itu tidak diambil alih.
		msg += " Jam mulai " + formatAppTimeT(*sch.NextRunAt, loc) +
			" baru saja tiba"
		if snap, err := s.engine.Snapshot(sch.StreamID); err == nil &&
			snap.Status.Active() &&
			(snap.ScheduleID == nil || *snap.ScheduleID != sch.ID) {
			if snap.Owner == engine.OwnerManual {
				msg += ", tetapi stream sedang live manual, jadi run jadwal ini akan dilewati tercatat dan siaran manual tidak diambil alih."
			} else {
				msg += ", tetapi stream sedang live oleh jadwal lain, jadi run jadwal ini akan dilewati tercatat."
			}
		} else {
			msg += ", jadi live dimulai segera dengan sisa durasi."
		}
	case sch.NextRunAt != nil:
		msg += " Run berikutnya " + formatAppTimeT(*sch.NextRunAt, loc) + "."
	}
	if warnings, err := s.streams.Warnings(sch.StreamID); err == nil &&
		len(warnings) > 0 {
		msg += " Peringatan kesiapan: " + strings.Join(warnings, " ") +
			" Jadwal tetap jalan tanpa konfirmasi manual dan peringatan ini dicatat di Riwayat."
	}
	return msg
}

// jadwalStopPesan keterangan jujur sesudah nonaktif/hapus jadwal
// yang jendelanya berjalan: stream run jadwal dihentikan, kecuali
// siaran sudah diambil alih manual (stop manual menang, scheduler
// tidak membunuhnya).
func (s *Server) jadwalStopPesan(before scheduler.Schedule) string {
	if before.WindowState != scheduler.WindowBerjalan {
		return ""
	}
	if snap, err := s.engine.Snapshot(before.WindowStreamID); err == nil &&
		snap.Status.Active() {
		return " Siaran yang sedang live sudah diambil alih manual, jadi tidak dihentikan."
	}
	return " Stream run yang sedang live sudah dihentikan."
}

func (s *Server) jadwalCreate(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	in, err := s.jadwalFormValues(r)
	if err != nil {
		redirectJadwal(w, r, "", jadwalErrorMessage(err))
		return
	}
	sch, err := s.scheduler.Create(in)
	if err != nil {
		redirectJadwal(w, r, "", jadwalErrorMessage(err))
		return
	}
	redirectJadwal(w, r, s.jadwalPesan("Jadwal dibuat", sch), "")
}

func (s *Server) jadwalUpdate(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	id, ok := pathID(r)
	if !ok {
		redirectJadwal(w, r, "", "Jadwal tidak ditemukan.")
		return
	}
	before, err := s.scheduler.Get(id)
	if err != nil {
		redirectJadwal(w, r, "", jadwalErrorMessage(err))
		return
	}
	in, err := s.jadwalFormValues(r)
	if err != nil {
		redirectJadwal(w, r, "", jadwalErrorMessage(err))
		return
	}
	sch, err := s.scheduler.Update(id, in)
	if err != nil {
		redirectJadwal(w, r, "", jadwalErrorMessage(err))
		return
	}
	msg := s.jadwalPesan("Jadwal disimpan", sch)
	if before.WindowState == scheduler.WindowBerjalan && in.Enabled {
		msg += " Perubahan berlaku run berikutnya; yang sedang live tidak berubah, termasuk akhir jendelanya."
	}
	if !in.Enabled {
		msg += s.jadwalStopPesan(before)
	}
	redirectJadwal(w, r, msg, "")
}

func (s *Server) jadwalSetEnabled(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	id, ok := pathID(r)
	if !ok {
		redirectJadwal(w, r, "", "Jadwal tidak ditemukan.")
		return
	}
	before, err := s.scheduler.Get(id)
	if err != nil {
		redirectJadwal(w, r, "", jadwalErrorMessage(err))
		return
	}
	enabled := r.PostFormValue("aktif") == "1"
	if err := s.scheduler.SetEnabled(id, enabled); err != nil {
		redirectJadwal(w, r, "", jadwalErrorMessage(err))
		return
	}
	sch, err := s.scheduler.Get(id)
	if err != nil {
		redirectJadwal(w, r, "", jadwalErrorMessage(err))
		return
	}
	if enabled {
		redirectJadwal(w, r, s.jadwalPesan("Jadwal diaktifkan", sch), "")
		return
	}
	msg := fmt.Sprintf("Jadwal stream “%s” dinonaktifkan.", sch.StreamName)
	msg += s.jadwalStopPesan(before)
	redirectJadwal(w, r, msg, "")
}

func (s *Server) jadwalDelete(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	id, ok := pathID(r)
	if !ok {
		redirectJadwal(w, r, "", "Jadwal tidak ditemukan.")
		return
	}
	before, err := s.scheduler.Get(id)
	if err != nil {
		redirectJadwal(w, r, "", jadwalErrorMessage(err))
		return
	}
	if err := s.scheduler.Delete(id); err != nil {
		redirectJadwal(w, r, "", jadwalErrorMessage(err))
		return
	}
	msg := fmt.Sprintf(
		"Jadwal stream “%s” dihapus. Riwayat live-nya tetap bisa dilihat di halaman Riwayat.",
		before.StreamName)
	msg += s.jadwalStopPesan(before)
	redirectJadwal(w, r, msg, "")
}
