// Package memorywindowv2 is an independent, monitor-only instruction contract.
// A valid session MAC authenticates transport; it is not remote attestation.
package memorywindowv2

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"strconv"
)

//go:embed manifest.json
var manifest []byte
//go:embed profile.json
var profile []byte

const WindowCount = 17
const SampleBytes = 58
const FullMask uint32 = (1 << WindowCount) - 1
const ZeroDigest = "0000000000000000000000000000000000000000000000000000000000000000"
const BaselineHex = "751032c0744e0f84ba0200007e040f844701000032c06a032b8130010000be3412000074300f84940000000f84200200007e066a018bcfff501c"
const StatusOK = "ok"
const StatusModuleUnknown = "module_unknown"
const StatusProfileUnverified = "profile_unverified"
const StatusUnreadable = "window_unreadable"

func ManifestSHA256() string { h := sha256.Sum256(manifest); return hex.EncodeToString(h[:]) }
func ProfileSHA256() string { h := sha256.Sum256(profile); return hex.EncodeToString(h[:]) }
func CanonicalHex(s string, bytes int) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == bytes && hex.EncodeToString(b) == s
}
func KnownDeclaration(m, p string) bool { return m == ManifestSHA256() && p == ProfileSHA256() }

type Window struct { ID, ModuleID uint8; RVA uint32; Width, Offset uint8 }
var windows = [WindowCount]Window{
	{1,1,0x2113a5,2,0}, {2,1,0x1b7e25,2,2}, {3,1,0x1b7e4e,2,4}, {4,1,0x210c45,6,6},
	{5,1,0x1ad1c0,2,12}, {6,1,0x20c1aa,6,14}, {7,1,0x1bc949,2,20}, {9,1,0x1a3cb0,2,22},
	{10,1,0x02ed61,6,24}, {11,1,0x1aa0e4,5,30}, {12,1,0x20468f,2,35}, {13,1,0x1cccf6,6,37},
	{14,1,0x210cdf,6,43}, {15,2,0x00aa6e,2,49}, {16,1,0x210d82,2,51}, {17,1,0x210d84,2,53}, {18,1,0x210d86,3,55},
}
func Windows() [WindowCount]Window { return windows }
type Sample struct {
	Status string `json:"status"`
	Mask uint32 `json:"stable_read_mask"`
	Values [SampleBytes]byte `json:"values"`
}
type WindowEvidence struct {
	ID uint8 `json:"id"`
	ModuleID uint8 `json:"module_id"`
	RVA uint32 `json:"rva"`
	Width uint8 `json:"width"`
	ExpectedHex string `json:"expected_hex"`
	ObservedHex string `json:"observed_hex"`
	StableReadable bool `json:"stable_readable"`
}
func ParseSample(status, maskText, valuesText string) (Sample, error) {
	s := Sample{Status: status}
	mask, err := strconv.ParseUint(maskText,16,32)
	if err != nil || len(maskText)!=5 || fmt.Sprintf("%05x",mask)!=maskText || len(valuesText)!=SampleBytes*2 || !CanonicalHex(valuesText,SampleBytes) {
		return s, fmt.Errorf("invalid memorywindow-v2 canonical widths")
	}
	s.Mask = uint32(mask); values,_:=hex.DecodeString(valuesText);copy(s.Values[:],values)
	return s,s.Validate()
}
func (s Sample) Validate() error {
	if s.Mask & ^FullMask != 0 { return fmt.Errorf("invalid memorywindow-v2 mask") }
	switch s.Status {
	case StatusOK: if s.Mask!=FullMask { return fmt.Errorf("ok requires all seventeen stable reads") }
	case StatusModuleUnknown,StatusProfileUnverified:
		if s.Mask!=0 { return fmt.Errorf("unknown module/profile cannot claim reads") }
	case StatusUnreadable: if s.Mask==FullMask { return fmt.Errorf("unreadable requires a missing/unstable instruction") }
	default: return fmt.Errorf("unknown memorywindow-v2 status")
	}
	for i,w:=range windows { if s.Mask & (1<<i)==0 { for _,b:=range s.Values[int(w.Offset):int(w.Offset)+int(w.Width)] { if b!=0{return fmt.Errorf("unread instruction bytes must be zero")} } } }
	return nil
}
// Qualification is carried in READY/binding rather than repeated in every
// report. All consumers validate the same status/catalog semantics here.
func (s Sample) ValidateQualification(digest string) error {
	if err:=s.Validate();err!=nil{return err}
	if !CanonicalHex(digest,32){return fmt.Errorf("invalid v2 qualification digest")}
	unknown:=s.Status==StatusModuleUnknown||s.Status==StatusProfileUnverified
	if unknown!=(digest==ZeroDigest){return fmt.Errorf("v2 status and qualification disagree")}
	return nil
}
func (s Sample) Changed() bool { return s.Validate()==nil && s.Status==StatusOK && hex.EncodeToString(s.Values[:])!=BaselineHex }
func (s Sample) Fingerprint() string { return fmt.Sprintf("%s %05x %s",s.Status,s.Mask,hex.EncodeToString(s.Values[:])) }
func (s Sample) Evidence() []WindowEvidence {
	baseline,_:=hex.DecodeString(BaselineHex);out:=make([]WindowEvidence,0,WindowCount)
	for i,w:=range windows { start,end:=int(w.Offset),int(w.Offset)+int(w.Width);out=append(out,WindowEvidence{w.ID,w.ModuleID,w.RVA,w.Width,hex.EncodeToString(baseline[start:end]),hex.EncodeToString(s.Values[start:end]),s.Mask & (1<<i)!=0}) }
	return out
}
