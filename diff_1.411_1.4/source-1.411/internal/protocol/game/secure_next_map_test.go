package game

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"sync"
	"testing"
)

func secureNextMapFixture(t *testing.T) (SecureNextMapContext, GameNextMapRequest, []byte) {
	t.Helper()
	context := SecureNextMapContext{UIN: 1000001, ClientTag: 0x11223344, RoomID: 7, GameID: 11, StageGameID: 19, MapID: 1601}
	for index := range context.SessionID {
		context.SessionID[index] = byte(index + 1)
	}
	key := make([]byte, 32)
	for index := range key {
		key[index] = byte(index)
	}
	return context, GameNextMapRequest{PlayerID: 22, ClientTime: 12345, ContinueID: 1642, NextMapID: 1602}, key
}

func TestSecureNextMapReplayGuardSurvivesStageAndForgery(t *testing.T) {
	context, request, key := secureNextMapFixture(t)
	session, err := NewSecureNextMapSession(key, context.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	first, _ := SealSecureNextMap(context, 1, request, key)
	if got, err := session.Open(context, first); err != nil || got != request {
		t.Fatalf("first request = %+v, %v", got, err)
	}
	if _, err := session.Open(context, first); err == nil {
		t.Fatal("identical packet replay accepted")
	}
	forged := first
	forged.Body = append([]byte(nil), first.Body...)
	binary.BigEndian.PutUint64(forged.Body[31:39], 1_000_000)
	if _, err := session.Open(context, forged); err == nil {
		t.Fatal("forged counter accepted")
	}
	context.StageGameID, context.MapID = 20, 1602
	second, _ := SealSecureNextMap(context, 2, request, key)
	if _, err := session.Open(context, second); err != nil {
		t.Fatalf("stage transition or forgery consumed a valid counter: %v", err)
	}
	// A freshly authenticated old counter is still rejected on the next stage.
	stale, _ := SealSecureNextMap(context, 1, request, key)
	if _, err := session.Open(context, stale); err == nil {
		t.Fatal("stage change reset the replay counter")
	}
	third, _ := SealSecureNextMap(context, 3, request, key)
	var wait sync.WaitGroup
	results := make(chan bool, 8)
	for range 8 {
		wait.Add(1)
		go func() { defer wait.Done(); _, err := session.Open(context, third); results <- err == nil }()
	}
	wait.Wait()
	close(results)
	accepted := 0
	for ok := range results {
		if ok {
			accepted++
		}
	}
	if accepted != 1 {
		t.Fatalf("simultaneous replays accepted %d times", accepted)
	}
	session.Close()
	fourth, _ := SealSecureNextMap(context, 4, request, key)
	if _, err := session.Open(context, fourth); err == nil {
		t.Fatal("closed login retained usable material")
	}
}

func TestSecureNextMapAuthenticatedEncryption(t *testing.T) {
	context, request, key := secureNextMapFixture(t)
	event, err := SealSecureNextMap(context, 1, request, key)
	if err != nil {
		t.Fatal(err)
	}
	if event.Schema == RequestGameNextMap || len(event.Body) != secureNextMapBodySize {
		t.Fatal("legacy command/plaintext was sent as the secure request")
	}
	const nativeVector = "010102030405060708090a0b0c0d0e0f1000070000000b00000013000006410000000000000001e7aee36077ac192699695bf20aa2ab822d3e6d49fe2d4ddbddff0c5119ba"
	if hex.EncodeToString(event.Body) != nativeVector {
		t.Fatal("Go server does not match the verified native BCrypt vector")
	}
	got, sequence, err := OpenSecureNextMap(context, event, key)
	if err != nil || got != request || sequence != 1 {
		t.Fatalf("decoded=%+v sequence=%d err=%v", got, sequence, err)
	}
	other, err := SealSecureNextMap(context, 2, request, key)
	if err != nil || bytes.Equal(event.Body[secureNextMapHeaderSize:], other.Body[secureNextMapHeaderSize:]) {
		t.Fatal("two counters reuse encrypted plaintext/nonce")
	}
	// Every header, ciphertext and authentication-tag byte is protected.
	for index := range event.Body {
		tampered := event
		tampered.Body = append([]byte(nil), event.Body...)
		tampered.Body[index] ^= 1
		if _, _, err := OpenSecureNextMap(context, tampered, key); err == nil {
			t.Fatalf("tampering body byte %d was accepted", index)
		}
	}
	for _, mutate := range []func(*SecureNextMapContext){
		func(c *SecureNextMapContext) { c.SessionID[0] ^= 1 },
		func(c *SecureNextMapContext) { c.UIN++ },
		func(c *SecureNextMapContext) { c.ClientTag++ },
		func(c *SecureNextMapContext) { c.RoomID++ },
		func(c *SecureNextMapContext) { c.GameID++ },
		func(c *SecureNextMapContext) { c.StageGameID++ },
		func(c *SecureNextMapContext) { c.MapID++ },
	} {
		other := context
		mutate(&other)
		if _, _, err := OpenSecureNextMap(other, event, key); err == nil {
			t.Fatal("another connection/match/stage accepted the encrypted request")
		}
	}
	badKey := append([]byte(nil), key...)
	badKey[0] ^= 1
	if _, _, err := OpenSecureNextMap(context, event, badKey); err == nil {
		t.Fatal("another session key accepted the request")
	}
	// The original REQUEST_PLAY outer wrapper is unchanged; only its opaque
	// GameData uses the new secure schema, bypassing the old native TDR type.
	payload, err := MarshalGameEventPayload(event.UIN, event.ClientTag, event.Schema, event.Body)
	if err != nil {
		t.Fatal(err)
	}
	if binary.BigEndian.Uint16(payload[8:10]) != uint16(4+len(event.Body)) || binary.LittleEndian.Uint32(payload[10:14]) != uint32(RequestSecureGameNextMap) || !bytes.Equal(payload[14:], event.Body) {
		t.Fatal("REQUEST_PLAY wrapper changed")
	}
	t.Logf("native fixture secure body: %x", event.Body)
}

func TestSecureNextMapRejectsLegacyAndMalformedEnvelope(t *testing.T) {
	context, request, key := secureNextMapFixture(t)
	event, err := SealSecureNextMap(context, 1, request, key)
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range []int{0, 1, secureNextMapHeaderSize - 1, secureNextMapBodySize - 1, secureNextMapBodySize + 1} {
		bad := event
		bad.Body = make([]byte, size)
		copy(bad.Body, event.Body)
		if _, _, err := OpenSecureNextMap(context, bad, key); err == nil {
			t.Fatalf("length %d accepted", size)
		}
	}
	legacy := event
	legacy.Schema = RequestGameNextMap
	if _, _, err := OpenSecureNextMap(context, legacy, key); err == nil {
		t.Fatal("legacy command accepted as authenticated")
	}
	zeroCounter := event
	zeroCounter.Body = append([]byte(nil), event.Body...)
	binary.BigEndian.PutUint64(zeroCounter.Body[31:39], 0)
	if _, _, err := OpenSecureNextMap(context, zeroCounter, key); err == nil {
		t.Fatal("zero counter accepted")
	}
	if _, err := SealSecureNextMap(context, 0, request, key); err == nil {
		t.Fatal("zero sender counter accepted")
	}
	if _, err := SealSecureNextMap(context, 1, request, key[:16]); err == nil {
		t.Fatal("legacy 128-bit TEA key accepted as the AEAD key")
	}
}
