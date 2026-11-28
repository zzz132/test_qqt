package clientmodulepolicy

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestInspectionProgressCountsCompletedFilesAndRetry(t *testing.T) {
	root, p := fixturePolicy(t)
	for i := 0; i < 50; i++ {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("asset-%d.dat", i)), []byte("resource"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for pass := 0; pass < 2; pass++ {
		var reports []Progress
		ctx := WithProgress(t.Context(), func(p Progress) { reports = append(reports, p) })
		lease, err := p.check(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		lease.Close()
		if len(reports) < 2 || !reports[0].Discovering || reports[0].Checked != 0 {
			t.Fatalf("no fresh start: %+v", reports)
		}
		last := reports[len(reports)-1]
		if last.Discovering || last.Checked != 51 || last.Total != 51 {
			t.Fatalf("fabricated total: %+v", last)
		}
		checked, total := 0, 0
		for _, p := range reports {
			if p.Checked < checked || p.Total < total || p.Checked > p.Total {
				t.Fatalf("nonmonotonic %+v", reports)
			}
			checked, total = p.Checked, p.Total
		}
	}
}

func TestInspectionCancelledProgressNeverClaimsCompletion(t *testing.T) {
	root, p := fixturePolicy(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var reports []Progress
	ctx = WithProgress(ctx, func(p Progress) { reports = append(reports, p) })
	lease, err := p.checkWithInspector(ctx, root, func(ctx context.Context, j inspectionJob) (*os.File, int64, error) {
		cancel()
		<-ctx.Done()
		return nil, 0, &Failure{"inspection_incomplete", j.relative}
	})
	if err == nil || lease != nil {
		t.Fatal("cancelled inspection accepted")
	}
	for _, p := range reports {
		if !p.Discovering && p.Total > 0 && p.Checked == p.Total {
			t.Fatal("cancelled inspection reported complete")
		}
	}
}
