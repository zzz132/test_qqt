package game

import("encoding/hex";"encoding/json";"os";"strings";"testing")

func TestMemoryWindowV2CrossLanguageMACVectors(t *testing.T){
	raw,err:=os.ReadFile("testdata/memorywindow-v2-vectors.json");if err!=nil{t.Fatal(err)}
	var v struct{Key string `json:"key_hex"`;Identity string `json:"login_identity_hex"`;Vectors []struct{Direction string;Unsigned string `json:"unsigned_text"`;Input string `json:"mac_input_text"`;MAC string `json:"mac_hex"`}}
	if err=json.Unmarshal(raw,&v);err!=nil||len(v.Vectors)!=6{t.Fatal(err)}
	key,_:=hex.DecodeString(v.Key);identityRaw,_:=hex.DecodeString(v.Identity);var identity [16]byte;copy(identity[:],identityRaw)
	for _,row:=range v.Vectors{
		var got,opposite,v1,legacy string
		if row.Direction=="command"{
			if row.Input!=strings.TrimPrefix(row.Unsigned,"/qqt ")||len(row.Unsigned)+65>500{t.Fatal("prefix/length contract")}
			got,err=MemoryWindowV2CommandMAC(key,identity,row.Input);opposite,_=MemoryWindowV2NoticeMAC(key,identity,row.Input);v1,_=MemoryWindowCommandMAC(key,identity,row.Input);legacy,_=Integrity15CommandMAC(key,identity,row.Input)
		}else{got,err=MemoryWindowV2NoticeMAC(key,identity,row.Unsigned);opposite,_=MemoryWindowV2CommandMAC(key,identity,row.Unsigned);v1,_=MemoryWindowNoticeMAC(key,identity,row.Unsigned);legacy,_=Integrity15NoticeMAC(key,identity,row.Unsigned)}
		if err!=nil||got!=row.MAC||got==opposite||got==v1||got==legacy{t.Fatal(row,got,err)}
	}
	var keyArray [32]byte;copy(keyArray[:],key);session:=&SecureNextMapSession{key:keyArray,identity:identity}
	command,tag:=v.Vectors[0].Input,v.Vectors[0].MAC
	if !session.VerifyMemoryWindowV2Command(identity,command,tag){t.Fatal("valid v2 rejected")}
	other:=identity;other[0]^=1;if session.VerifyMemoryWindowV2Command(other,command,tag)||session.VerifyMemoryWindowV2Command(identity,command+" ",tag){t.Fatal("cross epoch/content accepted")}
	session.Close();if session.VerifyMemoryWindowV2Command(identity,command,tag){t.Fatal("closed grant revived")}
	if _,err=session.SignMemoryWindowV2Notice(identity,"QQT_MW2|1|ACK");err==nil{t.Fatal("revoked key signed")}
	if _,err=MemoryWindowV2CommandMAC(key,identity,strings.Repeat("x",501));err==nil{t.Fatal("unbounded authenticated input")}
}
