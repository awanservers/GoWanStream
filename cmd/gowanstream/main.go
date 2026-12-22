// GoWanStream: panel self-hosted untuk live RTMP video pre-recorded.
// Config dari env, database SQLite + migrasi, panel web dengan
// setup/login/sesi/CSRF. Fitur aset/playlist/live/jadwal menyusul
// per rencana di docs/.
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/awanservers/GoWanStream/internal/config"
	"github.com/awanservers/GoWanStream/internal/db"
	"github.com/awanservers/GoWanStream/internal/web"
)

// Version dan Commit ditampilkan di sidebar panel; bisa di-override
// saat build:
//
//	go build -ldflags "-X main.Version=0.1.0 -X main.Commit=abc1234" ./cmd/gowanstream
var (
	Version = "0.1.0-dev"
	Commit  = ""
)

func main() {
	log.SetFlags(log.LstdFlags)
	if err := run(); err != nil {
		log.Fatalf("GoWanStream berhenti karena error: %v", err)
	}
}

// bootDatabase membuka database, menjalankan migrasi, lalu menentukan
// timezone efektif. Env TZ (cfg.TZ, mentah dari config) hanya benih
// awal: mengisi settings.timezone saat database baru. Sesudah itu
// settings yang menang dan TZ diabaikan sepenuhnya — termasuk yang
// kosong/invalid, boot tetap jalan (lihat db.Settings.SeedTimezone;
// validasi TZ hanya di sana, saat baris settings belum ada). Timezone
// efektif dibaca balik dari settings supaya log tidak menipu dan nilai
// rusak di database gagal boot dengan pesan jelas, bukan jalan dengan
// zona diam-diam. Pada error database sudah ditutup.
func bootDatabase(cfg config.Config) (*sql.DB, string, error) {
	dbPath := filepath.Join(cfg.DataDir, "gowanstream.db")
	database, err := db.Open(dbPath)
	if err != nil {
		return nil, "", err
	}
	if err := db.Migrate(database); err != nil {
		database.Close()
		return nil, "", fmt.Errorf("migrasi database %s: %w", dbPath, err)
	}
	settings := db.NewSettings(database)
	if err := settings.SeedTimezone(cfg.TZ); err != nil {
		database.Close()
		return nil, "", err
	}
	tz, err := settings.Timezone()
	if err != nil {
		database.Close()
		return nil, "", err
	}
	return database, tz, nil
}

// versionRequested: `gowanstream -version` (atau --version) mencetak
// versi lalu keluar tanpa membaca config/membuka database — untuk cek
// binary rilis dan laporan bug.
func versionRequested(args []string) bool {
	return len(args) == 1 && (args[0] == "-version" || args[0] == "--version")
}

func run() error {
	if versionRequested(os.Args[1:]) {
		if Commit != "" {
			fmt.Printf("GoWanStream v%s (%s)\n", Version, Commit)
		} else {
			fmt.Printf("GoWanStream v%s\n", Version)
		}
		return nil
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	database, tz, err := bootDatabase(cfg)
	if err != nil {
		return err
	}
	defer database.Close()

	panel, err := web.New(database, cfg.DataDir, Version, Commit, cfg.Secret)
	if err != nil {
		return err
	}
	defer panel.Close()

	// ReadTimeout/WriteTimeout global sengaja 0: upload chunk besar
	// dan SSE (Task 7) tidak boleh mati di tengah jalan oleh batas
	// total. Gantinya deadline per request di middleware web
	// (default 30 detik, chunk upload memperpanjang per chunk;
	// SSE memasang deadline tulis pendek yang diperbarui sebelum
	// tiap kirim, jadi klien macet diputus tanpa membunuh klien
	// sehat), jadi slow-drip tetap terbatas tanpa membunuh
	// transfer sah.
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           panel.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Bind dulu, log "jalan" sesudahnya: kalau port bentrok, yang keluar
	// hanya error, bukan log jalan yang menyesatkan.
	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return fmt.Errorf("bind %s: %w", cfg.Addr, err)
	}
	log.Printf("GoWanStream %s jalan di %s (data: %s, TZ: %s)", Version, cfg.Addr, cfg.DataDir, tz)
	for _, bin := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(bin); err != nil {
			log.Printf("PERINGATAN: %s tidak ditemukan di PATH; upload aset tidak bisa diperiksa isinya (dipertahankan BELUM READY) dan live tidak bisa jalan. Pasang ffmpeg di server.", bin)
		}
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(ln)
	}()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		log.Printf("sinyal berhenti diterima, shutdown...")
		// Panel dulu, HTTP sesudahnya. panel.Close menutup koneksi
		// SSE halaman Live (berumur panjang: http.Server.Shutdown
		// akan menunggunya sampai deadline 10 detik bila urutannya
		// dibalik) lalu menghentikan semua stream bersih (proses
		// ffmpeg mati, run ditutup). Sesudah itu Shutdown HTTP
		// hanya menunggu request biasa yang tersisa. Permintaan
		// start yang datang di sela ini ditolak engine yang sudah
		// tertutup, bukan melahirkan proses yatim. Defer panel.Close
		// di atas jadi pengaman jalur lain dan idempoten.
		panel.Close()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			return err
		}
		// Tunggu Serve benar-benar kembali sebelum keluar.
		if err := <-errCh; err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		log.Printf("GoWanStream berhenti bersih")
		return nil
	}
}
