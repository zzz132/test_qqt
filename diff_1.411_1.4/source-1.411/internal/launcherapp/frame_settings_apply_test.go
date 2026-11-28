package launcherapp

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func writeFrameSettingsFixture(t *testing.T, gameConfig, devConfig string) (root, gamePath, devPath string) {
	t.Helper()
	root = t.TempDir()
	configDir := filepath.Join(root, "config")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatal(err)
	}
	gamePath = filepath.Join(configDir, "GameCFG.ini")
	devPath = filepath.Join(root, "devConfig.txt")
	if err := os.WriteFile(gamePath, []byte(gameConfig), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(devPath, []byte(devConfig), 0o644); err != nil {
		t.Fatal(err)
	}
	return root, gamePath, devPath
}

func readFrameSettingsFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestApplyClientFrameSettingsWritesSupportedRates(t *testing.T) {
	const gameConfig = "[options]\r\nlimitfps=60\r\nshowroomtrick=1\r\n\r\n[TimeLevel]\r\nt1=10\r\n"
	const devConfig = "class device:\r\n  fps= 0\r\n  openCount= 9\r\n  theme= classic\r\n"
	for _, maximumFPS := range []int{64, 128, 256} {
		t.Run(strconv.Itoa(maximumFPS), func(t *testing.T) {
			root, gamePath, devPath := writeFrameSettingsFixture(t, gameConfig, devConfig)
			if err := applyClientFrameSettings(root, maximumFPS, true); err != nil {
				t.Fatal(err)
			}
			wantGame := fmt.Sprintf("[options]\r\nlimitfps=%d\r\nshowroomtrick=1\r\n\r\n[TimeLevel]\r\nt1=10\r\n", maximumFPS)
			if got := string(readFrameSettingsFile(t, gamePath)); got != wantGame {
				t.Fatalf("updated GameCFG.ini = %q, want %q", got, wantGame)
			}
			wantDev := "class device:\r\n  fps= 1\r\n  openCount= 9\r\n  theme= classic\r\n"
			if got := string(readFrameSettingsFile(t, devPath)); got != wantDev {
				t.Fatalf("updated devConfig.txt = %q, want %q", got, wantDev)
			}
		})
	}
}

func TestApplyClientFrameSettingsWritesFPSVisibilityFalse(t *testing.T) {
	const devConfig = "class device:\r\n  fps= 1\r\n  openCount= 9\r\n"
	root, _, devPath := writeFrameSettingsFixture(t, "[options]\r\nlimitfps=128\r\nshowroomtrick=1\r\n", devConfig)
	if err := applyClientFrameSettings(root, 128, false); err != nil {
		t.Fatal(err)
	}
	wantDev := "class device:\r\n  fps= 0\r\n  openCount= 9\r\n"
	if got := string(readFrameSettingsFile(t, devPath)); got != wantDev {
		t.Fatalf("updated devConfig.txt = %q, want %q", got, wantDev)
	}
}

func TestApplyClientFrameSettingsRejectsUnsupportedRatesWithoutChangingFiles(t *testing.T) {
	const gameConfig = "[options]\r\nlimitfps=60\r\nshowroomtrick=1\r\n"
	const devConfig = "class device:\r\n  fps= 0\r\n  openCount= 9\r\n"
	for _, maximumFPS := range []int{45, 60, 144, 300, 0} {
		t.Run(strconv.Itoa(maximumFPS), func(t *testing.T) {
			root, gamePath, devPath := writeFrameSettingsFixture(t, gameConfig, devConfig)
			beforeGame := readFrameSettingsFile(t, gamePath)
			beforeDev := readFrameSettingsFile(t, devPath)
			err := applyClientFrameSettings(root, maximumFPS, true)
			if err == nil {
				t.Fatalf("maximumFPS=%d was accepted", maximumFPS)
			}
			if !strings.Contains(err.Error(), "64、128、256") {
				t.Fatalf("error %q does not name the supported rates", err)
			}
			if got := readFrameSettingsFile(t, gamePath); !bytes.Equal(beforeGame, got) {
				t.Fatalf("rejected rate changed GameCFG.ini = %q, want %q", got, beforeGame)
			}
			if got := readFrameSettingsFile(t, devPath); !bytes.Equal(beforeDev, got) {
				t.Fatalf("rejected rate changed devConfig.txt = %q, want %q", got, beforeDev)
			}
		})
	}
}

func TestEnsureNativeClientFrameRateKeepsSupportedValuesByteIdentical(t *testing.T) {
	for _, maximumFPS := range []int{64, 128, 256} {
		t.Run(strconv.Itoa(maximumFPS), func(t *testing.T) {
			input := fmt.Sprintf("[options]\r\nlimitfps=%d\nshowroomtrick=1\r\n\r\n[TimeLevel]\r\nlimitfps=144\r\nt1=10\r\n", maximumFPS)
			root, gamePath, _ := writeFrameSettingsFixture(t, input, "class device:\r\n  fps= 0\r\n")
			before := readFrameSettingsFile(t, gamePath)
			if err := ensureNativeClientFrameRate(root); err != nil {
				t.Fatal(err)
			}
			after := readFrameSettingsFile(t, gamePath)
			if !bytes.Equal(before, after) {
				t.Fatalf("valid [options] limitfps=%d changed bytes: %q -> %q", maximumFPS, before, after)
			}
			if !bytes.Contains(after, []byte("[TimeLevel]\r\nlimitfps=144\r\n")) {
				t.Fatalf("unrelated section changed: %q", after)
			}
		})
	}
}

func TestEnsureNativeClientFrameRateRewritesLegacyAndInvalidValues(t *testing.T) {
	cases := []struct {
		name     string
		value    string
		expected string
	}{
		{name: "legacy45", value: "45", expected: "128"},
		{name: "legacy60", value: "60", expected: "128"},
		{name: "legacy144", value: "144", expected: "128"},
		{name: "legacy300", value: "300", expected: "128"},
		{name: "invalidText", value: "abc", expected: "128"},
		{name: "unsupported1024", value: "1024", expected: "128"},
		{name: "zero", value: "0", expected: "128"},
		{name: "empty", value: "", expected: "128"},
		{name: "trailingComment", value: "144 ; legacy", expected: "128 ; legacy"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := fmt.Sprintf("[options]\r\nlimitfps=%s\nshowroomtrick=1\r\n\r\n[TimeLevel]\r\nlimitfps=144\r\nt1=10\r\n", tc.value)
			want := fmt.Sprintf("[options]\r\nlimitfps=%s\nshowroomtrick=1\r\n\r\n[TimeLevel]\r\nlimitfps=144\r\nt1=10\r\n", tc.expected)
			root, gamePath, _ := writeFrameSettingsFixture(t, input, "class device:\r\n  fps= 0\r\n")
			if err := ensureNativeClientFrameRate(root); err != nil {
				t.Fatal(err)
			}
			if got := string(readFrameSettingsFile(t, gamePath)); got != want {
				t.Fatalf("updated GameCFG.ini = %q, want %q", got, want)
			}
		})
	}
}

func TestEnsureNativeClientFrameRateAddsMissingOptionsKeyOnly(t *testing.T) {
	const input = "[options]\r\nshowroomtrick=1\r\n\r\n[TimeLevel]\r\nlimitfps=144\r\nt1=10\r\n"
	const want = "[options]\r\nshowroomtrick=1\r\nlimitfps=128\r\n\r\n[TimeLevel]\r\nlimitfps=144\r\nt1=10\r\n"
	root, gamePath, _ := writeFrameSettingsFixture(t, input, "class device:\r\n  fps= 0\r\n")
	if err := ensureNativeClientFrameRate(root); err != nil {
		t.Fatal(err)
	}
	got := string(readFrameSettingsFile(t, gamePath))
	if got != want {
		t.Fatalf("updated GameCFG.ini = %q, want %q", got, want)
	}
	if !strings.Contains(got, "[TimeLevel]\r\nlimitfps=144\r\n") {
		t.Fatalf("other section's limitfps changed: %q", got)
	}
}

func TestEnsureNativeClientFrameRateRejectsMissingConfigWithoutCreatingIt(t *testing.T) {
	root := t.TempDir()
	err := ensureNativeClientFrameRate(root)
	if err == nil {
		t.Fatal("missing GameCFG.ini was accepted")
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing config error = %v, want os.ErrNotExist", err)
	}
	path := filepath.Join(root, "config", "GameCFG.ini")
	if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("missing config was generated: stat error = %v", statErr)
	}
}

func TestEnsureNativeClientFrameRateRejectsConfigWithoutOptionsSection(t *testing.T) {
	const input = "[TimeLevel]\r\nlimitfps=144\r\nt1=10\r\n"
	root, gamePath, _ := writeFrameSettingsFixture(t, input, "class device:\r\n  fps= 0\r\n")
	err := ensureNativeClientFrameRate(root)
	if err == nil {
		t.Fatal("config without [options] was accepted")
	}
	if !strings.Contains(err.Error(), "[options]") {
		t.Fatalf("error %q does not name the missing section", err)
	}
	if got := string(readFrameSettingsFile(t, gamePath)); got != input {
		t.Fatalf("config without [options] changed: %q", got)
	}
}
func TestNativeStartupRetires512AndInputPump(t *testing.T) {
	for _, rate := range []int{64, 128, 256, 512} {
		root, path, _ := writeFrameSettingsFixture(t, fmt.Sprintf("[options]\r\nlimitfps=%d\r\n[Timing]\r\nlocal1024Enabled=1\r\nother=7\r\n", rate), "fps=1\r\n")
		if err := ensureNativeClientFrameRate(root); err != nil {
			t.Fatal(err)
		}
		want := rate
		if rate == 512 {
			want = 128
		}
		text := string(readFrameSettingsFile(t, path))
		if !strings.Contains(text, fmt.Sprintf("limitfps=%d\r\n", want)) || !strings.Contains(text, "local1024Enabled=1\r\nother=7") {
			t.Fatal(text)
		}
	}
}

func TestNativeStartupMigratesClockOffPreserving256AndPump(t *testing.T) {
	root, path, _ := writeFrameSettingsFixture(t, "[options]\r\nlimitfps=256\r\n[Timing]\r\nhighResolutionClock=0 ; legacy\r\nlocal1024Enabled=1\r\n", "fps=1\r\n")
	if err := ensureNativeClientFrameRate(root); err != nil {
		t.Fatal(err)
	}
	text := string(readFrameSettingsFile(t, path))
	for _, value := range []string{"limitfps=256", "highResolutionClock=1 ; legacy", "local1024Enabled=1"} {
		if !strings.Contains(text, value) {
			t.Fatal(text)
		}
	}
}
