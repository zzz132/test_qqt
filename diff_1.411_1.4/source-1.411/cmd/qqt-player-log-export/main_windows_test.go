//go:build windows

package main

import (
	"qqtang/internal/playerdiagnostics"
	"strings"
	"testing"
)

func TestCompletionPopupNamesArchiveAndRecipient(t *testing.T) {
	message := completionMessage(playerdiagnostics.Result{Archive: "C:\\Export\\player.zip", Processes: 1})
	if !strings.Contains(message, "C:\\Export\\player.zip") || !strings.Contains(message, "请将这份文件发给：924162422-海豚") {
		t.Fatalf("popup text %q", message)
	}
}
