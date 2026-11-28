//go:build windows

package clientmodulepolicy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func createOwnedPolicyJunction(path, target string) error {
	output, err := exec.Command("cmd", "/c", "mklink", "/J", path, target).CombinedOutput()
	if err != nil {
		return fmt.Errorf("owned junction prerequisite: %w: %s", err, output)
	}
	return nil
}

// Same exact body compiles on0ae and candidate. Every path belongs to this
// test's TempDirs. No process/module enumeration or executable loading occurs.
// The external hardlink deliberately has the same identity+hash, so a
// post-open SameFile check cannot mask the old ancestor-junction escape.
func TestModulePolicyAncestorSwapCannotAcceptExternalHardlink(t *testing.T) {
	root, policy := fixturePolicy(t)
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(sub, "approved.dll")
	if err := os.Rename(filepath.Join(root, "approved.dll"), original); err != nil {
		t.Fatal(err)
	}
	e := policy.entries["approved.dll"]
	delete(policy.entries, "approved.dll")
	e.Path = "sub/approved.dll"
	policy.entries[e.Path] = e
	externalRoot := t.TempDir()
	external := filepath.Join(externalRoot, "approved.dll")
	if err := os.Link(original, external); err != nil {
		t.Fatalf("owned same-volume hardlink prerequisite: %v", err)
	}
	a, err := os.Lstat(original)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.Lstat(external)
	if err != nil || !os.SameFile(a, b) {
		t.Fatalf("same-object counterexample prerequisite: %v", err)
	}
	retained := filepath.Join(t.TempDir(), "retained-original-sub")
	var once sync.Once
	var setupErr error
	var mutated atomic.Int32
	inspect := func(ctx context.Context, job inspectionJob) (*os.File, int64, error) {
		if job.relative == e.Path {
			once.Do(func() {
				if setupErr = os.Rename(sub, retained); setupErr != nil {
					return
				}
				setupErr = createOwnedPolicyJunction(sub, externalRoot)
				if setupErr == nil {
					mutated.Store(1)
				}
			})
			if setupErr != nil {
				return nil, 0, setupErr
			}
		}
		return policy.inspectFile(ctx, job)
	}
	lease, err := policy.checkWithInspector(context.Background(), root, inspect)
	if lease != nil {
		lease.Close()
	}
	if setupErr != nil || mutated.Load() != 1 {
		t.Fatalf("mutation prerequisite did not execute; not a product verdict: %v", setupErr)
	}
	if err == nil || lease != nil {
		t.Fatal("ancestor-junction path escaped installation root and still obtained a strict accepting lease")
	}
	var failure *Failure
	if !errors.As(err, &failure) || failure.Reason != "read_unavailable" {
		t.Fatalf("worker did not refuse before external open: %v", err)
	}
	// Remove only the owned junction entry, never its target. Restore the
	// original directory and prove the same required-module policy still works.
	if err := os.Remove(sub); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(retained, sub); err != nil {
		t.Fatal(err)
	}
	retry, err := policy.check(context.Background(), root)
	if err != nil {
		t.Fatalf("normal retry changed required-module policy: %v", err)
	}
	defer retry.Close()
	if retry.ModulesChecked != 1 || retry.BytesHashed != e.Size {
		t.Fatalf("retry is not a complete strict lease: %+v", retry)
	}
}

func TestModulePolicyAnchoredWalkerDoesNotVisitExternalJunction(t *testing.T) {
	root, policy := fixturePolicy(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "outside-sentinel.dll"), harmlessImage(), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "redirect")
	if err := createOwnedPolicyJunction(link, outside); err != nil {
		t.Fatalf("owned prerequisite unavailable; traversal guard has NOT RUN: %v", err)
	}
	defer os.Remove(link)
	var outsideJobs atomic.Int32
	lease, err := policy.checkWithInspector(context.Background(), root,
		func(ctx context.Context, job inspectionJob) (*os.File, int64, error) {
			if strings.HasPrefix(job.relative, "redirect/") || strings.Contains(job.relative, "outside-sentinel") {
				outsideJobs.Add(1)
				return nil, 0, errors.New("walker entered an external owned fixture")
			}
			return policy.inspectFile(ctx, job)
		})
	if lease != nil {
		lease.Close()
	}
	var failure *Failure
	if !errors.As(err, &failure) || failure.Reason != "linked_entry" || outsideJobs.Load() != 0 {
		t.Fatalf("outside tree was visited or static reparse guard changed: err=%v outside_jobs=%d", err, outsideJobs.Load())
	}
}

func TestModulePolicyWorkerUsesHeldRootNotAbsoluteJobPath(t *testing.T) {
	root, policy := fixturePolicy(t)
	outside := filepath.Join(t.TempDir(), "approved.dll")
	if err := os.WriteFile(outside, harmlessImage(), 0600); err != nil {
		t.Fatal(err)
	}
	var changed atomic.Int32
	lease, err := policy.checkWithInspector(context.Background(), root,
		func(ctx context.Context, job inspectionJob) (*os.File, int64, error) {
			if job.relative == "approved.dll" {
				job.path = outside // diagnostic text must not choose the I/O object
				changed.Add(1)
			}
			return policy.inspectFile(ctx, job)
		})
	if err != nil || lease == nil {
		t.Fatalf("relative required identity was not used: %v", err)
	}
	defer lease.Close()
	if changed.Load() != 1 || lease.ModulesChecked != 1 || lease.BytesHashed != 256 {
		t.Fatalf("required-module positive control did not execute: changed=%d lease=%+v", changed.Load(), lease)
	}
}

func TestModulePolicyHdPixelMediaStillRejectsJunction(t *testing.T) {
	root, policy := fixturePolicy(t)
	dir := filepath.Join(root, filepath.FromSlash(hdPixelsDir))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	link := filepath.Join(dir, hdPixelName(1))
	if err := createOwnedPolicyJunction(link, outside); err != nil {
		t.Fatalf("owned junction prerequisite unavailable; HD media reparse guard has NOT RUN: %v", err)
	}
	defer os.Remove(link)
	wantFailure(t, policy, root, "linked_entry")
}

func TestModulePolicyMediaNameStillRejectsJunction(t *testing.T) {
	root, policy := fixturePolicy(t)
	outside := t.TempDir()
	link := filepath.Join(root, "media.png")
	if err := createOwnedPolicyJunction(link, outside); err != nil {
		t.Fatalf("owned junction prerequisite unavailable; media reparse guard has NOT RUN: %v", err)
	}
	defer os.Remove(link)
	wantFailure(t, policy, root, "linked_entry")
}
