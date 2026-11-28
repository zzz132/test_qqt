// Package loginnotice downloads public plain-text login announcements.
package loginnotice

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const CachePath = "runtime/client-patched/object/ui/login/qqt_login_notice.txt"

// JSON can escape every decoded byte as a six-byte Unicode escape.
const MaxResponse = 6*(96*1024+512) + 4096

type Notice struct {
	Version   int    `json:"version"`
	Revision  int64  `json:"revision"`
	Enabled   bool   `json:"enabled"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	UpdatedAt string `json:"updated_at"`
}

func Endpoint(address string) (string, error) {
	u, e := url.Parse(address)
	if e != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("invalid public content URL")
	}
	u.Path = "/api/login-notice"
	u.RawPath = ""
	return u.String(), nil
}

// Update replaces the cache only after the whole response has been validated.
// The caller supplies a short deadline and treats failures as optional.
func Update(ctx context.Context, client *http.Client, address, root string) error {
	endpoint, e := Endpoint(address)
	if e != nil {
		return e
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if e != nil {
		return e
	}
	if client == nil {
		client = http.DefaultClient
	}
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, e := c.Do(req)
	if e != nil {
		return e
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("notice HTTP %d", response.StatusCode)
	}
	raw, e := io.ReadAll(io.LimitReader(response.Body, MaxResponse+1))
	if e != nil {
		return e
	}
	if len(raw) > MaxResponse || !utf8.Valid(raw) {
		return fmt.Errorf("invalid notice size or UTF-8")
	}
	// Pointer fields distinguish missing required fields from legitimate zero values.
	var required struct {
		Version   *int    `json:"version"`
		Revision  *int64  `json:"revision"`
		Enabled   *bool   `json:"enabled"`
		Title     *string `json:"title"`
		Body      *string `json:"body"`
		UpdatedAt *string `json:"updated_at"`
	}
	if json.Unmarshal(raw, &required) != nil || required.Version == nil || required.Revision == nil || required.Enabled == nil || required.Title == nil || required.Body == nil || required.UpdatedAt == nil {
		return fmt.Errorf("incomplete notice")
	}
	var n Notice
	if e = json.Unmarshal(raw, &n); e != nil {
		return e
	}
	if n.Version != 1 || n.Revision < 0 || len(n.Title) > 512 || len(n.Body) > 96<<10 || len(n.UpdatedAt) > 128 || strings.ContainsAny(n.Title, "\r\n\x00") || strings.ContainsRune(n.Body, 0) {
		return fmt.Errorf("invalid notice fields")
	}
	body := strings.ReplaceAll(strings.ReplaceAll(n.Body, "\r\n", "\n"), "\r", "\n")
	flag := "0"
	if n.Enabled {
		flag = "1"
	}
	data := []byte(flag + "\n" + n.Title + "\n" + body)
	target := filepath.Join(root, filepath.FromSlash(CachePath))
	if old, err := os.ReadFile(target); err == nil && bytes.Equal(old, data) {
		return nil
	}
	if e = os.MkdirAll(filepath.Dir(target), 0755); e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(target), ".login-notice-*")
	if e != nil {
		return e
	}
	name := f.Name()
	defer os.Remove(name)
	if _, e = f.Write(data); e != nil {
		f.Close()
		return e
	}
	if e = f.Sync(); e != nil {
		f.Close()
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	return os.Rename(name, target)
}
