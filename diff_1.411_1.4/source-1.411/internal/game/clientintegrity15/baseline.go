// Package clientintegrity15 describes only the user-requested 15 byte points.
// It has no memory-writing, account, transport or moderation capability.
package clientintegrity15

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

//go:embed baseline.json
var baselineJSON []byte

const PointCount = 15

type Module struct {
	ID            uint8  `json:"id"`
	Name          string `json:"name"`
	SHA256        string `json:"sha256"`
	PreferredBase uint32 `json:"preferred_base"`
	Timestamp     uint32 `json:"timestamp"`
	ImageSize     uint32 `json:"image_size"`
}

type Point struct {
	ID                       uint8  `json:"id"`
	Module                   uint8  `json:"module"`
	RVA                      uint32 `json:"rva"`
	Width                    uint8  `json:"width"`
	Expected                 string `json:"expected"`
	Kind                     string `json:"kind"`
	PunitiveBaselineVerified bool   `json:"punitive_baseline_verified"`
}

type Manifest struct {
	Schema     uint8    `json:"schema"`
	Policy     string   `json:"policy"`
	PointCount uint8    `json:"point_count"`
	Scope      string   `json:"scope"`
	Modules    []Module `json:"modules"`
	Points     []Point  `json:"points"`
}

func Baseline() Manifest {
	var out Manifest
	if err := json.Unmarshal(baselineJSON, &out); err != nil {
		panic("invalid embedded integrity15 baseline: " + err.Error())
	}
	return out
}

func ManifestSHA256() string {
	// The same reviewed manifest can be checked out with LF or CRLF. Bind its
	// exact semantic fields, not a platform's text-file newline convention.
	raw, _ := json.Marshal(Baseline())
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// RuntimeAddress applies ASLR to exactly one RVA. No neighboring-byte scan is
// allowed. Points themselves have no loader relocation or IAT slot overlap.
func RuntimeAddress(point Point, module Module, runtimeBase uint64) (uint32, error) {
	if point.Module != module.ID || point.Width != 1 || point.RVA >= module.ImageSize ||
		runtimeBase == 0 || runtimeBase+uint64(module.ImageSize) > 1<<32 {
		return 0, fmt.Errorf("integrity15 module address unavailable")
	}
	return uint32(runtimeBase + uint64(point.RVA)), nil
}

type ModuleIdentity struct {
	ID        uint8
	SHA256    string
	Timestamp uint32
	ImageSize uint32
}

func KnownModules(manifest string, modules []ModuleIdentity) bool {
	if manifest != ManifestSHA256() || len(modules) != 2 {
		return false
	}
	expected := Baseline().Modules
	seen := map[uint8]bool{}
	for _, got := range modules {
		found := false
		for _, want := range expected {
			if got.ID == want.ID && got.SHA256 == want.SHA256 && got.Timestamp == want.Timestamp && got.ImageSize == want.ImageSize {
				found = true
			}
		}
		if !found || seen[got.ID] {
			return false
		}
		seen[got.ID] = true
	}
	return true
}

type Verdict string

const (
	Unchanged           Verdict = "unchanged"
	ConfirmedByteChange Verdict = "confirmed_byte_change"
	Unreadable          Verdict = "unreadable"
	UnsupportedVersion  Verdict = "unsupported_module_version"
	UnverifiedData      Verdict = "unverified_writable_data"
	Offline             Verdict = "offline_or_unbound"
)

type Observation struct {
	PointID  uint8
	Actual   byte
	Readable bool
}

type Evidence struct {
	PointID  uint8   `json:"point_id"`
	Module   string  `json:"module"`
	RVA      uint32  `json:"rva"`
	Width    uint8   `json:"width"`
	Expected string  `json:"expected"`
	Actual   string  `json:"actual,omitempty"`
	Verdict  Verdict `json:"verdict"`
}

// Evaluate is called only with a producer scope that the ingress has separately
// bound to the current authenticated account, owning connection and round. A
// version mismatch/read failure/offline playback is never modification proof.
func Evaluate(boundOnline bool, manifest string, modules []ModuleIdentity, observations []Observation) ([]Evidence, error) {
	if len(observations) != PointCount {
		return nil, fmt.Errorf("integrity15 requires exactly %d point readings", PointCount)
	}
	known := KnownModules(manifest, modules)
	baseline := Baseline()
	byID := map[uint8]Observation{}
	for _, item := range observations {
		if item.PointID < 1 || item.PointID > PointCount {
			return nil, fmt.Errorf("unrequested integrity point")
		}
		if _, exists := byID[item.PointID]; exists {
			return nil, fmt.Errorf("duplicate integrity point")
		}
		byID[item.PointID] = item
	}
	result := make([]Evidence, 0, PointCount)
	for _, point := range baseline.Points {
		observed := byID[point.ID]
		module := baseline.Modules[point.Module-1]
		evidence := Evidence{PointID: point.ID, Module: module.Name, RVA: point.RVA, Width: 1, Expected: point.Expected}
		if observed.Readable {
			evidence.Actual = hex.EncodeToString([]byte{observed.Actual})
		}
		switch {
		case !boundOnline:
			evidence.Verdict = Offline
		case !known:
			evidence.Verdict = UnsupportedVersion
		case !observed.Readable:
			evidence.Verdict = Unreadable
		case !point.PunitiveBaselineVerified:
			evidence.Verdict = UnverifiedData
		case evidence.Actual == evidence.Expected:
			evidence.Verdict = Unchanged
		default:
			evidence.Verdict = ConfirmedByteChange
		}
		result = append(result, evidence)
	}
	return result, nil
}
