package push

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigHandlerServesTheAndroidOptions(t *testing.T) {
	unconfigured, err := LoadConfig(filepath.Join(t.TempDir(), "push.json"))
	if err != nil {
		t.Fatalf("a missing push.json must disable push, got %v", err)
	}
	for name, test := range map[string]struct {
		cfg     Config
		fixture string
	}{
		"configured":   {loadConfig(t, "https://unused.invalid", unchanged), "push-config-response.json"},
		"unconfigured": {unconfigured, "push-config-response.unconfigured.json"},
	} {
		t.Run(name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			ConfigHandler(test.cfg).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/v1/push-config", nil))
			if recorder.Code != http.StatusOK {
				t.Errorf("status = %d", recorder.Code)
			}
			assertEqual(t, "body", parse(t, recorder.Body.Bytes()), fixture(t, test.fixture))
		})
	}
}

func TestLoadConfigUsesTheRealServicesByDefault(t *testing.T) {
	for environment, apnsURL := range map[string]string{
		"sandbox":    "https://api.sandbox.push.apple.com",
		"production": "https://api.push.apple.com",
	} {
		t.Run(environment, func(t *testing.T) {
			cfg := loadConfig(t, "https://unused.invalid", func(config object) {
				config["apns"].(object)["environment"] = environment
				delete(config["apns"].(object), "baseURL")
				delete(config["fcm"].(object), "baseURL")
				delete(config["fcm"].(object), "tokenURL")
			})
			for name, pair := range map[string][2]string{
				"APNs URL":  {cfg.APNs.BaseURL, apnsURL},
				"FCM URL":   {cfg.FCM.BaseURL, "https://fcm.googleapis.com"},
				"token URL": {cfg.FCM.TokenURL, "https://oauth2.googleapis.com/token"},
			} {
				if pair[0] != pair[1] {
					t.Errorf("%s = %s, want %s", name, pair[0], pair[1])
				}
			}
		})
	}
}

func TestLoadConfigNamesTheInvalidField(t *testing.T) {
	for name, test := range map[string]struct {
		section, field string
		value          any
		want           string
	}{
		"missing key id":      {"apns", "keyId", "", "keyId"},
		"unknown environment": {"apns", "environment", "staging", "environment"},
		"plain HTTP":          {"apns", "baseURL", "http://127.0.0.1:7415", "baseURL"},
		"wrong key type":      {"apns", "keyPath", "rsa.p8", "rsa.p8"},
		"missing key file":    {"apns", "keyPath", "absent.p8", "absent.p8"},
		"misspelled field":    {"fcm", "projectID_", "x", "projectID_"},
		"no Android options":  {"fcm", "android", object{}, "android.apiKey"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := LoadConfig(writeConfig(t, "https://unused.invalid", func(config object) {
				config[test.section].(object)[test.field] = test.value
			}))
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("error = %v, want it to name %s", err, test.want)
			}
		})
	}
}
