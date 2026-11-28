package memorywindowv2

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"testing"
)

func baselineSample(t *testing.T) Sample { t.Helper();s,e:=ParseSample(StatusOK,"1ffff",BaselineHex);if e!=nil{t.Fatal(e)};return s }
func TestV2PinnedManifestAndEveryInstruction(t *testing.T){
	if ManifestSHA256()!="aa22f2c34c673b9c13cd55d33f28d18c532500739528fa375e862749eecdc2d2"||ProfileSHA256()!="2650fd7cd0a40099bd89acafc0df6bacd8f9bf70f94232d49d22c806313329a0"{t.Fatal("unreviewed contract drift")}
	var m struct{Format string;Windows []struct{ID uint8;ModuleID uint8 `json:"module_id"`;RVA uint32;Width,Offset uint8;ExpectedHex string `json:"expected_hex"`}}
	if e:=json.Unmarshal(manifest,&m);e!=nil||m.Format!="memorywindow/v2"||len(m.Windows)!=WindowCount{t.Fatal(e,m)}
	bytes:=0
	for i,w:=range Windows(){r:=m.Windows[i];if r.ID!=w.ID||r.ModuleID!=w.ModuleID||r.RVA!=w.RVA||r.Width!=w.Width||r.Offset!=w.Offset||r.ExpectedHex!=BaselineHex[int(w.Offset)*2:(int(w.Offset)+int(w.Width))*2]{t.Fatal("manifest/table mismatch",i)};if w.ID==8{t.Fatal("dynamic point8 was promoted")};if i<14{bytes+=int(w.Width)}}
	if bytes!=51||windows[9].ID!=11||windows[9].RVA!=0x1aa0e4||windows[9].Width!=5{t.Fatal("full instruction boundary mismatch")}
	if windows[14].RVA!=0x210d82||windows[15].RVA!=0x210d84||windows[16].RVA!=0x210d86{t.Fatal("TAB gate starts inside instruction")}
}
func TestV2FourteenLegacyBlindInertExamples(t *testing.T){
	// These arrays are data. None is mapped executable or called.
	for i,w:=range Windows(){if i>=14{break};t.Run(fmt.Sprint(w.ID),func(t *testing.T){
		s:=baselineSample(t);oldOffset:=0;if w.ID==11{oldOffset=1}
		changedOffset:=(oldOffset+1)%int(w.Width);old:=s.Values[int(w.Offset)+oldOffset];s.Values[int(w.Offset)+changedOffset]^=1
		if s.Values[int(w.Offset)+oldOffset]!=old||!s.Changed(){t.Fatal("uncovered operand mutation missed")}
		if w.ID==11{opcode:=baselineSample(t);opcode.Values[w.Offset]^=1;if opcode.Values[int(w.Offset)+1]!=old||!opcode.Changed(){t.Fatal("point11 opcode mutation missed")}}
	})}
}
func TestV2AllThirtyBytesMissingFromS01Union(t *testing.T){
	count:=0
	for i,w:=range Windows(){if i>=14||w.ID==2||w.ID==3||w.ID==4{continue};oldOffset:=0;if w.ID==11{oldOffset=1}
		for off:=0;off<int(w.Width);off++{if off==oldOffset{continue};s:=baselineSample(t);s.Values[int(w.Offset)+off]^=1;if !s.Changed(){t.Fatal("S01 union blind byte missed",w.ID,off)};count++}
	}
	if count!=30{t.Fatal("wrong S01 union coverage gap",count)}
}
func TestV2HealthNeverBecomesChanged(t *testing.T){
	for _,status:=range []string{StatusModuleUnknown,StatusProfileUnverified,StatusUnreadable}{s,e:=ParseSample(status,"00000",fmt.Sprintf("%0116x",0));if e!=nil||s.Changed(){t.Fatal(status,s,e)}}
	s:=baselineSample(t);s.Status=StatusUnreadable;s.Mask &^=1;s.Values[0]=0;s.Values[1]=0;s.Values[2]^=1
	if s.Validate()!=nil||s.Changed(){t.Fatal("partial stable changed subset must stay health")}
	s=baselineSample(t);s.Status=StatusProfileUnverified;if s.Validate()==nil||s.Changed(){t.Fatal("unapproved profile claimed immutable bytes")}
	if baselineSample(t).Changed(){t.Fatal("unchanged normal TAB/skill/high-damage behavior became code evidence")}
}
func TestV2StrictMaskAndValueWidths(t *testing.T){
	for _,mask:=range []string{"ffff","1FFFF","20000","01ffff","+ffff"," 0000","0000g"}{if _,e:=ParseSample(StatusOK,mask,BaselineHex);e==nil{t.Fatal(mask)}}
	for _,values:=range []string{BaselineHex[:len(BaselineHex)-2],BaselineHex+"00","AA"+BaselineHex[2:]}{if _,e:=ParseSample(StatusOK,"1ffff",values);e==nil{t.Fatal(values)}}
	s:=baselineSample(t);s.Status=StatusUnreadable;s.Mask &^=1;if s.Validate()==nil{t.Fatal("unread bytes were not zeroed")}
	s=baselineSample(t);s.Mask=FullMask+1;if s.Validate()==nil{t.Fatal("extra mask bit accepted")}
	e:=baselineSample(t).Evidence();if len(e)!=17||e[9].ObservedHex!="be34120000"||e[13].ModuleID!=2{t.Fatal(e)}
	raw,_:=hex.DecodeString(BaselineHex);if len(raw)!=58{t.Fatal(len(raw))}
}
func TestV2StatusQualificationSemantics(t *testing.T){
	for _,row:=range []struct{status,catalog string;valid bool}{
		{StatusModuleUnknown,ZeroDigest,true},{StatusProfileUnverified,ZeroDigest,true},
		{StatusModuleUnknown,"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",false},
		{StatusProfileUnverified,"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",false},
		{StatusUnreadable,"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",true},
		{StatusUnreadable,ZeroDigest,false},{StatusOK,ZeroDigest,false},
		{StatusOK,"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",true},
	}{s:=Sample{Status:row.status};if row.status==StatusOK{s=baselineSample(t)};if (s.ValidateQualification(row.catalog)==nil)!=row.valid{t.Fatal(row)}}
}
