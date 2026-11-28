package persistence

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"qqtang/internal/game/memorywindow"
)

type MemoryWindowObservationRequest struct {
	UIN uint32
	RoomID uint16
	GameID,StageID uint32
	ScopeSHA256,BindingSHA256 string
	ManifestSHA256,ProfileSHA256 string
	Sample memorywindow.Sample
	BoundOnline bool
	// Server-owned transition ordinal; never the producer sequence or tick.
	HealthOrdinal uint64
	// Server-owned: an already accepted duplicate or known login health receipt
	// must verify its original durable row. Never decoded from client input.
	RequireExisting bool
	// Optional server-owned scope/owner/revocation recheck, not persisted.
	// This runs before Commit, without claiming atomicity with a later revoke.
	// The ingress must recheck once more before sending an ACK after Commit.
	BeforeCommit func() error
}
type MemoryWindowObservationReceipt struct {
	EventID string `json:"event_id,omitempty"`
	Status string `json:"status"`
	Created bool `json:"created"`
}
type MemoryWindowObservationAudit struct {
	UIN uint32 `json:"uin"`
	RoomID uint16 `json:"room_id"`
	GameID uint32 `json:"game_id"`
	StageID uint32 `json:"stage_id"`
	ScopeSHA256 string `json:"scope_sha256"`
	FirstBindingSHA256 string `json:"first_binding_sha256"`
	ManifestSHA256 string `json:"manifest_sha256"`
	ProfileSHA256 string `json:"profile_sha256"`
	Status string `json:"status"`
	ReadMask uint8 `json:"stable_read_mask"`
	ValuesHex string `json:"values_hex"`
	HealthOrdinal uint64 `json:"health_ordinal,omitempty"`
	Windows []memorywindow.WindowEvidence `json:"windows"`
	Function string `json:"function"`
	Action string `json:"action"`
	ActualAction string `json:"actual_action"`
	ExperienceDebit uint64 `json:"experience_debit"`
	SourceClaim string `json:"source_claim"`
}

func(store *PlayerStore) RecordMemoryWindowObservation(ctx context.Context,r MemoryWindowObservationRequest)(MemoryWindowObservationReceipt,error){
	empty:=MemoryWindowObservationReceipt{}
	audit,status,err:=canonicalMemoryWindowObservationAudit(r)
	if err!=nil{return empty,err}
	if status=="no_change"{return MemoryWindowObservationReceipt{Status:status},nil}
	values,action:=audit.ValuesHex,audit.Action
	// Producer restart and report retry cannot manufacture a second change row.
	// Health re-entry after recovery has a server-owned ordinal, not client time.
	// Preserve the v1 identity bytes; this repair does not rename existing rows.
	identity,err:=json.Marshal(struct{Scope,Manifest,Profile,Status,Values string;UIN,Game,Stage uint32;Mask uint8;HealthOrdinal uint64}{
		r.ScopeSHA256,r.ManifestSHA256,r.ProfileSHA256,r.Sample.Status,values,r.UIN,r.GameID,r.StageID,r.Sample.Mask,r.HealthOrdinal})
	if err!=nil{return empty,err}
	id:=enforcementEventID("memorywindow-observation/v1/"+string(identity))
	raw,err:=json.Marshal(audit);if err!=nil{return empty,err}
	tx,err:=store.db.BeginTx(ctx,nil);if err!=nil{return empty,err};defer tx.Rollback()
	created:=false
	if !r.RequireExisting{
		created,err=insertEnforcementEvidenceTx(ctx,tx,EnforcementEvidence{ID:id,Kind:"memory_window_v1",UIN:r.UIN,GameID:r.GameID,Action:action,Evidence:raw})
		if err!=nil{return empty,fmt.Errorf("persist window observation: %w",err)}
	}
	if !created{
		var kind,storedAction,proof string;var uin,gameID uint32
		if err=tx.QueryRowContext(ctx,`SELECT kind,uin,game_id,action,evidence_json FROM enforcement_evidence WHERE event_id=?`,id).Scan(&kind,&uin,&gameID,&storedAction,&proof);err!=nil{return empty,err}
		if kind!="memory_window_v1"||uin!=r.UIN||gameID!=r.GameID||storedAction!=action{
			return empty,fmt.Errorf("stored window receipt conflicts with indexed identity/action")
		}
		if err=validateStoredMemoryWindowObservation(proof,audit);err!=nil{return empty,err}
	}
	if r.BeforeCommit!=nil{if err=r.BeforeCommit();err!=nil{return empty,err}}
	if err=tx.Commit();err!=nil{return empty,err}
	return MemoryWindowObservationReceipt{EventID:id,Status:status,Created:created},nil
}

// This is the sole construction rule for both new and repeated v1 proofs.
// Version is bound by the immutable v1 kind, manifest/profile and ID namespace;
// no new optional JSON version is invented for records already written by S01.
func canonicalMemoryWindowObservationAudit(r MemoryWindowObservationRequest)(MemoryWindowObservationAudit,string,error){
	empty:=MemoryWindowObservationAudit{}
	if !r.BoundOnline||r.UIN==0||(r.GameID==0)!=(r.StageID==0)||r.GameID!=0&&r.RoomID==0||
		r.ManifestSHA256!=memorywindow.ManifestSHA256()||r.ProfileSHA256!=memorywindow.ProfileSHA256(){return empty,"",fmt.Errorf("window observation lacks supported online scope")}
	for _,digest:=range []string{r.ScopeSHA256,r.BindingSHA256}{raw,err:=hex.DecodeString(digest);if err!=nil||len(raw)!=32||hex.EncodeToString(raw)!=digest{return empty,"",fmt.Errorf("invalid window scope/binding digest")}}
	if err:=r.Sample.Validate();err!=nil{return empty,"",err}
	status,action,label:="monitor_health","health_only","监测健康待核；未判定作弊"
	if r.Sample.Status==memorywindow.StatusOK {
		if r.HealthOrdinal!=0{return empty,"",fmt.Errorf("healthy snapshot cannot carry health transition")}
		if !r.Sample.Changed(){return empty,"no_change",nil}
		status,action,label="monitor_recorded","record_only","指定窗口完整性变动；具体功能未知，未处罚"
	}else if r.HealthOrdinal==0 {return empty,"",fmt.Errorf("health observation lacks server transition")}
	values:=hex.EncodeToString(r.Sample.Values[:])
	audit:=MemoryWindowObservationAudit{UIN:r.UIN,RoomID:r.RoomID,GameID:r.GameID,StageID:r.StageID,ScopeSHA256:r.ScopeSHA256,FirstBindingSHA256:r.BindingSHA256,
		ManifestSHA256:r.ManifestSHA256,ProfileSHA256:r.ProfileSHA256,Status:r.Sample.Status,ReadMask:r.Sample.Mask,ValuesHex:values,HealthOrdinal:r.HealthOrdinal,
		Windows:r.Sample.Evidence(),Function:label,Action:action,ActualAction:"none",ExperienceDebit:0,
		SourceClaim:"authenticated owning-session client observation; declaration/profile are not remote attestation; static hook lifetimes remain unverified"}
	return audit,status,nil
}

func validateStoredMemoryWindowObservation(raw string,expected MemoryWindowObservationAudit) error {
	var previous MemoryWindowObservationAudit
	if err:=json.Unmarshal([]byte(raw),&previous);err!=nil{return fmt.Errorf("stored window proof cannot be decoded: %w",err)}
	if !integrity15ObservationDigest(previous.FirstBindingSHA256){return fmt.Errorf("stored window first binding is not canonical")}
	// A producer/socket rebuild may retain a different, valid first binding.
	// This is the only field permitted to differ from the current request.
	expected.FirstBindingSHA256=previous.FirstBindingSHA256
	want,err:=json.Marshal(expected);if err!=nil{return err}
	if err=validateMemoryWindowProofShape([]byte(raw),want);err!=nil{return err}
	got,err:=json.Marshal(previous);if err!=nil{return err}
	// Canonical struct serialization compares every field, including all six
	// fields of every ordered window recomputed by Sample.Evidence(). Whitespace
	// and JSON key order remain harmless; missing zero-valued fields do not.
	if !bytes.Equal(got,want){return fmt.Errorf("stored window proof differs from canonical sample/manifest semantics")}
	return nil
}

// Decode exactly one object and reject duplicate keys, including escaped key
// aliases. json.Unmarshal alone silently accepts duplicate and omitted fields.
func memoryWindowProofObject(raw []byte)(map[string]json.RawMessage,error){
	d:=json.NewDecoder(bytes.NewReader(raw))
	token,err:=d.Token();if err!=nil||token!=json.Delim('{'){return nil,fmt.Errorf("stored window proof requires an object")}
	fields:=make(map[string]json.RawMessage)
	for d.More(){
		token,err=d.Token();if err!=nil{return nil,err}
		key,ok:=token.(string);if !ok{return nil,fmt.Errorf("stored window proof key is not a string")}
		if _,exists:=fields[key];exists{return nil,fmt.Errorf("stored window proof has duplicate field %q",key)}
		var value json.RawMessage
		if err=d.Decode(&value);err!=nil{return nil,err}
		fields[key]=value
	}
	token,err=d.Token();if err!=nil||token!=json.Delim('}'){return nil,fmt.Errorf("stored window proof object is incomplete")}
	if _,err=d.Token();err!=io.EOF{return nil,fmt.Errorf("stored window proof has trailing data")}
	return fields,nil
}

func matchingMemoryWindowProofFields(raw,canonical []byte)(map[string]json.RawMessage,error){
	fields,err:=memoryWindowProofObject(raw);if err!=nil{return nil,err}
	want,err:=memoryWindowProofObject(canonical);if err!=nil{return nil,err}
	if len(fields)!=len(want){return nil,fmt.Errorf("stored window proof has missing or extra fields")}
	for key,value:=range want{
		actual,ok:=fields[key];if !ok{return nil,fmt.Errorf("stored window proof lacks field %q",key)}
		if memoryWindowProofJSONType(actual)!=memoryWindowProofJSONType(value){return nil,fmt.Errorf("stored window proof field %q has wrong JSON type",key)}
	}
	return fields,nil
}

func memoryWindowProofJSONType(raw []byte) byte {
	raw=bytes.TrimSpace(raw);if len(raw)==0{return 0}
	switch raw[0]{case 't','f':return 'b';case '-','0','1','2','3','4','5','6','7','8','9':return '#';default:return raw[0]}
}

func validateMemoryWindowProofShape(raw,canonical []byte) error {
	fields,err:=matchingMemoryWindowProofFields(raw,canonical);if err!=nil{return err}
	want,err:=memoryWindowProofObject(canonical);if err!=nil{return err}
	var windows,expected []json.RawMessage
	if err=json.Unmarshal(fields["windows"],&windows);err!=nil{return err}
	if err=json.Unmarshal(want["windows"],&expected);err!=nil{return err}
	if len(windows)!=len(expected){return fmt.Errorf("stored window proof has wrong window count")}
	for i:=range expected{if _,err=matchingMemoryWindowProofFields(windows[i],expected[i]);err!=nil{return err}}
	return nil
}
