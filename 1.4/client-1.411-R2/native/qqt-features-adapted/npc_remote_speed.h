#pragma once
// Pinned Client dd27a8b2: the NPC host calls 5c452b at 5f3df5, whereas
// CRemoteController uses the player table (5c450f) at all three decode cuts.
// In all three callers ESI is the retained controller; [ESI+4] is its actor.
// Use the host's existing decoder for CNPCActor only, including both native
// alignment branches. Players and the separate competitive Boss keep their
// original decoder. No coordinates, packet bytes or speed tables are patched.
namespace qqt_npc_remote_speed {
constexpr uintptr_t kPlayerDecoder=0x5c450f,kNPCDecoder=0x5c452b;
constexpr uintptr_t kCalls[]={0x5d0c44,0x5d0d41,0x5d139f};
static bool installed=false;

static uintptr_t decoder(uintptr_t controller) {
    uintptr_t entity=0;uint32_t table=0;
    return real_turn::observationRead(controller,4,entity) &&
        real_turn::observationRead(entity,0,table) && table==0x7a1f54?
        kNPCDecoder:kPlayerDecoder;
}
}

// Native input: cdecl(int grade), ST0=float output, caller pops its argument.
// The bridge adds a temporary controller argument without consuming the
// original grade. Cdecl preserves ESI/EDI/EBX/EBP and the x87 control word.
extern "C"
#ifndef _MSC_VER
__attribute__((used,noinline))
#endif
float __cdecl QqtRemoteNPCSpeedDecode(uintptr_t controller,int grade) {
    using Decode=float(__cdecl*)(int);
    return reinterpret_cast<Decode>(qqt_npc_remote_speed::decoder(controller))(grade);
}
#ifdef _MSC_VER
__declspec(naked) static void remoteNPCSpeedBridge() {
    __asm {
        push dword ptr [esp+4]
        push esi
        call QqtRemoteNPCSpeedDecode
        add esp,8
        ret
    }
}
#else
__attribute__((used,naked)) static void remoteNPCSpeedBridge() {
    __asm__("pushl 4(%esp)\n\tpushl %esi\n\tcall _QqtRemoteNPCSpeedDecode\n\taddl $8,%esp\n\tret");
}
#endif

static bool installRemoteNPCSpeed() {
    using namespace qqt_npc_remote_speed;
    // These guards also pin the actual host decoder selection and the ESI
    // callsite contract. A partial/mismatched image must remain untouched.
    static const unsigned char playerCode[]={0x8b,0x44,0x24,0x04,0x85,0xc0,0x7d,0x04,
        0x33,0xc0,0xeb,0x08,0x83,0xf8,0x0a,0x76,0x03,0x6a,0x0a,0x58,
        0xd9,0x04,0x85,0x5c,0x49,0x7f,0x00,0xc3};
    static const unsigned char npcCode[]={0x8b,0x44,0x24,0x04,0x85,0xc0,0x7d,0x04,
        0x33,0xc0,0xeb,0x08,0x83,0xf8,0x0a,0x76,0x03,0x6a,0x0a,0x58,
        0xd9,0x04,0x85,0x88,0x49,0x7f,0x00,0xc3};
    const auto target=[](uintptr_t at,uintptr_t destination) {
        const auto* p=reinterpret_cast<const unsigned char*>(at);
        int32_t displacement=0;std::memcpy(&displacement,p+1,4);
        return p[0]==0xe8 && at+5+displacement==destination;
    };
    if(std::memcmp(reinterpret_cast<void*>(kPlayerDecoder),playerCode,sizeof playerCode) ||
       std::memcmp(reinterpret_cast<void*>(kNPCDecoder),npcCode,sizeof npcCode) ||
       !target(0x5f3df5,kNPCDecoder)) return false;
    unsigned char before[3][5];
    for(unsigned n=0;n<3;++n) {
        const unsigned char grade[]={0x0f,0xb6,static_cast<unsigned char>(n==2?0x46:0x47),
            static_cast<unsigned char>(n==2?0x21:0x11),0x50};
        if(!target(kCalls[n],kPlayerDecoder) ||
           std::memcmp(reinterpret_cast<void*>(kCalls[n]-5),grade,5)) return false;
        std::memcpy(before[n],reinterpret_cast<void*>(kCalls[n]),5);
    }
    for(unsigned n=0;n<3;++n) {
        if(!redirect(kCalls[n],kPlayerDecoder,reinterpret_cast<void*>(&remoteNPCSpeedBridge),0xe8)) {
            for(unsigned done=0;done<n;++done)
                writeCode(reinterpret_cast<void*>(kCalls[done]),before[done],5);
            return false;
        }
    }
    installed=true;return true;
}
