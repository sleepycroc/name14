package push

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"testing"
)

// open decrypts as the contract describes it: nonce, ciphertext and tag, with the pairing authenticated.
func open(sealed string, key []byte, pairing string) (object, error) {
	raw, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(raw) < aead.NonceSize() {
		return nil, errors.New("sealed push is too short")
	}
	plaintext, err := aead.Open(nil, raw[:aead.NonceSize()], raw[aead.NonceSize():], []byte(pairing))
	if err != nil {
		return nil, err
	}
	var content object
	return content, json.Unmarshal(plaintext, &content)
}

func sealedParts(t *testing.T, fake *fakeServer) (apns, fcm object) {
	t.Helper()
	apns = parse(t, only(t, fake.requestsTo("/3/device/")).body)["name14"].(object)
	fcm = parse(t, only(t, fake.requestsTo("/v1/")).body)["message"].(object)["data"].(object)
	return apns, fcm
}

func TestOnlyTheTargetDeviceCanOpenItsPush(t *testing.T) {
	fake := newFakeServer(t, reply{status: http.StatusOK, expiresIn: 3599})
	if err := newTestDispatcher(t, fake, bothDevices(), unchanged).Notify(t.Context(), notification); err != nil {
		t.Fatal(err)
	}
	apns, fcm := sealedParts(t, fake)
	apnsSealed, fcmSealed := apns["sealed"].(string), fcm["sealed"].(string)

	want := fixture(t, "push-content.json")
	for name, test := range map[string]struct {
		sealed, pairing string
		key             []byte
		opens           bool
	}{
		"iPhone":                       {apnsSealed, apnsPairing, apnsKey, true},
		"Android":                      {fcmSealed, fcmPairing, fcmKey, true},
		"iPhone push, Android key":     {apnsSealed, apnsPairing, fcmKey, false},
		"Android push, iPhone key":     {fcmSealed, fcmPairing, apnsKey, false},
		"iPhone push, another pairing": {apnsSealed, fcmPairing, apnsKey, false},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := open(test.sealed, test.key, test.pairing)
			if test.opens != (err == nil) {
				t.Fatalf("opened = %t (%v), want %t", err == nil, err, test.opens)
			}
			if test.opens {
				assertEqual(t, "content", got, want)
			}
		})
	}
}

func withoutKeys() *memoryStore {
	store := bothDevices()
	for i := range store.tokens {
		store.tokens[i].Key = nil
	}
	return store
}

func TestClearPayloadContent(t *testing.T) {
	secret := Notification{Title: "SECRET-title", App: "SECRET-app", Space: "SECRET-space", Thread: "SECRET-thread", Seq: 987654321}
	values := []string{"SECRET-title", "SECRET-app", "SECRET-space", "SECRET-thread", "987654321"}
	for name, test := range map[string]struct {
		store *memoryStore
		// What the FCM push may show. An APNs push never shows anything.
		fcmClear []string
	}{
		"with keys":    {bothDevices(), nil},
		"without keys": {withoutKeys(), []string{"SECRET-app", "SECRET-space", "SECRET-thread", "987654321"}},
	} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeServer(t, reply{status: http.StatusOK, expiresIn: 3599})
			if err := newTestDispatcher(t, fake, test.store, unchanged).Notify(t.Context(), secret); err != nil {
				t.Fatal(err)
			}
			apns, fcm := only(t, fake.requestsTo("/3/device/")).body, only(t, fake.requestsTo("/v1/")).body
			for _, value := range values {
				if bytes.Contains(apns, []byte(value)) {
					t.Errorf("APNs push shows %s: %s", value, apns)
				}
				if got, want := bytes.Contains(fcm, []byte(value)), slices.Contains(test.fcmClear, value); got != want {
					t.Errorf("FCM push shows %s = %t, want %t: %s", value, got, want, fcm)
				}
			}
		})
	}
}

// mobile/test/features/legacy_push_test.dart shows that the previous Android client displays this FCM fixture.
func TestAPhoneWithoutAKeyGetsTheGenericAlert(t *testing.T) {
	fake := newFakeServer(t, reply{status: http.StatusOK, expiresIn: 3599})
	if err := newTestDispatcher(t, fake, withoutKeys(), unchanged).Notify(t.Context(), notification); err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "APNs payload", parse(t, only(t, fake.requestsTo("/3/device/")).body), fixture(t, "push-apns-payload.no-key.json"))
	_, fcm := sealedParts(t, fake)
	assertEqual(t, "FCM data", fcm, fixture(t, "push-fcm-data.no-key.json"))
}

func TestEverySealUsesANewNonce(t *testing.T) {
	device := bothDevices().tokens[0]
	first, err := seal(device, notification)
	if err != nil {
		t.Fatal(err)
	}
	second, err := seal(device, notification)
	if err != nil {
		t.Fatal(err)
	}
	if first.sealed[:16] == second.sealed[:16] {
		t.Error("two pushes share a nonce")
	}
}

func TestSealedFixtureOpens(t *testing.T) {
	vector := fixture(t, "push-sealed.json")
	key, err := base64.StdEncoding.DecodeString(vector["key"].(string))
	if err != nil {
		t.Fatal(err)
	}
	got, err := open(vector["sealed"].(string), key, vector["pairing"].(string))
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "content", got, vector["content"].(object))
}
