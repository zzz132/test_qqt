package game

import("encoding/hex";"encoding/json";"os";"strings";"testing")

func TestMemoryWindowPublicCrossLanguageMACVectors(t *testing.T){
	raw,err:=os.ReadFile("testdata/memorywindow-v1-vectors.json");if err!=nil{t.Fatal(err)}
	var v struct{Key string `json:"key_hex"`;Identity string `json:"login_identity_hex"`;Vectors []struct{Direction string;Unsigned string `json:"unsigned_text"`;Input string `json:"mac_input_text"`;MAC string `json:"mac_hex"`}}
	if err=json.Unmarshal(raw,&v);err!=nil||len(v.Vectors)!=6{t.Fatal(err)}
	key,_:=hex.DecodeString(v.Key);identityRaw,_:=hex.DecodeString(v.Identity);var identity [16]byte;copy(identity[:],identityRaw)
	for _,row:=range v.Vectors{
		var got,opposite,legacy string
		if row.Direction=="command"{
			if row.Input!=strings.TrimPrefix(row.Unsigned,"/qqt "){t.Fatal("wrong command prefix rule")}
			got,err=MemoryWindowCommandMAC(key,identity,row.Input);opposite,_=MemoryWindowNoticeMAC(key,identity,row.Input);legacy,_=Integrity15CommandMAC(key,identity,row.Input)
		}else{got,err=MemoryWindowNoticeMAC(key,identity,row.Unsigned);opposite,_=MemoryWindowCommandMAC(key,identity,row.Unsigned);legacy,_=Integrity15NoticeMAC(key,identity,row.Unsigned)}
		if err!=nil||got!=row.MAC||got==opposite||got==legacy{t.Fatal(row,got,err)}
	}
	var keyArray [32]byte;copy(keyArray[:],key)
	session:=&SecureNextMapSession{key:keyArray,identity:identity}
	command:=v.Vectors[0].Input;tag:=v.Vectors[0].MAC
	if !session.VerifyMemoryWindowCommand(identity,command,tag){t.Fatal("new domain valid MAC rejected")}
	other:=identity;other[0]^=1
	if session.VerifyMemoryWindowCommand(other,command,tag)||session.VerifyMemoryWindowCommand(identity,command+" ",tag){t.Fatal("wrong epoch/content accepted")}
	session.Close()
	if session.VerifyMemoryWindowCommand(identity,command,tag){t.Fatal("closed grant revived")}
	if _,err=session.SignMemoryWindowNotice(identity,"QQT_MW1|1|ACK");err==nil{t.Fatal("revoked key signed")}
	if _,err=MemoryWindowCommandMAC(key,identity,strings.Repeat("x",501));err==nil{t.Fatal("unbounded command")}
}
