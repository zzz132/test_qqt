#pragma once
#include "adapter.h"
#include <memory>
#include <new>

// Separate ordinary-network control for a Type3 peer's actual mode-0 socket.
// The original native datagram is observed only; it is never rewritten here.
namespace QqtUDPRendezvous {
constexpr size_t Size = 10 + QqtUDPRecovery::Size;
constexpr size_t PeerLimit = 8;
using Packet = std::array<unsigned char, Size>;
using QqtUDPRecovery::Put;
using QqtUDPRecovery::Read32;
using QqtUDPRecovery::SameAddress;
inline uint64_t Read64(const unsigned char* p) {
    uint64_t value=0;for(size_t i=0;i<8;++i)value=(value<<8)|p[i];return value;
}

inline bool DeriveKey(const unsigned char* identity, uint32_t uin, uint16_t player,
                      uint32_t targetUIN, uint16_t targetPlayer, const unsigned char* key,
                      std::array<unsigned char,32>& derived) {
    unsigned char context[28]{};
    std::memcpy(context,identity,16);
    Put(context+16,uin,4); Put(context+20,player,2);
    Put(context+22,targetUIN,4); Put(context+26,targetPlayer,2);
    BCRYPT_ALG_HANDLE alg=nullptr; BCRYPT_HASH_HANDLE hash=nullptr;
    if (BCryptOpenAlgorithmProvider(&alg,BCRYPT_SHA256_ALGORITHM,nullptr,BCRYPT_ALG_HANDLE_HMAC_FLAG)<0) return false;
    bool ok=BCryptCreateHash(alg,&hash,nullptr,0,const_cast<PUCHAR>(key),32,0)>=0;
    constexpr char domain[]="QQTang mode-0 peer rendezvous recovery v1";
    if(ok) ok=BCryptHashData(hash,reinterpret_cast<PUCHAR>(const_cast<char*>(domain)),sizeof(domain),0)>=0 &&
              BCryptHashData(hash,context,sizeof(context),0)>=0 &&
              BCryptFinishHash(hash,derived.data(),32,0)>=0;
    if(hash) BCryptDestroyHash(hash);
    BCryptCloseAlgorithmProvider(alg,0);
    return ok;
}

inline void Wrap(uint32_t targetUIN,uint16_t targetPlayer,const QqtUDPRecovery::Packet& inner,Packet& out) {
    out={}; std::memcpy(out.data(),"QRV1",4); Put(out.data()+4,targetUIN,4); Put(out.data()+8,targetPlayer,2);
    std::memcpy(out.data()+10,inner.data(),inner.size());
}
inline bool Unwrap(const Packet& input,QqtUDPRecovery::Packet& inner) {
    if(std::memcmp(input.data(),"QRV1",4) || std::memcmp(input.data()+10,"QUR1",4) ||
       !Read32(input.data()+4) || (!input[8] && !input[9])) return false;
    std::memcpy(inner.data(),input.data()+10,inner.size()); return true;
}

// Used by ordinary-network interoperability tests; production replies are signed
// by the server. All outer identity fields participate in the KDF.
inline bool Sign(Packet& packet,const std::array<unsigned char,32>& key) {
    QqtUDPRecovery::Packet inner{}; if(!Unwrap(packet,inner)) return false;
    std::array<unsigned char,32> derived{};
    const bool derivedOK=DeriveKey(inner.data()+5,Read32(inner.data()+21),uint16_t(inner[25]*256+inner[26]),
        Read32(packet.data()+4),uint16_t(packet[8]*256+packet[9]),key.data(),derived);
    const bool ok=derivedOK && QqtUDPRecovery::Sign(inner,derived);
    SecureZeroMemory(derived.data(),derived.size());
    if(ok) std::memcpy(packet.data()+10,inner.data(),inner.size());
    return ok;
}

struct WipeAdapter {
    void operator()(QqtUDPRecovery::Adapter* value) const {
        if(!value) return;
        value->~Adapter();
        SecureZeroMemory(value,sizeof(*value));
        ::operator delete(value);
    }
};

class Adapter {
    struct Slot {
        std::unique_ptr<QqtUDPRecovery::Adapter,WipeAdapter> replay;
        uint32_t targetUIN=0;
        uint16_t player=0,targetPlayer=0;
        SOCKET socket=INVALID_SOCKET;
        sockaddr_in server{};
        ULONGLONG observedAt=0,startedAt=0,completedAt=0;
        bool awaiting=false,completed=false;
    };
  public:
    ~Adapter() { SecureZeroMemory(&material_,sizeof(material_)); }
    bool SetSession(const QqtAdventureSecurity::SessionMaterial& m) {
        if(m.magic!=0x31415351 || !m.uin) return false;
        unsigned char nonzero=0; for(auto b:m.identity) nonzero|=b;
        if(!nonzero) return false;
        AcquireSRWLockExclusive(&lock_);
        if(active_ && !std::memcmp(material_.identity,m.identity,16)) {
            const bool same=material_.uin==m.uin && !std::memcmp(material_.key,m.key,32);
            ReleaseSRWLockExclusive(&lock_); return same;
        }
        if(active_ && !std::memcmp(material_.key,m.key,32)) { ReleaseSRWLockExclusive(&lock_); return false; }
        for(auto& slot:slots_) slot=Slot{};
        SecureZeroMemory(&material_,sizeof(material_)); material_=m; active_=true;
        counterFloor_=transportFloor_=0;
        ReleaseSRWLockExclusive(&lock_); return true;
    }

    bool Probe(SOCKET socket,const unsigned char* data,int length,const sockaddr* to,int tolen,
               ULONGLONG now,Packet& out) {
        if(socket==INVALID_SOCKET || !data || length!=30 || !to || tolen<int(sizeof(sockaddr_in)) ||
           to->sa_family!=AF_INET || data[0]!=0 || data[1]!=30 || data[13]!=0 || data[14]!=3 || data[17]!=12) return false;
        const uint16_t player=uint16_t(data[7]*256+data[8]),targetPlayer=uint16_t(data[18]*256+data[19]);
        const uint32_t uin=Read32(data+9),targetUIN=Read32(data+20);
        if(!player || !targetPlayer || player==targetPlayer || !targetUIN || targetUIN==uin || (!data[28]&&!data[29])) return false;
        uint32_t sum=0; for(int i=0;i<length;i+=2) sum+=uint32_t(data[i])|(uint32_t(data[i+1])<<8);
        sum=(sum&65535)+(sum>>16); sum=(sum&65535)+(sum>>16);
        if(static_cast<uint16_t>(~sum)!=0) return false;
        const auto address=*reinterpret_cast<const sockaddr_in*>(to);
        AcquireSRWLockExclusive(&lock_);
        const auto finish=[&](bool ok){ReleaseSRWLockExclusive(&lock_);return ok;};
        if(!active_ || uin!=material_.uin) return finish(false);
        Slot* slot=nullptr; Slot* free=nullptr; Slot* oldest=nullptr; ULONGLONG oldestWhen=0;
        for(auto& candidate:slots_) {
            if(candidate.replay && candidate.player==player && candidate.targetUIN==targetUIN && candidate.targetPlayer==targetPlayer) {
                slot=&candidate; break;
            }
            const ULONGLONG last=candidate.completedAt>candidate.observedAt?candidate.completedAt:candidate.observedAt;
            if(!free && (!candidate.replay || now-last>15000)) free=&candidate;
            if(candidate.replay && (!oldest || last<oldestWhen)){oldest=&candidate;oldestWhen=last;}
        }
        if(!slot) slot=free?free:oldest;
        if(!slot) return finish(false);
        if(!slot->replay || slot->player!=player || slot->targetUIN!=targetUIN || slot->targetPlayer!=targetPlayer) {
            *slot=Slot{};
            QqtAdventureSecurity::SessionMaterial child=material_;
            std::array<unsigned char,32> derived{};
            const bool ok=DeriveKey(material_.identity,uin,player,targetUIN,targetPlayer,material_.key,derived);
            if(ok) std::memcpy(child.key,derived.data(),derived.size());
            SecureZeroMemory(derived.data(),derived.size());
            if(!ok) { SecureZeroMemory(&child,sizeof(child));return finish(false); }
            slot->replay.reset(new (std::nothrow) QqtUDPRecovery::Adapter());
            if(!slot->replay) {SecureZeroMemory(&child,sizeof(child));*slot=Slot{};return finish(false);}
            const bool ready=slot->replay->SetSession(child);
            SecureZeroMemory(&child,sizeof(child));
            if(!ready) { *slot=Slot{};return finish(false); }
            if(counterFloor_ && !slot->replay->SeedRecoveryCounters(counterFloor_,transportFloor_)) {
                *slot=Slot{};return finish(false);
            }
            slot->player=player;slot->targetUIN=targetUIN;slot->targetPlayer=targetPlayer;
        }
        const bool samePath=slot->socket==socket && SameAddress(slot->server,address);
        if(samePath) {
            slot->observedAt=now;
            // After ACK, receive polling is silent. Only continuing native
            // Type3 activity requests a fresh proof before the 15-second lease.
            if(slot->completed && now-slot->completedAt<9000) return finish(false);
        }
        // This local selector feeds the existing recovery state machine only.
        // It is NOT sent, and cannot register or touch the gameplay endpoint.
        unsigned char selector[24]{};
        Put(selector,24,2);Put(selector+7,player,2);Put(selector+9,uin,4);Put(selector+13,1,2);selector[17]=6;
        QqtUDPRecovery::Packet inner{};
        if(!slot->replay->Probe(socket,selector,sizeof(selector),to,tolen,now,inner)) return finish(false);
        if(!samePath || !slot->awaiting || now-slot->startedAt>=8000) slot->startedAt=now;
        slot->observedAt=now;slot->socket=socket;slot->server=address;slot->awaiting=true;slot->completed=false;
        RecordHighWaterLocked(inner);Wrap(targetUIN,targetPlayer,inner,out);return finish(true);
    }

    // Poll retries only an already-started, unexpired flight. Unsupported old
    // servers and quiet native transports never cause an endless control stream.
    bool Poll(SOCKET socket,ULONGLONG now,Packet& out,sockaddr_in& to) {
        AcquireSRWLockExclusive(&lock_);
        for(auto& slot:slots_) {
            if(!slot.replay || slot.socket!=socket || !slot.awaiting) continue;
            if(now-slot.startedAt>=8000 || now-slot.observedAt>=8000) {slot.awaiting=false;continue;}
            QqtUDPRecovery::Packet inner{};
            if(slot.replay->Poll(socket,now,inner,to)) {
                RecordHighWaterLocked(inner);
                Wrap(slot.targetUIN,slot.targetPlayer,inner,out);
                ReleaseSRWLockExclusive(&lock_);return true;
            }
        }
        ReleaseSRWLockExclusive(&lock_);return false;
    }

    bool Confirm(SOCKET socket,const Packet& input,const sockaddr_in& from,ULONGLONG now,Packet& out) {
        QqtUDPRecovery::Packet inner{};if(!Unwrap(input,inner))return false;
        AcquireSRWLockExclusive(&lock_);
        Slot* slot=FindLocked(socket,input,from,now);
        QqtUDPRecovery::Packet reply{};
        const bool ok=slot && slot->replay->Confirm(socket,inner,from,now,reply);
        if(ok) Wrap(slot->targetUIN,slot->targetPlayer,reply,out);
        ReleaseSRWLockExclusive(&lock_);return ok;
    }
    bool Acknowledge(SOCKET socket,const Packet& input,const sockaddr_in& from,ULONGLONG now) {
        QqtUDPRecovery::Packet inner{};if(!Unwrap(input,inner))return false;
        AcquireSRWLockExclusive(&lock_);
        Slot* slot=FindLocked(socket,input,from,now);
        const bool ok=slot && slot->replay->Acknowledge(socket,inner,from,now);
        if(ok) {slot->awaiting=false;slot->completed=true;slot->completedAt=now;}
        ReleaseSRWLockExclusive(&lock_);return ok;
    }
    void ForgetSocket(SOCKET socket) {
        AcquireSRWLockExclusive(&lock_);
        for(auto& slot:slots_) if(slot.replay) {
            slot.replay->ForgetSocket(socket);
            if(slot.socket==socket){slot.socket=INVALID_SOCKET;slot.awaiting=false;slot.completed=false;}
        }
        ReleaseSRWLockExclusive(&lock_);
    }
  private:
    void RecordHighWaterLocked(const QqtUDPRecovery::Packet& packet) {
        const uint64_t counter=Read64(packet.data()+27),transport=Read64(packet.data()+35);
        if(counter>counterFloor_)counterFloor_=counter;
        if(transport>transportFloor_)transportFloor_=transport;
    }
    Slot* FindLocked(SOCKET socket,const Packet& input,const sockaddr_in& from,ULONGLONG now) {
        if(!active_)return nullptr;
        for(auto& slot:slots_) if(slot.replay && slot.awaiting && slot.socket==socket && SameAddress(slot.server,from) &&
            now-slot.startedAt<8000 && slot.targetUIN==Read32(input.data()+4) &&
            slot.targetPlayer==uint16_t(input[8]*256+input[9])) return &slot;
        return nullptr;
    }
    SRWLOCK lock_=SRWLOCK_INIT;
    QqtAdventureSecurity::SessionMaterial material_{};
    std::array<Slot,PeerLimit> slots_{};
    // These survive eviction/close/room churn for the entire password login.
    // Recreated peers strictly exceed every previously emitted namespace.
    uint64_t counterFloor_=0,transportFloor_=0;
    bool active_=false;
};
} // namespace QqtUDPRendezvous
