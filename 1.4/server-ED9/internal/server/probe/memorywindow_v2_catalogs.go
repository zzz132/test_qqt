package probe

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"

	"qqtang/internal/game/memorywindowv2"
)

const memoryWindowV2MaxApprovedCatalogs = 8
const memoryWindowV2MaxApprovalJSONBytes = 16 * 1024

// These public identities are supplied only by reviewed server configuration.
// A client supplies the existing catalog digest, never a release/role approval.
// The digest already commits to the complete catalog and its role-artifact hash.
type MemoryWindowV2CatalogApproval struct {
	VariantID         string `json:"variant_id"`
	CatalogSHA256     string `json:"catalog_sha256"`
	ManifestSHA256    string `json:"manifest_sha256"`
	ProfileSHA256     string `json:"profile_sha256"`
	ReleaseID         string `json:"release_id"`
	CompositionSHA256 string `json:"composition_sha256"`
	RolesSHA256       string `json:"roles_sha256"`
	Generation       uint32 `json:"generation"`
	CatalogSetSHA256  string `json:"catalog_set_sha256"`
	Enabled          bool   `json:"enabled"`
	Revoked          bool   `json:"revoked"`
}

var memoryWindowV2ApprovalJSONKeys = [...]string{
	"variant_id", "catalog_sha256", "manifest_sha256", "profile_sha256",
	"release_id", "composition_sha256", "roles_sha256", "generation",
	"catalog_set_sha256", "enabled", "revoked",
}

// nil means the new field was absent. An explicit [] selects the new empty
// table and therefore cannot be combined with the former singleton input.
// null is rejected rather than silently falling back to a legacy approval.
type MemoryWindowV2CatalogApprovals []MemoryWindowV2CatalogApproval

func memoryWindowV2UniqueObjectFields(data []byte, selected map[string]bool) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') {
		return fmt.Errorf("memorywindow v2 approval settings require a JSON object")
	}
	seen := make(map[string]bool)
	for decoder.More() {
		token, err = decoder.Token()
		if err != nil {
			return err
		}
		name, ok := token.(string)
		if !ok {
			return fmt.Errorf("invalid memorywindow v2 approval field")
		}
		if selected == nil {
			known := false
			for _, exact := range memoryWindowV2ApprovalJSONKeys {
				known = known || name == exact
			}
			if !known {
				return fmt.Errorf("unknown or noncanonical memorywindow v2 approval field %q", name)
			}
		} else {
			// encoding/json also folds Unicode aliases such as long s. A
			// ToLower-only check would miss aliases of these two exact keys.
			for exact := range selected {
				if name != exact && strings.EqualFold(name, exact) {
					return fmt.Errorf("noncanonical memorywindow v2 approval field %q", name)
				}
			}
		}
		if selected == nil || selected[name] {
			if seen[name] {
				return fmt.Errorf("duplicate memorywindow v2 approval field %q", name)
			}
			seen[name] = true
		}
		var value json.RawMessage
		if err = decoder.Decode(&value); err != nil {
			return err
		}
		if selected == nil && (name == "enabled" || name == "revoked") {
			literal := string(bytes.TrimSpace(value))
			if literal != "true" && literal != "false" {
				return fmt.Errorf("memorywindow v2 approval %s requires an explicit boolean", name)
			}
		}
	}
	if selected == nil {
		if len(seen) != len(memoryWindowV2ApprovalJSONKeys) {
			return fmt.Errorf("memorywindow v2 approval requires exactly eleven declared fields")
		}
		for _, name := range memoryWindowV2ApprovalJSONKeys {
			if !seen[name] {
				return fmt.Errorf("missing memorywindow v2 approval field %q", name)
			}
		}
	}
	_, err = decoder.Token()
	return err
}

func memoryWindowV2JSONEnd(decoder *json.Decoder) error {
	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("trailing memorywindow v2 approval JSON")
	}
	return nil
}

func (approval *MemoryWindowV2CatalogApproval) UnmarshalJSON(data []byte) error {
	if len(data) > memoryWindowV2MaxApprovalJSONBytes {
		return fmt.Errorf("memorywindow v2 approval exceeds the bounded metadata limit")
	}
	if err := memoryWindowV2UniqueObjectFields(data, nil); err != nil {
		return err
	}
	type plain MemoryWindowV2CatalogApproval
	var decoded plain
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&decoded); err != nil {
		return err
	}
	if err := memoryWindowV2JSONEnd(decoder); err != nil {
		return err
	}
	*approval = MemoryWindowV2CatalogApproval(decoded)
	return nil
}

func (approvals *MemoryWindowV2CatalogApprovals) UnmarshalJSON(data []byte) error {
	if len(data) > memoryWindowV2MaxApprovalJSONBytes {
		return fmt.Errorf("memorywindow_v2_approved_catalogs exceeds %d bytes", memoryWindowV2MaxApprovalJSONBytes)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	token, err := decoder.Token()
	if err != nil || token != json.Delim('[') {
		return fmt.Errorf("memorywindow_v2_approved_catalogs requires an array, never null")
	}
	decoded := make(MemoryWindowV2CatalogApprovals, 0, memoryWindowV2MaxApprovedCatalogs)
	for decoder.More() {
		if len(decoded) == memoryWindowV2MaxApprovedCatalogs {
			return fmt.Errorf("memorywindow_v2_approved_catalogs permits at most %d complete variants", memoryWindowV2MaxApprovedCatalogs)
		}
		var approval MemoryWindowV2CatalogApproval
		if err = decoder.Decode(&approval); err != nil {
			return err
		}
		decoded = append(decoded, approval)
	}
	if _, err = decoder.Token(); err != nil {
		return err
	}
	if err = memoryWindowV2JSONEnd(decoder); err != nil {
		return err
	}
	if err = memoryWindowV2ValidateApprovals(decoded); err != nil {
		return err
	}
	*approvals = decoded
	return nil
}

func memoryWindowV2NonzeroDigest(value string) bool {
	return value != memorywindowv2.ZeroDigest && memorywindowv2.CanonicalHex(value, 32)
}

func memoryWindowV2SafeID(value string, maximum int) bool {
	if len(value) == 0 || len(value) > maximum {
		return false
	}
	for index, c := range []byte(value) {
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || (index > 0 && (c == '-' || c == '_'))) {
			return false
		}
	}
	return true
}

func memoryWindowV2ValidateApprovals(approvals MemoryWindowV2CatalogApprovals) error {
	if len(approvals) > memoryWindowV2MaxApprovedCatalogs {
		return fmt.Errorf("memorywindow_v2_approved_catalogs permits at most %d complete variants", memoryWindowV2MaxApprovedCatalogs)
	}
	seen := make(map[string]bool, len(approvals))
	seenIDs := make(map[string]bool, len(approvals))
	for index, approval := range approvals {
		if !memoryWindowV2NonzeroDigest(approval.CatalogSHA256) ||
			!memorywindowv2.KnownDeclaration(approval.ManifestSHA256, approval.ProfileSHA256) ||
			!memoryWindowV2SafeID(approval.ReleaseID, 48) || !memoryWindowV2SafeID(approval.VariantID, 32) ||
			!memoryWindowV2NonzeroDigest(approval.CompositionSHA256) ||
			!memoryWindowV2NonzeroDigest(approval.RolesSHA256) || approval.Generation == 0 ||
			!memoryWindowV2NonzeroDigest(approval.CatalogSetSHA256) || (approval.Enabled && approval.Revoked) {
			return fmt.Errorf("invalid memorywindow v2 catalog approval identity or state")
		}
		if seen[approval.CatalogSHA256] || seenIDs[approval.VariantID] {
			return fmt.Errorf("duplicate memorywindow v2 approved catalog digest or variant ID")
		}
		if index > 0 {
			first := approvals[0]
			if approval.ReleaseID != first.ReleaseID || approval.CompositionSHA256 != first.CompositionSHA256 ||
				approval.Generation != first.Generation || approval.CatalogSetSHA256 != first.CatalogSetSHA256 {
				return fmt.Errorf("memorywindow v2 approvals must identify one complete catalog set")
			}
		}
		seen[approval.CatalogSHA256] = true
		seenIDs[approval.VariantID] = true
	}
	return nil
}

func (config Config) validateMemoryWindowV2Catalogs() error {
	if config.MemoryWindowV2ApprovedCatalogs != nil && config.MemoryWindowV2ApprovedCatalogSHA256 != "" {
		return fmt.Errorf("memorywindow v2 legacy singleton and approval table are mutually exclusive")
	}
	if config.MemoryWindowV2ApprovedCatalogSHA256 != "" && !memoryWindowV2NonzeroDigest(config.MemoryWindowV2ApprovedCatalogSHA256) {
		return fmt.Errorf("memorywindow_v2_approved_catalog_sha256 requires a canonical nonzero digest")
	}
	return memoryWindowV2ValidateApprovals(config.MemoryWindowV2ApprovedCatalogs)
}

func memoryWindowV2CloneApprovals(approvals MemoryWindowV2CatalogApprovals) MemoryWindowV2CatalogApprovals {
	if approvals == nil {
		return nil
	}
	copyOf := make(MemoryWindowV2CatalogApprovals, len(approvals))
	copy(copyOf, approvals)
	return copyOf
}

// Only the two monitoring inputs get an additional duplicate-key rule. Other
// configuration fields and their existing decoding behavior are unchanged.
func validateMemoryWindowV2ConfigJSON(data []byte) error {
	return memoryWindowV2UniqueObjectFields(data, map[string]bool{
		"memorywindow_v2_approved_catalog_sha256": true,
		"memorywindow_v2_approved_catalogs": true,
	})
}

// A snapshot is immutable after publication. Each replacement allocates a new
// object, including remove-then-readd of identical entries. An old binding keeps
// the old object alive and can never mistake a later object for its approval.
// The legacy digest is explicitly separate: no invented release/role review is
// attached to the old singleton compatibility mode.
type memoryWindowV2ApprovalSnapshot struct {
	entries      [memoryWindowV2MaxApprovedCatalogs]MemoryWindowV2CatalogApproval
	count        int
	legacyDigest string
}

type memoryWindowV2ApprovalRegistry struct {
	mu      sync.Mutex
	current atomic.Pointer[memoryWindowV2ApprovalSnapshot]
}

func memoryWindowV2CompileApprovals(config Config) (*memoryWindowV2ApprovalSnapshot, error) {
	if err := config.validateMemoryWindowV2Catalogs(); err != nil {
		return nil, err
	}
	snapshot := &memoryWindowV2ApprovalSnapshot{legacyDigest: config.MemoryWindowV2ApprovedCatalogSHA256}
	snapshot.count = copy(snapshot.entries[:], config.MemoryWindowV2ApprovedCatalogs)
	return snapshot, nil
}

func (snapshot *memoryWindowV2ApprovalSnapshot) approves(digest string) bool {
	if snapshot == nil || !memoryWindowV2NonzeroDigest(digest) {
		return false
	}
	if snapshot.legacyDigest != "" {
		return snapshot.legacyDigest == digest
	}
	for i := 0; i < snapshot.count; i++ {
		entry := snapshot.entries[i]
		if entry.CatalogSHA256 == digest {
			return entry.Enabled && !entry.Revoked
		}
	}
	return false
}

func (server *Server) memoryWindowV2ApprovalSnapshot() *memoryWindowV2ApprovalSnapshot {
	registry := &server.memoryWindowV2Approvals
	if snapshot := registry.current.Load(); snapshot != nil {
		return snapshot
	}
	// Configuration is immutable after construction. Deferring the initial
	// bounded copy until first use also preserves existing package fixtures that
	// finish their serial configuration before their first monitoring command.
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if snapshot := registry.current.Load(); snapshot != nil {
		return snapshot
	}
	snapshot, err := memoryWindowV2CompileApprovals(server.config)
	if err != nil {
		return nil // Direct test/server literals cannot bypass config validation.
	}
	registry.current.Store(snapshot)
	return snapshot
}

// This is an explicit in-process administrative configuration operation, not
// a chat/account/HTTP endpoint. A validated replacement is published atomically
// and invalidates all prior nonzero READY bindings. Empty/nil clears approvals.
// Validation failure keeps the prior table and returns an error. No session,
// auth, grant, world, database or TCP-writer lock is acquired here.
func (server *Server) ReplaceMemoryWindowV2ApprovedCatalogs(approvals MemoryWindowV2CatalogApprovals) error {
	if approvals == nil {
		approvals = MemoryWindowV2CatalogApprovals{}
	}
	snapshot, err := memoryWindowV2CompileApprovals(Config{MemoryWindowV2ApprovedCatalogs: approvals})
	if err != nil {
		return err
	}
	registry := &server.memoryWindowV2Approvals
	registry.mu.Lock()
	registry.current.Store(snapshot)
	registry.mu.Unlock()
	return nil
}

func (server *Server) memoryWindowV2AcquireApproval(digest string) (*memoryWindowV2ApprovalSnapshot, bool) {
	snapshot := server.memoryWindowV2ApprovalSnapshot()
	if digest == memorywindowv2.ZeroDigest {
		return nil, true // Only ParseSample/ValidateQualification health may use it.
	}
	return snapshot, snapshot.approves(digest)
}

func (server *Server) memoryWindowV2ApprovalCurrent(snapshot *memoryWindowV2ApprovalSnapshot, digest string) bool {
	if digest == memorywindowv2.ZeroDigest {
		return snapshot == nil
	}
	return snapshot != nil && server.memoryWindowV2Approvals.current.Load() == snapshot && snapshot.approves(digest)
}
