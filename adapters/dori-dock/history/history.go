// Package history holds what the adapter and the daemon must agree on when they read a thread of dori-dock:
// which reported files may be shared, and how message IDs look outside the Mac.
package history

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"slices"
	"strings"
)

const publicPrefix = "opaque-"

// PublicID returns the ID under which a phone sees a message.
//
// A lane claim ID embeds the original evidence, even after it moves.
// Never base identity on a basename or on whether a file still exists.
func PublicID(id string) string {
	if !strings.Contains(id, "/") {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return publicPrefix + hex.EncodeToString(sum[:16])
}

// IsReplaced reports whether id can be one that PublicID made up, so that it is unknown to dori-dock.
func IsReplaced(id string) bool { return strings.HasPrefix(id, publicPrefix) }

// OriginalID returns the one of ids that a phone sees as public, or "" when there is none.
func OriginalID(public string, ids []string) string {
	if i := slices.IndexFunc(ids, func(id string) bool { return PublicID(id) == public }); i >= 0 {
		return ids[i]
	}
	return ""
}

// Within reports whether path is spelled as a path inside dir.
// Check the original spelling before resolving anything: a path
// cannot gain access by normalizing away parent components.
func Within(dir, path string) bool {
	return filepath.IsAbs(dir) && strings.HasPrefix(path, dir+string(filepath.Separator)) && filepath.Clean(path) == path
}

// RelativeFile returns the file that dori-dock resolved a relative evidence entry to, or "" when the entry is not
// relative or the file is not inside the profile's working directory. A lane that names a full path chose that
// very file; a relative one is only meant for the project.
func RelativeFile(evidence, file, workingDirectory string) string {
	if filepath.IsAbs(evidence) || strings.HasPrefix(evidence, "file:") || !Within(workingDirectory, file) {
		return ""
	}
	return file
}

// SegmentPolicy consumes file segments oldest first, scoped to one thread
// snapshot. The CLI recognizes a path even in a quotation. Repeating an
// owner-only mention in a reply does not make it a new local share.
// managed is dori-dock's own statement that the file is its copy of an attachment.
func SegmentPolicy() func(role, path string, managed bool) bool {
	ownerOnly := make(map[string]bool)
	return func(role, path string, managed bool) bool {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return false
		}
		if managed {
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
