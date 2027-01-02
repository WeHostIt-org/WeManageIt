//go:build !linux && !windows

package hoststats

import "errors"

func statfs(string) (int64, int64, error) {
	return 0, 0, errors.New("filesystem statistics require Linux")
}
