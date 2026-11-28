//go:build windows

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"
)

func fixture(t *testing.T) (string, string, Plan) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "install")
	payload := filepath.Join(t.TempDir(), "payload")
	put := func(p, s string) {
		t.Helper()
		if e := os.MkdirAll(filepath.Dir(p), 0755); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(p, []byte(s), 0644); e != nil {
			t.Fatal(e)
		}
	}
	put(filepath.Join(root, "runtime/client-patched/Client.exe"), "binary")
	h, _ := hash(filepath.Join(root, "runtime/client-patched/Client.exe"))
	plan := Plan{Source: "reviewed-source", Client: h, OldIndex: "old-index", NewIndex: "new-index"}
	for rel := range dataPaths {
		put(filepath.Join(root, rel), "old")
		old, _ := hash(filepath.Join(root, rel))
		put(filepath.Join(payload, "files", rel), "new")
		n, _ := hash(filepath.Join(payload, "files", rel))
		plan.Files = append(plan.Files, Row{Path: rel, SHA: n, Bytes: 3, Allowed: []string{old, n}})
	}
	rel := obsoletePath
	put(filepath.Join(root, rel), "obsolete")
	old, _ := hash(filepath.Join(root, rel))
	plan.Obsolete = []Row{{Path: rel, SHA: "b6d325a0f937a3619f1d4688dec628e4445438862a9bd095238abb5f13b0f314"}}
	_ = old
	os.Remove(filepath.Join(root, rel))
	put(filepath.Join(root, "release-manifest.json"), `{"files":[],"feature_sources":{"login_art_15":"keep-login"},"source_revision":"keep-binary","large_integer":9007199254740993,"display_art_profile":{"master_index_sha256":"old-index"},"source_index_sha256":"old-index"}`)
	for _, rel := range []string{"runtime/patches/dot-hd-assets.json", "runtime/patches/client-clear-scale.json"} {
		put(filepath.Join(root, rel), `{"index_sha256":"old-index","approved_15x_index_sha256":"old-index","source_index_sha256":"old-index","before_sha256":"old-index","source_revision":"keep-renderer","login_art":{"source_revision":"keep-login"}}`)
	}
	put(filepath.Join(root, "runtime/client-patched/config/HDUI.ini"), "private preference")
	b, _ := json.Marshal(plan)
	put(filepath.Join(payload, "plan.json"), string(b))
	return root, payload, plan
}

func TestCommitSharingViolationRollsBackAllBytes(t *testing.T) {
	for attempt := 0; attempt < 5; attempt++ {
		root, payload, plan := fixture(t)
		for i := range plan.Files {
			if plan.Files[i].Path == "runtime/client-patched/res/qqt-hd/pixels/cb1b0ab85cfaec9d554cde0746c015587e15d5798c2282d0657419a0c5aa2402.bin" {
				os.Remove(filepath.Join(root, plan.Files[i].Path))
				plan.Files[i].Allowed = append(plan.Files[i].Allowed, "missing")
			}
		}
		raw, e := json.Marshal(plan)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(filepath.Join(payload, "plan.json"), raw, 0644); e != nil {
			t.Fatal(e)
		}
		snapshot := func() map[string]string {
			t.Helper()
			result := map[string]string{}
			if e := filepath.WalkDir(root, func(p string, d os.DirEntry, e error) error {
				if e != nil {
					return e
				}
				if !d.IsDir() {
					rel, e := filepath.Rel(root, p)
					if e != nil {
						return e
					}
					h, e := hash(p)
					if e != nil {
						return e
					}
					result[rel] = h
				}
				return nil
			}); e != nil {
				t.Fatal(e)
			}
			return result
		}
		before := snapshot()
		locked := filepath.Join(root, "release-manifest.json")
		name, e := syscall.UTF16PtrFromString(locked)
		if e != nil {
			t.Fatal(e)
		}
		handle, e := syscall.CreateFile(name, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
		if e != nil {
			t.Fatal(e)
		}
		failure := run(root, payload, true)
		after := snapshot()
		syscall.CloseHandle(handle)
		if failure == nil {
			t.Fatal("accepted a destination locked against rename/delete")
		}
		if !reflect.DeepEqual(before, after) {
			t.Fatalf("rollback changed files: before=%v after=%v err=%v", before, after, failure)
		}
		t.Logf("attempt %d: sharing violation rejected; complete path/SHA snapshot unchanged, no new plane/temp/backup", attempt+1)
	}
}

func TestApplyReplayPreservesVersionProvenanceAndPreference(t *testing.T) {
	root, payload, plan := fixture(t)
	if e := run(root, payload, true); e != nil {
		t.Fatal(e)
	}
	for _, r := range plan.Files {
		h, e := hash(filepath.Join(root, r.Path))
		if e != nil || h != r.SHA {
			t.Fatalf("file %s", r.Path)
		}
	}
	if _, e := os.Stat(filepath.Join(root, plan.Obsolete[0].Path)); !os.IsNotExist(e) {
		t.Fatal("obsolete survived")
	}
	m, e := readJSON(filepath.Join(root, "release-manifest.json"))
	if e != nil {
		t.Fatal(e)
	}
	if m["source_revision"] != "keep-binary" || m["source_index_sha256"] != "old-index" || m["large_integer"] != json.Number("9007199254740993") {
		t.Fatalf("metadata changed: %+v", m)
	}
	if m["feature_sources"].(map[string]interface{})["login_art_15"] != "keep-login" {
		t.Fatal("login provenance lost")
	}
	before, _ := os.ReadFile(filepath.Join(root, "release-manifest.json"))
	if e = run(root, payload, true); e != nil {
		t.Fatal(e)
	}
	after, _ := os.ReadFile(filepath.Join(root, "release-manifest.json"))
	if string(before) != string(after) {
		t.Fatal("replay not idempotent")
	}
	b, _ := os.ReadFile(filepath.Join(root, "runtime/client-patched/config/HDUI.ini"))
	if string(b) != "private preference" {
		t.Fatal("preference changed")
	}
	patch, e := readJSON(filepath.Join(root, "runtime/patches/dot-hd-assets.json"))
	if e != nil {
		t.Fatal(e)
	}
	if patch["index_sha256"] != "new-index" || patch["source_index_sha256"] != "old-index" || patch["before_sha256"] != "old-index" || patch["source_revision"] != "keep-renderer" {
		t.Fatalf("patch provenance changed: %+v", patch)
	}
}

func TestUnknownDataRejectedBeforeAnyMutation(t *testing.T) {
	root, payload, plan := fixture(t)
	path := filepath.Join(root, plan.Files[3].Path)
	if e := os.WriteFile(path, []byte("unknown"), 0644); e != nil {
		t.Fatal(e)
	}
	before, _ := os.ReadFile(filepath.Join(root, "release-manifest.json"))
	if e := run(root, payload, true); e == nil {
		t.Fatal("unknown input accepted")
	}
	after, _ := os.ReadFile(filepath.Join(root, "release-manifest.json"))
	if string(before) != string(after) {
		t.Fatal("metadata changed before rejection")
	}
	h, _ := hash(filepath.Join(root, plan.Files[0].Path))
	if h == plan.Files[0].SHA {
		t.Fatal("data changed before rejection")
	}
}

func TestExactDataPathWhitelistAndUnsafePaths(t *testing.T) {
	root, payload, plan := fixture(t)
	for _, rel := range []string{"C:/Windows/test", "runtime/client-patched/data/object.pkg:stream", "runtime\\client-patched\\data\\object.pkg", "../outside", "/absolute"} {
		if _, e := safe(root, rel); e == nil {
			t.Fatalf("unsafe accepted %q", rel)
		}
	}
	plan.Files[0].Path = "runtime/client-patched/HDUI.ini"
	b, _ := json.Marshal(plan)
	if e := os.WriteFile(filepath.Join(payload, "plan.json"), b, 0644); e != nil {
		t.Fatal(e)
	}
	if e := run(root, payload, false); e == nil {
		t.Fatal("non-whitelisted preference path accepted")
	}
}
