package daemon_test

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updateFixtures = flag.Bool("update-fixtures", false, "regenerate proto/fixtures/session-signature.json")

type signatureVector struct {
	SeedHex         string `json:"seedHex"`
	PublicKey       []byte `json:"publicKey"`
	DeviceID        string `json:"deviceId"`
	Timestamp       string `json:"timestamp"`
	Nonce           string `json:"nonce"`
	CertFingerprint string `json:"certFingerprint"`
	MessageHex      string `json:"messageHex"`
	Signature       []byte `json:"signature"`
}

func (v signatureVector) message() []byte {
	return []byte(strings.Join([]string{"name14-session-v1", v.DeviceID, v.Timestamp, v.Nonce, v.CertFingerprint}, "\n"))
}

func (v signatureVector) privateKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	seed, err := hex.DecodeString(v.SeedHex)
	if err != nil || len(seed) != ed25519.SeedSize {
		t.Fatalf("seedHex %q is not a %d-byte hex seed: %v", v.SeedHex, ed25519.SeedSize, err)
	}
	return ed25519.NewKeyFromSeed(seed)
}

func TestSessionSignatureFixtureVerifies(t *testing.T) {
	path := filepath.Join(fixtureDir, "session-signature.json")
	if *updateFixtures {
		writeSignatureVector(t, path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var vector signatureVector
	if err := json.Unmarshal(raw, &vector); err != nil {
		t.Fatal(err)
	}

	if want := hex.EncodeToString(vector.message()); vector.MessageHex != want {
		t.Errorf("messageHex = %s, want %s", vector.MessageHex, want)
	}
	publicKey := vector.privateKey(t).Public().(ed25519.PublicKey)
	if !bytes.Equal(vector.PublicKey, publicKey) {
		t.Errorf("publicKey = %x, want %x", vector.PublicKey, publicKey)
	}
	if !ed25519.Verify(publicKey, vector.message(), vector.Signature) {
		t.Error("signature does not verify")
	}
}

func writeSignatureVector(t *testing.T, path string) {
	t.Helper()
	vector := signatureVector{
		SeedHex:         "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f",
		DeviceID:        "dev_3f9c2a7b1e604d58",
		Timestamp:       "2026-12-25T09:00:00Z",
		Nonce:           "EBESExQVFhcYGRobHB0eHw==",
		CertFingerprint: "c0ffee00112233445566778899aabbccddeeff00112233445566778899aabbcc",
	}
	key := vector.privateKey(t)
	vector.PublicKey = key.Public().(ed25519.PublicKey)
	vector.MessageHex = hex.EncodeToString(vector.message())
	vector.Signature = ed25519.Sign(key, vector.message())
	raw, err := json.MarshalIndent(vector, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(raw, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}
