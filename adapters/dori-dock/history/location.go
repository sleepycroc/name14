package history

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// location identifies what a path leads to. Every decision about shared files compares locations and never paths:
// one file has many spellings, such as /tmp and /private/tmp, other letter case or /System/Volumes/Data. Something
// that is not there has only its path.
func location(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return path
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return fmt.Sprintf("%d:%d", stat.Dev, stat.Ino)
	}
	return path
}

// Inside reports whether the file at path really is in dir or below it, following links on both sides.
// It fails when it cannot tell, which must not be taken for being elsewhere. Nothing is in a dir that does not exist.
func Inside(dir, path string) (bool, error) {
	if _, err := os.Stat(dir); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false, err
	}
	want := location(dir)
	for {
		parent := filepath.Dir(real)
		if parent == real {
			return false, nil
		}
		if location(parent) == want {
			return true, nil
		}
		real = parent
	}
}
