//go:build !unix

package telemetry

import "errors"

// DiskSpace is not available on this platform; the disk gauges and alerts are then absent, not zero.
func DiskSpace(dir string) (free, total uint64, err error) {
	return 0, 0, errors.New("telemetry: no disk space probe on this platform")
}
