package chat

import (
	"net/url"
	"path"
	"regexp"
	"strings"
)

// macRoot matches the start of a path on this Mac. The top level of a macOS volume is fixed, so matching
// its directories leaves other text that starts with a slash, such as API routes and commands, alone.
const macRoot = `(?:~|/(?:Applications|Library|Network|System|Users|Volumes|bin|cores|dev|etc|home|nix|opt|private|sbin|tmp|usr|var))/`

var (
	webURL   = regexp.MustCompile(`^(?i)(?:https?|wss?)://[^\s<>"'` + "`" + `]+`)
	otherURL = regexp.MustCompile(`^(?i)[a-z][a-z0-9+.-]*://[^\s<>"'` + "`" + `]+`)
	fileURL  = regexp.MustCompile(`^(?i)file://`)
	// A wrapped path may contain spaces.
	wrappedPath = regexp.MustCompile(`^(?i)(?:"` + macRoot + `[^"\n]*"|'` + macRoot + `[^'\n]*'|<` + macRoot + `[^>\n]*>|` +
		"`" + macRoot + "[^`\n]*`" + `)`)
	barePath = regexp.MustCompile(`^(?i)` + macRoot + `(?:\\.|[^\s\\<>"'` + "`" + `|;,])*`)
	// innerPath finds a second path, which means the wrapped text is a command line, not one path.
	innerPath = regexp.MustCompile(`(?i)\s-|[\s=:]` + macRoot)
	urlPath   = regexp.MustCompile(`(?i)` + macRoot)
)

const trailingPunctuation = ".,:;!?)]}"

// redact replaces every absolute Mac path in text with its last component.
func redact(text string) string {
	var out strings.Builder
	for i := 0; i < len(text); {
		length, replacement := 0, ""
		if startsToken(text, i) {
			length, replacement = redactAt(text[i:])
		}
		if length == 0 {
			out.WriteByte(text[i])
			i++
			continue
		}
		out.WriteString(replacement)
		i += length
	}
	return out.String()
}

// startsToken reports whether a path or URL can start at i, as opposed to continuing a relative path or a word.
func startsToken(text string, i int) bool {
	if i == 0 {
		return true
	}
	c := text[i-1]
	return !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("_-./~", c) >= 0)
}

// redactAt returns how much of rest the path or URL at its start covers and what replaces it, or 0 for neither.
func redactAt(rest string) (int, string) {
	if match := webURL.FindString(rest); match != "" {
		return len(match), match
	}
	if match := otherURL.FindString(rest); match != "" {
		if !fileURL.MatchString(match) && !urlPath.MatchString(match) {
			return len(match), match
		}
		kept := trimPunctuation(match)
		name := path.Base(kept)
		if decoded, err := url.PathUnescape(name); err == nil {
			name = path.Base(decoded)
		}
		return len(kept), name
	}
	if match := wrappedPath.FindString(rest); match != "" {
		inner := match[1 : len(match)-1]
		if !innerPath.MatchString(inner) {
			return len(match), match[:1] + path.Base(inner) + match[len(match)-1:]
		}
	}
	if match := barePath.FindString(rest); match != "" {
		kept := trimPunctuation(match)
		return len(kept), path.Base(kept)
	}
	return 0, ""
}

// trimPunctuation drops sentence punctuation after a path, keeping a bracket that closes one inside it.
func trimPunctuation(match string) string {
	for match != "" {
		last := match[len(match)-1]
		if strings.IndexByte(trailingPunctuation, last) < 0 {
			break
		}
		if open := strings.IndexByte(")]}", last); open >= 0 &&
			strings.Count(match, "([{"[open:open+1]) >= strings.Count(match, string(last)) {
			break
		}
		match = match[:len(match)-1]
	}
	return match
}
