package game

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

// V2 never reuses a v1/I15 MAC domain, wire declaration, mask or sequence.
func memoryWindowV2MAC(key []byte, identity [16]byte, domain, content string) (string,error) {
	if len(key)!=32 || identity==([16]byte{}) || len(content)==0 || len(content)>500 { return "",fmt.Errorf("invalid memorywindow-v2 authenticated content") }
	mac:=hmac.New(sha256.New,key);mac.Write([]byte(domain));mac.Write(identity[:]);mac.Write([]byte(content))
	return hex.EncodeToString(mac.Sum(nil)),nil
}
func MemoryWindowV2CommandMAC(key []byte, identity [16]byte, command string) (string,error) { return memoryWindowV2MAC(key,identity,"QQTang memorywindow command v2\x00",command) }
func MemoryWindowV2NoticeMAC(key []byte, identity [16]byte, notice string) (string,error) { return memoryWindowV2MAC(key,identity,"QQTang memorywindow notice v2\x00",notice) }
func (session *SecureNextMapSession) VerifyMemoryWindowV2Command(identity [16]byte, command, tag string) bool {
	if session==nil{return false};session.mu.Lock();defer session.mu.Unlock()
	if session.closed||identity!=session.identity||len(tag)!=64{return false}
	want,err:=MemoryWindowV2CommandMAC(session.key[:],identity,command)
	return err==nil&&hmac.Equal([]byte(want),[]byte(tag))
}
func (session *SecureNextMapSession) SignMemoryWindowV2Notice(identity [16]byte, notice string)(string,error) {
	if session==nil{return "",fmt.Errorf("memorywindow-v2 login unavailable")};session.mu.Lock();defer session.mu.Unlock()
	if session.closed||identity!=session.identity{return "",fmt.Errorf("memorywindow-v2 login revoked")}
	return MemoryWindowV2NoticeMAC(session.key[:],identity,notice)
}
