package main

import (
	"bytes"
	"encoding/json"
	"regexp"
	"unicode/utf8"

	"golang.org/x/net/html"
)

// Limit temporary allocations on the A7. Only decode the top-level fields;
// keep video URLs, large integers and other nested data as raw JSON.
const maxPlayerJSON = 2 << 20

var playerAdFields = []string{"playerAds", "adPlacements", "adSlots", "adBreakHeartbeatParams"}

func removePlayerAds(player map[string]json.RawMessage) bool {
	before := len(player)
	for _, field := range playerAdFields {
		delete(player, field)
	}
	return len(player) != before
}

// Return the original bytes on unknown formats. Some API responses wrap
// the player in playerResponse; never delete matching keys recursively.
func filterPlayerJSON(data []byte, inline bool) []byte {
	if len(data) > maxPlayerJSON || len(data) == 0 || data[0] != '{' || !utf8.Valid(data) {
		return data
	}
	var player map[string]json.RawMessage
	dec := json.NewDecoder(bytes.NewReader(data))
	if dec.Decode(&player) != nil {
		return data
	}
	tail := data[dec.InputOffset():]
	if rest := bytes.TrimSpace(tail); len(rest) != 0 && !(inline && rest[0] == ';') {
		return data
	}
	changed := removePlayerAds(player)
	if nested := player["playerResponse"]; len(nested) > 0 {
		var inner map[string]json.RawMessage
		if json.Unmarshal(nested, &inner) == nil && removePlayerAds(inner) {
			clean, err := json.Marshal(inner)
			if err != nil {
				return data
			}
			player["playerResponse"] = clean
			changed = true
		}
	}
	if !changed {
		return data
	}
	// Marshal escapes HTML-sensitive characters, including embedded </script>.
	clean, err := json.Marshal(player)
	if err != nil {
		return data
	}
	return append(clean, tail...)
}

func filterPlayerAPI(data []byte) []byte {
	body := data
	if bytes.HasPrefix(body, []byte(")]}'")) {
		body = body[4:]
	}
	body = bytes.TrimLeft(body, " \t\r\n")
	clean := filterPlayerJSON(body, false)
	if bytes.Equal(clean, body) {
		return data
	}
	prefix := len(data) - len(body)
	return append(data[:prefix:prefix], clean...)
}

var initialPlayer = regexp.MustCompile(`^\s*(?:(?:(?:var|let|const)\s+|window\.)?ytInitialPlayerResponse|window\["ytInitialPlayerResponse"\])\s*=\s*`)

// Tokenize only to locate the assignment. Do not reserialize the document,
// execute JavaScript or match a JSON-looking string in a comment or user text.
func initialPlayerRange(data []byte) (int, int) {
	if !bytes.Contains(data, []byte("ytInitialPlayerResponse")) {
		return 0, 0
	}
	z := html.NewTokenizer(bytes.NewReader(data))
	offset, script := 0, false
	for {
		kind := z.Next()
		if kind == html.ErrorToken {
			return 0, 0
		}
		raw := z.Raw()
		offset += len(raw)
		if script && kind == html.TextToken {
			// Mobile pages declare the global as null in an earlier script.
			// Only an object can carry player data (including a login denial).
			// Stop at the first object, even if it is not playable.
			if prefix := initialPlayer.Find(raw); prefix != nil && len(prefix) < len(raw) && raw[len(prefix)] == '{' {
				return offset - len(raw) + len(prefix), offset
			}
		}
		script = false
		if kind == html.StartTagToken {
			name, _ := z.TagName()
			script = bytes.Equal(name, []byte("script"))
		}
	}
}

func filterPlayerHTML(data []byte) []byte {
	start, end := initialPlayerRange(data)
	body := data[start:end]
	clean := filterPlayerJSON(body, true)
	if bytes.Equal(clean, body) {
		return data
	}
	out := make([]byte, 0, len(data)-len(body)+len(clean))
	out = append(out, data[:start]...)
	out = append(out, clean...)
	return append(out, data[end:]...)
}
