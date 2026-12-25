package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

// transferTimeout bounds one blob upload or download, which can be far slower than a call.
const transferTimeout = 10 * time.Minute

func (c client) putBlob(path string) (sha string, result error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { result = errors.Join(result, file.Close()) }()
	kind := mime.TypeByExtension(filepath.Ext(path))
	if kind == "" {
		kind = "application/octet-stream"
	}
	header := http.Header{"Content-Type": {kind}, "X-Name14-Filename": {url.PathEscape(filepath.Base(path))}}
	resp, err := c.do("PUT", "blobs", io.NopCloser(file), header, transferTimeout) // The transport must not close file.
	if err != nil {
		return "", err
	}
	defer func() { result = errors.Join(result, resp.Body.Close()) }()
	var blob struct{ SHA256 string }
	err = json.NewDecoder(resp.Body).Decode(&blob)
	return blob.SHA256, err
}

// getBlob writes --out only after the downloaded bytes match the requested hash.
func (c client) getBlob(o options, stdout io.Writer) (result error) {
	resp, err := c.do("GET", "blobs/"+url.PathEscape(o.sha), nil, http.Header{}, transferTimeout)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, resp.Body.Close()) }()
	file, err := os.CreateTemp(filepath.Dir(o.out), ".blob-*")
	if err != nil {
		return err
	}
	saved := false
	defer func() {
		if !saved {
			result = errors.Join(result, os.Remove(file.Name()))
		}
	}()
	sum := sha256.New()
	size, err := io.Copy(io.MultiWriter(file, sum), resp.Body)
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	if got := hex.EncodeToString(sum.Sum(nil)); got != o.sha {
		return fmt.Errorf("blobs/%s: sha256 mismatch: received %s", o.sha, got)
	}
	if err = os.Rename(file.Name(), o.out); err != nil {
		return err
	}
	saved = true
	line, err := json.Marshal(map[string]any{"sha256": o.sha, "size": size, "path": o.out})
	if err != nil {
		return err
	}
	return printJSON(stdout, line)
}
