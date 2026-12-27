package assets

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/awanservers/GoWanStream/internal/probe"
)

// enqueueProbe mengantrekan probe satu aset; aset yang sudah
// terantre/berjalan tidak diantrekan dobel. Antrean penuh tidak
// memblokir pemanggil (HTTP complete): pengiriman dilanjutkan
// goroutine kecil; worker-nya tetap terbatas.
func (s *Store) enqueueProbe(assetID int64) {
	s.probeMu.Lock()
	if s.probeQueued[assetID] {
		s.probeMu.Unlock()
		return
	}
	s.probeQueued[assetID] = true
	s.probeMu.Unlock()
	s.probePending.Add(1)
	select {
	case s.queue <- assetID:
	default:
		go func() {
			select {
			case s.queue <- assetID:
			case <-s.ctx.Done():
				s.unqueueProbe(assetID)
				s.probePending.Add(-1)
			}
		}()
	}
}

func (s *Store) unqueueProbe(assetID int64) {
	s.probeMu.Lock()
	delete(s.probeQueued, assetID)
	s.probeMu.Unlock()
}

// Reprobe mengantrekan ulang probe aset yang masih berstatus
// memproses — jalan keluar sesudah error probe transien (mis.
// ffprobe sempat tidak ada, lalu ffmpeg dipasang) tanpa upload
// ulang. Aset yang sudah selesai diperiksa ditolak.
func (s *Store) Reprobe(assetID int64) error {
	asset, err := s.GetAsset(assetID)
	if err != nil {
		return err
	}
	if asset.ProbeStatus != "memproses" {
		return &ErrValidation{"Aset ini sudah selesai diperiksa."}
	}
	s.enqueueProbe(assetID)
	return nil
}

func (s *Store) probeWorker() {
	defer s.workers.Done()
	for {
		select {
		case <-s.ctx.Done():
			return
		case assetID := <-s.queue:
			s.processProbe(assetID)
			s.unqueueProbe(assetID)
			s.probePending.Add(-1)
		}
	}
}

// processProbe memeriksa satu aset: validasi isi + jenis cocok tab,
// thumbnail video, kesiapan. File palsu / jenis tidak cocok ditolak
// bersih: baris, file, dan thumbnail dihapus, alasannya dicatat
// sebagai pemberitahuan yang tampil di halaman Aset (user tahu hasil
// probe asinkronnya tanpa menunggu di halaman upload).
//
// Error probe TRANSIEN (ffprobe tidak ada, timeout, hasil tidak
// terbaca) BUKAN penolakan: file bagus tidak boleh terhapus hanya
// karena ffmpeg belum terpasang. Aset dipertahankan berstatus
// memproses + alasan jelas, dan bisa diprobe ulang lewat tombol
// Periksa ulang atau otomatis saat boot berikutnya.
func (s *Store) processProbe(assetID int64) {
	asset, err := s.GetAsset(assetID)
	if err != nil {
		return // sudah dihapus user sebelum sempat diprobe
	}
	abs, err := s.AssetAbs(asset)
	if err != nil {
		s.markProbeFailed(asset, fmt.Sprintf(
			"Gagal diperiksa: path file aset tidak valid (%v). File tetap tersimpan.", err))
		return
	}
	info, err := s.probeFn(s.ctx, abs)
	if err != nil {
		if s.ctx.Err() != nil {
			return // server berhenti; aset tetap memproses, diantrekan ulang saat boot
		}
		if isNotMedia(err) {
			s.rejectAsset(asset, "Isi file bukan media yang valid, file ditolak dan dihapus. "+
				"Periksa file aslinya lalu upload lagi.")
			return
		}
		// Transien: pertahankan aset + file, catat alasannya.
		s.markProbeFailed(asset, fmt.Sprintf(
			"Gagal diperiksa: %v. File tetap tersimpan; sesudah ffmpeg "+
				"terpasang/beres di server, tekan Periksa ulang di aset ini.", err))
		return
	}
	if info.Kind != asset.Kind {
		s.rejectAsset(asset, fmt.Sprintf(
			"Isi file ternyata %s, bukan %s seperti tab upload-nya. "+
				"File ditolak dan dihapus; upload lagi di tab %s.",
			kindLabel(info.Kind), kindLabel(asset.Kind), kindLabel(info.Kind)))
		return
	}

	ready, alasan := Readiness(info)
	readiness := "not_ready"
	if ready {
		readiness = "ready"
	}

	// Thumbnail video; gagal thumbnail tidak menggagalkan aset.
	thumbRel := ""
	if asset.Kind == KindVideo {
		if id, err := randomID(); err == nil {
			rel := filepath.ToSlash(filepath.Join("thumbs", id+".jpg"))
			dst := filepath.Join(s.dataDir, filepath.FromSlash(rel))
			at := 1.0
			if info.DurationSeconds > 0 && info.DurationSeconds < 2 {
				at = info.DurationSeconds / 2
			}
			if err := s.thumbFn(s.ctx, abs, dst, at); err != nil {
				log.Printf("aset %d: thumbnail gagal: %v", asset.ID, err)
				_ = os.Remove(dst)
			} else {
				thumbRel = rel
			}
		}
	}

	var duration, fps, gop any
	var width, height, bitrate any
	if info.DurationSeconds > 0 {
		duration = info.DurationSeconds
	}
	if info.Width > 0 {
		width = info.Width
	}
	if info.Height > 0 {
		height = info.Height
	}
	if info.FPS > 0 {
		fps = info.FPS
	}
	if info.Bitrate > 0 {
		bitrate = info.Bitrate
	}
	if info.HasGOP {
		gop = info.GOPSeconds
	}
	res, err := s.db.Exec(
		`UPDATE assets SET duration_seconds = ?, video_codec = ?, audio_codec = ?,
		 width = ?, height = ?, fps = ?, bitrate = ?, gop_seconds = ?,
		 probe_status = 'selesai', readiness = ?, readiness_reason = ?,
		 thumbnail_path = ?, updated_at = ?
		 WHERE id = ?`,
		duration, info.VideoCodec, info.AudioCodec, width, height, fps,
		bitrate, gop, readiness, strings.Join(alasan, " "), thumbRel,
		s.now().Format(time.RFC3339), asset.ID)
	if err != nil {
		log.Printf("aset %d: simpan hasil probe: %v", asset.ID, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 && thumbRel != "" {
		// Aset dihapus user saat probe berjalan: thumbnail jangan yatim.
		_ = os.Remove(filepath.Join(s.dataDir, filepath.FromSlash(thumbRel)))
	}
}

func isNotMedia(err error) bool {
	return errors.Is(err, probe.ErrNotMedia)
}

// markProbeFailed mencatat kegagalan probe transien: aset tetap
// memproses (diantrekan ulang saat boot, atau tombol Periksa ulang)
// dan BELUM READY dengan alasan yang jelas. Bukan MEMPROSES
// selamanya tanpa penjelasan/jalan keluar.
func (s *Store) markProbeFailed(asset Asset, reason string) {
	if _, err := s.db.Exec(
		`UPDATE assets SET probe_status = 'memproses', readiness = 'not_ready',
		 readiness_reason = ?, updated_at = ? WHERE id = ?`,
		reason, s.now().Format(time.RFC3339), asset.ID); err != nil {
		log.Printf("aset %d: catat gagal probe transien: %v", asset.ID, err)
	}
}

// rejectAsset menghapus baris+file+thumbnail aset yang ditolak probe
// dan mencatat pemberitahuannya. Bila baris sudah hilang (dihapus
// user saat probe berjalan) tidak ada pemberitahuan: user sendiri
// yang menghapusnya.
func (s *Store) rejectAsset(asset Asset, message string) {
	res, err := s.db.Exec(`DELETE FROM assets WHERE id = ?`, asset.ID)
	if err != nil {
		// Dipakai playlist/stream di sela probe: jangan paksa hapus,
		// tapi jangan tinggalkan MEMPROSES tanpa alasan juga.
		log.Printf("aset %d: tolak probe gagal menghapus baris: %v", asset.ID, err)
		s.markProbeFailed(asset, "File ditolak hasil pemeriksaan, tapi masih dipakai "+
			"playlist/stream/jadwal sehingga belum bisa dihapus. Lepaskan pemakainya, "+
			"lalu tekan Periksa ulang atau hapus aset ini manual.")
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return
	}
	s.removeAssetFiles(asset)
	if _, err := s.db.Exec(
		`INSERT INTO asset_notices (name, message, created_at) VALUES (?, ?, ?)`,
		asset.Name, message, s.now().Format(time.RFC3339)); err != nil {
		log.Printf("aset %d: catat pemberitahuan: %v", asset.ID, err)
	}
	_, _ = s.db.Exec(
		`DELETE FROM asset_notices WHERE id NOT IN
		 (SELECT id FROM asset_notices ORDER BY id DESC LIMIT ?)`, noticeKeep)
}
