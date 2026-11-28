#pragma once
#include <windows.h>
#include <cstdint>
#include <cstring>
#include "memory_command_contract.h"

#include "memory_patch_observer_win32_v2.h"

namespace QqtFeatureCommands {
// UI controls use the reserved, server-consumed /qqt namespace. Never expose
// a generic "send without chat limits" API, or classify ordinary typed chat
// by its prefix inside the native limiter.
inline bool Allowed(const char* text) {
    if (!text || std::strncmp(text, "/qqt ", 5)) return false;
    size_t size = 0;
    for (; text[size]; ++size) {
        if (size >= 500 || static_cast<unsigned char>(text[size]) < 32 || text[size] == 127) return false;
    }
    const char* name = text + 5;
    size_t length = 0;
    while (name[length] && name[length] != ' ') ++length;
    if ((length==11 && !std::memcmp(name,"integrity15",11)) ||
        (length==12 && !std::memcmp(name,"memorywindow",12)))
        return QqtMemoryCommand::Allowed(text);
#if defined(QQT_SECURITY_EFFECT_TEST)
    if (length==11 && !std::memcmp(name,"effect-test",11)) return true;
#endif
    constexpr const char* commands[] = {
        "petrify", "pickup-cap", "welcome-ack", "remark", "petcodex", "petsell", "staff-kick", "room-options", "activities", "inventory",
        "random-teams", "random-map", "friend-track", "adventure-icons", "seat-spawn", "blast-wave",
        "disconnect", "pve-difficulty", "pve-region", "pve-damage", "purple", "room-previews", "team-steps", "today-adventure", "today-competitive", "combine", "room-signup", "room-pet-sync", "pve-tier", "screen", "events", "vip", "card", "discard"
    };
    for (const auto* command : commands)
        if (std::strlen(command) == length && !std::memcmp(name, command, length)) return true;
    return false;
}

// No request may elicit private controls before their native receiver is ready.
inline bool (*receiveReady)() = nullptr;
inline bool installed = false;
// Only the synchronous, allowlisted API below establishes this scope. Native
// human chat, including a typed /qqt string, still enters the original quota.
inline thread_local const char* sending = nullptr;
inline thread_local bool accepted = false;
// The native sender chooses whisper/kin delivery after its common validator.
// Isolate only this synchronous control request; never invoke the chat UI to
// change channels, since doing so clears a player's unsubmitted input.
inline thread_local bool isolateRoute = false;
inline thread_local unsigned char* isolatedContext = nullptr;
inline thread_local uint32_t savedWhisper = 0, savedKin = 0;
inline int __cdecl Classify(void* context, const char* text) {
    if (!sending) return 0;
    if (!context || !text || std::strcmp(sending, text)) return -1;
    auto* bytes = static_cast<unsigned char*>(context);
    uint32_t whisper = 0, kin = 0;
    std::memcpy(&whisper,bytes+0xc5b0,4);
    std::memcpy(&kin,bytes+0xc5dc,4);
    if (isolateRoute) {
        if (isolatedContext && isolatedContext != bytes) return -1;
        if (!isolatedContext) {
            isolatedContext=bytes;
            savedWhisper=whisper;
            savedKin=kin;
            const uint32_t publicRoute=0;
            std::memcpy(bytes+0xc5b0,&publicRoute,4);
            std::memcpy(bytes+0xc5dc,&publicRoute,4);
        } else if (whisper || kin) {
            return -1;
        }
    } else if (whisper || kin) {
        // A scoped text value alone never permits private/kin routing.
        return -1;
    }
    accepted=true;
    return 1;
}

inline bool Install() {
    if (installed) return true;
    auto* section = reinterpret_cast<unsigned char*>(GetModuleHandleW(L"QQTSection.dll"));
    if (!section) return false;
    auto* entry = section + 0x23a26;
    // Classify after the disabled/mute callback but BEFORE role exemptions:
    // 0x23a5f jumps directly to success for staff. Every control must validate
    // its native route first, including staff. Ordinary traffic replays the
    // identity load and retains the original role exemptions and quota checks.
    constexpr unsigned char expected[] = {0x8b,0x86,0xc8,0x01,0,0,0xb9,0,0,4,0};
    if (std::memcmp(entry,expected,sizeof(expected))) return false;
    auto* page = static_cast<unsigned char*>(VirtualAlloc(nullptr,4096,MEM_COMMIT|MEM_RESERVE,PAGE_READWRITE));
    if (!page) return false;
    QqtMemoryPatchObservationV2::ObserveAllocation(page, 4096);
    // pushfd/pushad preserve the native ESI=context, EDI=quota and frame.
    // Classify(context,[ebp+8]): 0=ordinary, 1=control, -1=unsafe route.
    unsigned char code[] = {
        0x9c,0x60,0xff,0x75,0x08,0x56,0xb8,0,0,0,0,0xff,0xd0,
        0x83,0xc4,0x08,0x85,0xc0,0x78,0x09,0x74,0x0e,
        0x61,0x9d,0xe9,0,0,0,0,
        0x61,0x9d,0xe9,0,0,0,0,
        0x61,0x9d,0x8b,0x86,0xc8,0x01,0,0,0xe9,0,0,0,0
    };
    const auto classify = reinterpret_cast<uintptr_t>(&Classify);
    std::memcpy(code+7,&classify,4);
    const auto relative = [&](size_t offset, unsigned char* target) {
        const auto displacement = static_cast<int32_t>(reinterpret_cast<uintptr_t>(target)-reinterpret_cast<uintptr_t>(page+offset+4));
        std::memcpy(code+offset,&displacement,4);
    };
    relative(25,section+0x23b67); // native success epilogue
    relative(32,section+0x23b40); // native rejected-send epilogue
    relative(45,entry+6);        // original role selection after identity load
    QqtMemoryPatchObservationV2::WriteGuard pageObservation(8, page, code, sizeof(code));
    std::memcpy(page,code,sizeof(code));
    DWORD old = 0;
    if (!VirtualProtect(page,4096,PAGE_EXECUTE_READ,&old)) { QqtMemoryPatchObservationV2::ObservedVirtualFree(page,0,MEM_RELEASE); return false; }
    FlushInstructionCache(GetCurrentProcess(),page,sizeof(code));
    pageObservation.Complete(true);
    unsigned char patch[] = {0xe9,0,0,0,0,0x90};
    auto jump = static_cast<int32_t>(reinterpret_cast<uintptr_t>(page)-reinterpret_cast<uintptr_t>(entry)-5);
    std::memcpy(patch+1,&jump,4);
    QqtMemoryPatchObservationV2::WriteGuard observation(8, entry, patch, sizeof(patch));
    if (!VirtualProtect(entry,sizeof(patch),PAGE_EXECUTE_READWRITE,&old)) { QqtMemoryPatchObservationV2::ObservedVirtualFree(page,0,MEM_RELEASE); return false; }
    std::memcpy(entry,patch,sizeof(patch));
    FlushInstructionCache(GetCurrentProcess(),entry,sizeof(patch));
    DWORD unused = 0;
    const BOOL observationRestored = VirtualProtect(entry,sizeof(patch),old,&unused);
    observation.Complete(observationRestored != FALSE);
    installed=true;
    return true;
}

using SendChat = void (__cdecl*)(int,const char*);
inline bool DispatchControl(SendChat sender, const char* text) {
    if (!sender || sending || !Allowed(text)) return false;
    struct Scope {
        explicit Scope(const char* text) {
            sending=text; accepted=false; isolateRoute=true;
            isolatedContext=nullptr;
        }
        ~Scope() {
            if (isolatedContext) {
                std::memcpy(isolatedContext+0xc5b0,&savedWhisper,4);
                std::memcpy(isolatedContext+0xc5dc,&savedKin,4);
            }
            isolatedContext=nullptr; isolateRoute=false; sending=nullptr;
        }
    } scope(text);
    sender(0,text);
    return accepted;
}

inline bool Send(int inRoom, const char* text) {
    if ((inRoom != 0 && inRoom != 1) || sending || !Allowed(text) || !receiveReady || !receiveReady()) return false;
    // The resource-verified Client.exe bindings retain normal packet creation,
    // authentication, content validation and transport. No new socket or raw
    // packet path is introduced. Only their human-chat quota classification
    // differs during this one control request.
    const auto address = inRoom ? uintptr_t(0x48e2e0) : uintptr_t(0x48e5b0);
    const auto* binding = reinterpret_cast<const unsigned char*>(address);
    constexpr unsigned char prologue[] = {0x55,0x8b,0xec,0x83,0xec,0x44,0x53,0x56,0x57};
    if (std::memcmp(binding,prologue,sizeof(prologue)) || !Install()) return false;
    return DispatchControl(reinterpret_cast<SendChat>(address),text);
}
inline bool SceneReceipt(const char* text) {
    constexpr const char* prefix="/qqt activities ";
    if(!text||std::strncmp(text,prefix,16))return false;
    const char* at=text+16;
    for(unsigned i=0;i<32;++i) {
        const char c=*at++;
        if(!((c>='0'&&c<='9')||(c>='a'&&c<='f')))return false;
    }
    unsigned fields=0;
    if(!std::strncmp(at," pickup ",8)){fields=6;at+=8;}
    else if(!std::strncmp(at," landed ",8)){fields=5;at+=8;}
    else if(!std::strncmp(at," pickup-confirm ",16)){fields=7;at+=16;}
    else return false;
    for(unsigned field=0;field<fields;++field) {
        unsigned digits=0;
        while(*at>='0'&&*at<='9'){++at;if(++digits>10)return false;}
        if(!digits)return false;
        if(field+1<fields) {if(*at++!=' ')return false;}
    }
    return !*at;
}
inline bool SendActivityScene(int inRoom,const char* text) {
    if(inRoom!=1||sending||!SceneReceipt(text))return false;
    // Use the shared scoped route isolation so activity receipts also preserve
    // whisper/kin selection and unsent chat drafts on every return path.
    return Send(1,text);
}
}
