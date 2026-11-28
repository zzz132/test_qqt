package probe

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"qqtang/internal/game/memorywindow"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// All mutable fields are protected by the owning connection's session mutex.
// No I15 producer/counter, movement state or native memory write is reused.
type memoryWindowBinding struct {
	Scope integrity15Scope
	Producer,Challenge,ScopeSHA256,BindingSHA256 string
	LastSequence uint32
	LastHealthOrdinal uint64 // Retained for complete durable-proof validation on exact retries.
	LastPayload,LastStatus,LastEvent string
	DeliveryEpoch atomic.Uint64 // Writer predicate never reads session-owned fields.
}
type memoryWindowHealthReceipt struct {
	Scope integrity15Scope
	Status string
	Mask uint8
	EventID string
}

func isMemoryWindowCommand(content string)bool{
	command,recognized:=normalizePlayerFeatureCommand(content);a:=strings.Fields(command)
	return recognized&&len(a)>=3&&a[0]=="memorywindow"&&a[1]=="v1"&&(a[2]=="ready"||a[2]=="report")
}
func memoryWindowCanonicalHex(s string,n int)bool{b,e:=hex.DecodeString(s);return e==nil&&len(b)==n&&hex.EncodeToString(b)==s}

// Called by postResponse after the dispatcher releases session.mu. Never send
// or enqueue while holding that mutex; the TCP writer has its own lifecycle.
func(server *Server) sendMemoryWindowNotice(session *connectionSession,scope integrity15Scope,binding *memoryWindowBinding,sequence uint32,content string){
	if session==nil||binding==nil{return}
	session.mu.Lock()
	if session.memoryWindow!=binding||binding.Scope!=scope||binding.LastSequence!=sequence||!server.memoryMonitorScopeCurrent(session,scope){session.mu.Unlock();return}
	epoch:=binding.DeliveryEpoch.Load()
	tag,err:=scope.Security.replay.SignMemoryWindowNotice(scope.Security.identity,content)
	if err!=nil{session.mu.Unlock();return}
	connection,id,local,remote:=session.connection,session.connectionID,session.localAddress,session.remoteAddress
	template:=session.packetTemplate()
	packet,err:=game.BuildLocalRawSectionChatNotification(template,content+"|"+tag)
	session.mu.Unlock()
	if err!=nil||len(template)==0{return}
	server.enqueueTCPIfCurrent(connection,id,local,remote,packet,"qqt_memorywindow_control",func()bool{
		// The writer must not wait for session.mu. Atomic lifetime/binding
		// checks suppress a superseded READY/ACK and a revoked/closed socket.
		if session.liveUIN.Load()!=scope.UIN||session.liveRoomID.Load()!=uint32(scope.RoomID)||session.adventureSecurity.Load()!=scope.Security||
			session.transportClosed.Load()||session.moderationKicked.Load()||binding.DeliveryEpoch.Load()!=epoch{return false}
		_,err:=scope.Security.replay.SignMemoryWindowNotice(scope.Security.identity,content)
		return err==nil
	})
	// This is queue acceptance, not delivery. A world/stage transition after
	// the locked snapshot is not made atomic with the eventual network write.
}

func(server *Server) handleMemoryWindowCommand(session *connectionSession,response []byte,args []string)protocolMessageResult{
	result:=protocolMessageResult{handled:true,response:response,result:"qqt_memorywindow_rejected"}
	if !server.config.EnableMemoryWindowMonitor {result.result="qqt_memorywindow_disabled";return result}
	if server.playerStore==nil {result.result="qqt_memorywindow_storage_unavailable";return result}
	scope,valid:=server.currentIntegrity15Scope(session)
	if !valid||session.spectatingRoomID.Load()!=0||len(args)<4||args[0]!="memorywindow"||args[1]!="v1" {return result}
	unsigned:=strings.Join(args[:len(args)-1]," ")
	commandMAC:=args[len(args)-1]
	if len(unsigned)+5+1+len(args[len(args)-1])>500||!scope.Security.replay.VerifyMemoryWindowCommand(scope.Security.identity,unsigned,args[len(args)-1]){return result}
	args=args[:len(args)-1]
	login,lockErr:=scope.Security.lockMemoryMonitorLogin()
	if lockErr!=nil{result.result="qqt_memorywindow_login_unavailable";return result}
	defer scope.Security.memoryMonitorMu.Unlock()
	// MAC verification is repeated after any grant-local wait and at commit.
	current:=func()bool{return server.memoryMonitorScopeCurrent(session,scope)&&scope.Security.replay.VerifyMemoryWindowCommand(scope.Security.identity,unsigned,commandMAC)}
	if !current(){return result}
	if len(args)==12&&args[2]=="ready"{
		uin,e1:=strconv.ParseUint(args[6],10,32);gameID,e2:=strconv.ParseUint(args[7],10,32);stage,e3:=strconv.ParseUint(args[8],10,32)
		stamp,e4:=strconv.ParseUint(args[10],16,32);size,e5:=strconv.ParseUint(args[11],16,32)
		if !memoryWindowCanonicalHex(args[5],16)||e1!=nil||e2!=nil||e3!=nil||e4!=nil||e5!=nil||uint32(uin)!=scope.UIN||uint32(gameID)!=scope.GameID||uint32(stage)!=scope.StageID||
			!memorywindow.KnownDeclaration(args[3],args[4],args[9],uint32(stamp),uint32(size)){
			if old:=session.memoryWindow;old!=nil{old.DeliveryEpoch.Add(1)}
			session.memoryWindow=nil;result.result="qqt_memorywindow_unsupported_or_unbound";return result
		}
		binding:=session.memoryWindow
		if binding==nil||binding.Scope!=scope||binding.Producer!=args[5]{
			var nonce [16]byte;if _,err:=rand.Read(nonce[:]);err!=nil{result.result="qqt_memorywindow_challenge_unavailable";return result}
			// A private random lifetime distinguishes fresh password proofs, even
			// if a fixture reuses the same key. Socket/producer are not scope IDs.
			scopeHash:=sha256.Sum256([]byte(fmt.Sprintf("memorywindow-login-scope/v1/%x/%x/%d/%d/%d/%d",login.lifetime,scope.Security.identity,scope.UIN,scope.RoomID,scope.GameID,scope.StageID)))
			bindingHash:=sha256.Sum256([]byte(fmt.Sprintf("memorywindow-binding/v1/%x/%s/%x",scopeHash,args[5],nonce)))
			if binding!=nil{binding.DeliveryEpoch.Add(1)}
			binding=&memoryWindowBinding{Scope:scope,Producer:args[5],Challenge:hex.EncodeToString(nonce[:]),ScopeSHA256:hex.EncodeToString(scopeHash[:]),BindingSHA256:hex.EncodeToString(bindingHash[:])}
			session.memoryWindow=binding
		}
		content:=fmt.Sprintf("QQT_MW1|%d|READY|%s|%d|%d|%s|%s|%s|%d",scope.UIN,binding.Challenge,scope.GameID,scope.StageID,memorywindow.ManifestSHA256(),memorywindow.ProfileSHA256(),binding.Producer,scope.RoomID)
		readySequence:=binding.LastSequence
		result.result="qqt_memorywindow_ready";result.postResponse=func(){server.sendMemoryWindowNotice(session,scope,binding,readySequence,content)};return result
	}
	if len(args)!=11||args[2]!="report"{return result}
	binding:=session.memoryWindow
	uin,e1:=strconv.ParseUint(args[4],10,32);gameID,e2:=strconv.ParseUint(args[5],10,32);stage,e3:=strconv.ParseUint(args[6],10,32);sequence,e4:=strconv.ParseUint(args[7],10,32)
	sample,e5:=memorywindow.ParseSample(args[8],args[9],args[10])
	if binding==nil||binding.Scope!=scope||args[3]!=binding.Challenge||e1!=nil||e2!=nil||e3!=nil||e4!=nil||e5!=nil||uint32(uin)!=scope.UIN||uint32(gameID)!=scope.GameID||uint32(stage)!=scope.StageID||sequence==0{return result}
	payload:=strings.Join(args[8:]," ")
	ack:=func(status,id string){
		content:=fmt.Sprintf("QQT_MW1|%d|ACK|%s|%d|%s|%s",scope.UIN,binding.Challenge,sequence,status,id)
		result.postResponse=func(){server.sendMemoryWindowNotice(session,scope,binding,uint32(sequence),content)}
	}
	duplicate:=uint32(sequence)==binding.LastSequence&&payload==binding.LastPayload
	if !duplicate&&sequence!=uint64(binding.LastSequence)+1{return result}
	const protocol="memorywindow/v1"
	health:=sample.Status!=memorywindow.StatusOK
	fingerprint:=fmt.Sprintf("%s/%x/%x",sample.Status,sample.Mask,sample.Values)
	ordinal:=uint64(0)
	reuseHealth:=false
	if health {
		if duplicate {
			ordinal,reuseHealth=binding.LastHealthOrdinal,true
			if ordinal==0{result.result="qqt_memorywindow_receipt_invalid";return result}
		}else{
			var reason string
			ordinal,reuseHealth,reason=login.planHealth(protocol,binding.ScopeSHA256,fingerprint,session.connectionID,time.Now())
			if reason!=""{result.result="qqt_memorywindow_"+reason;return result}
		}
	}
	if !duplicate&&sample.Changed()&&!login.changeLastWrite[protocol].IsZero()&&time.Since(login.changeLastWrite[protocol])<3*time.Second{
		result.result="qqt_memorywindow_change_rate_limited";return result
	}
	ctx,cancel:=context.WithTimeout(context.Background(),3*time.Second);defer cancel()
	// Only this trusted login's monitor mutex spans the DB. authMu is released
	// by currentIntegrity15Scope before every persistence operation.
	beforeCommit:=func()error{
		if !current(){return fmt.Errorf("memory monitor authority unavailable or scope changed")}
		return nil
	}
	if err:=beforeCommit();err!=nil{return result}
	receipt,err:=server.playerStore.RecordMemoryWindowObservation(ctx,persistence.MemoryWindowObservationRequest{
		UIN:scope.UIN,RoomID:scope.RoomID,GameID:scope.GameID,StageID:scope.StageID,
		ScopeSHA256:binding.ScopeSHA256,BindingSHA256:binding.BindingSHA256,
		ManifestSHA256:memorywindow.ManifestSHA256(),ProfileSHA256:memorywindow.ProfileSHA256(),
		Sample:sample,BoundOnline:true,HealthOrdinal:ordinal,BeforeCommit:beforeCommit,
		// A trusted prior receipt must survive; retries never recreate its proof.
		RequireExisting:duplicate||reuseHealth,
	})
	if err!=nil{result.result="qqt_memorywindow_persist_failed";return result}
	if (health&&receipt.Status!="monitor_health")||(!health&&sample.Changed()&&receipt.Status!="monitor_recorded")||
		(!health&&!sample.Changed()&&(receipt.Status!="no_change"||receipt.EventID!=""||receipt.Created))||
		(receipt.Status!="no_change"&&!memoryWindowCanonicalHex(receipt.EventID,32)){
		result.result="qqt_memorywindow_receipt_invalid";return result
	}
	if duplicate&&(receipt.EventID!=binding.LastEvent||receipt.Status!=binding.LastStatus){
		result.result="qqt_memorywindow_receipt_invalid";return result
	}
	// Count successful durable work before final ACK authority is checked.
	// Revocation/transport loss can suppress the ACK but cannot erase a row
	// already committed, nor give a reconnect a fresh login budget.
	if health {
		login.commitHealth(protocol,binding.ScopeSHA256,fingerprint,session.connectionID,receipt.EventID,ordinal,reuseHealth,time.Now())
		session.memoryWindowHealth=&memoryWindowHealthReceipt{Scope:scope,Status:sample.Status,Mask:sample.Mask,EventID:receipt.EventID}
	}else{
		login.clearHealth(protocol)
		session.memoryWindowHealth=nil
	}
	if receipt.Created&&sample.Changed(){login.changeLastWrite[protocol]=time.Now()}
	// Compatibility diagnostic mirrors; these are never authority/budget inputs.
	session.memoryWindowHealthOrdinal=login.healthOrdinal
	session.memoryWindowHealthLastWrite=login.healthLastWrite
	session.memoryWindowChangeLastWrite=login.changeLastWrite[protocol]
	if !current(){result.result="qqt_memorywindow_scope_unavailable";return result}
	if duplicate{result.result="qqt_memorywindow_duplicate";ack(receipt.Status,receipt.EventID);return result}
	binding.LastSequence=uint32(sequence);binding.LastPayload=payload;binding.LastStatus=receipt.Status;binding.LastEvent=receipt.EventID
	binding.LastHealthOrdinal=ordinal
	binding.DeliveryEpoch.Add(1)
	result.result="qqt_memorywindow_"+receipt.Status;ack(receipt.Status,receipt.EventID)
	return result // Record/health only; no ban, experience mutation or kick branch.
}
