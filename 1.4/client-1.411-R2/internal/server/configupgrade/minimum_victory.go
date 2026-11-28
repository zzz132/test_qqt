// Package configupgrade performs the single explicitly authorized minimum-time
// XP config migration. It has no service, database, network or GM capability.
package configupgrade

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const MaxConfigBytes = 1024 * 1024
const minimumKey = "enable_minimum_victory_penalty"

type Receipt struct {
	Status         string `json:"status"`
	BeforeSHA256   string `json:"before_sha256,omitempty"`
	AfterSHA256    string `json:"after_sha256,omitempty"`
	BackupRelative string `json:"backup_relative,omitempty"`
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// parseObject rejects ambiguous top-level keys, trailing JSON and non-boolean
// policy values. RawMessage and byte offsets preserve every unrelated byte.
func parseObject(data []byte) (map[string]json.RawMessage, int, int, int, error) {
	if len(data) == 0 || len(data) > MaxConfigBytes || !utf8.Valid(data) {
		return nil, 0, 0, 0, fmt.Errorf("config size is outside 1..%d bytes", MaxConfigBytes)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	first, err := decoder.Token()
	if err != nil || first != json.Delim('{') {
		return nil, 0, 0, 0, fmt.Errorf("config must be a valid JSON object")
	}
	insert := int(decoder.InputOffset())
	values := map[string]json.RawMessage{}
	start, end := -1, -1
	for decoder.More() {
		token, err := decoder.Token()
		key, ok := token.(string)
		if err != nil || !ok {
			return nil, 0, 0, 0, fmt.Errorf("invalid config JSON key")
		}
		if key != minimumKey && strings.EqualFold(key, minimumKey) {
			return nil, 0, 0, 0, fmt.Errorf("noncanonical minimum-victory policy key")
		}
		if _, duplicate := values[key]; duplicate {
			return nil, 0, 0, 0, fmt.Errorf("duplicate top-level config key")
		}
		var value json.RawMessage
		if err = decoder.Decode(&value); err != nil {
			return nil, 0, 0, 0, fmt.Errorf("invalid config JSON value")
		}
		values[key] = value
		if key == minimumKey {
			if !bytes.Equal(value, []byte("true")) && !bytes.Equal(value, []byte("false")) {
				return nil, 0, 0, 0, fmt.Errorf("minimum-victory policy must be a JSON boolean")
			}
			end = int(decoder.InputOffset())
			start = end - len(value)
			if start < 0 || !bytes.Equal(data[start:end], value) {
				return nil, 0, 0, 0, fmt.Errorf("config value offset mismatch")
			}
		}
	}
	if token, err := decoder.Token(); err != nil || token != json.Delim('}') {
		return nil, 0, 0, 0, fmt.Errorf("incomplete config JSON object")
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, 0, 0, 0, fmt.Errorf("trailing config JSON content")
	}
	return values, insert, start, end, nil
}

func enableMinimumJSON(data []byte) ([]byte, bool, error) {
	before, insert, start, end, err := parseObject(data)
	if err != nil {
		return nil, false, err
	}
	if value, present := before[minimumKey]; present && bytes.Equal(value, []byte("true")) {
		return data, false, nil
	}
	var updated []byte
	if start >= 0 {
		updated = append(append(append([]byte{}, data[:start]...), []byte("true")...), data[end:]...)
	} else {
		addition := `"` + minimumKey + `":true`
		if len(before) > 0 {
			addition += ","
		}
		updated = append(append(append([]byte{}, data[:insert]...), addition...), data[insert:]...)
	}
	after, _, _, _, err := parseObject(updated)
	if err != nil || !bytes.Equal(after[minimumKey], []byte("true")) {
		return nil, false, fmt.Errorf("minimum-victory merged JSON validation failed")
	}
	for key, old := range before {
		if key != minimumKey && !bytes.Equal(old, after[key]) {
			return nil, false, fmt.Errorf("unrelated config value changed")
		}
	}
	want := len(before)
	if start < 0 {
		want++
	}
	if len(after) != want {
		return nil, false, fmt.Errorf("unrelated config key set changed")
	}
	return updated, true, nil
}

func readBounded(file *os.File) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(file, MaxConfigBytes+1))
	if err != nil || len(data) > MaxConfigBytes {
		return nil, fmt.Errorf("cannot read bounded config")
	}
	return data, nil
}

func writeOwnedFile(dir, pattern string, data []byte) (string, error) {
	file, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", fmt.Errorf("create owned upgrade file: %w", err)
	}
	name := file.Name()
	if _, err = file.Write(data); err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(name) // Only this invocation's just-created owned file.
		return "", fmt.Errorf("write owned upgrade file: %w", err)
	}
	return name, nil
}

// EnableMinimumVictory upgrades only this fixed file below an explicit local
// installation root. Already-true configs cause no file writes or backups.
func EnableMinimumVictory(root string) (Receipt, error) {
	return enableMinimumVictory(root, nil)
}

func enableMinimumVictory(root string, beforeRecheck func()) (receipt Receipt, err error) {
	receipt.Status = "not_applied"
	if !filepath.IsAbs(root) || strings.HasPrefix(root, `\\`) {
		return receipt, fmt.Errorf("an absolute local installation root is required")
	}
	root = filepath.Clean(root)
	dir := filepath.Join(root, "configs")
	config := filepath.Join(dir, "server-directory-local-ui.json")
	if err = checkSafeConfigPath(config); err != nil {
		return receipt, err
	}
	file, err := openPinnedConfig(config)
	if err != nil {
		return receipt, fmt.Errorf("open fixed config: %w", err)
	}
	defer func() { _ = file.Close() }()
	original, err := readBounded(file)
	if err != nil {
		return receipt, err
	}
	receipt.BeforeSHA256 = digest(original)
	updated, changed, err := enableMinimumJSON(original)
	if err != nil {
		return receipt, err
	}
	if !changed {
		receipt.Status, receipt.AfterSHA256 = "already_enabled", receipt.BeforeSHA256
		return receipt, nil
	}
	lockPath := filepath.Join(dir, ".qqt-minimum-victory-upgrade.lock")
	lock, err := os.OpenFile(lockPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return receipt, fmt.Errorf("another upgrade or retained upgrade lock exists")
	}
	defer func() { _ = lock.Close(); _ = os.Remove(lockPath) }()
	if err = checkSafeConfigPath(config); err != nil {
		return receipt, err
	}
	backup, err := writeOwnedFile(dir, "qqt-minimum-victory-before-*.json", original)
	if err != nil {
		return receipt, err
	}
	receipt.BackupRelative = filepath.Join("configs", filepath.Base(backup))
	temporary, err := writeOwnedFile(dir, ".qqt-minimum-victory-new-*", updated)
	if err != nil {
		return receipt, err
	}
	defer func() { _ = os.Remove(temporary) }()
	if err = file.Close(); err != nil {
		return receipt, fmt.Errorf("close pinned original config: %w", err)
	}
	if beforeRecheck != nil {
		beforeRecheck() // Tests only: a real concurrent edit before the hash gate.
	}
	if err = checkSafeConfigPath(config); err != nil {
		return receipt, err
	}
	current, err := openPinnedConfig(config)
	if err != nil {
		return receipt, fmt.Errorf("reopen original config for hash gate: %w", err)
	}
	now, readErr := readBounded(current)
	closeErr := current.Close()
	if readErr != nil || closeErr != nil || digest(now) != receipt.BeforeSHA256 {
		return receipt, fmt.Errorf("config changed before commit; original and backup retained")
	}
	if err = atomicReplaceConfig(temporary, config); err != nil {
		return receipt, fmt.Errorf("atomic config commit failed; original and backup retained: %w", err)
	}
	receipt.Status, receipt.AfterSHA256 = "enabled", digest(updated)
	return receipt, nil
}
