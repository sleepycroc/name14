// Package attachments reads the exact-path index maintained by dori-dock.
package attachments

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Directory follows dori-dock's DORI_DOCK_HOME and ~/ expansion rules.
func Directory(home, user, profile string) string {
	if !filepath.IsLocal(profile) || profile == "." || filepath.Base(profile) != profile {
		return ""
	}
	switch {
	case home == "":
		home = filepath.Join(user, ".dori-dock")
	case home == "~" || strings.HasPrefix(home, "~/"):
		home = filepath.Join(user, strings.TrimPrefix(home, "~"))
	}
	dir, err := filepath.Abs(filepath.Join(home, profile, "attachments"))
	if err != nil {
		return ""
	}
	return dir
}

// Indexed returns a lazy snapshot for one history read. Never reuse it across
// calls: copies can be added and the entire directory can move.
func Indexed(dir string) func(string) bool {
	load := sync.OnceValue(func() map[string]bool {
		for _, path := range []string{filepath.Dir(dir), dir} {
			if info, err := os.Lstat(path); err != nil || !info.IsDir() {
				return nil
			}
		}
		index := filepath.Join(dir, ".index.jsonl")
		info, err := os.Lstat(index)
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		file, err := os.Open(index)
		if err != nil {
			return nil
		}
		defer file.Close()
		current, err := file.Stat()
		if err != nil || !os.SameFile(info, current) {
			return nil
		}
		paths := make(map[string]bool)
		lines := bufio.NewScanner(file)
		for lines.Scan() {
			var row struct {
				Path string `json:"path"`
			}
			if json.Unmarshal(lines.Bytes(), &row) != nil || row.Path == "" {
				return nil
			}
			if within(dir, row.Path) {
				paths[row.Path] = true
			}
		}
		if lines.Err() != nil {
			return nil
		}
		return paths
	})
	return func(path string) bool {
		return within(dir, path) && load()[path]
	}
}

// Check the original spelling before resolving anything: an index entry
// cannot grant access by normalizing away parent components.
func within(dir, path string) bool {
	return filepath.IsAbs(dir) && strings.HasPrefix(path, dir+string(filepath.Separator)) &&
		filepath.Clean(path) == path && path != filepath.Join(dir, ".index.jsonl")
}

// Confined validates existing copies. The host still opens through os.Root
// so the check here is not relied on for confinement during the actual read.
func Confined(dir, path string) bool {
	if !within(dir, path) {
		return false
	}
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return false
	}
	real, err := filepath.EvalSymlinks(path)
	return err == nil && within(root, real)
}

// SegmentPolicy consumes file segments oldest first, scoped to one thread
// snapshot. The CLI recognizes a path even in a quotation. Repeating an
// owner-only mention in a reply does not make it a new local share.
func SegmentPolicy(dir string) func(role, path string) bool {
	indexed := Indexed(dir)
	ownerOnly := make(map[string]bool)
	return func(role, path string) bool {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return false
		}
		if indexed(path) {
			return true
		}
		switch role {
		case "owner":
			ownerOnly[path] = true
		case "dori", "lane":
			return !ownerOnly[path]
		}
		return false
	}
}
