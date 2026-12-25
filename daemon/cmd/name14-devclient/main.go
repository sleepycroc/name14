// Command name14-devclient exercises the pinned phone protocol in an isolated NAME14_HOME.
package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sleepycroc/name14/daemon/internal/auth"
	"github.com/sleepycroc/name14/daemon/internal/pairing"
	"github.com/sleepycroc/name14/daemon/internal/registry"
)

type client struct {
	Base, FP string
	ID       registry.DeviceID
	Key      ed25519.PrivateKey
	Session  auth.Session
}

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

const usage = "set NAME14_DEV=1 and NAME14_HOME; use pair (link on stdin), session, devices, " +
	"threads-list, threads-get, send, blob-get or events"

func run(args []string, stdin io.Reader, stdout io.Writer) error {
	home := os.Getenv("NAME14_HOME")
	if home == "" || os.Getenv("NAME14_DEV") != "1" || len(args) == 0 {
		return errors.New(usage)
	}
	path := filepath.Join(home, "devclient.json")
	var c client
	cmd := args[0]
	if cmd != "pair" {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err = json.Unmarshal(data, &c); err != nil {
			return err
		}
	}
	switch cmd {
	case "threads-list", "threads-get", "send", "blob-get", "events":
		return c.command(cmd, args[1:], stdout)
	}
	if len(args) != 1 {
		return errors.New(usage)
	}
	switch cmd {
	case "pair":
		raw, err := io.ReadAll(io.LimitReader(stdin, 4096))
		if err != nil {
			return err
		}
		u, err := url.Parse(strings.TrimSpace(string(raw)))
		if err != nil || u.Scheme != "name14" || u.Host != "pair" {
			return fmt.Errorf("invalid pairing link")
		}
		q := u.Query()
		c.Base = "https://" + strings.Split(q.Get("h"), ",")[0] + ":" + q.Get("p") + "/v1/"
		c.FP = q.Get("fp")
		pub, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		c.Key = key
		req := pairing.Request{Code: q.Get("c"), PublicKey: base64.StdEncoding.EncodeToString(pub), Platform: "other", Name: "QA phone"}
		req.Retention.Kind = "idle"
		req.Retention.Days = json.RawMessage("30")
		var d pairing.Response
		if err = c.call(cmd, req, &d); err != nil {
			return err
		}
		c.ID = d.ID
		fmt.Fprintln(stdout, "paired", d.ID)
	case "session":
		var nonce [16]byte
		rand.Read(nonce[:])
		p := auth.Request{ID: c.ID, Timestamp: time.Now().UTC().Format(time.RFC3339Nano), Nonce: base64.StdEncoding.EncodeToString(nonce[:])}
		p.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(c.Key, p.Message(c.FP)))
		if err := c.call(cmd, p, &c.Session); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "session expires", c.Session.Expires)
	case "devices":
		var list json.RawMessage
		if err := c.call(cmd, nil, &list); err != nil {
			return err
		}
		return printJSON(stdout, list)
	default:
		return errors.New(usage)
	}
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

func (c client) transport() *http.Transport {
	return &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true, // The pairing fingerprint, not system roots, authenticates this self-signed leaf.
		VerifyConnection: func(cs tls.ConnectionState) error {
			sum := sha256.Sum256(cs.PeerCertificates[0].Raw)
			if hex.EncodeToString(sum[:]) != c.FP {
				return fmt.Errorf("pin mismatch")
			}
			return nil
		}}}
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// do sends one request over the pinned connection. The caller closes the body of the 200 response.
func (c client) do(method, route string, body io.Reader, header http.Header, timeout time.Duration) (*http.Response, error) {
	req, err := http.NewRequest(method, c.Base+route, body)
	if err != nil {
		return nil, err
	}
	req.Header = header
	if c.Session.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Session.Token)
	}
	h := http.Client{Transport: c.transport(), Timeout: timeout, CheckRedirect: noRedirect}
	resp, err := h.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, errors.Join(apiError(route, resp), resp.Body.Close())
	}
	return resp, nil
}

func apiError(route string, resp *http.Response) error {
	var e struct{ Error string }
	if err := json.NewDecoder(resp.Body).Decode(&e); err != nil {
		return fmt.Errorf("%s: %d without an error body: %w", route, resp.StatusCode, err)
	}
	return fmt.Errorf("%s: %d %s", route, resp.StatusCode, e.Error)
}

// call sends body as JSON (GET when it is nil) and decodes the JSON answer into out.
func (c client) call(route string, body, out any) (result error) {
	method := "GET"
	var input io.Reader
	if body != nil {
		method = "POST"
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		input = bytes.NewReader(b)
	}
	resp, err := c.do(method, route, input, http.Header{"Content-Type": {"application/json"}}, 30*time.Second)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, resp.Body.Close()) }()
	return json.NewDecoder(resp.Body).Decode(out)
}
