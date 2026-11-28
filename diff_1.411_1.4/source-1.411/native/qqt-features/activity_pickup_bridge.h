#pragma once

// These three CALL sites are after native collision/authority validation.
// Ordinary items retain the exact native send and return address. Activity
// items take the normal epilogue WITHOUT multicast or local consumption.
static bool activityPickupBridgeInstalled=false;
static int __cdecl activityNativeCandidate(const void* body) {
    using namespace qqt_activity_pickups;
    if(!body)return 0;
    void* game=field<void*>(clientLayer(),0x7d4);
    const auto id=read<uint32_t>(body,6),wire=game?field<uint32_t>(game,0x14):0;
    if(!material(id)&&!managedPetCard(wire,id))return 0;
    QqtPickupDiagnostics::add(QqtPickupDiagnostics::Candidate);
    if(!supported||!activityPickupBridgeInstalled||inPractice()||!game||field<int>(game,8)!=1){QqtPickupDiagnostics::add(QqtPickupDiagnostics::CandidateState);return 1;}
    void* actor=field<void*>(game,0x4b34);
    const auto player=read<uint16_t>(body,0),x=read<uint16_t>(body,10),y=read<uint16_t>(body,12);
    if(!actor||player!=field<uint16_t>(actor,0x328)||!validPlayer(player)||x/40>255||y/40>255){QqtPickupDiagnostics::add(QqtPickupDiagnostics::CandidateActor);return 1;}
    uint32_t instance=0;
    if(!instanceAt(wire,id,uint8_t(y/40),uint8_t(x/40),instance)){QqtPickupDiagnostics::add(QqtPickupDiagnostics::CandidateInstance);return 1;}
    // Identity is the authorized cell/instance, independent of object pointers
    // and the presence of peers. Actor is stable during this collision tick.
    sendRequest(actor,wire,player,id,x,y,read<uint32_t>(body,2),GetTickCount(),instance,activitySendCommand);
    return 1;
}
static int __cdecl activityNativeConfirmation(const void* body) {
    using namespace qqt_activity_pickups;
    if(!body)return 0;
    void* game=field<void*>(clientLayer(),0x7d4);
    const auto id=read<uint32_t>(body,6),wire=game?field<uint32_t>(game,0x14):0;
    if(!material(id)&&!managedPetCard(wire,id))return 0;
    QqtPickupDiagnostics::add(QqtPickupDiagnostics::Confirm);
    if(!supported||!activityPickupBridgeInstalled||inPractice()||!game||field<int>(game,8)!=1){QqtPickupDiagnostics::add(QqtPickupDiagnostics::ConfirmState);return 1;}
    void* local=field<void*>(game,0x4b34);
    if(!local||local!=field<void*>(game,0x1310+0x3830)){QqtPickupDiagnostics::add(QqtPickupDiagnostics::ConfirmAuthority);return 1;}
    const auto player=read<uint16_t>(body,0),x=read<uint16_t>(body,10),y=read<uint16_t>(body,12);
    // Native missing-object FAD (player FFFF) is not an award. Keep it off the
    // peer channel; the collector's bounded retry can reach a new arbitrator.
    if(!validPlayer(player)||x/40>255||y/40>255){QqtPickupDiagnostics::add(QqtPickupDiagnostics::ConfirmPlayer);return 1;}
    const auto time=read<uint32_t>(body,2);
    uint32_t instance=0;
    if(!instanceAt(wire,id,uint8_t(y/40),uint8_t(x/40),instance)){QqtPickupDiagnostics::add(QqtPickupDiagnostics::ConfirmInstance);return 1;}
    char command[224]{};
    std::snprintf(command,sizeof(command),"/qqt activities %08x%08x%08x%08x pickup-confirm %u %u %u %u %u %u %u",
        wire,instance,id,uint32_t(player),wire,id,unsigned(x),unsigned(y),time,instance,unsigned(player));
    const bool accepted=activitySendCommand(1,command);
    QqtPickupDiagnostics::add(accepted?QqtPickupDiagnostics::ConfirmAccepted:QqtPickupDiagnostics::ConfirmRejected);
    return 1;
}
inline std::vector<unsigned char> activityPickupThunk(uintptr_t callback,uintptr_t epilogue) {
    // Entry stack: return/schema/body. PUSHFD+PUSHAD moves body to ESP+44.
    // A handled activity removes those 12 bytes, then uses the caller's own
    // epilogue. Thus no permanent-inventory update or scene FAD runs locally.
    std::vector<unsigned char> code={
        0x9c,0x60,0xff,0x74,0x24,0x2c,0xb8,0,0,0,0,0xff,0xd0,
        0x83,0xc4,0x04,0x85,0xc0,0x74,0x0b,
        0x61,0x9d,0x83,0xc4,0x0c,0x68,0,0,0,0,0xc3,
        0x61,0x9d,0x68,0x4c,0x2f,0x5a,0,0xc3};
    const uint32_t target=uint32_t(callback),end=uint32_t(epilogue);
    std::memcpy(code.data()+7,&target,4);std::memcpy(code.data()+26,&end,4);
    return code;
}
static bool installActivityPickupBridge() {
    if(activityPickupBridgeInstalled)return true;
    constexpr uintptr_t sites[]={0x60c488,0x60568a,0x605760};
    constexpr uintptr_t ends[]={0x60c511,0x605765,0x605765};
    std::array<std::array<unsigned char,5>,3> originals{};
    for(unsigned i=0;i<3;++i) {
        auto* entry=reinterpret_cast<unsigned char*>(sites[i]);
        if(entry[0]!=0xe8||sites[i]+5+field<int32_t>(entry,1)!=0x5a2f4c)return false;
        std::memcpy(originals[i].data(),entry,5);
    }
    auto* page=static_cast<unsigned char*>(VirtualAlloc(nullptr,192,MEM_COMMIT|MEM_RESERVE,PAGE_READWRITE));
    if(!page)return false;
    QqtMemoryPatchObservationV2::ObserveAllocation(page,192);
    for(unsigned i=0;i<3;++i) {
        auto code=activityPickupThunk(reinterpret_cast<uintptr_t>(i?&activityNativeConfirmation:&activityNativeCandidate),ends[i]);
        QqtMemoryPatchObservationV2::WriteGuard observation(25,page+i*64,code.data(),code.size());
        std::memcpy(page+i*64,code.data(),code.size());observation.Complete(true);
    }
    DWORD old=0;
    if(!VirtualProtect(page,192,PAGE_EXECUTE_READ,&old)){QqtMemoryPatchObservationV2::ObservedVirtualFree(page,0,MEM_RELEASE);return false;}
    FlushInstructionCache(GetCurrentProcess(),page,192);
    for(unsigned i=0;i<3;++i) {
        if(!redirect(sites[i],0x5a2f4c,page+i*64,0xe8)) {
            // Leave the bridges allocated if rollback fails; never jump to
            // freed memory. Disabled material collisions remain fail-closed.
            bool restored=true;
            for(unsigned j=0;j<i;++j)restored=writeCode(reinterpret_cast<void*>(sites[j]),originals[j].data(),5)&&restored;
            if(restored)QqtMemoryPatchObservationV2::ObservedVirtualFree(page,0,MEM_RELEASE);
            return false;
        }
    }
    activityPickupBridgeInstalled=true;return true;
}
