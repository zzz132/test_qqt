package clientmodulepolicy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestModulePolicySlowResourcesCompleteWithoutSkippingFiles(t *testing.T) {
	root, p := fixturePolicy(t)
	for i := 0; i < 64; i++ {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("resource-%03d.dat", i)), make([]byte, 128), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var active, peak, checked atomic.Int32
	inspect := func(ctx context.Context, job inspectionJob) (*os.File, int64, error) {
		n := active.Add(1)
		defer active.Add(-1)
		for prior := peak.Load(); n > prior; prior = peak.Load() {
			if peak.CompareAndSwap(prior, n) {
				break
			}
		}
		select {
		case <-time.After(8 * time.Millisecond):
		case <-ctx.Done():
			return nil, 0, &Failure{"inspection_incomplete", job.relative}
		}
		checked.Add(1)
		return p.inspectFile(ctx, job)
	}
	// Serial I/O needs at least 520ms. This deadline still leaves substantial
	// scheduling headroom for a complete bounded parallel scan.
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	l, err := p.checkWithInspector(ctx, root, inspect)
	if err != nil {
		t.Fatal("valid installation timed out on slow resource reads:", err)
	}
	defer l.Close()
	if checked.Load() != 65 || l.FilesChecked != 65 || l.ModulesChecked != 1 || peak.Load() < 2 || peak.Load() > inspectionWorkers {
		t.Fatalf("scan skipped files or did not bound I/O: checked=%d peak=%d lease=%+v", checked.Load(), peak.Load(), l)
	}
}

func TestModulePolicySlowScanStillRejectsRenamedImage(t *testing.T) {
	root, p := fixturePolicy(t)
	for i := 0; i < 20; i++ {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("data-%03d.dat", i)), make([]byte, 128), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "zzz-resource.data"), harmlessImage(), 0600); err != nil {
		t.Fatal(err)
	}
	l, err := p.check(context.Background(), root)
	var failure *Failure
	if l != nil || !errors.As(err, &failure) || failure.Reason != "unapproved_module" {
		t.Fatalf("late renamed executable was accepted: lease=%v err=%v", l, err)
	}
}

func TestModulePolicyCancellationWaitsForReadersAndNeverAccepts(t *testing.T) {
	root, p := fixturePolicy(t)
	for i := 0; i < 8; i++ {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("data-%03d.dat", i)), make([]byte, 128), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var active atomic.Int32
	inspect := func(ctx context.Context, job inspectionJob) (*os.File, int64, error) {
		active.Add(1)
		defer active.Add(-1)
		<-ctx.Done()
		return nil, 0, &Failure{"inspection_incomplete", job.relative}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	l, err := p.checkWithInspector(ctx, root, inspect)
	var failure *Failure
	if l != nil || !errors.As(err, &failure) || failure.Reason != "inspection_incomplete" || active.Load() != 0 {
		t.Fatalf("incomplete scan accepted or left active readers: lease=%v err=%v readers=%d", l, err, active.Load())
	}
}

func TestModulePolicyIncompleteMessageDoesNotClaimModuleWasChanged(t *testing.T) {
	message := (&Failure{"inspection_incomplete", "."}).Error()
	if strings.Contains(message, "模块校验未通过") || !strings.Contains(message, "检查未完成") {
		t.Fatal("unfinished scan is still described as a module integrity failure:", message)
	}
}
