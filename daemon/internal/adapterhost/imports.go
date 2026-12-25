package adapterhost

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sleepycroc/name14/daemon/internal/blobs"
)

type importParams struct {
	Path   string `json:"path"`
	CallID string `json:"callId"`
	threadRef
}

var errDenied = errors.New("file not authorized by thread history")

// The active request, not the adapter's path or a phone-supplied role,
// determines which history can grant access. Read it lazily once per get.
type importScope struct {
	ctx     context.Context
	space   string
	allowed func() (map[string]bool, error)
}

func (m Manifest) scope(ctx context.Context, p getParams) *importScope {
	return &importScope{ctx: ctx, space: p.Space, allowed: sync.OnceValues(func() (map[string]bool, error) {
		return m.reported(ctx, p)
	})}
}

func (m Manifest) env(name string) string {
	if value, ok := m.Env[name]; ok {
		return value
	}
	return os.Getenv(name)
}

func (c *connection) importAllowed(ctx context.Context, store *blobs.Store, p importParams) (blobs.Blob, error) {
	if !filepath.IsAbs(p.Path) || filepath.Clean(p.Path) != p.Path {
		return blobs.Blob{}, errDenied
	}
	var scope *importScope
	switch {
	case p.CallID != "" && p.Space == "" && p.Thread == "":
		c.mu.Lock()
		scope = c.pending[p.CallID].access
		c.mu.Unlock()
	case p.CallID == "" && p.Space != "" && p.Thread != "":
		// Watches do not have a parent RPC. Verify each independently.
		scope = c.manifest.scope(ctx, getParams{threadRef: p.threadRef})
	default:
		return blobs.Blob{}, errDenied
	}
	if scope == nil || scope.ctx.Err() != nil || !filepath.IsLocal(scope.space) || filepath.Base(scope.space) != scope.space || scope.space == "." {
		return blobs.Blob{}, errDenied
	}
	home := c.manifest.env("DORI_DOCK_HOME")
	if home == "" {
		home = filepath.Join(c.manifest.env("HOME"), ".dori-dock")
	}
	root := filepath.Join(home, scope.space, "attachments")
	if rel, err := filepath.Rel(root, p.Path); err == nil && filepath.IsLocal(rel) {
		return importAttachment(store, root, rel)
	}
	allowed, err := scope.allowed()
	if err != nil || !allowed[p.Path] || scope.ctx.Err() != nil || ctx.Err() != nil {
		return blobs.Blob{}, errDenied
	}
	return store.ImportPath(p.Path)
}

func importAttachment(store *blobs.Store, dir, rel string) (blobs.Blob, error) {
	// Reject redirects at the profile and attachments directories. Within
	// the directory, open through the root handle rather than re-opening by path.
	for _, path := range []string{filepath.Dir(dir), dir} {
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() {
			return blobs.Blob{}, errDenied
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return blobs.Blob{}, err
	}
	defer root.Close()
	if info, err := root.Stat(rel); err != nil || !info.Mode().IsRegular() {
		return blobs.Blob{}, errDenied
	}
	file, err := root.Open(rel)
	if err != nil {
		return blobs.Blob{}, err
	}
	defer file.Close()
	return store.Put(file, filepath.Base(rel), mime.TypeByExtension(filepath.Ext(rel)))
}

// Obtain the allow-set directly from the local CLI. A stdio peer declaring
// "role=dori" is not evidence that the local program reported a path.
func (m Manifest) reported(ctx context.Context, p getParams) (map[string]bool, error) {
	if m.ID != "dori-dock" {
		return nil, errDenied
	}
	bin := m.env("DORI_DOCK_BIN")
	if bin == "" {
		bin = "/Applications/dori-dock.app/Contents/Resources/bin/dori-dock"
		if _, err := os.Stat(bin); errors.Is(err, os.ErrNotExist) {
			bin = "dori-dock"
		}
	}
	args := []string{"api", "messages", "--dori", p.Space, "--thread", p.Thread}
	if p.Limit != nil {
		args = append(args, "--limit", strconv.Itoa(*p.Limit))
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.WaitDelay = 2 * time.Second
	cmd.Env = os.Environ()
	for k, v := range m.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	data, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var history struct {
		API      int
		Thread   struct{ ID string }
		Messages []struct {
			Role     string
			Segments []struct {
				Type, Path string
				Exists     bool
			}
			Evidence []string
		}
	}
	if json.Unmarshal(data, &history) != nil || history.API != 1 || history.Thread.ID != strings.TrimPrefix(p.Thread, "dock:") {
		return nil, errDenied
	}
	allowed := map[string]bool{}
	for _, msg := range history.Messages {
		if msg.Role != "dori" && msg.Role != "lane" {
			continue
		}
		for _, s := range msg.Segments {
			if s.Type == "file" && s.Exists {
				allowed[s.Path] = true
			}
		}
		for _, item := range msg.Evidence {
			if filepath.IsAbs(item) {
				allowed[item] = true
			} else if u, err := url.Parse(item); err == nil && u.Scheme == "file" && (u.Host == "" || u.Host == "localhost") {
				allowed[u.Path] = true
			}
		}
	}
	return allowed, nil
}
