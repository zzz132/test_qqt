package playerdiagnostics

import (
	"encoding/json"
	"io"
	"regexp"
	"strings"
)

var secretPair = regexp.MustCompile(`(?i)((?:password|passwd|pwd|password_hash|api[_-]?key|access[_-]?token|refresh[_-]?token|session[_-]?token|token|authorization|cookie|ticket|secret|credentials?|private[_-]?key|username|account|uin|密码|口令)["']?\s*(?:=|:)\s*)(?:"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[^,;&}\r\n]+)`)
var authHeader = regexp.MustCompile(`(?i)\b(Bearer|Basic)\s+[A-Za-z0-9_.+/=:%-]+`)
var longKey = regexp.MustCompile(`(?i)\b(?:user_[A-Za-z0-9_-]{16,}|sk-[A-Za-z0-9_-]{12,})`)
var userPath = regexp.MustCompile(`(?i)[a-z]:\\(?:Users|Documents and Settings)\\[^\\\r\n"]+`)
var urlCredentials = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)[^/\s@]+@`)

func sensitiveKey(key string) bool {
	key = strings.ToLower(key)
	key = strings.NewReplacer("_", "", "-", "", ".", "", " ", "").Replace(key)
	for _, part := range []string{"password", "passwd", "apikey", "accesstoken", "refreshtoken", "sessiontoken", "cookie", "secret", "credential", "privatekey"} {
		if strings.Contains(key, part) {
			return true
		}
	}
	switch key {
	case "pwd", "token", "authorization", "ticket", "username", "account", "uin", "sid", "email", "密码", "口令":
		return true
	}
	return false
}
func scrubPlain(text, root string) string {
	text = secretPair.ReplaceAllString(text, `${1}"[REDACTED]"`)
	text = authHeader.ReplaceAllString(text, "${1} [REDACTED]")
	text = longKey.ReplaceAllString(text, "[REDACTED]")
	text = urlCredentials.ReplaceAllString(text, "${1}[REDACTED]@")
	if root != "" {
		pattern := regexp.MustCompile("(?i)" + regexp.QuoteMeta(strings.TrimRight(root, "\\/")))
		text = pattern.ReplaceAllLiteralString(text, "[GAME]")
	}
	return userPath.ReplaceAllLiteralString(text, "[USER]")
}
func cleanJSON(value any, root string) any {
	switch current := value.(type) {
	case map[string]any:
		for key, item := range current {
			if sensitiveKey(key) {
				current[key] = "[REDACTED]"
			} else {
				current[key] = cleanJSON(item, root)
			}
		}
	case []any:
		for i, item := range current {
			current[i] = cleanJSON(item, root)
		}
	case string:
		return scrubPlain(current, root)
	}
	return value
}
func sanitizeJSON(text, root string) (string, bool) {
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) != nil {
		return "", false
	}
	var second any
	if err := decoder.Decode(&second); err != io.EOF {
		return "", false
	}
	data, err := json.Marshal(cleanJSON(value, root))
	if err != nil {
		return "", false
	}
	return string(data), true
}

// SanitizeText preserves diagnostic numbers while redacting credentials and
// personal path components. Collectors separately exclude credential files.
func SanitizeText(text, gameRoot string) string {
	if cleaned, ok := sanitizeJSON(text, gameRoot); ok {
		return cleaned
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if cleaned, ok := sanitizeJSON(line, gameRoot); ok {
			lines[i] = cleaned
		}
	}
	return scrubPlain(strings.Join(lines, "\n"), gameRoot)
}
