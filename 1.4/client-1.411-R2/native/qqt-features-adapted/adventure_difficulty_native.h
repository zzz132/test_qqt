#pragma once
#include "../qqt-features/adventure_difficulty.h"

// Ordinary adventure combat only. No receive/ACK/HP-setter hook: those carry
// absolute state and rescaling them would compound damage on secondary clients.
namespace QqtDifficultyNative {
static unsigned Level(void* actor) {
    if(!supported || !QqtDifficulty::installed || !actor) return 0;
    void* layer=clientLayer();
    if(!layer || field<unsigned char>(layer,0x56f04)) return 0;
    void* game=field<void*>(layer,0x7d4);
    if(!game || field<void*>(actor,0x3fc)!=static_cast<unsigned char*>(game)+0x1310) return 0;
    void* rule=field<void*>(game,0x4ea4);
    if(!rule || field<uint32_t>(rule,8)!=12) return 0;
    const auto state=QqtDifficulty::Get();
    return state.active(field<uint32_t>(game,0x14),field<uint32_t>(game,0x18)) ? state.level : 0;
}
static bool NPC(void* actor) {
    return actor && field<uintptr_t>(actor,0)==0x7a1f54;
}
static int __fastcall Defense(void* actor,void*) {
    return QqtDifficulty::Defense(field<int>(actor,0x938),Level(actor));
}
static int Damage(void* actor,int raw,bool subtractsDefense) {
    const unsigned level=Level(actor);
    if(!level || raw<=0) return raw;
    const bool npc=NPC(actor);
    if(!npc && !isRoomPlayer(clientLayer(),actor)) return raw;
    return subtractsDefense ? QqtDifficulty::BeforeDefense(raw,npc?Defense(actor,nullptr):0,level,npc)
                            : QqtDifficulty::Taken(raw,level,npc);
}
static void __fastcall RecoverNPC(void* actor,void*,int amount) {
    // NPC vtable +0x40 is the signed HP-delta entry, also used by the
    // positive "HP" trap attribute at 0x5FA915..0x5FA91A. Its native
    // ownership, maximum-HP and notification behavior stays in the original.
    // Absolute HP setters/receive handlers are not routed through this hook.
    using Original=void(__thiscall*)(void*,int);
    const int recovered=amount>0 && NPC(actor) ? QqtDifficulty::Recovery(amount,Level(actor)) : amount;
    native<Original>(0x88190e)(actor,recovered);
}

// PUSHAD layout. Only raw-damage registers/locals are changed; the tail call
// uses the original HP getter and original calling convention/return address.
struct Registers { uint32_t edi,esi,ebp,esp,ebx,edx,ecx,eax; };
extern "C" void __cdecl qqtDifficultyBlast(Registers* saved) {
    const int damage=Damage(reinterpret_cast<void*>(saved->esi),int(saved->edi),true);
    saved->edi=uint32_t(damage);
    *reinterpret_cast<int*>(saved->ebp+8)=damage;
}
extern "C" void __cdecl qqtDifficultyTrap(Registers* saved) {
    saved->ebx=uint32_t(Damage(reinterpret_cast<void*>(saved->esi),int(saved->ebx),true));
}
extern "C" void __cdecl qqtDifficultyContact(Registers* saved) {
    saved->edi=uint32_t(Damage(reinterpret_cast<void*>(saved->esi),int(saved->edi),false));
}
#if defined(__i386__)
extern "C" __attribute__((naked)) void qqtDifficultyBlastHP() {
    __asm__ volatile("pushal\n\tmovl %esp,%eax\n\tpushl %eax\n\tcall _qqtDifficultyBlast\n\taddl $4,%esp\n\tpopal\n\tpushl $0x5aa8e8\n\tret\n\t");
}
extern "C" __attribute__((naked)) void qqtDifficultyTrapHP() {
    __asm__ volatile("pushal\n\tmovl %esp,%eax\n\tpushl %eax\n\tcall _qqtDifficultyTrap\n\taddl $4,%esp\n\tpopal\n\tpushl $0x5aa8e8\n\tret\n\t");
}
extern "C" __attribute__((naked)) void qqtDifficultyContactHP() {
    __asm__ volatile("pushal\n\tmovl %esp,%eax\n\tpushl %eax\n\tcall _qqtDifficultyContact\n\taddl $4,%esp\n\tpopal\n\tpushl $0x5aa8e8\n\tret\n\t");
}
#elif defined(_MSC_VER) && defined(_M_IX86)
extern "C" __declspec(naked) void qqtDifficultyBlastHP() {
    __asm { pushad }
    __asm { mov eax, esp }
    __asm { push eax }
    __asm { call qqtDifficultyBlast }
    __asm { add esp, 4 }
    __asm { popad }
    __asm { push 05aa8e8h }
    __asm { ret }
}
extern "C" __declspec(naked) void qqtDifficultyTrapHP() {
    __asm { pushad }
    __asm { mov eax, esp }
    __asm { push eax }
    __asm { call qqtDifficultyTrap }
    __asm { add esp, 4 }
    __asm { popad }
    __asm { push 05aa8e8h }
    __asm { ret }
}
extern "C" __declspec(naked) void qqtDifficultyContactHP() {
    __asm { pushad }
    __asm { mov eax, esp }
    __asm { push eax }
    __asm { call qqtDifficultyContact }
    __asm { add esp, 4 }
    __asm { popad }
    __asm { push 05aa8e8h }
    __asm { ret }
}
#endif
static void __cdecl ScriptDamage(void* actor,int damage) {
    using Original=void(__cdecl*)(void*,int);
    native<Original>(0x5b57db)(actor,Damage(actor,damage,false));
}
static bool Layout(const qqt_practice_latency::Image& image) {
    // The raw-damage register and stack location are part of each hook ABI.
    // Checking only the CALL destination would accept an incompatible caller.
    struct Pin { uintptr_t address; const char* bytes; size_t count; };
    const Pin pins[] = {
        {0x5ba69f,"\x8b\x81\x38\x09\x00\x00\xc3",7},
        {0x607b9c,"\x8b\x8e\x00\x04\x00\x00\x0f\xb7\xfa\x89\x7d\x08",12},
        {0x60c9cf,"\x8b\x8e\x00\x04\x00\x00\x0f\xb7\xdf",9},
        {0x615fc8,"\x8b\x86\x00\x04\x00\x00\x89\x45\xe4\x8b\x07\x8b\xcf\xff\x90\xd8\x00\x00\x00\x8b\x4d\xe4\x8b\xf8",24},
        {0x5fa922,"\xf7\xd8\x50\x57",4},
        {0x5fa90c,"\x8b\x45\x0c\x8b\x00\x85\xc0\x7e\x0d\x8b\x17\x50\x8b\xcf\xff\x52\x40",17},
    };
    for(const auto& pin:pins) {
        const auto* bytes=image.at(pin.address,pin.count);
        if(!bytes || std::memcmp(bytes,pin.bytes,pin.count)) return false;
    }
    return true;
}
static bool Install() {
    if(QqtDifficulty::installed) return true;
#if defined(__i386__) || (defined(_MSC_VER) && defined(_M_IX86))
    auto* base=reinterpret_cast<unsigned char*>(GetModuleHandleW(nullptr));
    if(reinterpret_cast<uintptr_t>(base)!=qqt_practice_latency::imageBase) return false;
    const auto* dos=reinterpret_cast<IMAGE_DOS_HEADER*>(base);
    if(dos->e_magic!=IMAGE_DOS_SIGNATURE) return false;
    const auto* nt=reinterpret_cast<IMAGE_NT_HEADERS32*>(base+dos->e_lfanew);
    if(nt->Signature!=IMAGE_NT_SIGNATURE || nt->OptionalHeader.Magic!=IMAGE_NT_OPTIONAL_HDR32_MAGIC) return false;
    const qqt_practice_latency::Image image{base,nt->OptionalHeader.SizeOfImage};
    if(!Layout(image)) return false;
    qqt_practice_latency::Transaction transaction(image);
    // Exact retail getter/calls and HP-delta slot, checked before any write.
    if(!transaction.pointer(0x7a1f94,0x88190e,reinterpret_cast<uintptr_t>(&RecoverNPC)) ||
       !transaction.pointer(0x7a1f9c,0x5ba69f,reinterpret_cast<uintptr_t>(&Defense)) ||
       !transaction.branch(0x607ba8,0x5aa8e8,reinterpret_cast<uintptr_t>(&qqtDifficultyBlastHP)) ||
       !transaction.branch(0x60c9d8,0x5aa8e8,reinterpret_cast<uintptr_t>(&qqtDifficultyTrapHP)) ||
       !transaction.branch(0x615fe0,0x5aa8e8,reinterpret_cast<uintptr_t>(&qqtDifficultyContactHP)) ||
       !transaction.branch(0x5fa926,0x5b57db,reinterpret_cast<uintptr_t>(&ScriptDamage))) return false;
    QqtDifficulty::installed=transaction.commit();
#endif
    return QqtDifficulty::installed;
}
}
