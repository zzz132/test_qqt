package chatfilter

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"
)

// Dictionary exposes the fixed client vocabulary by reason and GM additions
// separately in Custom. Legacy category additions migrate into Custom on load.
// Entries contain 1–64 characters, including individual Chinese characters
// and letters. Matching is case-insensitive, including within longer words.
type Dictionary struct {
	Political   []string `json:"political"`
	Sexual      []string `json:"sexual"`
	Insults     []string `json:"insults"`
	Advertising []string `json:"advertising"`
	Custom      []string `json:"custom"`
}

type Filter struct {
	mu         sync.RWMutex
	terms      [][]rune
	dictionary Dictionary
	path       string
}

var ErrInvalidDictionary = errors.New("invalid chat filter dictionary")

// This is the exact four-category vocabulary previously baked into clients.
// It ships inside the server and cannot be removed by a GM/config update.
//
//go:embed builtin.json
var builtinJSON []byte

func Builtin() Dictionary {
	var dictionary Dictionary
	if err := json.Unmarshal(builtinJSON, &dictionary); err != nil {
		panic(err)
	}
	return dictionary
}

func Default() *Filter {
	filter, _ := New(Dictionary{})
	return filter
}

func Load(path string) (*Filter, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read chat filter %q: %w", path, err)
	}
	var dictionary Dictionary
	if err := json.Unmarshal(data, &dictionary); err != nil {
		return nil, fmt.Errorf("decode chat filter %q: %w", path, err)
	}
	filter, err := New(dictionary)
	if err != nil {
		return nil, err
	}
	filter.path = path
	return filter, nil
}

// LoadOrDefault gives installations without a dictionary a durable destination
// for the first GM save. Explicitly configured files still use strict Load.
func LoadOrDefault(path string) (*Filter, error) {
	filter, err := Load(path)
	if errors.Is(err, os.ErrNotExist) {
		filter = Default()
		filter.path = path
		return filter, nil
	}
	return filter, err
}

func New(dictionary Dictionary) (*Filter, error) {
	filter := &Filter{}
	seen := make(map[string]struct{})
	builtin := Builtin()
	// Migrate any extra terms in legacy editable categories into Custom. The
	// four displayed categories always come from the embedded client baseline.
	sources := [][]string{builtin.Political, builtin.Sexual, builtin.Insults, builtin.Advertising, dictionary.Political, dictionary.Sexual, dictionary.Insults, dictionary.Advertising, dictionary.Custom}
	destinations := []*[]string{&filter.dictionary.Political, &filter.dictionary.Sexual, &filter.dictionary.Insults, &filter.dictionary.Advertising, &filter.dictionary.Custom, &filter.dictionary.Custom, &filter.dictionary.Custom, &filter.dictionary.Custom, &filter.dictionary.Custom}
	filter.dictionary.Custom = []string{}
	count := 0
	for index, category := range sources {
		if index < 4 {
			*destinations[index] = []string{}
		}
		for _, word := range category {
			word = strings.TrimSpace(word)
			lower := []rune(strings.ToLower(word))
			if len(lower) < 1 || len(lower) > 64 || strings.ContainsAny(word, "\r\n\x00") {
				return nil, fmt.Errorf("%w: 词条 %q 必须为 1～64 个字符，且不含换行或空字符", ErrInvalidDictionary, word)
			}
			if _, duplicate := seen[string(lower)]; duplicate {
				continue
			}
			count++
			if count > 5000 {
				return nil, fmt.Errorf("%w: 最多允许 5000 个词条", ErrInvalidDictionary)
			}
			seen[string(lower)] = struct{}{}
			filter.terms = append(filter.terms, lower)
			*destinations[index] = append(*destinations[index], word)
		}
	}
	return filter, nil
}

func (filter *Filter) Snapshot() Dictionary {
	filter.mu.RLock()
	defer filter.mu.RUnlock()
	d := filter.dictionary
	d.Political = append([]string{}, d.Political...)
	d.Sexual = append([]string{}, d.Sexual...)
	d.Insults = append([]string{}, d.Insults...)
	d.Advertising = append([]string{}, d.Advertising...)
	d.Custom = append([]string{}, d.Custom...)
	return d
}

// Publish installs an already validated immutable dictionary after its durable
// transaction commits. It deliberately does not rewrite the legacy JSON file.
func (filter *Filter) Publish(next *Filter) {
	next.mu.RLock()
	terms, dictionary := next.terms, next.dictionary
	next.mu.RUnlock()
	filter.mu.Lock()
	filter.terms, filter.dictionary = terms, dictionary
	filter.mu.Unlock()
}

// Update commits the file before publishing the same dictionary to all chat
// and name-validation users of this Filter. Failed saves leave both unchanged.
func (filter *Filter) Update(dictionary Dictionary) error {
	next, err := New(dictionary)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(next.dictionary, "", "  ")
	if err != nil {
		return err
	}
	filter.mu.Lock()
	defer filter.mu.Unlock()
	if filter.path != "" {
		file, err := os.CreateTemp(filepath.Dir(filter.path), ".chat-filter-*.tmp")
		if err != nil {
			return fmt.Errorf("保存敏感词失败: %w", err)
		}
		defer os.Remove(file.Name())
		if _, err = file.Write(append(data, '\n')); err == nil {
			err = file.Sync()
		}
		closeErr := file.Close()
		if err == nil {
			err = closeErr
		}
		if err == nil {
			err = os.Rename(file.Name(), filter.path)
		}
		if err != nil {
			return fmt.Errorf("保存敏感词失败: %w", err)
		}
	}
	filter.terms, filter.dictionary = next.terms, next.dictionary
	return nil
}

// Mask replaces every character in every matched substring. It preserves all
// other characters, including spaces and punctuation, and also catches ASCII
// case variants such as VX/vx without widening Chinese word matches.
func (filter *Filter) Mask(message string) string {
	if filter == nil || message == "" {
		return message
	}
	filter.mu.RLock()
	defer filter.mu.RUnlock()
	if len(filter.terms) == 0 {
		return message
	}
	original := []rune(message)
	lower := make([]rune, len(original))
	masked := make([]bool, len(original))
	for index, char := range original {
		lower[index] = unicode.ToLower(char)
	}
	changed := false
	for _, term := range filter.terms {
		for start := 0; start+len(term) <= len(lower); start++ {
			matched := true
			for offset, char := range term {
				if lower[start+offset] != char {
					matched = false
					break
				}
			}
			if matched {
				changed = true
				for offset := range term {
					masked[start+offset] = true
				}
			}
		}
	}
	if !changed {
		return message
	}
	for index, hidden := range masked {
		if hidden {
			original[index] = '*'
		}
	}
	return string(original)
}

func (filter *Filter) ValidateName(name string) error {
	if filter.Mask(name) != name {
		return fmt.Errorf("名称含有不允许使用的词语")
	}
	return nil
}
