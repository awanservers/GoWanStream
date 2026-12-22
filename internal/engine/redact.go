package engine

import (
	"strings"
	"sync"
	"time"
)

// redactionMark pengganti stream key / URL ber-key di semua log dan
// pesan error yang keluar dari engine.
const redactionMark = "••••"

// redactor menyaring secret (stream key dan URL RTMP utuh ber-key)
// dari aliran byte stderr ffmpeg secara streaming.
//
// Tantangannya: secret bisa terbelah antar-chunk baca (separuh di
// chunk ini, separuh di chunk berikutnya), jadi redaksi per chunk
// saja bocor. Redactor menahan ekor buffer yang masih mungkin jadi
// awal secret: sesudah mengganti semua kemunculan utuh, suffix
// terpanjang yang merupakan prefix sejati salah satu secret tidak
// dikeluarkan sampai chunk berikutnya tiba (atau Flush). Sisa buffer
// aman dikeluarkan karena tidak mungkin lagi membentuk secret
// bersama byte yang belum datang.
type redactor struct {
	secrets []string // terurut panjang menurun, tanpa duplikat/kosong
	pending []byte
}

func newRedactor(secrets ...string) *redactor {
	seen := map[string]bool{}
	var out []string
	for _, s := range secrets {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	// Panjang menurun: URL utuh diganti lebih dulu sebelum key-nya,
	// supaya tidak tersisa potongan URL yang masih memuat key.
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if len(out[j]) > len(out[i]) {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return &redactor{secrets: out}
}

// Write memasukkan satu chunk dan mengembalikan bagian yang sudah
// aman dikeluarkan (secret utuh sudah diganti, ekor yang mungkin
// awal secret ditahan).
func (r *redactor) Write(chunk []byte) []byte {
	if len(r.secrets) == 0 {
		return chunk
	}
	r.pending = append(r.pending, chunk...)
	r.replaceSecrets()
	hold := r.holdbackLen()
	emit := r.pending[:len(r.pending)-hold]
	r.pending = append([]byte(nil), r.pending[len(r.pending)-hold:]...)
	return emit
}

// Flush mengeluarkan sisa buffer di akhir aliran. Suffix yang
// merupakan prefix secret dengan panjang berarti (>= 4) ikut
// diredaksi: log yang terpotong di tengah key tidak boleh
// membocorkan sebagian besar key-nya.
func (r *redactor) Flush() []byte {
	if len(r.secrets) == 0 {
		out := r.pending
		r.pending = nil
		return out
	}
	r.replaceSecrets()
	if hold := r.holdbackLen(); hold >= 4 {
		r.pending = append(r.pending[:len(r.pending)-hold], redactionMark...)
	}
	out := r.pending
	r.pending = nil
	return out
}

func (r *redactor) replaceSecrets() {
	s := string(r.pending)
	for _, secret := range r.secrets {
		s = strings.ReplaceAll(s, secret, redactionMark)
	}
	r.pending = []byte(s)
}

// holdbackLen panjang suffix terpanjang pending yang merupakan
// prefix sejati salah satu secret (belum utuh, mungkin dilengkapi
// chunk berikutnya).
func (r *redactor) holdbackLen() int {
	best := 0
	for _, secret := range r.secrets {
		max := len(secret) - 1
		if max > len(r.pending) {
			max = len(r.pending)
		}
		for n := max; n > best; n-- {
			if string(r.pending[len(r.pending)-n:]) == secret[:n] {
				best = n
				break
			}
		}
	}
	return best
}

// redactString meredaksi secret dari satu string utuh (pesan error
// yang dibangun engine, bukan aliran).
func redactString(s string, secrets ...string) string {
	for _, secret := range secrets {
		if secret != "" {
			s = strings.ReplaceAll(s, secret, redactionMark)
		}
	}
	return s
}

// LogLine satu baris log stream yang sudah teredaksi.
type LogLine struct {
	At     time.Time
	Source string // "ffmpeg" atau "engine"
	Text   string
}

// logRing ring buffer baris log terbatas per stream. Penulis adalah
// goroutine pembaca stderr (tidak pernah memblokir ffmpeg: baris
// tertua dibuang), pembaca snapshot/SSE.
type logRing struct {
	mu    sync.Mutex
	lines []LogLine
	cap   int
}

func newLogRing(capacity int) *logRing {
	if capacity <= 0 {
		capacity = 300
	}
	return &logRing{cap: capacity}
}

func (r *logRing) add(source, text string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = append(r.lines, LogLine{At: time.Now(), Source: source, Text: text})
	if len(r.lines) > r.cap {
		r.lines = append([]LogLine(nil), r.lines[len(r.lines)-r.cap:]...)
	}
}

// tail mengembalikan salinan n baris terakhir (semua bila n <= 0).
func (r *logRing) tail(n int) []LogLine {
	r.mu.Lock()
	defer r.mu.Unlock()
	if n <= 0 || n > len(r.lines) {
		n = len(r.lines)
	}
	out := make([]LogLine, n)
	copy(out, r.lines[len(r.lines)-n:])
	return out
}

// lastFFmpegLine baris stderr ffmpeg terakhir yang berarti, untuk
// alasan gagal ringkas. Sudah teredaksi sejak masuk ring.
func (r *logRing) lastFFmpegLine() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.lines) - 1; i >= 0; i-- {
		if r.lines[i].Source == "ffmpeg" && strings.TrimSpace(r.lines[i].Text) != "" {
			return strings.TrimSpace(r.lines[i].Text)
		}
	}
	return ""
}
