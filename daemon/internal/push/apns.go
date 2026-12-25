package push

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// Apple accepts a provider token for 60 minutes and rejects senders that renew it more than once per 20 minutes.
const apnsTokenLifetime = 50 * time.Minute

type apnsSender struct {
	cfg    APNsConfig
	client *http.Client
	token  apnsToken
}

type apnsPayload struct {
	APS    apnsAPS    `json:"aps"`
	Name14 apnsName14 `json:"name14"`
}

type apnsAPS struct {
	Alert apnsAlert `json:"alert"`
	Sound string    `json:"sound"`
	// 1 makes iOS run the app's notification service extension, which hides pushes from other pairings.
	MutableContent int `json:"mutable-content"`
}

type apnsAlert struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

type apnsName14 struct {
	Pairing string `json:"pairing"`
	App     string `json:"app"`
	Space   string `json:"space"`
	Thread  string `json:"thread"`
	Seq     int64  `json:"seq"`
}

func (s *apnsSender) send(ctx context.Context, device DeviceToken, n Notification) error {
	jwt, err := s.token.get(s.cfg, time.Now())
	if err != nil {
		return err
	}
	payload, err := json.Marshal(apnsPayload{
		APS:    apnsAPS{Alert: apnsAlert{Title: n.Title, Body: n.Body}, Sound: "default", MutableContent: 1},
		Name14: apnsName14{Pairing: device.Pairing, App: n.App, Space: n.Space, Thread: n.Thread, Seq: n.Seq},
	})
	if err != nil {
		return fmt.Errorf("encode payload: %w", err)
	}
	endpoint := s.cfg.BaseURL + "/3/device/" + url.PathEscape(device.Token)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Authorization", "bearer "+jwt)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("apns-topic", s.cfg.Topic)
	req.Header.Set("apns-push-type", "alert")
	req.Header.Set("apns-priority", "10")

	status, body, err := do(s.client, req)
	if err != nil {
		return err
	}
	if status == http.StatusOK {
		return nil
	}
	var failure struct {
		Reason string `json:"reason"`
	}
	// The status alone still identifies the failure when the body is not Apple's JSON.
	_ = json.Unmarshal(body, &failure)
	if status == http.StatusGone || failure.Reason == "BadDeviceToken" || failure.Reason == "Unregistered" {
		return fmt.Errorf("%w: status %d %s", errTokenGone, status, failure.Reason)
	}
	return fmt.Errorf("status %d %s", status, failure.Reason)
}

type apnsToken struct {
	mu       sync.Mutex
	value    string
	issuedAt time.Time
}

func (t *apnsToken) get(cfg APNsConfig, now time.Time) (string, error) {
	// The monotonic clock stops while the Mac sleeps; Apple checks the token's age by wall clock.
	now = now.Round(0)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.value != "" && now.Sub(t.issuedAt) < apnsTokenLifetime {
		return t.value, nil
	}
	value, err := signES256(cfg.Key, cfg.KeyID, struct {
		Issuer   string `json:"iss"`
		IssuedAt int64  `json:"iat"`
	}{cfg.TeamID, now.Unix()})
	if err != nil {
		return "", err
	}
	t.value, t.issuedAt = value, now
	return value, nil
}
