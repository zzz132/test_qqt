#pragma once
// Same dd27a8b2... retail image only. Native player placement sound is
// x09_01.wav at 7F2EF4. Both placement sites push that pointer, call the
// no-argument sound-manager getter 5A0CE5, then 5A0DBA(this,name,ret4).
// At these sites EDI is the placing actor and ESI is the completed bubble.
// Keep the original sound/volume path; never synthesize a new sound ID.
#include <windows.h>
#include <array>
#include <cstdint>
#include <cstring>
#include "practice_latency_install.h"

namespace qqt_practice_bubble_sound {
constexpr uintptr_t kGetter = 0x5a0ce5, kPlay = 0x5a0dba, kName = 0x7f2ef4;
constexpr unsigned char kGetterBytes[] = {
    0xf6,0x05,0x6c,0x4a,0x80,0x00,0x01,0x56,0xbe,0x68,0x4a,0x80,0x00,0x75,0x19,
    0x80,0x0d,0x6c,0x4a,0x80,0x00,0x01,0x8b,0xce,0xe8,0x19,0x00,0x00,0x00,
    0x68,0x11,0x0d,0x5a,0x00,0xe8,0x92,0xf3,0x07,0x00,0x59,0x8b,0xc6,0x5e,0xc3};
constexpr unsigned char kPlayBytes[] = {0x83,0x7c,0x24,0x04,0x00,0x74,0x0d,0x6a,0x01,
    0xff,0x74,0x24,0x08,0xe8,0x3f,0x8d,0xe6,0xff,0x59,0x59,0xc2,0x04,0x00};
constexpr unsigned char kOrdinaryBytes[] = {0x68,0xf4,0x2e,0x7f,0x00,0xe8,0xca,0x02,
    0xff,0xff,0x8b,0xc8,0xe8,0x98,0x03,0xff,0xff};
constexpr unsigned char kKeyboardBytes[] = {0x68,0xf4,0x2e,0x7f,0x00,0xe8,0x47,0xff,
    0xf8,0xff,0x8b,0xc8,0xe8,0x15,0x00,0xf9,0xff};
using Packet = std::array<unsigned char,15>;
using Getter = void* (__cdecl*)();
using Play = void (__thiscall*)(void*,const char*);
using Active = bool (*)(const void*,uint64_t,const void*);
struct Context {
    const void* game = nullptr;
    uint64_t generation = 0;
    const void* actor = nullptr;
    bool operator==(const Context& rhs) const {
        return game==rhs.game && generation==rhs.generation && actor==rhs.actor;
    }
};
struct Credit { bool used=false; Context context{}; Packet packet{}; };
class Delivery;
struct State {
    bool installed=false;
    Getter getter=nullptr;
    Play play=nullptr;
    const char* name=nullptr;
    Active active=nullptr;
    std::array<Credit,64> credits{};
    Delivery* delivery=nullptr;
    uint64_t epoch=0;
    unsigned played=0, suppressed=0, forwarded=0;
};
inline State state;
inline bool current(const Context& context) {
    return state.installed && context.game && context.generation && context.actor &&
        state.active && state.active(context.game,context.generation,context.actor);
}
inline void reset() {
    state.credits={};
    state.delivery=nullptr;
    ++state.epoch;
}
// Call only AFTER the bounded gameplay request was accepted. A rejected press
// cannot reserve a credit or produce sound. Audio credits are diagnostic state,
// never gameplay/package state, and are reset at every pseudo-client boundary.
inline bool accepted(Context context,const Packet& packet) {
    if (!current(context) || !state.getter || !state.play || !state.name) return false;
    Credit* free=nullptr;
    for (auto& credit:state.credits) {
        if (credit.used && credit.context==context && credit.packet==packet) return false;
        if (!credit.used && !free) free=&credit;
    }
    if (!free) return false;
    void* manager=state.getter();
    if (!manager) return false;
    *free={true,context,packet};
    state.play(manager,state.name);
    ++state.played;
    return true;
}
template<class T> inline T read(const void* object,unsigned offset) {
    T value{};std::memcpy(&value,static_cast<const unsigned char*>(object)+offset,sizeof(value));return value;
}
// Each dequeued request retires its exact credit, even when the cell is now
// blocked, the receiver is absent, or construction fails. Only a synchronous
// matching native placement inside this guard can consume the preplayed sound.
// No queued/global skip counter survives a failed placement.
class Delivery {
    Context context{};
    Packet packet{};
    Delivery* previous=nullptr;
    uint64_t epoch=0;
    bool preplayed=false,consumed=false;
public:
    Delivery(Context value,const Packet& request):context(value),packet(request),
            previous(state.delivery),epoch(state.epoch) {
        for (auto& credit:state.credits) {
            if (!credit.used || credit.context.game!=context.game ||
                credit.context.generation!=context.generation || credit.packet!=packet) continue;
            // The old actor can die/disappear before its request becomes due.
            // Retire by immutable request/session even then; never transfer its
            // suppression privilege to a replacement current player.
            preplayed=credit.context==context;credit={};break;
        }
        state.delivery=this;
    }
    Delivery(const Delivery&)=delete;
    Delivery& operator=(const Delivery&)=delete;
    ~Delivery() {
        if (epoch==state.epoch && state.delivery==this) state.delivery=previous;
    }
    bool suppress(void* actor,void* bubble,const char* name) {
        if (!preplayed || consumed || epoch!=state.epoch || name!=state.name ||
            actor!=context.actor || !bubble || !current(context)) return false;
        if (read<uint16_t>(actor,0x328)!=read<uint16_t>(packet.data(),0) ||
            read<uint16_t>(bubble,0x1c)!=read<uint16_t>(packet.data(),0) ||
            read<uint32_t>(bubble,0x24)!=read<uint32_t>(packet.data(),2) ||
            read<uint32_t>(bubble,4)!=read<uint32_t>(packet.data(),6) ||
            read<int16_t>(bubble,0x28)!=packet[10] ||
            read<int16_t>(bubble,0x2a)!=packet[11] ||
            read<uint16_t>(bubble,0x1e)!=read<uint16_t>(packet.data(),12)) return false;
        consumed=true;++state.suppressed;return true;
    }
};
inline void dispatch(void* manager,void* actor,void* bubble,const char* name) {
    if (state.delivery && state.delivery->suppress(actor,bubble,name)) return;
    ++state.forwarded;
    if (state.play) state.play(manager,name);
}
inline bool preflight(const qqt_practice_latency::Image& image) {
    struct Signature { uintptr_t va; const void* bytes; size_t size; };
    const Signature signatures[]={
        {kGetter,kGetterBytes,sizeof(kGetterBytes)}, {kPlay,kPlayBytes,sizeof(kPlayBytes)},
        {kName,"x09_01.wav",11}, {0x5b0a11,kOrdinaryBytes,sizeof(kOrdinaryBytes)},
        {0x610d94,kKeyboardBytes,sizeof(kKeyboardBytes)}};
    for (const auto& signature:signatures) {
        auto* at=image.at(signature.va,signature.size);
        if (!at || std::memcmp(at,signature.bytes,signature.size)) return false;
    }
    return true;
}
} // namespace qqt_practice_bubble_sound

// Naked bridge observes the original site's EDI/ESI BEFORE a compiler prologue.
// Stack entry is [return,name]. The callback is cdecl(manager,actor,bubble,name),
// then ret4 consumes exactly the original thiscall filename argument.
extern "C" {
#if defined(_MSC_VER)
__declspec(noinline) inline void __cdecl QqtPracticeBubbleSoundDispatch(
#else
__attribute__((used,noinline)) inline void __cdecl QqtPracticeBubbleSoundDispatch(
#endif
        void* manager,void* actor,void* bubble,const char* name) {
    qqt_practice_bubble_sound::dispatch(manager,actor,bubble,name);
}
#if defined(_MSC_VER)
__declspec(naked) inline void QqtPracticeBubbleSoundBridge() {
    __asm { push dword ptr[esp+4] push esi push edi push ecx
        call QqtPracticeBubbleSoundDispatch add esp,16 ret 4 }
}
#else
__attribute__((used,naked)) inline void QqtPracticeBubbleSoundBridge() {
    __asm__ volatile("pushl 4(%esp)\n\tpushl %esi\n\tpushl %edi\n\tpushl %ecx\n\t"
                     "call _QqtPracticeBubbleSoundDispatch\n\taddl $16,%esp\n\tret $4");
}
#endif
}
namespace qqt_practice_bubble_sound {
inline bool plan(const qqt_practice_latency::Image& image,uintptr_t bridge,
                 qqt_practice_latency::Transaction& transaction) {
    if (!preflight(image)) return false;
    struct Site { uintptr_t va; const unsigned char* before; };
    const Site sites[]={{0x5b0a1d,kOrdinaryBytes+12},{0x610da0,kKeyboardBytes+12}};
    for (const auto& site:sites) {
        unsigned char after[5]={0xe8};
        const uint32_t delta=static_cast<uint32_t>(bridge-
            reinterpret_cast<uintptr_t>(image.at(site.va,5))-5);
        std::memcpy(after+1,&delta,4);
        if (!transaction.bytes(site.va,site.before,after,sizeof(after))) return false;
    }
    return true;
}
inline bool install(const qqt_practice_latency::Image& image,Active active) {
    if (state.installed) return true;
    if (!active || !preflight(image)) return false;
    qqt_practice_latency::Transaction transaction(image);
    if (!plan(image,reinterpret_cast<uintptr_t>(&QqtPracticeBubbleSoundBridge),transaction)) return false;
    state.active=active;
    state.getter=reinterpret_cast<Getter>(image.at(kGetter,1));
    state.play=reinterpret_cast<Play>(image.at(kPlay,1));
    state.name=reinterpret_cast<const char*>(image.at(kName,11));
    if (!transaction.commit()) { state=State{};return false; }
    state.installed=true;
    return true;
}
inline bool installLoaded(Active active) {
    auto* base=reinterpret_cast<unsigned char*>(GetModuleHandleW(nullptr));
    if (reinterpret_cast<uintptr_t>(base)!=qqt_practice_latency::imageBase) return false;
    const auto* dos=reinterpret_cast<IMAGE_DOS_HEADER*>(base);
    if (dos->e_magic!=IMAGE_DOS_SIGNATURE || dos->e_lfanew<=0 || dos->e_lfanew>0x1000) return false;
    const auto* nt=reinterpret_cast<IMAGE_NT_HEADERS32*>(base+dos->e_lfanew);
    if (nt->Signature!=IMAGE_NT_SIGNATURE || nt->OptionalHeader.Magic!=IMAGE_NT_OPTIONAL_HDR32_MAGIC) return false;
    return install({base,nt->OptionalHeader.SizeOfImage},active);
}
} // namespace qqt_practice_bubble_sound
