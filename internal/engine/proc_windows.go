//go:build windows

package engine

import (
	"os"
	"os/exec"
)

// Windows tidak punya process group POSIX; ffmpeg dihentikan lewat
// "q" ke stdin lebih dulu (jalur utama di semua platform), dan
// sinyal paksa jatuh ke TerminateProcess proses itu sendiri.
func setProcessGroup(cmd *exec.Cmd) {}

func signalProcessGroup(pid int, kill bool) {
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
}
