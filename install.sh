#!/bin/sh
# Installer GoWanStream (Docker). Idempotent: aman dijalankan ulang
# untuk update — folder data dan .env (secret, PORT, BIND) yang sudah
# ada tidak diubah, hanya compose.yml diunduh ulang lalu image
# di-pull + up. Karena itu atur port/bind di .env, bukan compose.yml.
#
#   curl -fsSL https://raw.githubusercontent.com/awanservers/GoWanStream/main/install.sh | sh
#
# Folder pasang default ~/gowanstream, bisa diganti:
#   GOWANSTREAM_DIR=/opt/gowanstream sh install.sh
set -eu

APP_DIR="${GOWANSTREAM_DIR:-$HOME/gowanstream}"
COMPOSE_URL="https://raw.githubusercontent.com/awanservers/GoWanStream/main/compose.yml"
DOCKER_INSTALL_URL="https://get.docker.com"

say() { printf '%s\n' "$*"; }
die() { printf 'Error: %s\n' "$*" >&2; exit 1; }

# unduh URL ke file tujuan (curl bila ada, wget bila tidak).
unduh() {
    if command -v curl >/dev/null 2>&1; then
        curl -fsSL "$1" -o "$2"
    elif command -v wget >/dev/null 2>&1; then
        wget -qO "$2" "$1"
    else
        die "butuh curl atau wget untuk mengunduh. Pasang salah satunya dulu (mis. sudo apt install curl)."
    fi
}

[ "$(uname -s)" = "Linux" ] || die "installer ini untuk Linux. Di Windows/macOS pasang Docker Desktop lalu pakai compose.yml manual (lihat README)."

# sudo hanya bila bukan root dan memang tersedia.
SUDO=""
if [ "$(id -u)" != "0" ]; then
    if command -v sudo >/dev/null 2>&1; then
        SUDO="sudo"
    fi
fi

# --- Docker -------------------------------------------------------------
if ! command -v docker >/dev/null 2>&1; then
    say "Docker belum ada, memasang dari get.docker.com ..."
    [ -n "$SUDO" ] || [ "$(id -u)" = "0" ] || die "butuh root/sudo untuk memasang Docker. Jalankan sebagai root atau pasang Docker manual: https://docs.docker.com/engine/install/"
    tmp_installer="$(mktemp)"
    # shellcheck disable=SC2064
    trap "rm -f '$tmp_installer'" EXIT INT TERM
    unduh "$DOCKER_INSTALL_URL" "$tmp_installer"
    # $SUDO sengaja tanpa kutip: kosong = jalan langsung sebagai root.
    # shellcheck disable=SC2086
    $SUDO sh "$tmp_installer"
    rm -f "$tmp_installer"
    trap - EXIT INT TERM
    command -v docker >/dev/null 2>&1 || die "Docker selesai dipasang tapi perintah docker tidak ketemu di PATH. Buka terminal baru lalu jalankan installer ini lagi."
fi

# Docker bisa diakses langsung, atau perlu sudo (user belum masuk grup
# docker)? Putuskan sekali, pakai konsisten sesudahnya.
USE_SUDO_DOCKER=""
if docker info >/dev/null 2>&1; then
    :
elif [ -n "$SUDO" ] && sudo docker info >/dev/null 2>&1; then
    USE_SUDO_DOCKER="1"
    say "Catatan: docker perlu sudo untuk user ini. Agar tanpa sudo: sudo usermod -aG docker $USER lalu login ulang."
else
    die "Docker ada tapi daemon tidak bisa diakses. Coba: sudo systemctl start docker, lalu jalankan installer ini lagi."
fi

docker_cmd() {
    if [ -n "$USE_SUDO_DOCKER" ]; then
        sudo docker "$@"
    else
        docker "$@"
    fi
}

docker_cmd compose version >/dev/null 2>&1 || die "plugin Docker Compose tidak ada. Pasang docker-compose-plugin (get.docker.com memasangnya sekalian), lalu jalankan installer ini lagi."

# --- Folder, .env, compose ----------------------------------------------
mkdir -p "$APP_DIR/data" 2>/dev/null || die "tidak bisa membuat folder $APP_DIR. Pilih folder milik user ini, mis. GOWANSTREAM_DIR=$HOME/gowanstream, atau buat dulu: sudo mkdir -p $APP_DIR && sudo chown $(id -un) $APP_DIR — lalu jalankan installer ini lagi."
cd "$APP_DIR" || die "tidak bisa masuk folder $APP_DIR. Periksa izin folder itu, lalu jalankan installer ini lagi."

if [ -f .env ]; then
    say ".env sudah ada, dipertahankan (secret tidak diubah)."
else
    say "Membuat .env dengan secret acak ..."
    secret="$(head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n')"
    [ "${#secret}" -eq 64 ] || die "gagal membuat secret acak dari /dev/urandom."
    umask 077
    {
        printf '# GoWanStream — jangan ganti GOWAN_SECRET sesudah jalan pertama:\n'
        printf '# stream key tersimpan terenkripsi dengan kunci ini.\n'
        printf '# Backup file ini bersama folder data/.\n'
        printf 'GOWAN_SECRET=%s\n' "$secret"
        printf 'TZ=Asia/Jakarta\n'
        printf '# BIND=0.0.0.0 membuka panel ke LAN — selesaikan setup admin dulu.\n'
        printf 'BIND=127.0.0.1\n'
        printf '# PORT = port host panel. Ganti di sini (bukan compose.yml) bila\n'
        printf '# 8080 bentrok; update installer mempertahankan file ini.\n'
        printf 'PORT=8080\n'
    } > .env
    chmod 600 .env
fi

say "Mengunduh compose.yml ..."
# Unduh ke file sementara lalu pindah: unduhan gagal tidak merusak
# compose.yml lama yang masih jalan, dan file sementara dibersihkan
# trap bila unduhan/pindah gagal di tengah.
trap 'rm -f compose.yml.tmp' EXIT INT TERM
unduh "$COMPOSE_URL" compose.yml.tmp || die "gagal mengunduh compose.yml dari $COMPOSE_URL — cek koneksi internet."
mv compose.yml.tmp compose.yml
trap - EXIT INT TERM

# --- Jalan ----------------------------------------------------------------
say "Menarik image dan menjalankan GoWanStream ..."
docker_cmd compose pull
docker_cmd compose up -d

# Port panel dari .env (PORT custom selamat dari update); nilai
# bukan angka = compose sendiri yang akan menolak, tampilkan default.
panel_port="$(sed -n 's/^PORT=//p' .env 2>/dev/null | tail -n 1 | tr -d " \r\"'")"
case "$panel_port" in
    ''|*[!0-9]*) panel_port=8080 ;;
esac

say ""
say "GoWanStream jalan. Buka panel: http://127.0.0.1:$panel_port"
say "Kunjungan pertama membuat akun admin di /setup — selesaikan itu"
say "sebelum membuka akses ke LAN (BIND=0.0.0.0 di .env)."
say ""
docker_hint="docker"
[ -n "$USE_SUDO_DOCKER" ] && docker_hint="sudo docker"
say "Folder pasang : $APP_DIR"
say "Data          : $APP_DIR/data (backup folder ini + .env)"
say "Lihat log     : cd $APP_DIR && $docker_hint compose logs -f"
say "Update        : jalankan installer ini lagi (data & .env aman)"
say "Berhenti      : cd $APP_DIR && $docker_hint compose down"
