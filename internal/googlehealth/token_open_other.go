//go:build !windows

package googlehealth

import "os"

func openTokenFile(path string) (*os.File, error) {
	return os.Open(path)
}
