package chat

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
)

// Public walks the wire value, including fields added to chat@1 in the future.
// Use this only for results and events, never for private host RPCs.
func Public(value any) (any, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var wire any
	if err := decoder.Decode(&wire); err != nil {
		return nil, err
	}
	return scrub("", wire), nil
}

func scrub(key string, value any) any {
	switch v := value.(type) {
	case map[string]any:
		for name, item := range v {
			v[name] = scrub(name, item)
		}
	case []any:
		for i, item := range v {
			v[i] = scrub(key, item)
		}
	case string:
		// A lane claim ID embeds the original evidence, even after it moves.
		// Never base identity on a basename or on whether a file still exists.
		if (key == "id" || key == "messageId" || key == "threadId") && strings.Contains(v, "/") {
			sum := sha256.Sum256([]byte(v))
			return "opaque-" + hex.EncodeToString(sum[:16])
		}
		return redact(v)
	}
	return value
}
