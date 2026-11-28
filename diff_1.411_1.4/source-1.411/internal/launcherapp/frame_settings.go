package launcherapp

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var supportedClientFrameRates = map[int]struct{}{
	64: {}, 128: {}, 256: {},
}

const defaultNativeClientFrameRate = 128

func applyClientFrameSettings(clientRoot string, maximumFPS int, showFPS bool) error {
	if !isSupportedClientFrameRate(maximumFPS) {
		return fmt.Errorf("客户端最大帧率 %d 不受支持（可选 64、128、256）", maximumFPS)
	}
	files := []struct {
		path  string
		key   string
		value int
	}{
		{path: filepath.Join(clientRoot, "config", "GameCFG.ini"), key: "limitfps", value: maximumFPS},
		{path: filepath.Join(clientRoot, "devConfig.txt"), key: "fps", value: boolInteger(showFPS)},
	}
	for _, file := range files {
		data, err := os.ReadFile(file.path)
		if err != nil {
			return fmt.Errorf("读取客户端帧率配置 %s：%w", file.path, err)
		}
		updated, err := replaceScalarSetting(data, file.key, file.value)
		if err != nil {
			return fmt.Errorf("更新客户端帧率配置 %s：%w", file.path, err)
		}
		if bytes.Equal(data, updated) {
			continue
		}
		if err := os.WriteFile(file.path, updated, 0o644); err != nil {
			return fmt.Errorf("写入客户端帧率配置 %s：%w", file.path, err)
		}
	}
	return nil
}

// ensureNativeClientFrameRate keeps the native login path from leaving an
// unsupported [options] limitfps for the engine's early features bootstrap.
// A valid player choice is preserved byte-for-byte; only a missing, invalid,
// or legacy value is replaced with the 128 FPS fallback.
func ensureNativeClientFrameRate(clientRoot string) error {
	path := filepath.Join(clientRoot, "config", "GameCFG.ini")
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("读取客户端帧率配置 %s：%w", path, err)
	}
	updated, changed, err := ensureOptionsLimitFPS(data, defaultNativeClientFrameRate)
	if err == nil {
		normalized := enableRequiredFrameClock(updated)
		changed = changed || !bytes.Equal(updated, normalized)
		updated = normalized
	}

	if err != nil {
		return fmt.Errorf("更新客户端帧率配置 %s：%w", path, err)
	}
	if !changed {
		return nil
	}
	if err := os.WriteFile(path, updated, 0o644); err != nil {
		return fmt.Errorf("写入客户端帧率配置 %s：%w", path, err)
	}
	return nil
}

func isSupportedClientFrameRate(value int) bool {
	_, ok := supportedClientFrameRates[value]
	return ok
}

type iniKeyValue struct {
	valueStart int
	valueEnd   int
	valid      bool
}

func ensureOptionsLimitFPS(data []byte, fallback int) ([]byte, bool, error) {
	inOptions := false
	optionsSeen := false
	optionsInsertAt := -1
	values := make([]iniKeyValue, 0, 1)

	for _, line := range splitINILines(data) {
		contentEnd := line[1]
		if contentEnd > line[0] && data[contentEnd-1] == '\n' {
			contentEnd--
		}
		if contentEnd > line[0] && data[contentEnd-1] == '\r' {
			contentEnd--
		}
		content := data[line[0]:contentEnd]
		trimmed := strings.TrimSpace(string(content))

		if strings.HasPrefix(trimmed, "[") {
			if close := strings.IndexByte(trimmed, ']'); close > 0 {
				if inOptions && optionsInsertAt < 0 {
					optionsInsertAt = line[0]
				}
				inOptions = strings.EqualFold(strings.TrimSpace(trimmed[1:close]), "options")
				if inOptions {
					optionsSeen = true
					optionsInsertAt = -1
				}
				continue
			}
		}
		if !inOptions {
			continue
		}
		if trimmed == "" {
			continue
		}
		optionsInsertAt = line[1]
		if strings.HasPrefix(trimmed, ";") || strings.HasPrefix(trimmed, "#") {
			continue
		}
		equals := bytes.IndexByte(content, '=')
		if equals < 0 {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(string(content[:equals])), "limitfps") {
			continue
		}
		valueStart, valueEnd := iniScalarToken(data, line[0]+equals+1, contentEnd)
		value, parseErr := strconv.Atoi(string(data[valueStart:valueEnd]))
		values = append(values, iniKeyValue{
			valueStart: valueStart,
			valueEnd:   valueEnd,
			valid:      parseErr == nil && isSupportedClientFrameRate(value),
		})
	}

	if !optionsSeen {
		return nil, false, fmt.Errorf("未找到 [options] 配置段")
	}
	if len(values) > 1 {
		return nil, false, fmt.Errorf("配置项 limitfps 在 [options] 出现 %d 次，要求最多一次", len(values))
	}
	if optionsInsertAt < 0 {
		optionsInsertAt = len(data)
	}

	if len(values) == 0 {
		newline := iniNewline(data)
		insertion := []byte("limitfps=" + strconv.Itoa(fallback) + newline)
		if optionsInsertAt == len(data) && len(data) > 0 && data[len(data)-1] != '\n' {
			insertion = append([]byte(newline), insertion...)
		}
		updated := make([]byte, 0, len(data)+len(insertion))
		updated = append(updated, data[:optionsInsertAt]...)
		updated = append(updated, insertion...)
		updated = append(updated, data[optionsInsertAt:]...)
		return updated, true, nil
	}

	value := values[0]
	if value.valid {
		return data, false, nil
	}
	replacement := []byte(strconv.Itoa(fallback))
	updated := make([]byte, 0, len(data)+len(replacement))
	updated = append(updated, data[:value.valueStart]...)
	updated = append(updated, replacement...)
	updated = append(updated, data[value.valueEnd:]...)
	return updated, true, nil
}

func splitINILines(data []byte) [][2]int {
	lines := make([][2]int, 0, bytes.Count(data, []byte("\n"))+1)
	for start := 0; start < len(data); {
		offset := bytes.IndexByte(data[start:], '\n')
		if offset < 0 {
			lines = append(lines, [2]int{start, len(data)})
			break
		}
		end := start + offset + 1
		lines = append(lines, [2]int{start, end})
		start = end
	}
	return lines
}

func iniScalarToken(data []byte, start, end int) (int, int) {
	for start < end && isINIWhitespace(data[start]) {
		start++
	}
	tokenEnd := start
	for tokenEnd < end && !isINIWhitespace(data[tokenEnd]) && data[tokenEnd] != ';' && data[tokenEnd] != '#' {
		tokenEnd++
	}
	return start, tokenEnd
}

func isINIWhitespace(value byte) bool {
	return value == ' ' || value == '\t' || value == '\r'
}

func iniNewline(data []byte) string {
	if bytes.Contains(data, []byte("\r\n")) {
		return "\r\n"
	}
	return "\n"
}

func replaceScalarSetting(data []byte, key string, value int) ([]byte, error) {
	expression := regexp.MustCompile(`(?mi)^([ \t]*` + regexp.QuoteMeta(key) + `[ \t]*=[ \t]*)[^\r\n]*`)
	matches := expression.FindAllSubmatchIndex(data, -1)
	if len(matches) != 1 {
		return nil, fmt.Errorf("配置项 %s 出现 %d 次，要求恰好一次", key, len(matches))
	}
	match := matches[0]
	updated := make([]byte, 0, len(data)+8)
	updated = append(updated, data[:match[0]]...)
	updated = append(updated, data[match[2]:match[3]]...)
	updated = strconv.AppendInt(updated, int64(value), 10)
	updated = append(updated, data[match[1]:]...)
	return updated, nil
}

func boolInteger(value bool) int {
	if value {
		return 1
	}
	return 0
}

// Migrate only explicit clock-off tokens in [Timing]; retain input preference.
func enableRequiredFrameClock(data []byte) []byte {
	inTiming := false
	var out []byte
	for _, bounds := range splitINILines(data) {
		line := data[bounds[0]:bounds[1]]
		text := strings.TrimSpace(string(line))
		if strings.HasPrefix(text, "[") {
			if end := strings.IndexByte(text, ']'); end > 0 {
				inTiming = strings.EqualFold(strings.TrimSpace(text[1:end]), "Timing")
			}
		}
		if inTiming {
			if eq := bytes.IndexByte(line, '='); eq >= 0 && strings.EqualFold(strings.TrimSpace(string(line[:eq])), "highResolutionClock") {
				start, end := iniScalarToken(line, eq+1, len(line))
				if value, err := strconv.Atoi(string(line[start:end])); err == nil && value == 0 {
					out = append(out, line[:start]...)
					out = append(out, '1')
					out = append(out, line[end:]...)
					continue
				}
			}
		}
		out = append(out, line...)
	}
	return out
}
