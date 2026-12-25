package push

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// notification carries the values of proto/fixtures/push-content.json.
var notification = Notification{
	Title: "로그인 버그 수정", App: "dori-dock", Space: "work", Thread: "4F0C2B9A", Seq: 42,
}

func TestNotifyRoutesEachDeviceToItsProvider(t *testing.T) {
	fake := newFakeServer(t, reply{status: http.StatusOK, expiresIn: 3599})
	if err := newTestDispatcher(t, fake, bothDevices(), unchanged).Notify(t.Context(), notification); err != nil {
		t.Fatal(err)
	}

	apns := only(t, fake.requestsTo("/3/device/"))
	if apns.path != "/3/device/"+apnsDevice {
		t.Errorf("APNs path = %s", apns.path)
	}
	if apns.proto != 2 {
		t.Errorf("APNs protocol = HTTP/%d, want HTTP/2", apns.proto)
	}
	for name, want := range map[string]string{
		"apns-topic": "com.sleepycroc.name14", "apns-push-type": "alert", "apns-priority": "10",
	} {
		if got := apns.header.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	// The ciphertext differs every time; seal_test.go opens it.
	apnsPayload, fcmRequest := parse(t, apns.body), parse(t, only(t, fake.requestsTo("/v1/")).body)
	wantAPNs, wantFCM := fixture(t, "push-apns-payload.json"), fixture(t, "push-fcm-data.json")
	apnsSealed, fcmSealed := sealedParts(t, fake)
	wantAPNs["name14"].(object)["sealed"] = apnsSealed["sealed"]
	wantFCM["sealed"] = fcmSealed["sealed"]
	assertEqual(t, "APNs payload", apnsPayload, wantAPNs)

	fcm := only(t, fake.requestsTo("/v1/"))
	if fcm.path != "/v1/projects/name14-fixture/messages:send" {
		t.Errorf("FCM path = %s", fcm.path)
	}
	if got := fcm.header.Get("Authorization"); got != "Bearer access-1" {
		t.Errorf("FCM authorization = %q", got)
	}
	assertEqual(t, "FCM request", fcmRequest, object{"message": object{
		"token":   fcmDevice,
		"data":    wantFCM,
		"android": object{"priority": "HIGH"},
	}})
}

func TestAPNsProviderTokenIsSignedWithTheKey(t *testing.T) {
	fake := newFakeServer(t, reply{status: http.StatusOK, expiresIn: 3599})
	before := time.Now().Unix()
	if err := newTestDispatcher(t, fake, bothDevices(), unchanged).Notify(t.Context(), notification); err != nil {
		t.Fatal(err)
	}

	token, ok := strings.CutPrefix(only(t, fake.requestsTo("/3/device/")).header.Get("Authorization"), "bearer ")
	if !ok {
		t.Fatal("no bearer token")
	}
	jwt := parseJWT(t, token)
	assertEqual(t, "header", jwt.header, object{"alg": "ES256", "kid": "APNSKEYID1", "typ": "JWT"})
	assertRecent(t, "iat", jwt.claims, before)
	delete(jwt.claims, "iat")
	assertEqual(t, "claims", jwt.claims, object{"iss": "TEAMID1234"})
	key, err := testAPNsKey()
	if err != nil {
		t.Fatal(err)
	}
	if len(jwt.signature) != 64 {
		t.Fatalf("signature is %d bytes, want 64", len(jwt.signature))
	}
	r, s := new(big.Int).SetBytes(jwt.signature[:32]), new(big.Int).SetBytes(jwt.signature[32:])
	if !ecdsa.Verify(&key.PublicKey, jwt.digest, r, s) {
		t.Error("signature does not verify")
	}
}

func TestFCMAssertionIsSignedWithTheServiceAccount(t *testing.T) {
	fake := newFakeServer(t, reply{status: http.StatusOK, expiresIn: 3599})
	before := time.Now().Unix()
	if err := newTestDispatcher(t, fake, bothDevices(), unchanged).Notify(t.Context(), notification); err != nil {
		t.Fatal(err)
	}

	form, err := url.ParseQuery(string(only(t, fake.requestsTo("/token")).body))
	if err != nil {
		t.Fatal(err)
	}
	if got := form.Get("grant_type"); got != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
		t.Errorf("grant_type = %q", got)
	}
	jwt := parseJWT(t, form.Get("assertion"))
	assertEqual(t, "header", jwt.header, object{"alg": "RS256", "kid": "fcm-key-id", "typ": "JWT"})
	issuedAt := assertRecent(t, "iat", jwt.claims, before)
	assertEqual(t, "claims", jwt.claims, object{
		"iss":   "push@name14-fixture.iam.gserviceaccount.com",
		"scope": "https://www.googleapis.com/auth/firebase.messaging",
		"aud":   fake.URL + "/token",
		"iat":   issuedAt,
		"exp":   issuedAt + 3600,
	})
	key, err := testFCMKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, jwt.digest, jwt.signature); err != nil {
		t.Error(err)
	}
}

func TestOnlyDeadTokensAreRemoved(t *testing.T) {
	const unregistered = `{"error":{"status":"NOT_FOUND","details":[{"errorCode":"UNREGISTERED"}]}}`
	iphone := DeviceToken{"dev_iphone", ProviderAPNs, apnsDevice, apnsPairing, apnsKey}
	android := DeviceToken{"dev_android", ProviderFCM, fcmDevice, fcmPairing, fcmKey}
	for name, test := range map[string]struct {
		device  DeviceToken
		reply   reply
		removed bool
	}{
		"APNs 410":                {iphone, reply{status: 410, body: `{"reason":"Unregistered"}`}, true},
		"APNs BadDeviceToken":     {iphone, reply{status: 400, body: `{"reason":"BadDeviceToken"}`}, true},
		"APNs Unregistered":       {iphone, reply{status: 400, body: `{"reason":"Unregistered"}`}, true},
		"APNs wrong route":        {iphone, reply{status: 404, body: "404 page not found\n"}, false},
		"APNs other bad request":  {iphone, reply{status: 400, body: `{"reason":"BadTopic"}`}, false},
		"APNs unavailable":        {iphone, reply{status: 503, body: `down`}, false},
		"FCM UNREGISTERED":        {android, reply{status: 404, body: unregistered}, true},
		"FCM wrong route":         {android, reply{status: 404, body: "404 page not found\n"}, false},
		"FCM 404 without details": {android, reply{status: 404, body: `{"error":{"status":"NOT_FOUND"}}`}, false},
		"FCM invalid argument":    {android, reply{status: 400, body: `{"error":{"status":"INVALID_ARGUMENT"}}`}, false},
		"FCM unavailable":         {android, reply{status: 503, body: `down`}, false},
	} {
		t.Run(name, func(t *testing.T) {
			store := &memoryStore{tokens: []DeviceToken{test.device}}
			err := newTestDispatcher(t, newFakeServer(t, test.reply), store, unchanged).Notify(t.Context(), notification)
			if removed := len(store.tokens) == 0; removed != test.removed {
				t.Errorf("removed = %t, want %t", removed, test.removed)
			}
			if failed := err != nil; failed == test.removed {
				t.Errorf("error = %v", err)
			}
		})
	}
}

func TestDisabledProviderIsSkippedWithoutError(t *testing.T) {
	fake := newFakeServer(t, reply{status: http.StatusOK, expiresIn: 3599})
	store := bothDevices()
	dispatcher := newTestDispatcher(t, fake, store, func(config object) { delete(config, "fcm") })
	if err := dispatcher.Notify(t.Context(), notification); err != nil {
		t.Fatal(err)
	}

	only(t, fake.requestsTo("/3/device/"))
	if got := len(fake.requestsTo("/")); got != 1 {
		t.Errorf("%d requests, want only the APNs one", got)
	}
	if len(store.tokens) != 2 {
		t.Errorf("tokens = %v, want both kept", store.tokens)
	}
}

func TestOneFailingProviderDoesNotStopTheOther(t *testing.T) {
	fake := newFakeServer(t, reply{status: http.StatusOK, expiresIn: 3599})
	dispatcher := newTestDispatcher(t, fake, bothDevices(), func(config object) {
		config["apns"].(object)["baseURL"] = "https://127.0.0.1:1"
	})
	err := dispatcher.Notify(t.Context(), notification)
	if err == nil {
		t.Fatal("the unreachable provider reported no error")
	}
	if strings.Contains(err.Error(), apnsDevice) {
		t.Errorf("error leaks the device token: %v", err)
	}
	only(t, fake.requestsTo("/v1/"))
}

func TestAccessTokenIsReusedUntilItIsAboutToExpire(t *testing.T) {
	for name, test := range map[string]struct{ expiresIn, exchanges int }{
		"valid for an hour": {3599, 1},
		"about to expire":   {60, 2},
	} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeServer(t, reply{status: http.StatusOK, expiresIn: test.expiresIn})
			store := &memoryStore{tokens: []DeviceToken{{"dev_android", ProviderFCM, fcmDevice, fcmPairing, fcmKey}}}
			dispatcher := newTestDispatcher(t, fake, store, unchanged)
			for range 2 {
				if err := dispatcher.Notify(t.Context(), notification); err != nil {
					t.Fatal(err)
				}
			}
			if got := len(fake.requestsTo("/token")); got != test.exchanges {
				t.Errorf("%d token exchanges, want %d", got, test.exchanges)
			}
		})
	}
}

func TestAPNsProviderTokenIsRenewedAfterFiftyMinutes(t *testing.T) {
	cfg := *loadConfig(t, "https://unused.invalid", unchanged).APNs
	start := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	var cache apnsToken
	issuedAt := func(now time.Time) time.Time {
		t.Helper()
		token, err := cache.get(cfg, now)
		if err != nil {
			t.Fatal(err)
		}
		return time.Unix(int64(parseJWT(t, token).claims["iat"].(float64)), 0).UTC()
	}

	issuedAt(start)
	if got := issuedAt(start.Add(49 * time.Minute)); got != start {
		t.Errorf("after 49 minutes the token was issued at %s, want the first one", got)
	}
	renewal := start.Add(50 * time.Minute)
	if got := issuedAt(renewal); got != renewal {
		t.Errorf("after 50 minutes the token was issued at %s, want a new one", got)
	}
}

type parsedJWT struct {
	header, claims    object
	digest, signature []byte
}

func parseJWT(t *testing.T, token string) parsedJWT {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("JWT has %d parts", len(parts))
	}
	decoded := make([][]byte, len(parts))
	for i, part := range parts {
		var err error
		if decoded[i], err = base64.RawURLEncoding.DecodeString(part); err != nil {
			t.Fatal(err)
		}
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	return parsedJWT{parse(t, decoded[0]), parse(t, decoded[1]), digest[:], decoded[2]}
}

func assertRecent(t *testing.T, claim string, claims object, before int64) float64 {
	t.Helper()
	value, ok := claims[claim].(float64)
	if !ok || int64(value) < before || int64(value) > time.Now().Unix() {
		t.Fatalf("%s = %v, want the time of the send", claim, claims[claim])
	}
	return value
}

func only(t *testing.T, requests []request) request {
	t.Helper()
	if len(requests) != 1 {
		t.Fatalf("got %d requests, want 1", len(requests))
	}
	return requests[0]
}

func fixture(t *testing.T, name string) object {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("../../../proto/fixtures", name))
	if err != nil {
		t.Fatal(err)
	}
	return parse(t, raw)
}

func parse(t *testing.T, raw []byte) object {
	t.Helper()
	var value object
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("parse %s: %v", raw, err)
	}
	return value
}

func assertEqual(t *testing.T, name string, got, want object) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s = %v, want %v", name, got, want)
	}
}
