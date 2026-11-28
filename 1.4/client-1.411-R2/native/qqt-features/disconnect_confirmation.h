#pragma once
#include <windows.h>
#include <bcrypt.h>
#include <cstdint>
#include <cstdio>
#include <cstring>
#include <string>
#include <vector>
// Public, non-secret mailbox owned by this game process. Password material
// never enters this mapping. The launcher independently checks the server MAC.
namespace QqtDisconnectConfirmation {
struct Snapshot {
    uint32_t magic, version, serial, uin;
    unsigned char challenge[16];
    uint32_t armBytes;
    char arm[512];
    uint32_t pendingSequence, section, reason;
};
static_assert(sizeof(Snapshot)==560,"disconnect mailbox ABI");
inline SRWLOCK lock=SRWLOCK_INIT;
inline HANDLE mapping=nullptr;
inline Snapshot* shared=nullptr;
inline Snapshot state{};
inline bool EnsureLocked(){
    if(shared)return true;
    wchar_t name[100]{};
    swprintf(name,100,L"Local\\QQTang.Disconnect.v1.%lu",GetCurrentProcessId());
    mapping=CreateFileMappingW(INVALID_HANDLE_VALUE,nullptr,PAGE_READWRITE,0,sizeof(Snapshot),name);
    if(!mapping)return false;
    shared=static_cast<Snapshot*>(MapViewOfFile(mapping,FILE_MAP_WRITE,0,0,sizeof(Snapshot)));
    if(!shared){CloseHandle(mapping);mapping=nullptr;return false;}
    state.magic=0x31434451;state.version=1;
    return true;
}
inline void PublishLocked(){
    const auto next=(state.serial+2)&~uint32_t(1);
    InterlockedExchange(reinterpret_cast<volatile LONG*>(&shared->serial),static_cast<LONG>(next|1));
    state.serial=next|1;
    // Do not overwrite the seqlock word while a reader could see an even value.
    std::memcpy(shared,&state,8);
    std::memcpy(reinterpret_cast<unsigned char*>(shared)+12,reinterpret_cast<const unsigned char*>(&state)+12,sizeof(state)-12);
    MemoryBarrier();state.serial=next;
    InterlockedExchange(reinterpret_cast<volatile LONG*>(&shared->serial),static_cast<LONG>(next));
}
inline bool Begin(uint32_t uin){
    if(!uin)return false;
    unsigned char challenge[16]{};
    if(BCryptGenRandom(nullptr,challenge,sizeof(challenge),BCRYPT_USE_SYSTEM_PREFERRED_RNG)<0)return false;
    AcquireSRWLockExclusive(&lock);
    const bool ok=EnsureLocked();
    if(ok){state.uin=uin;std::memcpy(state.challenge,challenge,16);state.armBytes=0;std::memset(state.arm,0,sizeof(state.arm));state.pendingSequence=0;state.section=0;state.reason=0;PublishLocked();}
    ReleaseSRWLockExclusive(&lock);return ok;
}
inline void Cancel(){
    AcquireSRWLockExclusive(&lock);
    if(shared){state.uin=0;std::memset(state.challenge,0,16);state.armBytes=0;std::memset(state.arm,0,sizeof(state.arm));state.pendingSequence=0;PublishLocked();}
    ReleaseSRWLockExclusive(&lock);
}
inline std::string ChallengeLocked(){
    constexpr char hex[]="0123456789abcdef";std::string out;
    for(auto c:state.challenge){out+=hex[c>>4];out+=hex[c&15];}return out;
}
inline std::string Ready(){
    AcquireSRWLockShared(&lock);
    const auto result=state.uin&&state.armBytes==0?"/qqt disconnect ready "+ChallengeLocked():std::string();
    ReleaseSRWLockShared(&lock);return result;
}
inline bool Arm(const std::string& record){
    if(record.compare(0,16,"QQT_DSTATE1|arm|")!=0)return false;
    std::vector<std::string> fields;size_t start=0;
    for(size_t i=0;i<=record.size();++i)if(i==record.size()||record[i]=='|'){fields.push_back(record.substr(start,i-start));start=i+1;}
    if(fields.size()!=9||record.size()>=sizeof(state.arm))return true;
    AcquireSRWLockExclusive(&lock);
    if(shared&&state.uin&&fields[2]==ChallengeLocked()&&fields[5]==std::to_string(state.uin)){
        std::memcpy(state.arm,record.data(),record.size());state.armBytes=static_cast<uint32_t>(record.size());PublishLocked();
    }
    ReleaseSRWLockExclusive(&lock);return true;
}
inline void Pending(uint32_t section,uint32_t reason){
    AcquireSRWLockExclusive(&lock);
    if(EnsureLocked()){++state.pendingSequence;if(!state.pendingSequence)++state.pendingSequence;state.section=section&0xffff;state.reason=reason;PublishLocked();}
    ReleaseSRWLockExclusive(&lock);
}
}
// Called by the reviewed static QQTSection patch, not a remote-thread hook.
extern "C" __declspec(dllexport) void __cdecl QqtDistrictTransportPending(uint32_t section,uint32_t reason){
    QqtDisconnectConfirmation::Pending(section,reason);
}
