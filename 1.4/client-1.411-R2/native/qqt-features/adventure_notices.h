#pragma once
#include <windows.h>
#include <cstdint>
#include <cstring>
#include <deque>
#include <string>
#include "integrity15.h"
#include "disconnect_confirmation.h"
#include "server_inventory.h"
#include "feature_commands.h"
#include "team_steps.h"
#include "petrification.h"
#include "match_start.h"
#include "adventure_difficulty.h"
#include "adventure_regions.h"
#include "activity_pickups.h"
#include "pickup_caps.h"
#include "match_pet_snapshot.h"
#include "adventure_damage_attribution.h"

namespace QqtAdventureNotices {
inline constexpr std::string_view blastWaveRoomPrefix = "QQT_BLAST_WAVE_ROOM|1|";
inline constexpr std::string_view blastWaveEquipPrefix = "QQT_BLAST_WAVE_EQUIP|1|";
inline constexpr char damagePrefix[] = "QQT_ADAMAGE1|";
inline constexpr char seatSpawnPrefix[] = "QQT_SEAT_SPAWN|";
// NOTIFY_SECTION_CHAT, decoded by the original TDR, on the authenticated
// TCP connection. Do not rely on a nickname or execute message text as Python.
inline bool IsRecord(const unsigned char* data) {
    if (!data) return false;
    uint32_t source=0,identity=0; uint16_t size=0;
    std::memcpy(&source,data+0x406,4); std::memcpy(&identity,data+0x40a,4);
    std::memcpy(&size,data+4,2);
    if (source || identity!=0x4000) return false;
    if(size>=16 && !std::memcmp(data+6,"QQT_DSTATE1|arm|",16))return true;
    if(size>=12 && !std::memcmp(data+6,"QQT_PETRIFY|",12))return true;
    if(size>=11 && !std::memcmp(data+6,"QQT_START1|",11))return true;
    if(size>=sizeof(seatSpawnPrefix)-1 && size<=500 &&
       !std::memcmp(data+6,seatSpawnPrefix,sizeof(seatSpawnPrefix)-1))return true;
    // Even truncated/oversized private security records must not become chat.
    if(size>=8 && (!std::memcmp(data+6,"QQT_I15|",8) || !std::memcmp(data+6,"QQT_MW1|",8) || !std::memcmp(data+6,"QQT_MW2|",8)))return true;
    if(size>=13 && size<=500 && !std::memcmp(data+6,"QQT_PET_EGGS|",13))return true;
    if (size <= 500 && size >= QqtBlastWave::Prefix.size() &&
        !std::memcmp(data + 6, QqtBlastWave::Prefix.data(), QqtBlastWave::Prefix.size())) return true;
    if (size <= 500 && size >= blastWaveRoomPrefix.size() &&
        !std::memcmp(data + 6, blastWaveRoomPrefix.data(), blastWaveRoomPrefix.size())) return true;
    if (size <= 500 && size >= blastWaveEquipPrefix.size() &&
        !std::memcmp(data + 6, blastWaveEquipPrefix.data(), blastWaveEquipPrefix.size())) return true;
    if(size>500 || size<20)return false;
    constexpr char progress[]="QQT_ADVENTURE_PROGRESS|",tier[]="QQT_ADVENTURE_TIER|",screen[]="QQT_SPECTATE|",track[]="QQT_FRIEND_TRACK|",today[]="QQT_ADVENTURE_TODAY|",event[]="QQT_EVENT|",codex[]="QQT_PET_CODEX|";
    constexpr char combine[]="QQT_COMBINE|", sale[]="QQT_PET_SALE|", signup[]="QQT_ROOM_SIGNUP|", pet[]="QQT_ROOM_PET_APPEARANCE|";
    constexpr char purple[]="QQT_PURPLE|";
    constexpr char inventory[]="QQT_INVENTORY|";
    constexpr char steps[]="QQT_TEAM_STEPS|", difficulty[]="QQT_DIFFICULTY|", competitive[]="QQT_COMPETITIVE_TODAY|";
    constexpr char preview[]="QQT_ROOM_PREVIEW|", petResult[]="QQT_ROOM_PET|";
    constexpr char region[]="QQT_REGION|", activities[]="QQTACT1|", activityDrop[]="QQTACTDROP1|", activityGround[]="QQTACTDROP2|", activityCarrier[]="QQTACTDROP3|", activityPet[]="QQTACTDROP4|";
    return (size>=8 && (!std::memcmp(data+6,"QQT_I15|",8) || !std::memcmp(data+6,"QQT_MW1|",8) || !std::memcmp(data+6,"QQT_MW2|",8))) ||
           (size>=sizeof(inventory)-1 && !std::memcmp(data+6,inventory,sizeof(inventory)-1)) ||
           (size>=sizeof(damagePrefix)-1 && !std::memcmp(data+6,damagePrefix,sizeof(damagePrefix)-1)) ||
           (size>=14 && !std::memcmp(data+6,"QQT_MATCH_PET|",14)) ||
           (size>=16 && !std::memcmp(data+6,"QQT_PICKUP_CAPS|",16)) ||
           (size>=sizeof(activityPet)-1 && !std::memcmp(data+6,activityPet,sizeof(activityPet)-1)) ||
           (size>=sizeof(activityCarrier)-1 && !std::memcmp(data+6,activityCarrier,sizeof(activityCarrier)-1)) ||
           (size>=sizeof(activityGround)-1 && !std::memcmp(data+6,activityGround,sizeof(activityGround)-1)) ||
           (size>=sizeof(activityDrop)-1 && !std::memcmp(data+6,activityDrop,sizeof(activityDrop)-1)) ||
           (size>=sizeof(activities)-1 && !std::memcmp(data+6,activities,sizeof(activities)-1)) ||
           (size>=sizeof(region)-1 && !std::memcmp(data+6,region,sizeof(region)-1)) ||
           (size>=sizeof(petResult)-1 && !std::memcmp(data+6,petResult,sizeof(petResult)-1)) ||
           (size>=sizeof(preview)-1 && !std::memcmp(data+6,preview,sizeof(preview)-1)) ||
           (size>=sizeof(competitive)-1 && !std::memcmp(data+6,competitive,sizeof(competitive)-1)) ||
           (size>=sizeof(difficulty)-1 && !std::memcmp(data+6,difficulty,sizeof(difficulty)-1)) ||
           (size>=sizeof(steps)-1 && !std::memcmp(data+6,steps,sizeof(steps)-1)) ||
           (size>=sizeof(pet)-1 && !std::memcmp(data+6,pet,sizeof(pet)-1)) ||
           (size>=sizeof(sale)-1 && !std::memcmp(data+6,sale,sizeof(sale)-1)) ||
           (size>=sizeof(signup)-1 && !std::memcmp(data+6,signup,sizeof(signup)-1)) ||
           (size>=sizeof(combine)-1 && !std::memcmp(data+6,combine,sizeof(combine)-1)) ||
           (size>=sizeof(purple)-1 && !std::memcmp(data+6,purple,sizeof(purple)-1)) ||
           (size>=sizeof(progress)-1 && !std::memcmp(data+6,progress,sizeof(progress)-1)) ||
           (size>=sizeof(tier)-1 && !std::memcmp(data+6,tier,sizeof(tier)-1)) ||
           (size>=sizeof(screen)-1 && !std::memcmp(data+6,screen,sizeof(screen)-1)) ||
           (size>=sizeof(track)-1 && !std::memcmp(data+6,track,sizeof(track)-1)) ||
           (size>=sizeof(today)-1 && !std::memcmp(data+6,today,sizeof(today)-1)) ||
           (size>=sizeof(event)-1 && !std::memcmp(data+6,event,sizeof(event)-1)) ||
           (size>=sizeof(codex)-1 && !std::memcmp(data+6,codex,sizeof(codex)-1));
}
inline SRWLOCK lock=SRWLOCK_INIT;
inline std::deque<std::string> pending;
inline bool Capture(const unsigned char* data) {
    if (!IsRecord(data)) return false;
    uint16_t size=0; std::memcpy(&size,data+4,2);
    if(size>=16 && !std::memcmp(data+6,"QQT_DSTATE1|arm|",16)) { if(size<=500)QqtDisconnectConfirmation::Arm(std::string(reinterpret_cast<const char*>(data+6),size));return true; }
    if(size>=11 && !std::memcmp(data+6,"QQT_START1|",11)) {
        if(size<=500)QqtMatchStart::Control(std::string(reinterpret_cast<const char*>(data+6),size));
        return true;
    }
    if(size>=12 && !std::memcmp(data+6,"QQT_PETRIFY|",12)) {
        if(size<=900)QqtPetrification::Control(std::string(reinterpret_cast<const char*>(data+6),size));
        return true;
    }
    if(size>=8 && (!std::memcmp(data+6,"QQT_I15|",8) || !std::memcmp(data+6,"QQT_MW1|",8) || !std::memcmp(data+6,"QQT_MW2|",8))) {
        if(size<=500)(void)QqtIntegrity15::Instance().Control(0,0x4000,std::string(reinterpret_cast<const char*>(data+6),size));
        return true; // Reject privately too: never queue or show control/evidence text.
    }
    if(size>=sizeof(damagePrefix)-1 && !std::memcmp(data+6,damagePrefix,sizeof(damagePrefix)-1)) {
        const std::string record(reinterpret_cast<const char*>(data+6),size);
        QqtAdventureDamage::Control(record.c_str());
        return true; // Arm/ACK only here; never accept a Python/public-chat replay.
    }
    const std::string_view record(reinterpret_cast<const char*>(data + 6), size);
    if (record.substr(0, QqtBlastWave::Prefix.size()) == QqtBlastWave::Prefix) {
        QqtBlastWave::Receive(record);
        return true;
    }
    if(QqtMatchPets::Control(std::string(reinterpret_cast<const char*>(data+6),size)))return true;
    if(QqtPickupCaps::Control(std::string(reinterpret_cast<const char*>(data+6),size)))return true;
    if(qqt_activity_pickups::acceptNotice(std::string(reinterpret_cast<const char*>(data+6),size)))return true;
    if(size>=11 && !std::memcmp(data+6,"QQT_REGION|",11)) {
        QqtAdventureRegions::Control(std::string(reinterpret_cast<const char*>(data+6),size));
        return true; // Native scene control; never show or queue it as UI chat.
    }
    // Arm immediately in the authenticated receive callback, BEFORE the next
    // GAME_BEGIN/NEXTMAP frame. A later Python draw is too late for a zero prefix.
    QqtTeamSteps::Control(std::string(reinterpret_cast<const char*>(data+6),size));
    QqtDifficulty::Control(std::string(reinterpret_cast<const char*>(data+6),size));
    AcquireSRWLockExclusive(&lock);
    if (pending.size()>=128) pending.pop_front();
    pending.emplace_back(reinterpret_cast<const char*>(data+6),size);
    ReleaseSRWLockExclusive(&lock);
    return true;
}
inline std::string Pop() {
    AcquireSRWLockExclusive(&lock);
    std::string result;
    if (!pending.empty()) { result=std::move(pending.front()); pending.pop_front(); }
    ReleaseSRWLockExclusive(&lock);
    return result;
}
using Handler=int (__stdcall*)(void*,const unsigned char*);
inline Handler original=nullptr;
inline int __stdcall Receive(void* context,const unsigned char* data) {
    if (Capture(data)) return 0;
    return original(context,data);
}
inline SRWLOCK installLock=SRWLOCK_INIT;
inline HMODULE retainedSection=nullptr;
inline unsigned char* installedEntry=nullptr;
inline unsigned char* bridgePage=nullptr;
inline std::array<unsigned char,5> installedPatch{};
inline std::array<unsigned char,10> installedBridge{};
inline uint64_t installGeneration=0;
inline bool protectionRestored=false;
inline bool Matches(const void* address,const void* expected,size_t size){
    if(size>16)return false;
    unsigned char got[16]{};SIZE_T read=0;
    return ReadProcessMemory(GetCurrentProcess(),address,got,size,&read)&&read==size&&!std::memcmp(got,expected,size);
}
inline uint64_t GenerationLocked(){
    if(!retainedSection||GetModuleHandleW(L"QQTSection.dll")!=retainedSection||!protectionRestored||
       !QqtIntegrity15::KnownHeaders(reinterpret_cast<uintptr_t>(retainedSection),QqtIntegrity15::moduleSpecs[1])||
       !QqtServerInventory::Ready(reinterpret_cast<unsigned char*>(retainedSection))||
       !Matches(installedEntry,installedPatch.data(),installedPatch.size())||
       !Matches(bridgePage,installedBridge.data(),installedBridge.size()))return 0;
    return installGeneration;
}
inline uint64_t Generation(){
    AcquireSRWLockShared(&installLock);const auto result=GenerationLocked();ReleaseSRWLockShared(&installLock);return result;
}
inline bool Install(){
    QqtIntegrity15::Exclusive held(installLock);
    if(retainedSection)return GenerationLocked()!=0;
    HMODULE module=nullptr;
    if(!GetModuleHandleExW(0,L"QQTSection.dll",&module))return false;
    auto* section=reinterpret_cast<unsigned char*>(module);
    if(!QqtIntegrity15::KnownHeaders(reinterpret_cast<uintptr_t>(section),QqtIntegrity15::moduleSpecs[1])){FreeLibrary(module);return false;}
    if(!QqtServerInventory::Install(section)){FreeLibrary(module);return false;}
    auto* entry=section+0x1f3d6;
    unsigned char bytes[10]{};SIZE_T read=0;
    if(!ReadProcessMemory(GetCurrentProcess(),entry,bytes,sizeof(bytes),&read)||read!=sizeof(bytes)){FreeLibrary(module);return false;}
    uint32_t descriptor=0;int32_t call=0;std::memcpy(&descriptor,bytes+1,4);std::memcpy(&call,bytes+6,4);
    if(bytes[0]!=0xb8||bytes[5]!=0xe8||descriptor!=reinterpret_cast<uintptr_t>(section+0x50248)||
       reinterpret_cast<uintptr_t>(entry)+10+call!=reinterpret_cast<uintptr_t>(section+0x499b0)){FreeLibrary(module);return false;}
    auto* page=static_cast<unsigned char*>(VirtualAlloc(nullptr,4096,MEM_COMMIT|MEM_RESERVE,PAGE_READWRITE));
    if(!page){FreeLibrary(module);return false;}
    QqtMemoryPatchObservationV2::ObserveAllocation(page, 4096);
    unsigned char observedBridge[10]{};
    std::memcpy(observedBridge, bytes, 5); observedBridge[5] = 0xe9;
    const auto observedBack = static_cast<int32_t>(reinterpret_cast<uintptr_t>(entry + 5) - reinterpret_cast<uintptr_t>(page + 10));
    std::memcpy(observedBridge + 6, &observedBack, 4);
    QqtMemoryPatchObservationV2::WriteGuard pageObservation(7, page, observedBridge, sizeof(observedBridge));
    std::memcpy(page,bytes,5);page[5]=0xe9;
    const auto back=static_cast<int32_t>(reinterpret_cast<uintptr_t>(entry+5)-reinterpret_cast<uintptr_t>(page+10));std::memcpy(page+6,&back,4);
    DWORD old=0;
    if(!VirtualProtect(page,4096,PAGE_EXECUTE_READ,&old)){QqtMemoryPatchObservationV2::ObservedVirtualFree(page,0,MEM_RELEASE);FreeLibrary(module);return false;}
    FlushInstructionCache(GetCurrentProcess(),page,10);
    pageObservation.Complete(true);
    unsigned char patch[5]{0xe9};
    const auto displacement=static_cast<int32_t>(reinterpret_cast<uintptr_t>(&Receive)-reinterpret_cast<uintptr_t>(entry)-5);
    std::memcpy(patch+1,&displacement,4);
    QqtMemoryPatchObservationV2::WriteGuard observation(7, entry, patch, sizeof(patch));
    if(!VirtualProtect(entry,5,PAGE_EXECUTE_READWRITE,&old)){QqtMemoryPatchObservationV2::ObservedVirtualFree(page,0,MEM_RELEASE);FreeLibrary(module);return false;}
    // Retain the module reference/page once any callback can reach our bridge.
    // Even restore-protection failure must not free a live trampoline.
    retainedSection=module;installedEntry=entry;bridgePage=page;
    original=reinterpret_cast<Handler>(page);
    std::memcpy(installedPatch.data(),patch,5);std::memcpy(installedBridge.data(),page,10);
    std::memcpy(entry,patch,5);FlushInstructionCache(GetCurrentProcess(),entry,5);
    DWORD unused=0;protectionRestored=VirtualProtect(entry,5,old,&unused)!=FALSE;
    observation.Complete(protectionRestored);
    installGeneration=1;
    return GenerationLocked()!=0;
}
}

namespace QqtAdventureNotices {
inline void BindReceiver(){QqtFeatureCommands::receiveReady=&Install;}
}
