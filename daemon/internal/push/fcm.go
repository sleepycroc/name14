package push

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	fcmScope = "https://www.googleapis.com/auth/firebase.messaging"
	// An access token is renewed this long before Google expires it, so it cannot run out during a send.
	accessTokenMargin = 5 * time.Minute
)

type fcmSender struct {
	cfg         FCMConfig
	client      *http.Client
	accessToken fcmAccessToken
}

type fcmRequest struct {
	Message fcmMessage `json:"message"`
}

// fcmMessage has no notification block: the app shows the notification itself.
type fcmMessage struct {
	Token   string     `json:"token"`
	Data    fcmData    `json:"data"`
	Android fcmAndroid `json:"android"`
}

// fcmData values are all strings because FCM accepts nothing else.
type fcmData struct {
	Title   string `json:"title"`
	Body    string `json:"body"`
	Pairing string `json:"pairing"`
	App     string `json:"app"`
	Space   string `json:"space"`
	Thread  string `json:"thread"`
	Seq     string `json:"seq"`
}

type fcmAndroid struct {
	Priority string `json:"priority"`
}

func (s *fcmSender) send(ctx context.Context, device DeviceToken, n Notification) error {
	accessToken, err := s.accessToken.get(ctx, s.cfg, s.client)
	if err != nil {
		return fmt.Errorf("get access token: %w", err)
	}
	payload, err := json.Marshal(fcmRequest{Message: fcmMessage{
		Token: device.Token,
		Data: fcmData{
			Title: n.Title, Body: n.Body, Pairing: device.Pairing,
			App: n.App, Space: n.Space, Thread: n.Thread, Seq: strconv.FormatInt(n.Seq, 10),
		},
		Android: fcmAndroid{Priority: "HIGH"},
	}})
	if err != nil {
		return fmt.Errorf("encode message: %w", err)
	}
	endpoint := s.cfg.BaseURL + "/v1/projects/" + url.PathEscape(s.cfg.Android.ProjectID) + "/messages:send"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Content-Type", "application/json")

	status, body, err := do(s.client, req)
	if err != nil {
		return err
	}
	if status == http.StatusOK {
		return nil
	}
	code := fcmErrorCode(body)
	// A bare 404 can also mean a wrong URL or project, which says nothing about the token.
	if code == "UNREGISTERED" {
		return fmt.Errorf("%w: status %d %s", errTokenGone, status, code)
	}
	return fmt.Errorf("status %d %s", status, code)
}

// fcmErrorCode prefers the FCM-specific code over the generic status, and is empty when the body has neither.
func fcmErrorCode(body []byte) string {
	var failure struct {
		Error struct {
			Status  string `json:"status"`
			Details []struct {
				ErrorCode string `json:"errorCode"`
			} `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &failure); err != nil {
		return ""
	}
	for _, detail := range failure.Error.Details {
		if detail.ErrorCode != "" {
			return detail.ErrorCode
		}
	}
	return failure.Error.Status
}

// fcmAccessToken caches the OAuth2 access token. The lock is held during the exchange so concurrent sends share one.
type fcmAccessToken struct {
	mu        sync.Mutex
	value     string
	expiresAt time.Time
}

func (t *fcmAccessToken) get(ctx context.Context, cfg FCMConfig, client *http.Client) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	// Wall clock, because the monotonic clock stops while the Mac sleeps.
	now := time.Now().Round(0)
	if t.value != "" && now.Before(t.expiresAt.Add(-accessTokenMargin)) {
		return t.value, nil
	}
	value, lifetime, err := exchangeToken(ctx, cfg, client, now)
	if err != nil {
		return "", err
	}
	t.value, t.expiresAt = value, now.Add(lifetime)
	return value, nil
}

func exchangeToken(ctx context.Context, cfg FCMConfig, client *http.Client, now time.Time) (string, time.Duration, error) {
	assertion, err := signRS256(cfg.Key, cfg.KeyID, struct {
		Issuer    string `json:"iss"`
		Scope     string `json:"scope"`
		Audience  string `json:"aud"`
		IssuedAt  int64  `json:"iat"`
		ExpiresAt int64  `json:"exp"`
	}{cfg.ClientEmail, fcmScope, cfg.TokenURL, now.Unix(), now.Add(time.Hour).Unix()})
	if err != nil {
		return "", 0, err
	}
	form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {assertion}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", 0, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	status, body, err := do(client, req)
	if err != nil {
		return "", 0, err
	}
	var response struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
		Error       string `json:"error"`
	}
	parseErr := json.Unmarshal(body, &response)
	if status != http.StatusOK {
		return "", 0, fmt.Errorf("status %d %s", status, response.Error)
	}
	if parseErr != nil {
		return "", 0, fmt.Errorf("parse response: %w", parseErr)
	}
	if response.AccessToken == "" {
		return "", 0, errors.New("response has no access_token")
	}
	return response.AccessToken, time.Duration(response.ExpiresIn) * time.Second, nil
}
