#!/bin/sh
# Entrypoint GoWanStream: pastikan folder data bisa ditulis user
# aplikasi (gowan, uid 10001), lalu drop privilege dan exec aplikasi.
#
# Kenapa mulai root: volume Docker baru dan bind mount ./data yang
# dibuat Docker milik root, jadi USER non-root murni akan gagal menulis
# database pada jalan pertama. Di sini root hanya dipakai untuk chown,
# proses aplikasi selalu jalan sebagai gowan lewat su-exec (exec, jadi
# sinyal SIGTERM sampai langsung ke aplikasi).
#
# Perintah selain binary aplikasi (mis. chown/sh untuk perbaikan
# manual) di-exec apa adanya sebagai user pemanggil — root tetap
# root, tidak di-drop ke gowan — dan folder data tidak disentuh:
#   docker compose run --rm --user root gowanstream \
#     chown -R 10001:10001 /data
set -eu

DATA_DIR="${GOWAN_DATA:-/data}"

# Tanpa argumen (CMD ter-override kosong) = jalankan aplikasi.
if [ "$#" -eq 0 ]; then
    set -- /usr/local/bin/gowanstream
fi

case "$1" in
    gowanstream|/usr/local/bin/gowanstream)
        ;;
    -*)
        # Flag aplikasi (mis. -version): lengkapi dengan binary-nya.
        set -- /usr/local/bin/gowanstream "$@"
        ;;
    *)
        exec "$@"
        ;;
esac

if [ "$(id -u)" = "0" ]; then
    mkdir -p "$DATA_DIR"
    # chown rekursif hanya bila pemilik folder bukan gowan (jalan
    # pertama / data pindahan). Boot berikutnya pemilik sudah gowan,
    # jadi tidak menyapu ribuan file aset tiap restart. Bila isi lama
    # sebagian milik root (pernah jalan root), perbaiki sekali manual
    # dengan perintah chown di komentar atas (jalan sebagai root,
    # tidak lewat su-exec).
    owner="$(stat -c '%u' "$DATA_DIR")"
    if [ "$owner" != "10001" ]; then
        chown -R 10001:10001 "$DATA_DIR"
    fi
    exec su-exec gowan:gowan "$@"
fi

# Dijalankan dengan --user non-root: tidak bisa chown, folder data
# tanggung jawab pemanggil. Aplikasi gagal boot dengan pesan jelas
# bila tidak bisa menulis.
exec "$@"
