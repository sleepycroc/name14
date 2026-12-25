// Package push delivers completion notifications to paired phones through APNs and FCM.
package push

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"
)

const (
	sendTimeout      = 20 * time.Second
	maxResponseBytes = 64 << 10
)

// Provider names a push service, spelled as in the push-token request.
type Provider string

const (
	ProviderAPNs Provider = "apns"
	ProviderFCM  Provider = "fcm"
)

// DeviceToken is one push address of a paired device. Every push to it carries Pairing,
// so the phone can drop pushes from any other pairing. Key encrypts what the push is about;
// it is empty for a phone that paired without one.
type DeviceToken struct {
	DeviceID string
	Provider Provider
	Token    string
	Pairing  string
	Key      []byte
}

// TokenStore supplies the push tokens of active devices and forgets the ones a provider reports as dead.
type TokenStore interface {
	Tokens(ctx context.Context) ([]DeviceToken, error)
	// Remove deletes exactly this token. If the device has registered a newer one since, that one must stay.
	Remove(ctx context.Context, deviceID string, provider Provider, token string) error
}

// Notification is one finished thread. Title is the thread's own.
type Notification struct {
	Title  string
	App    string
	Space  string
	Thread string
	Seq    int64
}

// errTokenGone marks a token the provider will never accept again.
var errTokenGone = errors.New("device token is no longer valid")

type sender interface {
	send(ctx context.Context, m message) error
}

// Dispatcher sends notifications to every active device. It is safe for concurrent use.
type Dispatcher struct {
	senders map[Provider]sender
	store   TokenStore
	logger  *slog.Logger
}

// NewDispatcher builds a dispatcher for the configured providers.
// APNs speaks only HTTP/2, so a client with its own TLS config needs ForceAttemptHTTP2 on its transport.
func NewDispatcher(cfg Config, store TokenStore, client *http.Client, logger *slog.Logger) *Dispatcher {
	senders := map[Provider]sender{}
	if cfg.APNs != nil {
		senders[ProviderAPNs] = &apnsSender{cfg: *cfg.APNs, client: client}
	}
	if cfg.FCM != nil {
		senders[ProviderFCM] = &fcmSender{cfg: *cfg.FCM, client: client}
	}
	return &Dispatcher{senders: senders, store: store, logger: logger}
}

// Notify sends n to every active device and waits for the results. One device's failure does not stop the others;
// the returned error joins all failures. A disabled provider and a removed dead token are not failures.
func (d *Dispatcher) Notify(ctx context.Context, n Notification) error {
	tokens, err := d.store.Tokens(ctx)
	if err != nil {
		return fmt.Errorf("list push tokens: %w", err)
	}
	failures := make([]error, len(tokens))
	var sends sync.WaitGroup
	for i, token := range tokens {
		sends.Go(func() {
			if err := d.deliver(ctx, token, n); err != nil {
				failures[i] = fmt.Errorf("push to device %s via %s: %w", token.DeviceID, token.Provider, err)
			}
		})
	}
	sends.Wait()
	return errors.Join(failures...)
}

func (d *Dispatcher) deliver(ctx context.Context, token DeviceToken, n Notification) error {
	logger := d.logger.With("deviceId", token.DeviceID, "provider", token.Provider)
	provider, ok := d.senders[token.Provider]
	if !ok {
		logger.WarnContext(ctx, "push skipped: provider not configured")
		return nil
	}
	m, err := seal(token, n)
	if err != nil {
		return fmt.Errorf("seal push: %w", err)
	}
	sendCtx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	err = provider.send(sendCtx, m)
	if !errors.Is(err, errTokenGone) {
		return err
	}
	if err := d.store.Remove(ctx, token.DeviceID, token.Provider, token.Token); err != nil {
		return fmt.Errorf("remove dead token: %w", err)
	}
	logger.InfoContext(ctx, "push token removed", "reason", err)
	return nil
}

func do(client *http.Client, req *http.Request) (status int, body []byte, err error) {
	resp, err := client.Do(req)
	if err != nil {
		// url.Error prints the URL, and an APNs URL contains the device token.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return 0, nil, fmt.Errorf("request to %s: %w", req.URL.Host, err)
	}
	defer resp.Body.Close()
	body, err = io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return 0, nil, fmt.Errorf("read response from %s: %w", req.URL.Host, err)
	}
	return resp.StatusCode, body, nil
}
