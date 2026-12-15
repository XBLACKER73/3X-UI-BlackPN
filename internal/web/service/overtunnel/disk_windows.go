//go:build windows

package overtunnel

import "errors"

func statDiskUsage(string) (total, used uint64, err error) {
	return 0, 0, errors.New("disk usage is only available on Linux hosts")
}
