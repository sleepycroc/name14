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

// message is what a provider gets to see. Senders receive nothing else, so they cannot leak a Notification.
type message struct {
	token   string
	pairing string
	// sealed is empty for a phone that paired without a push key.
	sealed string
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
