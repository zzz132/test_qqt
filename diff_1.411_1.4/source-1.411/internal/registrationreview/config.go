// Package registrationreview implements a standalone, group-gated registration
// reviewer. It deliberately does not import the game server or run migrations.
package registrationreview

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

type Config struct {
	DatabasePath       string      `json:"database_path"`
	GMBaseURL          string      `json:"gm_base_url"`
	GMUsernameEnv      string      `json:"gm_username_env"`
	GMPasswordEnv      string      `json:"gm_password_env"`
	Groups             []string    `json:"groups"`
	Bots               []BotConfig `json:"bots"`
	PollSeconds        int         `json:"poll_seconds"`
	HTTPTimeoutSeconds int         `json:"http_timeout_seconds"`
	LogPath            string      `json:"log_path"`
}

type BotConfig struct {
	Name       string `json:"name"`
	BaseURL    string `json:"base_url"`
	ExpectedQQ string `json:"expected_qq"`
	TokenEnv   string `json:"token_env"`
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func LoadConfig(path string) (Config, error) {
	var cfg Config
	file, err := os.Open(path)
	if err != nil {
		return cfg, errors.New("cannot open config file")
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 1<<20+1))
	if err != nil || len(data) > 1<<20 {
		return cfg, errors.New("cannot read config or config exceeds 1 MiB")
	}
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&cfg) != nil || decoder.Decode(new(any)) != io.EOF {
		return cfg, errors.New("invalid config JSON or unsupported config field")
	}
	if cfg.PollSeconds == 0 {
		cfg.PollSeconds = 60
	}
	if cfg.HTTPTimeoutSeconds == 0 {
		cfg.HTTPTimeoutSeconds = 10
	}
	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	if cfg.LogPath != "" && !filepath.IsAbs(cfg.LogPath) {
		abs, err := filepath.Abs(path)
		if err != nil {
			return cfg, errors.New("cannot resolve config path")
		}
		cfg.LogPath = filepath.Join(filepath.Dir(abs), cfg.LogPath)
	}
	return cfg, nil
}

func (cfg Config) Validate() error {
	if !filepath.IsAbs(cfg.DatabasePath) {
		return errors.New("database_path must be an absolute path to the existing live database")
	}
	if validateOrigin(cfg.GMBaseURL) != nil {
		return errors.New("invalid gm_base_url: use loopback HTTP or verified HTTPS without a path or credentials")
	}
	if !envName.MatchString(cfg.GMUsernameEnv) || !envName.MatchString(cfg.GMPasswordEnv) {
		return errors.New("invalid GM credential environment variable names")
	}
	if cfg.PollSeconds < 5 || cfg.PollSeconds > 86400 || cfg.HTTPTimeoutSeconds < 1 || cfg.HTTPTimeoutSeconds > 60 {
		return errors.New("poll_seconds must be 5..86400 and http_timeout_seconds 1..60")
	}
	if len(cfg.Groups) == 0 || len(cfg.Groups) > 100 || len(cfg.Bots) == 0 || len(cfg.Bots) > 20 {
		return errors.New("configure 1..100 groups and 1..20 query bots")
	}
	seen := make(map[uint64]bool)
	for _, group := range cfg.Groups {
		id, err := parseID(group)
		if err != nil || seen[id] {
			return errors.New("group IDs must be unique positive decimal strings")
		}
		seen[id] = true
	}
	for _, bot := range cfg.Bots {
		if validateOrigin(bot.BaseURL) != nil {
			return errors.New("invalid bot base_url: use loopback HTTP or verified HTTPS without a path or credentials")
		}
		_, err := parseID(bot.ExpectedQQ)
		if err != nil || !envName.MatchString(bot.TokenEnv) {
			return errors.New("configure each bot expected_qq and token_env")
		}
		if len(bot.Name) > 80 || strings.ContainsAny(bot.Name, "\r\n\x00") {
			return errors.New("invalid bot name")
		}
	}
	return nil
}

func validateOrigin(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Host == "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" || (u.Path != "" && u.Path != "/") || u.RawPath != "" {
		return errors.New("invalid origin")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("invalid scheme")
	}
	if u.Scheme == "http" {
		host := u.Hostname()
		ip := net.ParseIP(host)
		if !strings.EqualFold(host, "localhost") && (ip == nil || !ip.IsLoopback()) {
			return errors.New("non-loopback HTTP is disabled")
		}
	}
	return nil
}

func parseID(raw string) (uint64, error) {
	if raw == "" || len(raw) > 19 || (len(raw) > 1 && raw[0] == '0') {
		return 0, errors.New("invalid numeric ID")
	}
	for _, char := range raw {
		if char < '0' || char > '9' {
			return 0, errors.New("invalid numeric ID")
		}
	}
	id, err := strconv.ParseUint(raw, 10, 63)
	if err != nil || id == 0 {
		return 0, errors.New("invalid numeric ID")
	}
	return id, nil
}

type wireID uint64

// Avoid float64 conversion: OneBot permits IDs as JSON integers or digit strings.
func (id *wireID) UnmarshalJSON(data []byte) error {
	raw := string(data)
	if len(raw) > 0 && raw[0] == '"' {
		if err := json.Unmarshal(data, &raw); err != nil {
			return errors.New("invalid ID")
		}
	}
	parsed, err := parseID(raw)
	if err != nil {
		return err
	}
	*id = wireID(parsed)
	return nil
}
