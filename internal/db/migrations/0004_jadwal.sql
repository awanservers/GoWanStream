-- Task 8: jadwal + scheduler (desain §7, keputusan §12).
--
-- schedules.window_*: penanda persisten jendela run yang sedang atau
-- terakhir diproses scheduler. Ini yang membuat keputusan §12 tahan
-- restart server:
-- * window_start_at/window_end_at: awal terjadwal + akhir jendela
--   (snapshot saat run dimulai; edit durasi saat live tidak mengubah
--   akhir jendela yang sedang berjalan, berlaku run berikutnya).
-- * window_stream_id: stream pemilik jendela ini. Edit jadwal yang
--   mengganti stream saat live tidak mengubah stream yang sedang
--   jalan; scheduler menghentikan stream pemilik jendela, bukan
--   stream baru hasil edit.
-- * window_state: '' belum pernah, 'berjalan' jendela aktif,
--   'selesai' (durasi habis / isi habis alami / dinonaktifkan /
--   dihapus di tengah jendela), 'dilewati' (terlewat >10 menit,
--   stream sudah live manual, tujuan bentrok, start gagal),
--   'gagal' (failed di tengah jendela, tidak di-start ulang),
--   'dihentikan-manual' (stop manual / diambil alih manual menang,
--   scheduler tidak menghidupkan lagi sampai run berikutnya).
-- next_run_at tetap ada: awal jendela berikutnya yang belum diproses,
-- dihitung scheduler dan disimpan (NULL = tidak ada run berikutnya,
-- mis. jadwal sekali sudah lewat atau jadwal nonaktif).
--
-- runs dibangun ulang: schedule_id ON DELETE SET NULL (sebelumnya
-- RESTRICT, jadi jadwal yang pernah jalan tidak bisa dihapus sama
-- sekali padahal desain §7 mewajibkan hapus jadwal bisa, termasuk
-- saat live) + kolom warning: peringatan BELUM READY / playlist
-- tidak kompatibel saat scheduler memulai run tanpa konfirmasi
-- manual dicatat di riwayat run itu (keputusan §12.7 untuk jadwal).

ALTER TABLE schedules ADD COLUMN window_start_at TEXT;
ALTER TABLE schedules ADD COLUMN window_end_at TEXT;
ALTER TABLE schedules ADD COLUMN window_stream_id INTEGER
    REFERENCES streams (id) ON DELETE SET NULL;
-- window_run_id: run persis milik jendela ini (resume sesudah restart
-- server membuat run baru dan memperbarui kolom ini), supaya hasil
-- run jendela sebelumnya tidak tertukar dengan jendela sekarang.
ALTER TABLE schedules ADD COLUMN window_run_id INTEGER
    REFERENCES runs (id) ON DELETE SET NULL;
ALTER TABLE schedules ADD COLUMN window_state TEXT NOT NULL DEFAULT ''
    CHECK (window_state IN ('', 'berjalan', 'selesai', 'dilewati',
                            'gagal', 'dihentikan-manual'));

CREATE TABLE runs_new (
    id            INTEGER PRIMARY KEY,
    stream_id     INTEGER REFERENCES streams (id) ON DELETE SET NULL,
    stream_name   TEXT NOT NULL DEFAULT '',
    schedule_id   INTEGER REFERENCES schedules (id) ON DELETE SET NULL,
    owner         TEXT NOT NULL DEFAULT 'manual'
                  CHECK (owner IN ('manual', 'jadwal')),
    started_at    TEXT NOT NULL,
    finished_at   TEXT,
    result        TEXT CHECK (result IS NULL
                              OR result IN ('selesai', 'dihentikan', 'gagal',
                                            'dilewati')),
    error_message TEXT NOT NULL DEFAULT '',
    warning       TEXT NOT NULL DEFAULT '',
    created_at    TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

INSERT INTO runs_new (id, stream_id, stream_name, schedule_id, owner,
                      started_at, finished_at, result, error_message,
                      warning, created_at)
SELECT id, stream_id, stream_name, schedule_id, owner,
       started_at, finished_at, result, error_message,
       '', created_at
FROM runs;

DROP TABLE runs;
ALTER TABLE runs_new RENAME TO runs;
CREATE INDEX idx_runs_stream_started ON runs (stream_id, started_at);
CREATE INDEX idx_runs_started ON runs (started_at DESC, id DESC);
CREATE INDEX idx_runs_schedule ON runs (schedule_id, id DESC);
