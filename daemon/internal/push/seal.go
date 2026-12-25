package push

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"fmt"
)

// alertTitle is all a push says in clear text. iOS shows it when the app's extension fails.
const alertTitle = "Dori 작업 완료"

// message is what a provider gets to see. Senders receive nothing else, so they cannot leak a thread title.
type message struct {
	token   string
	pairing string
	// Exactly one of these is set: legacy for a phone that paired without a push key.
	sealed string
	legacy *legacyRef
}

// legacyRef is what Android clients from before push keys need to show a notification at all. They drop a push
// without space and thread, and without seq a second one for the same thread replaces the first silently.
type legacyRef struct {
	app, space, thread string
	seq                int64
}

type content struct {
	Title  string `json:"title"`
	App    string `json:"app"`
	Space  string `json:"space"`
	Thread string `json:"thread"`
	Seq    int64  `json:"seq"`
}

// seal encrypts n for one device. The pairing is authenticated, so a push cannot be replayed under another one.
func seal(device DeviceToken, n Notification) (message, error) {
	m := message{token: device.Token, pairing: device.Pairing}
	if len(device.Key) == 0 {
		m.legacy = &legacyRef{n.App, n.Space, n.Thread, n.Seq}
		return m, nil
	}
	plaintext, err := json.Marshal(content(n))
	if err != nil {
		return message{}, fmt.Errorf("encode content: %w", err)
	}
	block, err := aes.NewCipher(device.Key)
	if err != nil {
		return message{}, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return message{}, err
	}
	m.sealed = base64.StdEncoding.EncodeToString(aead.Seal(nil, nil, plaintext, []byte(device.Pairing)))
	return m, nil
}
