-- Task 7: riwayat (runs) tetap terbaca sesudah stream dihapus.
-- Sebelumnya runs.stream_id NOT NULL ON DELETE RESTRICT, jadi stream
-- yang pernah live tidak bisa dihapus sama sekali. Keputusan:
-- nama stream disnapshot ke runs.stream_name saat run dibuat, dan
-- stream_id menjadi ON DELETE SET NULL. Menghapus stream yang
-- berhenti boleh; baris riwayatnya tetap ada dengan nama snapshot
-- (halaman Riwayat menandai "(sudah dihapus)").
-- Tabel dibangun ulang karena SQLite tidak bisa mengubah FK/NOT NULL
-- di tempat. runs tidak dirujuk tabel lain, jadi DROP aman dengan
-- foreign_keys menyala.

CREATE TABLE runs_new (
    id            INTEGER PRIMARY KEY,
    stream_id     INTEGER REFERENCES streams (id) ON DELETE SET NULL,
    stream_name   TEXT NOT NULL DEFAULT '',
    schedule_id   INTEGER REFERENCES schedules (id) ON DELETE RESTRICT,
    owner         TEXT NOT NULL DEFAULT 'manual'
                  CHECK (owner IN ('manual', 'jadwal')),
    started_at    TEXT NOT NULL,
    finished_at   TEXT,
    result        TEXT CHECK (result IS NULL
                              OR result IN ('selesai', 'dihentikan', 'gagal',
                                            'dilewati')),
    error_message TEXT NOT NULL DEFAULT '',
    created_at    TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

INSERT INTO runs_new (id, stream_id, stream_name, schedule_id, owner,
                      started_at, finished_at, result, error_message,
                      created_at)
SELECT r.id, r.stream_id, COALESCE(s.name, ''), r.schedule_id, r.owner,
       r.started_at, r.finished_at, r.result, r.error_message,
       r.created_at
FROM runs r LEFT JOIN streams s ON s.id = r.stream_id;

DROP TABLE runs;
ALTER TABLE runs_new RENAME TO runs;
CREATE INDEX idx_runs_stream_started ON runs (stream_id, started_at);
CREATE INDEX idx_runs_started ON runs (started_at DESC, id DESC);
