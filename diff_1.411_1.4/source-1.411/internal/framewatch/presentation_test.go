package framewatch

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const presentHeader = "Application,ProcessID,SwapChainAddress,Runtime,SyncInterval,PresentFlags,Dropped,TimeInSeconds,msInPresentAPI,msBetweenPresents,AllowsTearing,PresentMode,msUntilRenderComplete,msUntilDisplayed,msBetweenDisplayChange,msUntilRenderStart,msGPUActive,QPCTime\n"

func presentRow(pid int, chain, dropped string, qpc int, interval string) string {
	return fmt.Sprintf("Client.exe,%d,%s,D3D9,0,0,%s,1.0,0.1,%s,0,Composed: Copy with GPU GDI,1,2,%s,0.1,0.2,%d\n", pid, chain, dropped, interval, interval, qpc)
}

func TestPresentationTimelineAndDisplayCoverage(t *testing.T) {
	input := presentHeader + presentRow(42, "0xABCD", "0", 1000, "16.7") + presentRow(42, "0xABCD", "1", 1100, "100") + presentRow(42, "0xDCBA", "0", 1200, "200")
	var out bytes.Buffer
	s, e := parsePresentation(strings.NewReader(input), &out, 42, 900, 1000)
	if e != nil || s.Frames != 3 || s.DisplayRows != 2 || s.Chains != 2 {
		t.Fatalf("%+v %v", s, e)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	var a, b PresentationFrame
	if json.Unmarshal([]byte(lines[0]), &a) != nil || json.Unmarshal([]byte(lines[1]), &b) != nil {
		t.Fatal("invalid JSON")
	}
	if a.Second != .1 || a.Chain != 1 || a.BetweenDisplaysMS == nil || *a.BetweenDisplaysMS != 16.7 || b.BetweenDisplaysMS != nil || !b.NotDisplayed {
		t.Fatalf("%+v %+v", a, b)
	}
	for _, secret := range []string{"Client.exe", "ABCD", "DCBA", "ProcessID", "SwapChainAddress", "QPCTime"} {
		if strings.Contains(out.String(), secret) {
			t.Fatal("identity leaked", secret)
		}
	}
}

func TestPresentationRejectsUnrelatedRowsAndPreCapture(t *testing.T) {
	in := presentHeader + presentRow(99, "0xABCD", "0", 1100, "16.7") + presentRow(42, "0xABCD", "0", 899, "16.7")
	var out bytes.Buffer
	s, e := parsePresentation(strings.NewReader(in), &out, 42, 900, 1000)
	if e != nil || s.Frames != 0 || s.DisplayRows != 0 || s.ForeignRows != 1 || s.Status != "未取得" || out.Len() != 0 {
		t.Fatalf("%+v %v", s, e)
	}
}

func TestPresentationMissingDataIsNeverZeroFPS(t *testing.T) {
	for _, in := range []string{"", presentHeader, presentHeader + presentRow(42, "0xA", "1", 1000, "16.7")} {
		var out bytes.Buffer
		s, e := parsePresentation(strings.NewReader(in), &out, 42, 900, 1000)
		if e != nil || s.DisplayRows != 0 || strings.Contains(s.Status, "0") || strings.Contains(s.Status, "显示间隔") {
			t.Fatalf("%+v %v", s, e)
		}
	}
}

func TestPresentationMalformedStreamAndMetricRejection(t *testing.T) {
	good := presentHeader + presentRow(42, "0xA", "0", 1000, "16.7")
	for name, in := range map[string]string{
		"missing header": "secret data\n",
		"missing metric": strings.Replace(good, "msGPUActive", "unexpected", 1),
		"duplicate":      strings.Replace(good, "msGPUActive", "QPCTime", 1),
		"NaN":            strings.ReplaceAll(good, "16.7", "NaN"),
		"infinite":       strings.ReplaceAll(good, "16.7", "Inf"),
		"negative":       strings.ReplaceAll(good, "16.7", "-1"),
		"incomplete":     good + "Client.exe,42\n",
		"untrusted mode": strings.Replace(good, "Composed: Copy with GPU GDI", "private path", 1),
		"wrong name":     strings.Replace(good, "Client.exe", "Other.exe", 1),
		"oversized line": good + strings.Repeat("x", 8193),
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			if _, e := parsePresentation(strings.NewReader(in), &out, 42, 900, 1000); e == nil {
				t.Fatal("accepted malformed stream")
			}
		})
	}
}

func TestPresentationChainLimit(t *testing.T) {
	var in strings.Builder
	in.WriteString(presentHeader)
	for i := 0; i < 65; i++ {
		in.WriteString(presentRow(42, fmt.Sprintf("0x%X", i), "0", 1000+i, "16.7"))
	}
	var out bytes.Buffer
	s, e := parsePresentation(strings.NewReader(in.String()), &out, 42, 900, 1000)
	if e == nil || s.Frames != 64 || s.Chains != 64 {
		t.Fatalf("%+v %v", s, e)
	}
}

func TestLegacyRuntimeDoesNotInventAPITiming(t *testing.T) {
	in := presentHeader + strings.Replace(presentRow(42, "0xA", "0", 1000, "150"), "D3D9", "Other", 1)
	var out bytes.Buffer
	s, e := parsePresentation(strings.NewReader(in), &out, 42, 900, 1000)
	if e != nil || s.Frames != 1 {
		t.Fatalf("%+v %v", s, e)
	}
	var f PresentationFrame
	if e = json.Unmarshal(out.Bytes(), &f); e != nil {
		t.Fatal(e)
	}
	if f.InPresentMS != nil || f.BetweenPresentsMS != 150 || f.BetweenDisplaysMS == nil {
		t.Fatal("legacy kernel timestamp was promoted to API timing")
	}
}
