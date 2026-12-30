// Package atomicfile replaces a file in one step, so a crash halfway leaves
// the old file as it was and never half of the new one.
package atomicfile

import (
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// Rename is a variable so tests can fake a crash between write and rename.
var Rename = os.Rename

// Write replaces path with data: a temp file in the same folder, then a
// rename. The folder must exist. On Windows perm only sets the read-only flag.
func Write(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // nothing left to remove once it was renamed
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), perm); err != nil {
		return err
	}
	return renameRetry(tmp.Name(), path)
}

// renameRetry replaces the file. On Windows a rename over a file that another
// program (often antivirus) has open for a moment fails with "Access is
// denied", so it tries a few times before giving up. Elsewhere the first try
// either works or fails for good.
func renameRetry(from, to string) error {
	var err error
	for i := 0; i < 5; i++ {
		if err = Rename(from, to); err == nil || runtime.GOOS != "windows" {
			break
		}
		time.Sleep(time.Duration(i+1) * 20 * time.Millisecond)
	}
	return err
}
