package clientpatch

import (
	"bytes"
	"fmt"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func TestSTLoginMessageSectionContainsExactlyTheOriginalCodes(t *testing.T) {
	payload, err := buildSTLoginMessageSection(0xd64000)
	if err != nil {
		t.Fatal(err)
	}
	records := payload[len(payload)-4*stLoginMessageBytes:]
	for index, code := range []int{7, 8, 9, 10} {
		record := records[index*stLoginMessageBytes : (index+1)*stLoginMessageBytes]
		terminator := bytes.IndexByte(record, 0)
		if terminator <= 0 || !allZero(record[terminator:]) {
			t.Fatalf("ST-%02d record is not terminated and zero padded", code)
		}
		message, err := simplifiedchinese.GBK.NewDecoder().Bytes(record[:terminator])
		if err != nil {
			t.Fatal(err)
		}
		want := fmt.Sprintf("登录组件取凭证失败（ST-%02d）。\n请退出QQ堂重试，若仍失败请反馈此错误码。", code)
		if string(message) != want {
			t.Errorf("error code %d renders %q, want %q", code, message, want)
		}
	}
}

func TestSTLoginDetailsRejectUnreviewedBinaries(t *testing.T) {
	if _, err := BuildSTLoginErrorDetails([]byte("unexpected client")); err == nil {
		t.Fatal("unreviewed binary was accepted")
	}
}
