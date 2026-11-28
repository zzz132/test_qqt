#pragma once
#include "../qqt-adventure-security/adapter.h"
#include "adapter.h"
#include "npc_intent_wire.h"
#include <atomic>
#include <limits>

namespace QqtNPCIntent {
using QqtPeerTransport::Actions;
struct Observation { Record record;uint64_t generation=0;uint32_t scene=0;uint64_t receivedAt=0,boundAt=0,localRevision=0; };
inline bool Fresh(const Observation& sample,uint64_t now) {return sample.generation && now>=sample.receivedAt && now-sample.receivedAt<FreshMs && now>=sample.boundAt && now-sample.boundAt<1500;}
enum class ReadResult {Missing,Fresh,Busy};
struct Diagnostics {uint64_t hello=0,bind=0,sent=0,received=0,rejected=0,reads=0,expired=0,coalesced=0;};
// Source monotonic timestamps need no shared boot epoch. The best observed
// transit delay is the baseline; additional queue age consumes the record's
// remaining lifetime instead of restarting350ms when a delayed packet arrives.
struct SourceClock {
    bool known=false;uint32_t origin=0,last=0;uint64_t originAt=0;int64_t bestLag=0;
    bool Age(uint32_t tick,uint64_t now,uint64_t& age) {
        if(!known){known=true;origin=last=tick;originAt=now;bestLag=0;age=0;return true;}
        if(now<originAt || int32_t(tick-last)<0 || uint32_t(tick-origin)>=0x80000000u)return false;
        const int64_t lag=int64_t(now-originAt)-int64_t(uint32_t(tick-origin));
        if(lag<bestLag)bestLag=lag;last=tick;age=uint64_t(lag-bestLag);
        return age<FreshMs;
    }
};
class Adapter {
public:
#ifdef QQT_NPC_INTENT_TEST
    void TestLock(bool held){if(held)AcquireSRWLockExclusive(&lock_);else ReleaseSRWLockExclusive(&lock_);}
#endif
    bool SetSession(const QqtAdventureSecurity::SessionMaterial& m,bool enabled) {
        QqtPeerTransport::Identity id{};Key key{};
        std::memcpy(id.data(),m.identity,16);std::memcpy(key.data(),m.key,32);
        if(m.magic!=0x31415351 || !m.uin || !QqtPeerTransport::Nonzero(id)) return false;
        AcquireSRWLockExclusive(&lock_);
        bool ok=true;
        if(active_ && identity_==id) ok=uin_==m.uin && key_==key;
        else if(active_ && key_==key) ok=false;
        else {
            SecureZeroMemory(key_.data(),key_.size());key_=key;identity_=id;uin_=m.uin;active_=true;
            counter_=reply_=0;socket_=INVALID_SOCKET;haveServer_=false;player_=0;stage_=0;scene_=0;
            ResetBinding();
        }
        if(ok) enabled_.store(enabled);ReleaseSRWLockExclusive(&lock_);
        SecureZeroMemory(key.data(),key.size());return ok;
    }
    bool Enabled() const {return enabled_.load();}
    // UI liveness is independent of socket liveness. A long UI pause can
    // leave old datagrams queued on a perfectly live socket. Rebind with a
    // new nonce before those delayed records can become fresh observations.
    // UI callbacks only invalidate atomics; the network poll owns the lock.
    void RequestFreshBinding() {if(!rebind_.exchange(true))++localRevision_;}
    bool Current(const Observation& sample,uint64_t now) const {
        return !rebind_.load() && sample.localRevision==localRevision_.load() && Fresh(sample,now);
    }
    // Called only after the real rule factory succeeds, including same-address
    // construction. This is not derived from mutable RNG or an idle timeout.
    void SceneConstructed() {
        if(!Enabled()) return;
        AcquireSRWLockExclusive(&lock_);if(!++scene_)++scene_;ResetBinding();ReleaseSRWLockExclusive(&lock_);
    }
    void ObserveNative(SOCKET socket,const unsigned char* p,int n,const sockaddr* to,int tolen,uint32_t stage) {
        if(!Enabled() || !p || n<18 || n>1024 || !to || tolen<int(sizeof(sockaddr_in)) || to->sa_family!=AF_INET || Read(p,2)!=uint64_t(n))return;
        const auto kind=Read(p+13,2);if(kind!=1 && kind!=2)return;if(kind==1 && n!=24)return;
        const auto& address=*reinterpret_cast<const sockaddr_in*>(to);
        AcquireSRWLockExclusive(&lock_);
        if(active_ && Read(p+9,4)==uin_ && Read(p+7,2) && (!haveServer_ || QqtUDPRecovery::SameAddress(server_,address)) && (haveServer_ || kind==1)) {
            const auto player=uint16_t(Read(p+7,2));
            if(socket_!=socket || player_!=player || stage_!=stage) ResetBinding();
            socket_=socket;player_=player;stage_=stage;server_=address;haveServer_=true;
        }
        ReleaseSRWLockExclusive(&lock_);
    }
    void ForgetSocket(SOCKET socket) {
        if(!Enabled())return;AcquireSRWLockExclusive(&lock_);
        if(socket_==socket){socket_=INVALID_SOCKET;ResetBinding();}ReleaseSRWLockExclusive(&lock_);
    }
    void Poll(SOCKET socket,uint64_t now,uint32_t stage,Actions& actions) {
        if(!Enabled())return;AcquireSRWLockExclusive(&lock_);
        if(!active_ || !haveServer_ || socket_!=socket || !player_ || !stage){ReleaseSRWLockExclusive(&lock_);return;}
        if(rebind_.exchange(false))ResetBinding();
        if(!nonce_){ReleaseSRWLockExclusive(&lock_);return;}
        if(stage_!=stage){stage_=stage;ResetBinding();}
        if(!lastHello_ || now-lastHello_>=500) {
            Frame f=Own(Hello);f.payload.resize(8);QqtUDPRecovery::Put(f.payload.data(),nonce_,8);
            if(Emit(f,actions)){lastHello_=now;++diag_.hello;}
        }
        if(generation_ && now-boundAt_<1500 && host_==uin_ && scene_ && (!lastSent_ || now-lastSent_>=16)) {
            Frame f=Own(Snapshot);f.payload.resize(12);QqtUDPRecovery::Put(f.payload.data(),hostTick_,4);QqtUDPRecovery::Put(f.payload.data()+4,scene_,4);
            size_t count=0;
            for(size_t n=0;n<hostRecords_.size() && count<MaxRecords;++n) {
                const size_t index=cursor_++%hostRecords_.size();auto& slot=hostRecords_[index];
                if(!slot.record.id || slot.sent==slot.record.sequence || now-slot.at>=FreshMs)continue;
                const size_t at=f.payload.size();f.payload.resize(at+RecordSize);EncodeRecord(f.payload.data()+at,slot.record);
                slot.sent=slot.record.sequence;++count;
            }
            if(count){QqtUDPRecovery::Put(f.payload.data()+8,count,2);if(Emit(f,actions)){lastSent_=now;++diag_.sent;}}
        }
        ReleaseSRWLockExclusive(&lock_);
    }
    bool Receive(SOCKET socket,const unsigned char* p,size_t n,const sockaddr_in& from,uint64_t now,uint32_t stage) {
        if(!Enabled() || rebind_.load())return false;AcquireSRWLockExclusive(&lock_);
        Frame f;bool ok=!rebind_.load() && active_ && haveServer_ && socket==socket_ && stage && stage==stage_ && QqtUDPRecovery::SameAddress(from,server_) &&
            QqtNPCIntent::Open(p,n,key_,f) && f.identity==identity_ && f.uin==uin_ && f.player==player_ && f.game==stage && f.counter>reply_;
        if(ok && f.kind==Bind) {
            ok=Read(f.payload.data(),8)==nonce_ && f.peer==Read(f.payload.data()+8,4);
            if(ok){if(generation_!=f.generation || host_!=f.peer || room_!=f.room)ClearRecords();
                generation_=f.generation;host_=f.peer;room_=f.room;boundAt_=now;reply_=f.counter;++diag_.bind;}
        } else if(ok && f.kind==Snapshot) {
            ok=host_ && host_!=uin_ && f.peer==host_ && f.generation==generation_ && f.room==room_ && now-boundAt_<1500;
            if(ok){
                const uint32_t scene=uint32_t(Read(f.payload.data()+4,4));
                if(remoteScene_ && int32_t(scene-remoteScene_)<0)ok=false;
                if(ok){if(remoteScene_!=scene){for(auto& e:received_)e={};remoteScene_=scene;sourceClock_={};++localRevision_;}
                    uint64_t age=0;ok=sourceClock_.Age(uint32_t(Read(f.payload.data(),4)),now,age) && age<=now;
                    if(ok){for(size_t i=0;i<Read(f.payload.data()+8,2);++i){Record r;DecodeRecord(f.payload.data()+12+i*RecordSize,r);Store(r,now-age,now);}
                        reply_=f.counter;++diag_.received;}}
            }
        } else ok=false;
        if(!ok)++diag_.rejected;ReleaseSRWLockExclusive(&lock_);return ok;
    }
    // UI callbacks never wait behind network authentication/encryption.
    bool Publish(const Record* records,size_t count,uint32_t tick,uint64_t now) {
        if(!Enabled() || rebind_.load() || count>256 || (!records && count) || !TryAcquireSRWLockExclusive(&lock_))return false;
        if(rebind_.load()){ReleaseSRWLockExclusive(&lock_);return false;}
        for(auto& slot:hostRecords_)slot.seen=false;
        for(size_t n=0;n<count;++n){const auto& r=records[n];if(!Valid(r))continue;Host* slot=nullptr;
            for(auto& e:hostRecords_)if(e.record.id==r.id){slot=&e;break;}
            if(!slot)for(auto& e:hostRecords_)if(!e.record.id){slot=&e;break;}
            if(!slot)continue;if(slot->record.id && slot->sent!=slot->record.sequence)++diag_.coalesced;
            slot->record=r;slot->at=now;slot->seen=true;
        }
        for(auto& e:hostRecords_)if(!e.seen)e={};hostTick_=tick;ReleaseSRWLockExclusive(&lock_);return true;
    }
    ReadResult Latest(uint16_t id,uint32_t stage,uint64_t now,Observation& out) {
        if(!Enabled() || rebind_.load())return ReadResult::Missing;
        if(!TryAcquireSRWLockExclusive(&lock_))return ReadResult::Busy;
        bool ok=false;
        if(!rebind_.load() && stage && stage==stage_ && generation_ && host_!=uin_ && now-boundAt_<1500)
            for(const auto& e:received_)if(e.record.id==id){if(now-e.at<FreshMs){out={e.record,generation_,remoteScene_,e.at,boundAt_,localRevision_.load()};ok=true;++diag_.reads;}else ++diag_.expired;break;}
        ReleaseSRWLockExclusive(&lock_);return ok?ReadResult::Fresh:ReadResult::Missing;
    }
    bool Inspect(Diagnostics& d){if(!TryAcquireSRWLockShared(&lock_))return false;d=diag_;ReleaseSRWLockShared(&lock_);return true;}
private:
    struct Received {Record record;uint64_t at=0;};
    struct Host {Record record;uint64_t at=0;uint32_t sent=0;bool seen=false;};
    void Store(const Record& r,uint64_t at,uint64_t now) {
        Received* slot=nullptr;for(auto& e:received_)if(e.record.id==r.id){slot=&e;break;}
        if(slot && (int32_t(r.incarnation-slot->record.incarnation)<0 || (r.incarnation==slot->record.incarnation && int32_t(r.sequence-slot->record.sequence)<=0)))return;
        if(!slot)for(auto& e:received_)if(!e.record.id || now-e.at>=FreshMs){slot=&e;break;}
        if(slot)*slot={r,at};
    }
    Frame Own(unsigned char kind) {
        Frame f;f.kind=kind;f.identity=identity_;f.uin=uin_;f.player=player_;f.game=stage_;
        if(kind!=Hello){f.room=room_;f.generation=generation_;}
        if(counter_!=std::numeric_limits<uint64_t>::max())f.counter=++counter_;return f;
    }
    bool Emit(const Frame& f,Actions& actions){Bytes wire;if(actions.size()>=16 || !QqtNPCIntent::Seal(f,key_,wire))return false;actions.push_back({server_,std::move(wire)});return true;}
    void ClearRecords(){for(auto& e:received_)e={};for(auto& e:hostRecords_)e={};remoteScene_=0;cursor_=0;sourceClock_={};++localRevision_;}
    void ResetBinding(){ClearRecords();room_=0;generation_=0;host_=0;lastHello_=lastSent_=boundAt_=0;nonce_=0;
        if(BCryptGenRandom(nullptr,reinterpret_cast<PUCHAR>(&nonce_),sizeof(nonce_),BCRYPT_USE_SYSTEM_PREFERRED_RNG)<0)nonce_=0;}
    SRWLOCK lock_=SRWLOCK_INIT;std::atomic<bool> enabled_{false},rebind_{false};std::atomic<uint64_t> localRevision_{1};bool active_=false,haveServer_=false;
    SOCKET socket_=INVALID_SOCKET;sockaddr_in server_{};Key key_{};QqtPeerTransport::Identity identity_{};
    uint32_t uin_=0,stage_=0,host_=0,scene_=0,remoteScene_=0,hostTick_=0;
    uint16_t player_=0,room_=0;uint64_t counter_=0,reply_=0,nonce_=0,generation_=0,lastHello_=0,lastSent_=0,boundAt_=0;
    size_t cursor_=0;std::array<Received,256> received_{};std::array<Host,256> hostRecords_{};Diagnostics diag_{};
    SourceClock sourceClock_{};
};
}
