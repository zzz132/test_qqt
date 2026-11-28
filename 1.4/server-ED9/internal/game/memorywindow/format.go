// Package memorywindow defines a deliberately narrow, record-only window-v1
// format. Client declarations and MACs are not remote attestation.
package memorywindow

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
)

// These reviewed canonical files are pinned separately from legacy I15.
//go:embed manifest.json
var manifest []byte
//go:embed profile.json
var profile []byte

const ClientSHA256 = "dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68"
const ClientTimestamp uint32 = 0x54d3554a
const ClientImageSize uint32 = 0xd64000
const BaselineHex = "0f84ba020000018bcfff501c32c0744e"
const StatusOK = "ok"
const StatusModuleUnknown = "module_unknown"
const StatusProfileUnverified = "profile_unverified"
const StatusUnreadable = "window_unreadable"

func ManifestSHA256() string { h:=sha256.Sum256(manifest);return hex.EncodeToString(h[:]) }
func ProfileSHA256() string { h:=sha256.Sum256(profile);return hex.EncodeToString(h[:]) }

func KnownDeclaration(m,p,client string,stamp,size uint32) bool {
	return m==ManifestSHA256() && p==ProfileSHA256() && client==ClientSHA256 && stamp==ClientTimestamp && size==ClientImageSize
}

type Sample struct {
	Status string `json:"status"`
	Mask uint8 `json:"stable_read_mask"`
	Values [16]byte `json:"values"`
}
type WindowEvidence struct {
	ID uint8 `json:"id"`
	RVA uint32 `json:"rva"`
	Width uint8 `json:"width"`
	ExpectedHex string `json:"expected_hex"`
	ObservedHex string `json:"observed_hex"`
	StableReadable bool `json:"stable_readable"`
}

var widths=[4]int{6,6,2,2}
var rvas=[4]uint32{0x210c45,0x210d83,0x1b7e25,0x1b7e4e}

func ParseSample(status,maskText,valuesText string) (Sample,error) {
	var s Sample;s.Status=status
	// Canonical lower-case fixed widths prevent aliases in retry identity.
	if len(maskText)!=1 || !(maskText[0]>='0'&&maskText[0]<='9'||maskText[0]>='a'&&maskText[0]<='f') || len(valuesText)!=32 {
		return s,fmt.Errorf("invalid window-v1 widths")
	}
	if maskText[0]<='9' {s.Mask=maskText[0]-'0'} else {s.Mask=maskText[0]-'a'+10}
	raw,err:=hex.DecodeString(valuesText)
	if err!=nil||hex.EncodeToString(raw)!=valuesText {return s,fmt.Errorf("invalid window-v1 values")}
	copy(s.Values[:],raw)
	return s,s.Validate()
}

func (s Sample) Validate() error {
	if s.Mask>15 {return fmt.Errorf("invalid window-v1 mask")}
	switch s.Status {
	case StatusOK:
		if s.Mask!=15 {return fmt.Errorf("ok requires all four stable reads")}
	case StatusModuleUnknown,StatusProfileUnverified:
		if s.Mask!=0 {return fmt.Errorf("unknown identity/profile must not claim reads")}
	case StatusUnreadable:
		if s.Mask==15 {return fmt.Errorf("unreadable requires a missing/unstable window")}
	default:return fmt.Errorf("unknown window-v1 status")
	}
	offset:=0
	for i,width:=range widths {
		if s.Mask&(1<<i)==0 {
			for _,value:=range s.Values[offset:offset+width] {if value!=0 {return fmt.Errorf("unread window must be zero")}}
		}
		offset+=width
	}
	return nil
}

func (s Sample) Changed() bool {
	// A stable subset in an incomplete snapshot is health only.
	return s.Status==StatusOK && s.Mask==15 && hex.EncodeToString(s.Values[:])!=BaselineHex
}

func (s Sample) Evidence() []WindowEvidence {
	baseline,_:=hex.DecodeString(BaselineHex)
	out:=make([]WindowEvidence,0,4);offset:=0
	for i,width:=range widths {
		out=append(out,WindowEvidence{ID:uint8(i+1),RVA:rvas[i],Width:uint8(width),ExpectedHex:hex.EncodeToString(baseline[offset:offset+width]),
			ObservedHex:hex.EncodeToString(s.Values[offset:offset+width]),StableReadable:s.Mask&(1<<i)!=0})
		offset+=width
	}
	return out
}
