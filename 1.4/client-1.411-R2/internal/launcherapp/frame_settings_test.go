package launcherapp

import (
	"bytes"
	"strconv"
	"testing"
)

func TestSupportedClientFrameRatesExcludeRetired512(t *testing.T) {
	for _, rate := range []int{64, 128, 256} {
		if !isSupportedClientFrameRate(rate) {
			t.Fatalf("rate %d must remain selectable", rate)
		}
	}
	for _, rate := range []int{0, 45, 60, 144, 300, 512, 1024} {
		if isSupportedClientFrameRate(rate) {
			t.Fatalf("rate %d must stay unsupported", rate)
		}
	}
	// The 512 selector is a display choice only: the optional pump is the
	// separate explicit switch, so a supported cap must never imply it.
	if defaultNativeClientFrameRate != 128 {
		t.Fatal("the missing-value fallback must use the 128 FPS release default")
	}
}

func TestEnsureOptionsLimitFPSKeepsEverySupportedChoice(t *testing.T) {
	for _, rate := range []int{64, 128, 256} {
		input := []byte("[options]\r\nlimitfps=" + strconv.Itoa(rate) + "\r\n[Timing]\r\nlocal1024Enabled=1\r\n")
		updated, changed, err := ensureOptionsLimitFPS(input, defaultNativeClientFrameRate)
		if err != nil || changed {
			t.Fatalf("rate %d: changed=%v err=%v", rate, changed, err)
		}
		if !bytes.Equal(updated, input) {
			t.Fatalf("rate %d rewrote a valid choice: %q", rate, updated)
		}
	}
}

func TestReplaceScalarSettingPreservesSurroundingConfiguration(t *testing.T) {
	input := []byte("[options]\r\nlimitfps=64\r\nnext=1\r\n")
	got, err := replaceScalarSetting(input, "limitfps", 128)
	if err != nil {
		t.Fatal(err)
	}
	want := []byte("[options]\r\nlimitfps=128\r\nnext=1\r\n")
	if !bytes.Equal(got, want) {
		t.Fatalf("updated config = %q, want %q", got, want)
	}

	device := []byte("class device:\r\n  fps= 0\r\n  openCount= 1\r\n")
	got, err = replaceScalarSetting(device, "fps", 1)
	if err != nil {
		t.Fatal(err)
	}
	want = []byte("class device:\r\n  fps= 1\r\n  openCount= 1\r\n")
	if !bytes.Equal(got, want) {
		t.Fatalf("updated device config = %q, want %q", got, want)
	}
}
