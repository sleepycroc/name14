package chat

import (
	"bytes"
	"encoding/json"

	"github.com/sleepycroc/name14/adapters/dori-dock/history"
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
		switch key {
		case "id", "messageId", "threadId", "before":
			if public := history.PublicID(v); public != v {
				return public
			}
		}
		return redact(v)
	}
	return value
}
