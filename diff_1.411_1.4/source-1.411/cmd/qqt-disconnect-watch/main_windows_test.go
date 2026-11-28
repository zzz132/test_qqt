//go:build windows

package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestSameInstallSingleInstanceAndRelease(t *testing.T) {
	root := fmt.Sprintf(`C:\qqt-diag-fixture-%d`, time.Now().UnixNano())
	release, err := acquireSingleInstance(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if release != nil {
			release()
		}
	}()
	duplicateRelease, err := acquireSingleInstance(strings.ToUpper(root))
	if duplicateRelease != nil {
		duplicateRelease()
		t.Fatal("duplicate monitor admitted for same install")
	}
	if err == nil || !strings.Contains(err.Error(), "已有掉线诊断") {
		t.Fatalf("duplicate must explain existing monitor: %v", err)
	}
	release()
	release = nil
	reacquired, err := acquireSingleInstance(root)
	if err != nil {
		t.Fatalf("released monitor mutex was leaked: %v", err)
	}
	reacquired()
}
