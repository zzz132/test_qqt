package chatfilter

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestBuiltinMatchesPreviouslyPackagedClientVocabulary(t *testing.T) {
	data, err := os.ReadFile("../../../configs/chat-filter.json")
	if err != nil {
		t.Fatal(err)
	}
	var original Dictionary
	if err := json.Unmarshal(data, &original); err != nil {
		t.Fatal(err)
	}
	original.Custom = nil
	if !reflect.DeepEqual(Builtin(), original) {
		t.Fatal("server fixed list differs from the original packaged client list")
	}
}

func TestMaskMatchesContainedTermsAndPreservesOrdinaryChat(t *testing.T) {
	filter, err := New(Dictionary{Insults: []string{"傻逼", "草泥马"}, Advertising: []string{"vx", "卖号"}})
	if err != nil {
		t.Fatal(err)
	}
	for input, want := range map[string]string{
		"你好，别说傻逼，VX卖号也不行": "你好，别说**，****也不行",
		"今天买了西瓜，明天去冒险":    "今天买了西瓜，明天去冒险",
		"草泥马和傻逼":          "***和**",
	} {
		if got := filter.Mask(input); got != want {
			t.Errorf("Mask(%q) = %q, want %q", input, got, want)
		}
	}
	if err := filter.ValidateName("糖果家族"); err != nil {
		t.Fatal(err)
	}
	if err := filter.ValidateName("卖号家族"); err == nil {
		t.Fatal("blocked family name was accepted")
	}
}

func TestLiveDictionaryUpdatesAreDurableAndIsolated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat-filter.json")
	filter, err := LoadOrDefault(path)
	if err != nil {
		t.Fatal(err)
	}
	dictionary := Dictionary{Custom: []string{" 测试词 ", "VX", "vx", "测试词条"}}
	if err := filter.Update(dictionary); err != nil {
		t.Fatal(err)
	}
	dictionary.Custom[0] = "外部修改"
	snapshot := filter.Snapshot()
	if len(snapshot.Custom) != 2 {
		t.Fatalf("deduplicated snapshot = %+v", snapshot)
	}
	snapshot.Custom[0] = "外部修改"
	if got := filter.Mask("测试词条，vX正常"); got != "****，**正常" {
		t.Fatalf("mask = %q", got)
	}
	before, _ := os.ReadFile(path)
	if err := filter.Update(Dictionary{Custom: []string{" "}}); err == nil {
		t.Fatal("invalid dictionary accepted")
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("invalid update changed durable dictionary")
	}
	// Replacing the destination with a directory forces an actual persistence
	// failure; the running filter must not claim that the new terms are active.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := filter.Update(Dictionary{Custom: []string{"新词条"}}); err == nil {
		t.Fatal("failed save reported success")
	}
	if filter.Mask("测试词") != "***" || filter.Mask("新词条") != "新词条" {
		t.Fatal("failed save changed running filter")
	}
}

func TestBuiltinDictionarySurvivesGMUpdatesAndLegacyMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat-filter.json")
	if err := os.WriteFile(path, []byte(`{"advertising":["新增广告词"],"custom":["自定义词"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	filter, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(filter.Snapshot().Custom) != 2 {
		t.Fatal("legacy additions not migrated")
	}
	for _, category := range [][]string{Builtin().Political, Builtin().Sexual, Builtin().Insults, Builtin().Advertising} {
		for _, word := range category {
			if filter.Mask(word) == word {
				t.Errorf("original client word missing: %q", word)
			}
		}
	}
	if err := filter.Update(Dictionary{}); err != nil {
		t.Fatal(err)
	}
	if len(filter.Snapshot().Custom) != 0 || filter.Mask("新增广告词自定义词") != "新增广告词自定义词" {
		t.Fatal("custom words not removed")
	}
	reloaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Mask("微信裸聊") != "****" {
		t.Fatal("fixed dictionary was deleted by GM update/restart")
	}
	baseline := Builtin()
	baseline.Advertising[0] = "外部修改"
	if Builtin().Advertising[0] == "外部修改" {
		t.Fatal("fixed dictionary leaked mutable slices")
	}
}

func TestConcurrentDictionaryUpdateAndChat(t *testing.T) {
	filter, err := New(Dictionary{Custom: []string{"共同词"}})
	if err != nil {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	for worker := 0; worker < 4; worker++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for i := 0; i < 100; i++ {
				if got := filter.Mask("共同词正常"); got != "***正常" {
					t.Errorf("concurrent mask = %q", got)
				}
				if filter.ValidateName("共同词") == nil {
					t.Error("concurrent name validation missed a term")
				}
				filter.Snapshot()
			}
		}()
	}
	for i := 0; i < 50; i++ {
		if err := filter.Update(Dictionary{Custom: []string{"共同词", "新增词"}}); err != nil {
			t.Fatal(err)
		}
	}
	workers.Wait()
}

func TestSingleCharacterTermsLoadMaskAndPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat-filter.json")
	if err := os.WriteFile(path, []byte(`{"insults":["笨"],"custom":["A","a"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	filter, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(filter.Snapshot().Custom) != 2 {
		t.Fatal("single-letter terms were not deduplicated case-insensitively")
	}
	if err := filter.Update(filter.Snapshot()); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	for input, want := range map[string]string{
		"笨": "*", "A/a": "*/*", "笨笨AbCa": "***bC*",
		"Banana": "B*n*n*", "正常聊天": "正常聊天",
	} {
		if got := reloaded.Mask(input); got != want {
			t.Errorf("Mask(%q) = %q, want %q", input, got, want)
		}
	}
	if reloaded.ValidateName("玩家A") == nil || reloaded.ValidateName("笨玩家") == nil {
		t.Fatal("single-character terms did not apply to name validation")
	}
}

func TestDictionaryTermLengthBoundaries(t *testing.T) {
	for _, word := range []string{"字", "a", strings.Repeat("字", 64)} {
		if _, err := New(Dictionary{Custom: []string{word}}); err != nil {
			t.Errorf("valid term %q rejected: %v", word, err)
		}
	}
	for _, word := range []string{"", " \t ", strings.Repeat("字", 65), "换\n行", "换\r行", "\x00"} {
		if _, err := New(Dictionary{Custom: []string{word}}); err == nil {
			t.Errorf("invalid term %q accepted", word)
		}
	}
}
