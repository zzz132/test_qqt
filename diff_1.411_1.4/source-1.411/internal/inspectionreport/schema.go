// Package inspectionreport defines the single structured failure event that a
// launcher may upload after a local inspection failure. It intentionally
// carries no account, path, SID, process table, credential or free-form error
// text: only bounded codes and numeric diagnostics.
package inspectionreport

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	SchemaVersion = 1
	Build         = "inspection-report-20261117"
	// A queued event is at most 8 KiB; the store and the receiver enforce it.
	MaxEventBytes = 8 << 10
	MaxModules    = 8
	MaxFailures   = 8
	MaxCodeLen    = 96
	MaxStageLen   = 32
	MaxElapsedMS  = int64(30 * 60 * 1000)
	MaxCount      = 1 << 30
	MaxRVA        = uint32(0xffffffff)
	MaxReadSize   = uint32(1 << 20)
)

// Stages covered by this diagnostic revision.
const (
	StageStartupFiles       = "startup_files"
	StageStartupEnvironment = "startup_environment"
	StageWatchAdmission     = "watch_admission"
	StageHelperAdmission    = "helper_admission"
)

// Verdicts reuse clientadmission vocabulary plus a generic error value.
const (
	VerdictClear      = "no_supported_runtime_found"
	VerdictDenied     = "runtime_not_allowed"
	VerdictIncomplete = "inspection_incomplete"
	VerdictError      = "error"
)

// Categories separate timeouts, permission problems, plain read failures and
// file integrity failures without uploading any raw error string.
const (
	CategoryTimeout       = "timeout"
	CategoryPermission    = "permission"
	CategoryRead          = "read"
	CategoryFileIntegrity = "file_integrity"
	CategoryOther         = "other_error"
)

// Counts are bounded numeric counters only.
type Counts struct {
	Processes      int   `json:"processes"`
	Images         int   `json:"images"`
	CacheHits      int   `json:"cache_hits"`
	Failures       int   `json:"failures"`
	FilesChecked   int   `json:"files_checked,omitempty"`
	ModulesChecked int   `json:"modules_checked,omitempty"`
	BytesHashed    int64 `json:"bytes_hashed,omitempty"`
}

// FailureCode is a bounded reason code with its occurrence count.
type FailureCode struct {
	Code  string `json:"code"`
	Count int    `json:"count"`
}

// Module identifies a module read stage with numeric RVA/read size and an
// optional normalized error code. Module names, PIDs and process tables are
// deliberately omitted.
type Module struct {
	Stage     string  `json:"stage"`
	ErrorCode string  `json:"error_code,omitempty"`
	RVA       *uint32 `json:"rva,omitempty"`
	ReadSize  uint32  `json:"read_size,omitempty"`
}

// Event is the complete schema1 payload.
type Event struct {
	Schema         int           `json:"schema"`
	EventID        string        `json:"event_id"`
	UTC            string        `json:"utc"`
	Build          string        `json:"build"`
	InstallationID string        `json:"installation_id"`
	Stage          string        `json:"stage"`
	Reason         string        `json:"reason"`
	Category       string        `json:"category"`
	Verdict        string        `json:"verdict"`
	ElapsedMS      int64         `json:"elapsed_ms"`
	Counts         Counts        `json:"counts"`
	Failures       []FailureCode `json:"failure_codes,omitempty"`
	Modules        []Module      `json:"modules,omitempty"`
	// File is an optional safe basename of the affected file, never a path.
	File string `json:"file,omitempty"`
}

var codePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,95}$`)
var hexPattern = regexp.MustCompile(`^[0-9a-f]{16,64}$`)

// SanitizeCode lowercases and whitelists a reason/stage token. Unknown values
// collapse to the provided fallback so no raw error text can leak.
func SanitizeCode(value, fallback string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if len(value) > MaxCodeLen {
		value = value[:MaxCodeLen]
	}
	var out strings.Builder
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_', r == '.', r == '-':
			out.WriteRune(r)
		default:
			out.WriteByte('_')
		}
	}
	cleaned := collapseUnderscores(out.String())
	cleaned = strings.Trim(cleaned, "_.-")
	cleaned = strings.TrimLeft(cleaned, "_.-")
	for strings.HasPrefix(cleaned, "_") || strings.HasPrefix(cleaned, ".") || strings.HasPrefix(cleaned, "-") {
		cleaned = cleaned[1:]
	}
	cleaned = strings.TrimRight(cleaned, "_.-")
	if cleaned == "" || len(cleaned) > MaxCodeLen || !codePattern.MatchString(cleaned) {
		if codePattern.MatchString(fallback) {
			return fallback
		}
		return CategoryOther
	}
	return cleaned
}

func collapseUnderscores(value string) string {
	var builder strings.Builder
	previous := false
	for _, r := range value {
		if r == '_' {
			if previous {
				continue
			}
			previous = true
		} else {
			previous = false
		}
		builder.WriteRune(r)
	}
	return builder.String()
}

// SanitizeBasename keeps only a bounded, letters/digits/dot/underscore/dash
// file name. Directory components are discarded and nothing else survives.
func SanitizeBasename(value string) string {
	value = strings.ReplaceAll(value, `\`, "/")
	if at := strings.LastIndexByte(value, '/'); at >= 0 {
		value = value[at+1:]
	}
	var out strings.Builder
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			out.WriteRune(r)
		}
	}
	cleaned := out.String()
	if len(cleaned) > MaxCodeLen {
		cleaned = cleaned[:MaxCodeLen]
	}
	if cleaned == "." || cleaned == ".." {
		return ""
	}
	return cleaned
}

// CategoryOf classifies an already-sanitized reason code.
func CategoryOf(reason string) string {
	switch {
	case strings.Contains(reason, "timeout"), strings.Contains(reason, "deadline"), strings.Contains(reason, "cancel"):
		return CategoryTimeout
	case strings.Contains(reason, "access_denied"), strings.Contains(reason, "permission"),
		strings.Contains(reason, "os_error_5"), strings.Contains(reason, "win_error_5"),
		strings.Contains(reason, "sharing_violation"), strings.Contains(reason, "privilege"),
		strings.Contains(reason, "eacces"), strings.Contains(reason, "eperm"):
		return CategoryPermission
	case strings.Contains(reason, "read"), strings.Contains(reason, "header"), strings.Contains(reason, "open"), strings.Contains(reason, "io_"):
		return CategoryRead
	case strings.Contains(reason, "hash"), strings.Contains(reason, "mismatch"), strings.Contains(reason, "module"),
		strings.Contains(reason, "integrity"), strings.Contains(reason, "missing"), strings.Contains(reason, "catalog"),
		strings.Contains(reason, "signature"), strings.Contains(reason, "size"):
		return CategoryFileIntegrity
	}
	return CategoryOther
}

// CategoryOfAll combines the reason, file failure codes and module error
// codes. Timeout and permission causes win over a generic reason so the local
// report explains why the check really failed.
func CategoryOfAll(codes ...string) string {
	// A permission denial is a definite cause; a timeout is often only the
	// symptom of that denial, so permission outranks timeout here.
	rank := map[string]int{CategoryOther: 0, CategoryFileIntegrity: 1, CategoryRead: 2, CategoryTimeout: 3, CategoryPermission: 4}
	result := CategoryOther
	for _, code := range codes {
		if code == "" {
			continue
		}
		category := CategoryOf(code)
		if rank[category] > rank[result] {
			result = category
		}
	}
	return result
}

// NormalizeVerdict keeps only known verdicts.
func NormalizeVerdict(value string) string {
	switch value {
	case VerdictClear, VerdictDenied, VerdictIncomplete, VerdictError:
		return value
	}
	return VerdictError
}

// NewEventID returns a random 32 character hex identifier.
func NewEventID() string {
	var buffer [16]byte
	if _, err := rand.Read(buffer[:]); err != nil {
		return hex.EncodeToString([]byte(time.Now().UTC().Format(time.RFC3339Nano)))[:32]
	}
	return hex.EncodeToString(buffer[:])
}

// NewInstallationID returns a random 16 byte installation-local identifier.
func NewInstallationID() (string, error) {
	var buffer [16]byte
	if _, err := rand.Read(buffer[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(buffer[:]), nil
}

// Normalize fills deterministic defaults and bounds every field. It never
// returns an error; call Validate afterwards.
func Normalize(event Event) Event {
	event.Schema = SchemaVersion
	if event.Build == "" {
		event.Build = Build
	}
	if event.EventID == "" {
		event.EventID = NewEventID()
	}
	if event.UTC == "" {
		event.UTC = time.Now().UTC().Format(time.RFC3339)
	}
	event.Stage = SanitizeCode(event.Stage, CategoryOther)
	event.Reason = SanitizeCode(event.Reason, CategoryOther)
	// The category is derived from the reason and the per-file/module error
	// codes, never from the verdict: a refused runtime is not a permission
	// problem, while os_error_5 with a generic reason still is.
	categoryCodes := []string{event.Reason}
	event.Category = CategoryOfAll(categoryCodes...)
	event.Verdict = NormalizeVerdict(event.Verdict)
	event.ElapsedMS = clampInt64(event.ElapsedMS, 0, MaxElapsedMS)
	event.Counts = normalizeCounts(event.Counts)
	event.File = SanitizeBasename(event.File)
	_ = categoryCodes

	failures := make([]FailureCode, 0, len(event.Failures))
	seen := make(map[string]int, len(event.Failures))
	for _, failure := range event.Failures {
		code := SanitizeCode(failure.Code, CategoryOther)
		count := clampInt(failure.Count, 1, MaxCount)
		if index, ok := seen[code]; ok {
			failures[index].Count = clampInt(failures[index].Count+count, 1, MaxCount)
			continue
		}
		seen[code] = len(failures)
		failures = append(failures, FailureCode{Code: code, Count: count})
	}
	sort.SliceStable(failures, func(i, j int) bool {
		if failures[i].Count != failures[j].Count {
			return failures[i].Count > failures[j].Count
		}
		return failures[i].Code < failures[j].Code
	})
	if len(failures) > MaxFailures {
		failures = failures[:MaxFailures]
	}
	event.Failures = failures

	modules := make([]Module, 0, len(event.Modules))
	for _, module := range event.Modules {
		stage := SanitizeCode(module.Stage, CategoryOther)
		item := Module{Stage: stage}
		if strings.TrimSpace(module.ErrorCode) != "" {
			item.ErrorCode = SanitizeCode(module.ErrorCode, CategoryOther)
		}
		if module.RVA != nil {
			value := *module.RVA
			if value > MaxRVA {
				continue
			}
			item.RVA = &value
		}
		item.ReadSize = module.ReadSize
		if item.ReadSize > MaxReadSize {
			item.ReadSize = MaxReadSize
		}
		modules = append(modules, item)
		if len(modules) == MaxModules {
			break
		}
	}
	event.Modules = modules

	// Re-evaluate with the bounded failure and module codes now present.
	finalCodes := []string{event.Reason}
	for _, failure := range event.Failures {
		finalCodes = append(finalCodes, failure.Code)
	}
	for _, module := range event.Modules {
		finalCodes = append(finalCodes, module.ErrorCode)
	}
	event.Category = CategoryOfAll(finalCodes...)
	return event
}

func normalizeCounts(counts Counts) Counts {
	counts.Processes = clampInt(counts.Processes, 0, MaxCount)
	counts.Images = clampInt(counts.Images, 0, MaxCount)
	counts.CacheHits = clampInt(counts.CacheHits, 0, MaxCount)
	counts.Failures = clampInt(counts.Failures, 0, MaxCount)
	counts.FilesChecked = clampInt(counts.FilesChecked, 0, MaxCount)
	counts.ModulesChecked = clampInt(counts.ModulesChecked, 0, MaxCount)
	counts.BytesHashed = clampInt64(counts.BytesHashed, 0, 1<<40)
	return counts
}

func clampInt(value, minimum, maximum int) int {
	if value < minimum {
		return minimum
	}
	if value > maximum {
		return maximum
	}
	return value
}

func clampInt64(value, minimum, maximum int64) int64 {
	if value < minimum {
		return minimum
	}
	if value > maximum {
		return maximum
	}
	return value
}

// Validate is the strict schema1 whitelist used by both the launcher and the
// receiver. Any unknown field usage, bad character or out-of-range value is
// rejected; no partially-trusted event may be stored.
func Validate(event Event) error {
	if event.Schema != SchemaVersion {
		return errors.New("schema version")
	}
	if !hexPattern.MatchString(event.EventID) {
		return errors.New("event id")
	}
	if _, err := time.Parse(time.RFC3339, event.UTC); err != nil {
		return errors.New("utc timestamp")
	}
	if event.Build != Build {
		return errors.New("build")
	}
	if !hexPattern.MatchString(event.InstallationID) {
		return errors.New("installation id")
	}
	if !codePattern.MatchString(event.Stage) || len(event.Stage) > MaxStageLen {
		return errors.New("stage")
	}
	switch event.Stage {
	case StageStartupFiles, StageStartupEnvironment, StageWatchAdmission, StageHelperAdmission:
	default:
		return errors.New("stage")
	}
	if !codePattern.MatchString(event.Reason) {
		return errors.New("reason")
	}
	switch event.Category {
	case CategoryTimeout, CategoryPermission, CategoryRead, CategoryFileIntegrity, CategoryOther:
	default:
		return errors.New("category")
	}
	switch event.Verdict {
	case VerdictClear, VerdictDenied, VerdictIncomplete, VerdictError:
	default:
		return errors.New("verdict")
	}
	if event.ElapsedMS < 0 || event.ElapsedMS > MaxElapsedMS {
		return errors.New("elapsed")
	}
	if err := validateCounts(event.Counts); err != nil {
		return err
	}
	if len(event.Failures) > MaxFailures || len(event.Modules) > MaxModules {
		return errors.New("list bounds")
	}
	for _, failure := range event.Failures {
		if !codePattern.MatchString(failure.Code) || failure.Count <= 0 || failure.Count > MaxCount {
			return errors.New("failure code")
		}
	}
	for _, module := range event.Modules {
		if !codePattern.MatchString(module.Stage) {
			return errors.New("module stage")
		}
		if module.ErrorCode != "" && !codePattern.MatchString(module.ErrorCode) {
			return errors.New("module error code")
		}
		if module.RVA != nil && *module.RVA > MaxRVA {
			return errors.New("module rva")
		}
		if module.ReadSize > MaxReadSize {
			return errors.New("module read size")
		}
	}
	if event.File != "" {
		if !codePattern.MatchString(strings.ToLower(event.File)) || SanitizeBasename(event.File) != event.File {
			return errors.New("file name")
		}
		if strings.ContainsAny(event.File, `/\:`) {
			return errors.New("file name")
		}
	}
	return nil
}

func validateCounts(counts Counts) error {
	values := []int{counts.Processes, counts.Images, counts.CacheHits, counts.Failures, counts.FilesChecked, counts.ModulesChecked}
	for _, value := range values {
		if value < 0 || value > MaxCount {
			return errors.New("count bounds")
		}
	}
	if counts.BytesHashed < 0 || counts.BytesHashed > 1<<40 {
		return errors.New("byte bounds")
	}
	return nil
}

// Encode validates and serializes an event, rejecting anything larger than the
// 8 KiB queue limit.
func Encode(event Event) ([]byte, error) {
	if err := Validate(event); err != nil {
		return nil, err
	}
	data, err := json.Marshal(event)
	if err != nil {
		return nil, err
	}
	if len(data) > MaxEventBytes {
		return nil, errors.New("event too large")
	}
	return data, nil
}

// Fingerprint identifies an equivalent failure for persistent deduplication.
func Fingerprint(event Event) string {
	parts := []string{event.Stage, event.Reason, event.Category, event.Verdict, event.File}
	for _, failure := range event.Failures {
		parts = append(parts, failure.Code)
	}
	for _, module := range event.Modules {
		part := module.Stage + ":" + module.ErrorCode
		if module.RVA != nil {
			part += ":" + itoa(int64(*module.RVA))
		}
		part += "/" + itoa(int64(module.ReadSize))
		parts = append(parts, part)
	}
	return hashHex(strings.Join(parts, "|"))
}

func itoa(value int64) string {
	if value == 0 {
		return "0"
	}
	var digits [20]byte
	index := len(digits)
	negative := value < 0
	if negative {
		value = -value
	}
	for value > 0 {
		index--
		digits[index] = byte('0' + value%10)
		value /= 10
	}
	if negative {
		index--
		digits[index] = '-'
	}
	return string(digits[index:])
}
