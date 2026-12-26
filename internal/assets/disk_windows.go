//go:build windows

package assets

import (
	"syscall"
	"unsafe"
)

var getDiskFreeSpaceExW = syscall.NewLazyDLL("kernel32.dll").NewProc("GetDiskFreeSpaceExW")

// diskFree sisa byte yang bisa dipakai user di filesystem path.
func diskFree(path string) (uint64, error) {
	_, free, err := diskUsage(path)
	return free, err
}

// diskUsage total + sisa byte filesystem path (tampilan Beranda).
func diskUsage(path string) (uint64, uint64, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, 0, err
	}
	var freeAvailable, total, totalFree uint64
	r, _, callErr := getDiskFreeSpaceExW.Call(
		uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&freeAvailable)),
		uintptr(unsafe.Pointer(&total)),
		uintptr(unsafe.Pointer(&totalFree)),
	)
	if r == 0 {
		return 0, 0, callErr
	}
	return total, freeAvailable, nil
}
