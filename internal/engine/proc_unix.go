//go:build !windows

package engine

import (
	"os/exec"
	"syscall"
)

// setProcessGroup menaruh ffmpeg di process group sendiri supaya
// stop bisa memberi sinyal ke seluruh grupnya (ffmpeg + anak apa
// pun yang ia buat), bukan hanya proses induknya, dan supaya sinyal
// terminal ke server tidak ikut membunuh ffmpeg di tengah jalan.
func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// signalProcessGroup mengirim SIGTERM (kill=false) atau SIGKILL
// (kill=true) ke process group ffmpeg. Proses yang sudah mati
// sendiri diabaikan diam-diam: Wait yang menentukan kebenaran.
func signalProcessGroup(pid int, kill bool) {
	sig := syscall.SIGTERM
	if kill {
		sig = syscall.SIGKILL
	}
	if err := syscall.Kill(-pid, sig); err != nil {
		// Grup sudah hilang (proses mati di antara cek dan sinyal):
		// coba pid langsung sebagai pengaman terakhir.
		_ = syscall.Kill(pid, sig)
	}
}
