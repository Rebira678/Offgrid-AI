//go:build unix

package telemetry

import "syscall"

// DiskSpace is the space a normal user can still write in dir, and the size of the file system.
func DiskSpace(dir string) (free, total uint64, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, 0, err
	}
	bs := uint64(st.Bsize)                                     //nolint:unconvert // field types differ by platform
	return uint64(st.Bavail) * bs, uint64(st.Blocks) * bs, nil //nolint:unconvert
}
