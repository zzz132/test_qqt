#pragma once
#ifndef WIN32_LEAN_AND_MEAN
#define WIN32_LEAN_AND_MEAN
#endif
#ifndef NOMINMAX
#define NOMINMAX
#endif
#include <windows.h>
#include <bcrypt.h>
#include <array>
#include <vector>
#include <cstdint>
#include <cstring>
#include <limits>
#include <unordered_set>
namespace QqtShopAuth {
#pragma pack(push,1)
struct SessionMaterial { uint32_t magic,uin; unsigned char key[32],identity[16]; int64_t serverUnix; uint64_t transaction; };
struct FinishMaterial { uint32_t magic,accepted; unsigned char identity[16]; uint64_t transaction; };
#pragma pack(pop)
static_assert(sizeof(SessionMaterial)==72,"shop bridge ABI");
static_assert(sizeof(FinishMaterial)==32,"shop finish ABI");
inline bool Hmac(const unsigned char* key,const unsigned char* bytes,size_t size,unsigned char* out) {
    BCRYPT_ALG_HANDLE alg=nullptr; BCRYPT_HASH_HANDLE hash=nullptr; DWORD n=0,got=0;
    if(BCryptOpenAlgorithmProvider(&alg,BCRYPT_SHA256_ALGORITHM,nullptr,BCRYPT_ALG_HANDLE_HMAC_FLAG)<0)return false;
    if(BCryptGetProperty(alg,BCRYPT_OBJECT_LENGTH,reinterpret_cast<PUCHAR>(&n),sizeof(n),&got,0)<0){BCryptCloseAlgorithmProvider(alg,0);return false;}
    std::vector<unsigned char> object(n);bool ok=false;
    if(BCryptCreateHash(alg,&hash,object.data(),n,const_cast<PUCHAR>(key),32,0)>=0){
        ok=BCryptHashData(hash,const_cast<PUCHAR>(bytes),static_cast<ULONG>(size),0)>=0&&BCryptFinishHash(hash,out,32,0)>=0;
        BCryptDestroyHash(hash);
    }
    SecureZeroMemory(object.data(),object.size());BCryptCloseAlgorithmProvider(alg,0);return ok;
}
inline void BE(unsigned char* p,uint64_t n,unsigned count){for(unsigned i=0;i<count;++i)p[count-1-i]=static_cast<unsigned char>(n>>(i*8));}
inline uint32_t Read32(const unsigned char* p){return uint32_t(p[0])<<24|uint32_t(p[1])<<16|uint32_t(p[2])<<8|p[3];}
inline bool Eligible(uint32_t command){switch(command){case 0x0266:case 0x035e:case 0x035c:case 0x0259:case 0x008b:case 0x0085:return true;default:return false;}}
class Lock final {
    SRWLOCK* lock_;
public:explicit Lock(SRWLOCK& lock):lock_(&lock){AcquireSRWLockExclusive(lock_);}~Lock(){ReleaseSRWLockExclusive(lock_);}
    Lock(const Lock&)=delete;Lock& operator=(const Lock&)=delete;
};
class Adapter {
    SRWLOCK lock_=SRWLOCK_INIT;uint32_t uin_=0;
    std::array<unsigned char,16> identity_{};std::array<unsigned char,32> key_{};
    uint64_t counter_=0,tick_=0;int64_t serverUnix_=0;bool active_=false;
public:
    static Adapter& Instance(){static Adapter value;return value;}
    void Close(){Lock held(lock_);SecureZeroMemory(key_.data(),key_.size());identity_={};uin_=0;active_=false;}
    void RetainOnly(uint32_t uin,const unsigned char* identity){Lock held(lock_);if(active_&&(uin_!=uin||!identity||std::memcmp(identity_.data(),identity,16))){SecureZeroMemory(key_.data(),key_.size());identity_={};uin_=0;active_=false;}}
    bool SetSession(const SessionMaterial& m){
        unsigned char nonzero=0;for(auto c:m.identity)nonzero|=c;
        if(m.magic!=0x31534851||!m.uin||!nonzero||m.serverUnix<=0)return false;
        const char label[]="QQTang shop proof key v1";std::array<unsigned char,32> key{};
        if(!Hmac(m.key,reinterpret_cast<const unsigned char*>(label),sizeof(label),key.data()))return false;
        Lock held(lock_);
        if(active_&&!std::memcmp(identity_.data(),m.identity,16)){const bool same=uin_==m.uin&&key_==key;SecureZeroMemory(key.data(),key.size());return same;}
        SecureZeroMemory(key_.data(),key_.size());key_=key;uin_=m.uin;std::memcpy(identity_.data(),m.identity,16);
        counter_=0;tick_=GetTickCount64();serverUnix_=m.serverUnix;active_=true;SecureZeroMemory(key.data(),key.size());return true;
    }
    // The exact complete TDR payload and header enter before native QQTEA.
    bool Rewrite(unsigned char* body,uint32_t* length,const unsigned char* inner,uint32_t kind){
        Lock held(lock_);if(!active_)return true;if(!body||!length||!inner)return false;
        const uint16_t command=uint16_t(inner[0])<<8|inner[1];
        if(!Eligible(command)||*length<4||Read32(body)!=uin_)return true;
        if(*length>0x7f2-72||!kind||counter_==std::numeric_limits<uint64_t>::max()){*length=0;return false;}
        unsigned char header[40]={'Q','S','H','1'};std::memcpy(header+4,identity_.data(),16);BE(header+20,++counter_,8);
        BE(header+28,serverUnix_+(GetTickCount64()-tick_)/1000+30,8);BE(header+36,kind,4);
        const char domain[]="QQTang shop request v1";
        std::vector<unsigned char> input(reinterpret_cast<const unsigned char*>(domain),reinterpret_cast<const unsigned char*>(domain)+sizeof(domain));
        input.insert(input.end(),header,header+40);unsigned char binding[22]{};
        BE(binding,uin_,4);std::memcpy(binding+4,inner,14);BE(binding+18,*length,4);
        input.insert(input.end(),binding,binding+22);input.insert(input.end(),body,body+*length);
        unsigned char tag[32]{};if(!Hmac(key_.data(),input.data(),input.size(),tag)){*length=0;return false;}
        std::memcpy(body+*length,header,40);std::memcpy(body+*length+40,tag,32);*length+=72;
        SecureZeroMemory(tag,sizeof(tag));return true;
    }
};
// Serializes login changes, preparation, and publication of signing material.
// Binding supplies the existing readiness check. The session itself only becomes
// usable after a matching, unexpired commit under the current verified login.
template<class Binding>
class SessionTransactions {
    SRWLOCK lock_=SRWLOCK_INIT;
    Adapter& adapter_;
    Binding binding_;
    uint32_t loginUin_=0;
    std::array<unsigned char,16> loginIdentity_{};
    bool loginVerified_=false;
    uint64_t loginGeneration_=0, committed_=0, stagedAt_=0;
    SessionMaterial staged_{};
    // Keep used tickets until this login ends so cancelled requests cannot be replayed.
    std::unordered_set<uint64_t> seen_;
    static constexpr uint64_t lifetimeMs=60000;

    void Discard() {
        if(!staged_.transaction)return;
        SecureZeroMemory(&staged_,sizeof(staged_));
        binding_.Finish(false);
    }
    void Expire(uint64_t now) {
        if(staged_.transaction && now-stagedAt_>=lifetimeMs)Discard();
    }
    void ClearLogin() {
        Discard();adapter_.Close();
        loginUin_=0;loginIdentity_={};loginVerified_=false;committed_=0;seen_.clear();
    }
public:
    explicit SessionTransactions(Adapter& adapter):adapter_(adapter){}
    uint64_t BeginLogin(uint32_t uin,const unsigned char* identity) {
        Lock held(lock_);
        ++loginGeneration_;
        if(!uin||!identity){ClearLogin();return loginGeneration_;}
        if(uin!=loginUin_||std::memcmp(identity,loginIdentity_.data(),16)){
            ClearLogin();loginUin_=uin;std::memcpy(loginIdentity_.data(),identity,16);
        }
        loginVerified_=false;
        return loginGeneration_;
    }
    void EndLogin(uint64_t generation,bool success) {
        Lock held(lock_);
        if(generation!=loginGeneration_)return;
        if(!success){ClearLogin();return;}
        loginVerified_=loginUin_!=0;
    }
    bool Stage(const SessionMaterial& m) {
        Lock held(lock_);const uint64_t now=binding_.Now();Expire(now);
        if(!loginVerified_ || m.magic!=0x31534851 || m.uin!=loginUin_ ||
           m.serverUnix<=0 || !m.transaction || staged_.transaction ||
           std::memcmp(m.identity,loginIdentity_.data(),16))return false;
        const char identityDomain[]="QQTang adventure session id v1";
        unsigned char derived[32]{};
        const bool matches=Hmac(m.key,reinterpret_cast<const unsigned char*>(identityDomain),
                                sizeof(identityDomain),derived) && !std::memcmp(derived,m.identity,16);
        SecureZeroMemory(derived,sizeof(derived));
        if(!matches || !seen_.insert(m.transaction).second)return false;
        if(!binding_.Prepare())return false;
        staged_=m;stagedAt_=now;
        return true;
    }
    bool Finalize(const FinishMaterial& f) {
        Lock held(lock_);Expire(binding_.Now());
        if(f.magic!=0x31534651 || !f.transaction || f.accepted>1)return false;
        const bool sameIdentity=loginUin_ && !std::memcmp(f.identity,loginIdentity_.data(),16);
        const bool mine=sameIdentity && staged_.transaction==f.transaction;
        if(!f.accepted){if(mine)Discard();return true;}
        if(!loginVerified_||!sameIdentity)return false;
        if(committed_==f.transaction)return true;
        if(!mine)return false;
        struct Wipe { SessionMaterial& material;~Wipe(){SecureZeroMemory(&material,sizeof(material));} } wipe{staged_};
        if(!binding_.Finish(true)||!adapter_.SetSession(staged_))return false;
        committed_=f.transaction;
        return true;
    }
};

}
