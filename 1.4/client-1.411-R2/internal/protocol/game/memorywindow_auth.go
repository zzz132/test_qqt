package game

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

func memoryWindowMAC(key []byte,identity [16]byte,domain,content string)(string,error){
	if len(key)!=32||identity==([16]byte{})||len(content)==0||len(content)>500{return "",fmt.Errorf("invalid memorywindow authenticated content")}
	mac:=hmac.New(sha256.New,key);mac.Write([]byte(domain));mac.Write(identity[:]);mac.Write([]byte(content))
	return hex.EncodeToString(mac.Sum(nil)),nil
}
func MemoryWindowCommandMAC(key []byte,identity [16]byte,command string)(string,error){
	return memoryWindowMAC(key,identity,"QQTang memorywindow command v1\x00",command)
}
func MemoryWindowNoticeMAC(key []byte,identity [16]byte,notice string)(string,error){
	return memoryWindowMAC(key,identity,"QQTang memorywindow notice v1\x00",notice)
}
func(session *SecureNextMapSession) VerifyMemoryWindowCommand(identity [16]byte,command,tag string)bool{
	if session==nil{return false};session.mu.Lock();defer session.mu.Unlock()
	if session.closed||identity!=session.identity||len(tag)!=64{return false}
	want,err:=MemoryWindowCommandMAC(session.key[:],identity,command)
	return err==nil&&hmac.Equal([]byte(want),[]byte(tag))
}
func(session *SecureNextMapSession) SignMemoryWindowNotice(identity [16]byte,notice string)(string,error){
	if session==nil{return "",fmt.Errorf("memorywindow login unavailable")};session.mu.Lock();defer session.mu.Unlock()
	if session.closed||identity!=session.identity{return "",fmt.Errorf("memorywindow login revoked")}
	return MemoryWindowNoticeMAC(session.key[:],identity,notice)
}
