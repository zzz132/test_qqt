package accountauth

import (
	"strings"
	"testing"
)

func TestHelloContentVersionRoundTrip(t *testing.T) {
	for _, v := range []string{"", strings.Repeat("a", 64)} {
		m := Message{Type: MessageHello, UIN: 1000001, LauncherVersion: 7, ContentVersion: v}
		b, e := Marshal(m)
		if e != nil {
			t.Fatal(e)
		}
		got, e := Unmarshal(b)
		if e != nil || got.ContentVersion != m.ContentVersion || got.LauncherVersion != 7 || got.UIN != m.UIN {
			t.Fatalf("%+v %v", got, e)
		}
	}
}
