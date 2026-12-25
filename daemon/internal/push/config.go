package push

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const (
	apnsSandboxURL    = "https://api.sandbox.push.apple.com"
	apnsProductionURL = "https://api.push.apple.com"
	fcmURL            = "https://fcm.googleapis.com"
)

// Config holds the configured providers with their keys already parsed. A nil section means the provider is disabled.
type Config struct {
	APNs *APNsConfig
	FCM  *FCMConfig
}

// APNsConfig is the "apns" section of push.json.
type APNsConfig struct {
	Key     *ecdsa.PrivateKey
	KeyID   string
	TeamID  string
	Topic   string
	BaseURL string
}

// FCMConfig is the "fcm" section of push.json together with the service account it points to.
type FCMConfig struct {
	Key         *rsa.PrivateKey
	KeyID       string
	ClientEmail string
	Android     AndroidOptions
	BaseURL     string
	TokenURL    string
}

// AndroidOptions are the public Firebase client options the Android app initializes with.
type AndroidOptions struct {
	APIKey    string `json:"apiKey"`
	AppID     string `json:"appId"`
	SenderID  string `json:"senderId"`
	ProjectID string `json:"projectId"`
}

type configFile struct {
	APNs *apnsSection `json:"apns"`
	FCM  *fcmSection  `json:"fcm"`
}

type apnsSection struct {
	KeyPath     string `json:"keyPath"`
	KeyID       string `json:"keyId"`
	TeamID      string `json:"teamId"`
	Topic       string `json:"topic"`
	Environment string `json:"environment"`
	BaseURL     string `json:"baseURL"`
}

type fcmSection struct {
	ServiceAccountPath string `json:"serviceAccountPath"`
	ProjectID          string `json:"projectId"`
	Android            struct {
		APIKey   string `json:"apiKey"`
		AppID    string `json:"appId"`
		SenderID string `json:"senderId"`
	} `json:"android"`
	BaseURL  string `json:"baseURL"`
	TokenURL string `json:"tokenURL"`
}

type serviceAccount struct {
	ClientEmail  string `json:"client_email"`
	PrivateKeyID string `json:"private_key_id"`
	PrivateKey   string `json:"private_key"`
	TokenURI     string `json:"token_uri"`
}

// LoadConfig reads push.json and the key files it names. Relative key paths are resolved against its directory.
// A missing file is a valid configuration with every provider disabled.
func LoadConfig(path string) (Config, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Config{}, nil
	}
	if err != nil {
		return Config{}, fmt.Errorf("read push config: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var file configFile
	if err := decoder.Decode(&file); err != nil {
		return Config{}, fmt.Errorf("parse push config %s: %w", path, err)
	}

	var cfg Config
	dir := filepath.Dir(path)
	if file.APNs != nil {
		if cfg.APNs, err = file.APNs.load(dir); err != nil {
			return Config{}, fmt.Errorf("push config %s: apns: %w", path, err)
		}
	}
	if file.FCM != nil {
		if cfg.FCM, err = file.FCM.load(dir); err != nil {
			return Config{}, fmt.Errorf("push config %s: fcm: %w", path, err)
		}
	}
	return cfg, nil
}

func (s apnsSection) load(dir string) (*APNsConfig, error) {
	if err := requireFields(
		field{"keyPath", s.KeyPath}, field{"keyId", s.KeyID}, field{"teamId", s.TeamID}, field{"topic", s.Topic},
	); err != nil {
		return nil, err
	}
	var defaultURL string
	switch s.Environment {
	case "sandbox":
		defaultURL = apnsSandboxURL
	case "production":
		defaultURL = apnsProductionURL
	default:
		return nil, fmt.Errorf(`environment must be "sandbox" or "production", got %q`, s.Environment)
	}
	baseURL, err := httpsURL(field{"baseURL", s.BaseURL}, defaultURL)
	if err != nil {
		return nil, err
	}
	keyPEM, err := os.ReadFile(resolve(dir, s.KeyPath))
	if err != nil {
		return nil, fmt.Errorf("read key: %w", err)
	}
	key, err := parseES256Key(keyPEM)
	if err != nil {
		return nil, fmt.Errorf("key %s: %w", s.KeyPath, err)
	}
	return &APNsConfig{Key: key, KeyID: s.KeyID, TeamID: s.TeamID, Topic: s.Topic, BaseURL: baseURL}, nil
}

func (s fcmSection) load(dir string) (*FCMConfig, error) {
	if err := requireFields(
		field{"serviceAccountPath", s.ServiceAccountPath}, field{"projectId", s.ProjectID},
		field{"android.apiKey", s.Android.APIKey}, field{"android.appId", s.Android.AppID},
		field{"android.senderId", s.Android.SenderID},
	); err != nil {
		return nil, err
	}
	baseURL, err := httpsURL(field{"baseURL", s.BaseURL}, fcmURL)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(resolve(dir, s.ServiceAccountPath))
	if err != nil {
		return nil, fmt.Errorf("read service account: %w", err)
	}
	var account serviceAccount
	if err := json.Unmarshal(raw, &account); err != nil {
		return nil, fmt.Errorf("parse service account %s: %w", s.ServiceAccountPath, err)
	}
	if err := requireFields(
		field{"client_email", account.ClientEmail}, field{"private_key_id", account.PrivateKeyID},
		field{"private_key", account.PrivateKey}, field{"token_uri", account.TokenURI},
	); err != nil {
		return nil, fmt.Errorf("service account %s: %w", s.ServiceAccountPath, err)
	}
	tokenURL, err := httpsURL(field{"tokenURL", s.TokenURL}, account.TokenURI)
	if err != nil {
		return nil, err
	}
	key, err := parseRS256Key([]byte(account.PrivateKey))
	if err != nil {
		return nil, fmt.Errorf("service account %s: %w", s.ServiceAccountPath, err)
	}
	return &FCMConfig{
		Key:         key,
		KeyID:       account.PrivateKeyID,
		ClientEmail: account.ClientEmail,
		Android: AndroidOptions{
			APIKey:    s.Android.APIKey,
			AppID:     s.Android.AppID,
			SenderID:  s.Android.SenderID,
			ProjectID: s.ProjectID,
		},
		BaseURL:  baseURL,
		TokenURL: tokenURL,
	}, nil
}

// ConfigHandler serves GET /v1/push-config. The caller applies device authentication.
func ConfigHandler(cfg Config) http.Handler {
	var options any = struct{}{}
	if cfg.FCM != nil {
		options = cfg.FCM.Android
	}
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// A write error means the phone went away; there is no one left to answer.
		_ = json.NewEncoder(w).Encode(options)
	})
}

type field struct{ name, value string }

func requireFields(fields ...field) error {
	for _, f := range fields {
		if f.value == "" {
			return fmt.Errorf("%s is required", f.name)
		}
	}
	return nil
}

// httpsURL returns the configured URL or the fallback. Every request carries a credential, so plain HTTP is refused.
func httpsURL(f field, fallback string) (string, error) {
	value := f.value
	if value == "" {
		value = fallback
	}
	parsed, err := url.Parse(value)
	if err != nil {
		return "", fmt.Errorf("%s: %w", f.name, err)
	}
	if parsed.Scheme != "https" || parsed.Host == "" {
		return "", fmt.Errorf("%s must be an https URL, got %q", f.name, value)
	}
	return strings.TrimRight(value, "/"), nil
}

func resolve(dir, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(dir, path)
}
