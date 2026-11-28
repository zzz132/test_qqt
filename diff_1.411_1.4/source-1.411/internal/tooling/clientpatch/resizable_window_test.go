package clientpatch

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStaticResizableWindowPatchIsIdempotent(t *testing.T) {
	source := filepath.Join("..", "..", "..", "build-assets", "client-no-tp", "Client.exe")
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "Client.exe")
	if err := os.WriteFile(target, data, 0o755); err != nil {
		t.Fatal(err)
	}
	patched, err := PatchStaticResizableWindow(target)
	if err != nil {
		t.Fatal(err)
	}
	if patched.AlreadyPatched || patched.BeforeSHA256 == patched.AfterSHA256 || len(patched.Sites) != 3 {
		t.Fatalf("first patch result = %+v", patched)
	}
	checked, err := CheckStaticResizableWindow(target)
	if err != nil || !checked.AlreadyPatched || checked.BeforeSHA256 != patched.AfterSHA256 {
		t.Fatalf("check result = %+v err=%v", checked, err)
	}
	again, err := PatchStaticResizableWindow(target)
	if err != nil || !again.AlreadyPatched || again.BeforeSHA256 != again.AfterSHA256 {
		t.Fatalf("second patch result = %+v err=%v", again, err)
	}
}
