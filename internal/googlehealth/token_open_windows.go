package googlehealth

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

func openTokenFile(path string) (*os.File, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if len(absolute) >= 248 {
		switch {
		case strings.HasPrefix(absolute, `\\?\`), strings.HasPrefix(absolute, `\\.\`), strings.HasPrefix(absolute, `\??\`):
		case strings.HasPrefix(absolute, `\\`):
			absolute = `\\?\UNC\` + absolute[2:]
		default:
			absolute = `\\?\` + absolute
		}
	}
	name, err := syscall.UTF16PtrFromString(absolute)
	if err != nil {
		return nil, err
	}
	// A reader can finish reading its snapshot while another process replaces it.
	handle, err := syscall.CreateFile(name, syscall.GENERIC_READ,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(handle), path), nil
}
