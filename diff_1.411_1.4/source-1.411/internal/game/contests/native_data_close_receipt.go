package contests

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
)

var ErrNativeDataCloseUntrusted = errors.New("native journal successful close provenance required")

// NativeDataCloseReceipt is a process-local capability, not archive metadata or
// native authenticity proof. Only a successful SealRunWithReceipt can issue it.
// Keep its original pointer for retries; value copies and deserialization cannot
// create another valid capability. Unsafe/private-field mutation attacks inside
// the process are outside this API's trust boundary.
type NativeDataCloseReceipt struct {
	self        *NativeDataCloseReceipt
	issuer      *nativeDataCloseIssuer
	root        string
	id          string
	manifestSHA string
	reportJSON  string
}

// An issuer is created only after the original run returns a successful close.
// It is immutable after publication and does not retain the run's stage buffers.
type nativeDataCloseIssuer struct {
	receipt *NativeDataCloseReceipt
}

func (*NativeDataCloseReceipt) MarshalJSON() ([]byte, error) {
	return nil, ErrNativeDataCloseUntrusted
}

func (*NativeDataCloseReceipt) UnmarshalJSON([]byte) error {
	return ErrNativeDataCloseUntrusted
}

func nativeDataCanonicalRoot(root string) (string, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

// SealRunWithReceipt retains the ordinary report/error contract. A receipt is
// returned only to a non-cancelled caller observing this live run's successful
// immutable close, including native coverage and an actual published-file SHA.
// ReadNativeDataRun and startup discovery have no capability-issuing path.
func (r *NativeDataRun) SealRunWithReceipt(ctx context.Context, outcome string, expectedStages uint32) (NativeDataRunReport, *NativeDataCloseReceipt, error) {
	if r == nil || r.self != r {
		return NativeDataRunReport{}, nil, ErrNativeDataCloseUntrusted
	}
	if err := ctx.Err(); err != nil {
		r.recordFailure(err)
	}
	report, err := r.SealRun(ctx, outcome, expectedStages)
	if err != nil {
		return report, nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return report, nil, err
	}
	if r.closeError != nil || !r.finalized || !r.report.NativeDataComplete || r.report.ManifestSHA256 == "" {
		return report, nil, ErrNativeDataCloseUntrusted
	}
	if r.closeReceipt == nil {
		raw, err := json.Marshal(r.report)
		if err != nil {
			return report, nil, err
		}
		issuer := &nativeDataCloseIssuer{}
		p := &NativeDataCloseReceipt{issuer: issuer, root: r.root, id: r.id, manifestSHA: r.report.ManifestSHA256, reportJSON: string(raw)}
		p.self = p
		issuer.receipt = p
		r.closeReceipt = p
	}
	return report, r.closeReceipt, nil
}

// ValidateNativeDataCloseReceipt checks live provenance and the complete frozen
// report. Consumers must also verify current archive files and the SQLite owner
// binding before committing. It never consumes the capability on a failed save.
func ValidateNativeDataCloseReceipt(root string, report NativeDataRunReport, receipt *NativeDataCloseReceipt) error {
	if receipt == nil || receipt.self != receipt || receipt.issuer == nil || receipt.issuer.receipt != receipt || !report.NativeDataComplete || report.ManifestSHA256 == "" {
		return ErrNativeDataCloseUntrusted
	}
	canonical, err := nativeDataCanonicalRoot(root)
	if err != nil {
		return err
	}
	if canonical != receipt.root || report.RunID != receipt.id || report.ManifestSHA256 != receipt.manifestSHA {
		return ErrNativeDataCloseUntrusted
	}
	raw, err := json.Marshal(report)
	if err != nil || string(raw) != receipt.reportJSON {
		return ErrNativeDataCloseUntrusted
	}
	return nil
}
