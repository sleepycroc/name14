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
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	home := os.Getenv("NAME14_HOME")
	if home == "" || os.Getenv("NAME14_DEV") != "1" || len(os.Args) != 2 {
		return fmt.Errorf("set NAME14_DEV=1 and NAME14_HOME; use pair (link on stdin), session or devices")
	}
	path := filepath.Join(home, "devclient.json")
	var c client
	cmd := os.Args[1]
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
	case "pair":
		raw, err := io.ReadAll(io.LimitReader(os.Stdin, 4096))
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
		fmt.Println("paired", d.ID)
	case "session":
		var nonce [16]byte
		rand.Read(nonce[:])
		p := auth.Request{ID: c.ID, Timestamp: time.Now().UTC().Format(time.RFC3339Nano), Nonce: base64.StdEncoding.EncodeToString(nonce[:])}
		p.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(c.Key, p.Message(c.FP)))
		if err := c.call(cmd, p, &c.Session); err != nil {
			return err
		}
		fmt.Println("session expires", c.Session.Expires)
	case "devices":
		var list json.RawMessage
		if err := c.call(cmd, nil, &list); err != nil {
			return err
		}
		fmt.Println(string(list))
		return nil
	default:
		return fmt.Errorf("unknown dev command")
	}
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

func (c client) call(route string, body, out any) (result error) {
	transport := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true, // The pairing fingerprint, not system roots, authenticates this self-signed leaf.
		VerifyConnection: func(cs tls.ConnectionState) error {
			sum := sha256.Sum256(cs.PeerCertificates[0].Raw)
			if hex.EncodeToString(sum[:]) != c.FP {
				return fmt.Errorf("pin mismatch")
			}
			return nil
		}}}
	defer transport.CloseIdleConnections()
	h := http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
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
	req, err := http.NewRequest(method, c.Base+route, input)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if route == "devices" {
		req.Header.Set("Authorization", "Bearer "+c.Session.Token)
	}
	resp, err := h.Do(req)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, resp.Body.Close()) }()
	if resp.StatusCode != 200 {
		var e struct{ Error string }
		if err = json.NewDecoder(resp.Body).Decode(&e); err != nil {
			return err
		}
		return fmt.Errorf("%s: %d %s", route, resp.StatusCode, e.Error)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}
