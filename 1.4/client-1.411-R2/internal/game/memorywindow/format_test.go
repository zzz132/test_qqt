package memorywindow

import("encoding/json";"encoding/hex";"strings";"testing")

func TestMemoryWindowFrozenManifestAndProfile(t *testing.T){
	if ManifestSHA256()!="b739822a3cd26ff1392ad821a02bb2d5aeb111db705b029e5db65dbbc951cfbe"||ProfileSHA256()!="89d4b3715c7e9acbba6b9480a7c4aa029ddf5fceb6c887ad82b4d5aaad265de3"{t.Fatal("canonical reviewed pins drifted")}
	var decoded struct{Windows []struct{ID uint8;RVA uint32;Width uint8;Expected string `json:"expected_hex"`}}
	if err:=json.Unmarshal(manifest,&decoded);err!=nil||len(decoded.Windows)!=4{t.Fatal(err)}
	s,err:=ParseSample(StatusOK,"f",BaselineHex);if err!=nil||s.Changed(){t.Fatal(s,err)}
	for i,w:=range s.Evidence(){d:=decoded.Windows[i];if d.ID!=w.ID||d.RVA!=w.RVA||d.Width!=w.Width||d.Expected!=w.ExpectedHex||w.ObservedHex!=w.ExpectedHex{t.Fatal(d,w)}}
	if !KnownDeclaration(ManifestSHA256(),ProfileSHA256(),ClientSHA256,ClientTimestamp,ClientImageSize)||KnownDeclaration(ManifestSHA256(),strings.Repeat("0",64),ClientSHA256,ClientTimestamp,ClientImageSize){t.Fatal("unknown profile accepted")}
}
func TestMemoryWindowEveryByteAndIncompleteSnapshots(t *testing.T){
	base,_:=hex.DecodeString(BaselineHex)
	for i:=range base {raw:=append([]byte(nil),base...);raw[i]^=1;s,e:=ParseSample(StatusOK,"f",hex.EncodeToString(raw));if e!=nil||!s.Changed(){t.Fatal(i,s,e)}}
	for _,status:=range []string{StatusModuleUnknown,StatusProfileUnverified,StatusUnreadable}{s,e:=ParseSample(status,"0",strings.Repeat("0",32));if e!=nil||s.Changed(){t.Fatal(s,e)}}
	// Changed readable subset is health, never a complete changed snapshot.
	partial:=make([]byte,16);copy(partial,base[:6]);partial[0]^=1
	s,e:=ParseSample(StatusUnreadable,"1",hex.EncodeToString(partial));if e!=nil||s.Changed(){t.Fatal("partial snapshot promoted to a change",s,e)}
	for _,x:=range [][3]string{{"ok","e",BaselineHex},{StatusUnreadable,"f",BaselineHex},{StatusModuleUnknown,"1",strings.Repeat("0",32)},
		{StatusProfileUnverified,"0",BaselineHex},{"unknown","0",strings.Repeat("0",32)},{"ok","F",BaselineHex},{"ok","f",strings.ToUpper(BaselineHex)},
		{"ok","0f",BaselineHex},{"ok","f",BaselineHex[:30]},{"ok","f",BaselineHex+"00"}}{
		if _,e:=ParseSample(x[0],x[1],x[2]);e==nil{t.Fatal("malformed accepted",x)}
	}
}
