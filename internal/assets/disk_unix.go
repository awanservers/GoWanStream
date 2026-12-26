//go:build !windows

package assets

import "golang.org/x/sys/unix"

// diskFree sisa byte yang bisa dipakai user biasa di filesystem path.
func diskFree(path string) (uint64, error) {
	_, free, err := diskUsage(path)
	return free, err
}

// diskUsage total + sisa byte filesystem path (tampilan Beranda).
func diskUsage(path string) (total, free uint64, err error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, 0, err
	}
	return st.Blocks * uint64(st.Bsize), st.Bavail * uint64(st.Bsize), nil
}
