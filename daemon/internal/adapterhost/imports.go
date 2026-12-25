package adapterhost

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"mime"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sleepycroc/name14/adapters/dori-dock/history"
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
	ctx    context.Context
	grants func() (grants, error)
}

// grants are the files that one page of a thread shares.
type grants struct {
	dir   string // where dori-dock keeps its copies of attachments
	files map[string]bool
}

func (m Manifest) scope(ctx context.Context, p getParams) *importScope {
	return &importScope{ctx: ctx, grants: sync.OnceValues(func() (grants, error) {
		reported, err := m.reported(ctx, p)
		if err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "adapter.history", "app", m.ID, "error", err)
		}
		return reported, err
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
	if scope == nil || scope.ctx.Err() != nil {
		return blobs.Blob{}, errDenied
	}
	shared, err := scope.grants()
	if err != nil || !shared.files[p.Path] || scope.ctx.Err() != nil || ctx.Err() != nil {
		return blobs.Blob{}, errDenied
	}
	if within(shared.dir, p.Path) {
		if !confined(shared.dir, p.Path) {
			return blobs.Blob{}, errDenied
		}
		return importAttachment(store, shared.dir, strings.TrimPrefix(p.Path, shared.dir+string(filepath.Separator)))
	}
	return store.ImportPath(p.Path)
}

// Check the original spelling before resolving anything: a path
// cannot gain access by normalizing away parent components.
func within(dir, path string) bool {
	return filepath.IsAbs(dir) && strings.HasPrefix(path, dir+string(filepath.Separator)) && filepath.Clean(path) == path
}

// confined validates existing copies. importAttachment still opens through os.Root
// so the check here is not relied on for confinement during the actual read.
func confined(dir, path string) bool {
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
	return store.Put(file, blobs.CleanName(filepath.Base(rel)), mime.TypeByExtension(filepath.Ext(rel)))
}

type reportedHistory struct {
	API      int
	Thread   struct{ ID string }
	Messages []struct {
		ID, Role string
		Segments []struct {
			Type, Path      string
			Exists, Managed bool
		}
		Evidence      []string
		EvidenceFiles []struct {
			Path    string
			Managed bool
		}
	}
	HasMore              bool
	AttachmentsDirectory string
}

func (h reportedHistory) ids() []string {
	ids := make([]string, len(h.Messages))
	for i, msg := range h.Messages {
		ids[i] = msg.ID
	}
	return ids
}

func (m Manifest) history(ctx context.Context, p getParams) (reportedHistory, error) {
	var read reportedHistory
	if m.ID != "dori-dock" {
		return read, errDenied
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
	if p.Before != nil {
		args = append(args, "--before", *p.Before)
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.WaitDelay = 2 * time.Second
	cmd.Env = os.Environ()
	for k, v := range m.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	data, err := cmd.Output()
	if err != nil {
		return read, err
	}
	if json.Unmarshal(data, &read) != nil || read.API != 1 || read.Thread.ID != strings.TrimPrefix(p.Thread, "dock:") {
		return read, errDenied
	}
	if !filepath.IsAbs(read.AttachmentsDirectory) {
		return read, errors.New("dori-dock is too old: it does not report its attachments directory")
	}
	return read, nil
}

// Obtain the allow-set directly from the local CLI. A stdio peer declaring
// "role=dori" is not evidence that the local program reported a path.
func (m Manifest) reported(ctx context.Context, p getParams) (grants, error) {
	whole := sync.OnceValues(func() (reportedHistory, error) {
		all := math.MaxInt
		return m.history(ctx, getParams{threadRef: p.threadRef, Limit: &all})
	})
	if p.Before != nil && history.IsReplaced(*p.Before) {
		thread, err := whole()
		if err != nil {
			return grants{}, err
		}
		id := history.OriginalID(*p.Before, thread.ids())
		if id == "" {
			return grants{}, errDenied
		}
		p.Before = &id
	}
	page, err := m.history(ctx, p)
	if err != nil {
		return grants{}, err
	}
	// An owner mention may precede the requested page. Other messages
	// supply context only; they cannot grant access to an off-page file.
	visible := map[string]bool{}
	for _, id := range page.ids() {
		visible[id] = true
	}
	thread := page
	if page.HasMore {
		if thread, err = whole(); err != nil {
			return grants{}, err
		}
	}
	shared := grants{page.AttachmentsDirectory, map[string]bool{}}
	// Nothing in dori-dock's own directory is shared except the copies it vouches for.
	grant := func(path string, managed bool) {
		if managed || !within(shared.dir, path) {
			shared.files[path] = true
		}
	}
	share := history.SegmentPolicy()
	for _, msg := range thread.Messages {
		for _, s := range msg.Segments {
			if s.Type == "file" && share(msg.Role, s.Path, s.Managed) && s.Exists && visible[msg.ID] {
				grant(s.Path, s.Managed)
			}
		}
		if !visible[msg.ID] || (msg.Role != "dori" && msg.Role != "lane") {
			continue
		}
		managed := map[string]bool{}
		for _, file := range msg.EvidenceFiles {
			managed[file.Path] = file.Managed
		}
		for _, item := range msg.Evidence {
			if filepath.IsAbs(item) {
				grant(item, managed[item])
			} else if u, err := url.Parse(item); err == nil && u.Scheme == "file" && (u.Host == "" || u.Host == "localhost") {
				grant(u.Path, managed[u.Path])
			}
		}
	}
	return shared, nil
}
