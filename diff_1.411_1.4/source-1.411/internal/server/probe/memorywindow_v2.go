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
	"qqtang/internal/game/memorywindowv2"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// All mutable fields are protected by the owning connection's session mutex.
// No I15 producer/counter, movement state or native memory write is reused.
type memoryWindowV2Binding struct {
	Scope integrity15Scope
	CatalogApproval *memoryWindowV2ApprovalSnapshot // Immutable READY-era approval, never wire-provided.
	Producer,Challenge,ScopeSHA256,BindingSHA256,QualificationSHA256 string
	LastSequence uint32
	LastHealthOrdinal uint64 // Retained for complete durable-proof validation on exact retries.
	LastPayload,LastStatus,LastEvent string
	DeliveryEpoch atomic.Uint64
}
func isMemoryWindowV2Command(content string)bool{
	command,recognized:=normalizePlayerFeatureCommand(content);a:=strings.Fields(command)
	return recognized&&len(a)>=3&&a[0]=="memorywindow"&&a[1]=="v2"&&(a[2]=="ready"||a[2]=="report")
}
func memoryWindowV2Uint32(s string)(uint32,error){
	n,err:=strconv.ParseUint(s,10,32);if err!=nil||strconv.FormatUint(n,10)!=s{return 0,fmt.Errorf("noncanonical memorywindow-v2 integer")};return uint32(n),nil
}
func(server *Server) memoryWindowV2CatalogApproved(digest string)bool{
	if digest==memorywindowv2.ZeroDigest{return false}
	_,approved:=server.memoryWindowV2AcquireApproval(digest);return approved
}
// Called by postResponse after the dispatcher releases session.mu. Never send
// or enqueue while holding that mutex; the TCP writer has its own lifecycle.
func(server *Server) sendMemoryWindowV2Notice(session *connectionSession,scope integrity15Scope,binding *memoryWindowV2Binding,sequence uint32,content string){
	if session==nil||binding==nil{return}
	session.mu.Lock()
	if session.memoryWindowV2!=binding||binding.Scope!=scope||binding.LastSequence!=sequence||!server.memoryMonitorScopeCurrent(session,scope)||!server.memoryWindowV2ApprovalCurrent(binding.CatalogApproval,binding.QualificationSHA256){session.mu.Unlock();return}
	epoch:=binding.DeliveryEpoch.Load()
	approval,qualification:=binding.CatalogApproval,binding.QualificationSHA256
	tag,err:=scope.Security.replay.SignMemoryWindowV2Notice(scope.Security.identity,content)
	if err!=nil{session.mu.Unlock();return}
	connection,id,local,remote:=session.connection,session.connectionID,session.localAddress,session.remoteAddress
	template:=session.packetTemplate()
	packet,err:=game.BuildLocalRawSectionChatNotification(template,content+"|"+tag)
	session.mu.Unlock()
	if err!=nil||len(template)==0{return}
	server.enqueueTCPIfCurrent(connection,id,local,remote,packet,"qqt_memorywindow_v2_control",func()bool{
		// The writer must not wait for session.mu. Atomic lifetime/binding
		// checks suppress a superseded READY/ACK and a revoked/closed socket.
		if session.liveUIN.Load()!=scope.UIN||session.liveRoomID.Load()!=uint32(scope.RoomID)||session.adventureSecurity.Load()!=scope.Security||
			session.transportClosed.Load()||session.moderationKicked.Load()||binding.DeliveryEpoch.Load()!=epoch||
			!server.memoryWindowV2ApprovalCurrent(approval,qualification){return false}
		_,err:=scope.Security.replay.SignMemoryWindowV2Notice(scope.Security.identity,content)
		return err==nil
	})
	// This is queue acceptance, not delivery. A world/stage transition after
	// the locked snapshot is not made atomic with the eventual network write.
}

func(server *Server) handleMemoryWindowV2Command(session *connectionSession,response []byte,args []string)protocolMessageResult{
	result:=protocolMessageResult{handled:true,response:response,result:"qqt_memorywindow_v2_rejected"}
	if !server.config.EnableMemoryWindowV2Monitor {result.result="qqt_memorywindow_v2_disabled";return result}
	if server.playerStore==nil {result.result="qqt_memorywindow_v2_storage_unavailable";return result}
	scope,valid:=server.currentIntegrity15Scope(session)
	if !valid||session.spectatingRoomID.Load()!=0||len(args)<4||args[0]!="memorywindow"||args[1]!="v2" {return result}
	unsigned:=strings.Join(args[:len(args)-1]," ")
	commandMAC:=args[len(args)-1]
	if len(unsigned)+5+1+len(args[len(args)-1])>500||!scope.Security.replay.VerifyMemoryWindowV2Command(scope.Security.identity,unsigned,args[len(args)-1]){return result}
	args=args[:len(args)-1]
	login,lockErr:=scope.Security.lockMemoryMonitorLogin()
	if lockErr!=nil{result.result="qqt_memorywindow_v2_login_unavailable";return result}
	defer scope.Security.memoryMonitorMu.Unlock()
	// MAC verification is repeated after any grant-local wait and at commit.
	current:=func()bool{return server.memoryMonitorScopeCurrent(session,scope)&&scope.Security.replay.VerifyMemoryWindowV2Command(scope.Security.identity,unsigned,commandMAC)}
	if !current(){return result}
	if len(args)==10&&args[2]=="ready" {
		uin,e1:=memoryWindowV2Uint32(args[7]);gameID,e2:=memoryWindowV2Uint32(args[8]);stage,e3:=memoryWindowV2Uint32(args[9])
		if !memorywindowv2.CanonicalHex(args[6],16)||!memorywindowv2.CanonicalHex(args[5],32)||e1!=nil||e2!=nil||e3!=nil||uin!=scope.UIN||gameID!=scope.GameID||stage!=scope.StageID||
			!memorywindowv2.KnownDeclaration(args[3],args[4]) {
			if old:=session.memoryWindowV2;old!=nil{old.DeliveryEpoch.Add(1)}
			session.memoryWindowV2=nil;result.result="qqt_memorywindow_v2_unsupported_or_unbound";return result
		}
		// Zero qualifies only health. Nonzero READY captures one immutable Root
		// approval snapshot; a later replacement cannot revive an old binding.
		approval,approved:=server.memoryWindowV2AcquireApproval(args[5])
		if !approved {
			if old:=session.memoryWindowV2;old!=nil{old.DeliveryEpoch.Add(1)}
			session.memoryWindowV2=nil;result.result="qqt_memorywindow_v2_catalog_unapproved";return result
		}
		binding:=session.memoryWindowV2
		if binding==nil||binding.Scope!=scope||binding.Producer!=args[6]||binding.QualificationSHA256!=args[5]||binding.CatalogApproval!=approval {
			var nonce [16]byte;if _,err:=rand.Read(nonce[:]);err!=nil{result.result="qqt_memorywindow_v2_challenge_unavailable";return result}
			scopeHash:=sha256.Sum256([]byte(fmt.Sprintf("memorywindow-login-scope/v2/%x/%x/%d/%d/%d/%d",login.lifetime,scope.Security.identity,scope.UIN,scope.RoomID,scope.GameID,scope.StageID)))
			bindingHash:=sha256.Sum256([]byte(fmt.Sprintf("memorywindow-binding/v2/%x/%s/%s/%x",scopeHash,args[5],args[6],nonce)))
			if binding!=nil{binding.DeliveryEpoch.Add(1)}
			binding=&memoryWindowV2Binding{Scope:scope,CatalogApproval:approval,Producer:args[6],QualificationSHA256:args[5],Challenge:hex.EncodeToString(nonce[:]),ScopeSHA256:hex.EncodeToString(scopeHash[:]),BindingSHA256:hex.EncodeToString(bindingHash[:])}
			session.memoryWindowV2=binding
		}
		if !server.memoryWindowV2ApprovalCurrent(approval,args[5]){binding.DeliveryEpoch.Add(1);session.memoryWindowV2=nil;result.result="qqt_memorywindow_v2_catalog_unapproved";return result}
		content:=fmt.Sprintf("QQT_MW2|%d|READY|%s|%d|%d|%s|%s|%s|%s|%d",scope.UIN,binding.Challenge,scope.GameID,scope.StageID,memorywindowv2.ManifestSHA256(),memorywindowv2.ProfileSHA256(),binding.QualificationSHA256,binding.Producer,scope.RoomID)
		readySequence:=binding.LastSequence
		result.result="qqt_memorywindow_v2_ready";result.postResponse=func(){server.sendMemoryWindowV2Notice(session,scope,binding,readySequence,content)};return result
	}
	if len(args)!=11||args[2]!="report"{return result}
	binding:=session.memoryWindowV2
	uin,e1:=memoryWindowV2Uint32(args[4]);gameID,e2:=memoryWindowV2Uint32(args[5]);stage,e3:=memoryWindowV2Uint32(args[6]);sequence,e4:=memoryWindowV2Uint32(args[7])
	sample,e5:=memorywindowv2.ParseSample(args[8],args[9],args[10])
	if binding==nil||binding.Scope!=scope||args[3]!=binding.Challenge||e1!=nil||e2!=nil||e3!=nil||e4!=nil||e5!=nil||uint32(uin)!=scope.UIN||uint32(gameID)!=scope.GameID||uint32(stage)!=scope.StageID||sequence==0{return result}
	if sample.ValidateQualification(binding.QualificationSHA256)!=nil{return result}
	if !server.memoryWindowV2ApprovalCurrent(binding.CatalogApproval,binding.QualificationSHA256){result.result="qqt_memorywindow_v2_catalog_unapproved";return result}
	reportCurrent:=func()bool{return current()&&session.memoryWindowV2==binding&&server.memoryWindowV2ApprovalCurrent(binding.CatalogApproval,binding.QualificationSHA256)}
	payload:=strings.Join(args[8:]," ")
	ack:=func(status,id string){
		content:=fmt.Sprintf("QQT_MW2|%d|ACK|%s|%d|%s|%s",scope.UIN,binding.Challenge,sequence,status,id)
		result.postResponse=func(){server.sendMemoryWindowV2Notice(session,scope,binding,sequence,content)}
	}
	duplicate:=uint32(sequence)==binding.LastSequence&&payload==binding.LastPayload
	if !duplicate&&(binding.LastSequence==^uint32(0)||sequence!=binding.LastSequence+1){return result}
	const protocol="memorywindow/v2"
	health:=sample.Status!=memorywindowv2.StatusOK
	fingerprint:=binding.QualificationSHA256+"/"+fmt.Sprintf("%s/%x/%x",sample.Status,sample.Mask,sample.Values)
	ordinal:=uint64(0)
	reuseHealth:=false
	if health {
		if duplicate {
			ordinal,reuseHealth=binding.LastHealthOrdinal,true
			if ordinal==0{result.result="qqt_memorywindow_v2_receipt_invalid";return result}
		}else{
			var reason string
			ordinal,reuseHealth,reason=login.planHealth(protocol,binding.ScopeSHA256,fingerprint,session.connectionID,time.Now())
			if reason!=""{result.result="qqt_memorywindow_v2_"+reason;return result}
		}
	}
	if !duplicate&&sample.Changed()&&!login.changeLastWrite[protocol].IsZero()&&time.Since(login.changeLastWrite[protocol])<3*time.Second{
		result.result="qqt_memorywindow_v2_change_rate_limited";return result
	}
	ctx,cancel:=context.WithTimeout(context.Background(),3*time.Second);defer cancel()
	// Only this trusted login's monitor mutex spans the DB. authMu is released
	// by currentIntegrity15Scope before every persistence operation.
	beforeCommit:=func()error{
		if !reportCurrent(){return fmt.Errorf("memory monitor authority, scope or catalog approval changed")}
		return nil
	}
	if err:=beforeCommit();err!=nil{return result}
	receipt,err:=server.playerStore.RecordMemoryWindowV2Observation(ctx,persistence.MemoryWindowV2ObservationRequest{
		UIN:scope.UIN,RoomID:scope.RoomID,GameID:scope.GameID,StageID:scope.StageID,
		ScopeSHA256:binding.ScopeSHA256,BindingSHA256:binding.BindingSHA256,
		ManifestSHA256:memorywindowv2.ManifestSHA256(),ProfileSHA256:memorywindowv2.ProfileSHA256(),QualificationSHA256:binding.QualificationSHA256,
		Sample:sample,BoundOnline:true,HealthOrdinal:ordinal,BeforeCommit:beforeCommit,
		// A trusted prior receipt must survive; retries never recreate its proof.
		RequireExisting:duplicate||reuseHealth,
	})
	if err!=nil{result.result="qqt_memorywindow_v2_persist_failed";return result}
	if (health&&receipt.Status!="monitor_health")||(!health&&sample.Changed()&&receipt.Status!="monitor_recorded")||
		(!health&&!sample.Changed()&&(receipt.Status!="no_change"||receipt.EventID!=""||receipt.Created))||
		(receipt.Status!="no_change"&&!memoryWindowCanonicalHex(receipt.EventID,32)){
		result.result="qqt_memorywindow_v2_receipt_invalid";return result
	}
	if duplicate&&(receipt.EventID!=binding.LastEvent||receipt.Status!=binding.LastStatus){
		result.result="qqt_memorywindow_v2_receipt_invalid";return result
	}
	// Count successful durable work before final ACK authority is checked.
	// Revocation/transport loss can suppress the ACK but cannot erase a row
	// already committed, nor give a reconnect a fresh login budget.
	if health {
		login.commitHealth(protocol,binding.ScopeSHA256,fingerprint,session.connectionID,receipt.EventID,ordinal,reuseHealth,time.Now())
	}else{
		login.clearHealth(protocol)
	}
	if receipt.Created&&sample.Changed(){login.changeLastWrite[protocol]=time.Now()}
	if !reportCurrent(){result.result="qqt_memorywindow_v2_scope_unavailable";return result}
	if duplicate{result.result="qqt_memorywindow_v2_duplicate";ack(receipt.Status,receipt.EventID);return result}
	binding.LastSequence=uint32(sequence);binding.LastPayload=payload;binding.LastStatus=receipt.Status;binding.LastEvent=receipt.EventID
	binding.LastHealthOrdinal=ordinal
	binding.DeliveryEpoch.Add(1)
	result.result="qqt_memorywindow_v2_"+receipt.Status;ack(receipt.Status,receipt.EventID)
	return result // Record/health only; no ban, experience mutation or kick branch.
}
