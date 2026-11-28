//go:build windows

package launcherapp

import "testing"

func TestOwnedProcessDiscoveryFiltersBeforePathQuery(t *testing.T) {
	for _, tc := range []struct {
		name, expected string
		want           bool
	}{
		{"LeagueClient.exe", `E:\QQTang\runtime\bin\qqt-server-local.exe`, false},
		{"360hao.exe", `E:\QQTang\runtime\bin\qqt-server-local.exe`, false},
		{"chrome.exe", `E:\QQTang\runtime\client-patched\Client.exe`, false},
		{"qqt-server-local.exe", `E:\QQTang\runtime\bin\qqt-server-local.exe`, true},
		{"CLIENT.EXE", `E:\QQTang\runtime\client-patched\Client.exe`, true},
		{"Client.exe", "", false},
	} {
		if got := managedProcessNameMatches(tc.name, tc.expected); got != tc.want {
			t.Errorf("candidate %q expected %q: %v", tc.name, tc.expected, got)
		}
	}
}
