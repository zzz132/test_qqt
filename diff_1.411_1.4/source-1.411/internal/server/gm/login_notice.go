package gm

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// LoginNotice is the complete published document. There is no public draft.
type LoginNotice struct {
	Version   int    `json:"version"`
	Revision  uint64 `json:"revision"`
	Enabled   bool   `json:"enabled"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	UpdatedAt string `json:"updated_at"`
}

func validateLoginNotice(n LoginNotice) error {
	if n.Version != 1 || !utf8.ValidString(n.Title) || !utf8.ValidString(n.Body) || strings.ContainsAny(n.Title, "\r\n") || len(n.Title) > 512 || len(n.Body) > 96<<10 || strings.ContainsRune(n.Title, 0) || strings.ContainsRune(n.Body, 0) {
		return fmt.Errorf("公告标题限512字节，正文限96KiB，须为有效纯文本")
	}
	return nil
}

// Called only under loginNoticeMu. Settings' directory supplies the existing
// configured persistent root; it never derives a path from a web request.
func (s *Server) loadLoginNotice() (LoginNotice, error) {
	n := LoginNotice{Version: 1, Enabled: false, Body: defaultLoginNoticeBody}

	if s.settings == nil || s.settings.path == "" {
		return n, nil
	}
	data, err := os.ReadFile(s.settings.path + ".login-notice.json")
	if errors.Is(err, os.ErrNotExist) {
		return n, nil
	}
	if err != nil {
		return n, err
	}
	if err = json.Unmarshal(data, &n); err != nil {
		return n, err
	}
	return n, validateLoginNotice(n)
}
func (s *Server) saveLoginNotice(n LoginNotice) error {
	if s.settings == nil || s.settings.path == "" {
		return fmt.Errorf("公告持久化目录未配置")
	}
	target := s.settings.path + ".login-notice.json"
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(target), ".login-notice-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	data, err := json.Marshal(n)
	if err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), target)
}
func (s *Server) handlePublicLoginNotice(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeMethodNotAllowed(w, "GET, HEAD")
		return
	}
	s.loginNoticeMu.Lock()
	n, err := s.loadLoginNotice()
	s.loginNoticeMu.Unlock()
	if err != nil {
		writeError(w, 503, "公告暂不可用")
		return
	}
	if !n.Enabled {
		n.Title = ""
		n.Body = ""
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method == http.MethodHead {
		w.WriteHeader(200)
		return
	}
	writeJSON(w, 200, n)
}
func (s *Server) handleLoginNotice(w http.ResponseWriter, r *http.Request) {
	if s.credentials == nil {
		writeError(w, 503, "GM认证尚未配置")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		writeMethodNotAllowed(w, "GET, POST")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	s.loginNoticeMu.Lock()
	defer s.loginNoticeMu.Unlock()
	n, err := s.loadLoginNotice()
	if err != nil {
		writeError(w, 503, "公告暂不可用")
		return
	}
	if r.Method == http.MethodGet {
		writeJSON(w, 200, n)
		return
	}
	var req struct {
		ExpectedRevision *uint64 `json:"expected_revision"`
		Enabled          bool    `json:"enabled"`
		Title            string  `json:"title"`
		Body             string  `json:"body"`
	}
	if !decodeLoginNotice(w, r, &req) {
		return
	}
	if req.ExpectedRevision == nil {
		writeError(w, 400, "缺少公告版本号")
		return
	}
	if *req.ExpectedRevision != n.Revision {
		writeError(w, 409, "公告已被修改，请重新读取后再保存")
		return
	}
	next := LoginNotice{Version: 1, Revision: n.Revision + 1, Enabled: req.Enabled, Title: req.Title, Body: req.Body, UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	if err = validateLoginNotice(next); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	if err = s.saveLoginNotice(next); err != nil {
		writeError(w, 503, "公告保存失败，原公告保持不变")
		return
	}
	writeJSON(w, 200, next)
}

func decodeLoginNotice(w http.ResponseWriter, r *http.Request, target any) bool {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		writeError(w, 415, "公告须以JSON保存")
		return false
	}
	// JSON escaping can expand each permitted UTF-8 byte to six characters.
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 6*(96*1024+512)+4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		writeError(w, 400, "公告请求无效")
		return false
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		writeError(w, 400, "请只提交一份公告请求")
		return false
	}
	return true
}
