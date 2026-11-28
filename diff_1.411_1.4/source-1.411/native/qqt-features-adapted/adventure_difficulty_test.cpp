#include <windows.h>
#include <cassert>
#include <cstdio>
#include <cstring>
#include <cstdint>
#include "practice_latency_install.h"
static bool supported=true;
static unsigned char layer[0x57000], game[0x5200], rule[16], npc[0xa00], player[0xa00], stats[8];
template<class T> static T& field(void* p,unsigned offset) {return *reinterpret_cast<T*>(static_cast<unsigned char*>(p)+offset);}
static void* clientLayer() {return layer;}
static bool isRoomPlayer(void*,void* actor) {return actor==player;}
static void* scriptActor=nullptr;
static int scriptValue=0;
static void __cdecl scriptStub(void* actor,int value) {scriptActor=actor;scriptValue=value;}
static void __thiscall recoveryStub(void*,int) {}
template<class T> static T native(uintptr_t address) {
    assert(address==0x88190e || address==0x5b57db);
    const uintptr_t target=address==0x88190e ? reinterpret_cast<uintptr_t>(&recoveryStub)
                                           : reinterpret_cast<uintptr_t>(&scriptStub);
    return reinterpret_cast<T>(target);
}
#include "adventure_difficulty_native.h"
__attribute__((section(".qqtfixture"),used)) static unsigned char fixture[0x470000];

// Invoke the real production x86 wrapper with the caller's ESI/EDI/EBX/EBP
// contract. The HP getter is an isolated executable stub, not a live client.
extern "C" __attribute__((naked)) void invoke(void*,void*,int,int*) {
    __asm__ volatile(
        "pushl %ebp\n\tmovl %esp,%ebp\n\tpushl %ebx\n\tpushl %esi\n\tpushl %edi\n\t"
        "movl 8(%ebp),%edx\n\tmovl 12(%ebp),%esi\n\tmovl 16(%ebp),%edi\n\tmovl %edi,%ebx\n\t"
        "movl 0x400(%esi),%ecx\n\tcall *%edx\n\t"
        "movl 20(%ebp),%edx\n\tmovl %edi,0(%edx)\n\tmovl %ebx,4(%edx)\n\tmovl %eax,8(%edx)\n\t"
        "movl 8(%ebp),%eax\n\tmovl %eax,12(%edx)\n\t"
        "popl %edi\n\tpopl %esi\n\tpopl %ebx\n\tpopl %ebp\n\tret\n\t");
}
static void seed(uintptr_t address,const char* bytes,size_t size) {
    assert(address>=reinterpret_cast<uintptr_t>(fixture) && address+size<=reinterpret_cast<uintptr_t>(fixture)+sizeof(fixture));
    std::memcpy(reinterpret_cast<void*>(address),bytes,size);
}
static void call(uintptr_t address,uintptr_t target) {
    unsigned char bytes[5]={0xe8};const uint32_t delta=uint32_t(target-address-5);
    std::memcpy(bytes+1,&delta,4);seed(address,reinterpret_cast<char*>(bytes),5);
}
static void* target(uintptr_t address) {return reinterpret_cast<void*>(address+5+*reinterpret_cast<int32_t*>(address+1));}
static void arm(unsigned level) {
    assert(QqtDifficulty::Control("QQT_DIFFICULTY|ARM|1|77|333|1624|"+std::to_string(level)));
}
int main() {
    assert(reinterpret_cast<uintptr_t>(GetModuleHandleW(nullptr))==0x400000);
    seed(0x5ba69f,"\x8b\x81\x38\x09\x00\x00\xc3",7);
    seed(0x607b9c,"\x8b\x8e\x00\x04\x00\x00\x0f\xb7\xfa\x89\x7d\x08",12);
    seed(0x60c9cf,"\x8b\x8e\x00\x04\x00\x00\x0f\xb7\xdf",9);
    seed(0x615fc8,"\x8b\x86\x00\x04\x00\x00\x89\x45\xe4\x8b\x07\x8b\xcf\xff\x90\xd8\x00\x00\x00\x8b\x4d\xe4\x8b\xf8",24);
    seed(0x5fa922,"\xf7\xd8\x50\x57",4);
    seed(0x5fa90c,"\x8b\x45\x0c\x8b\x00\x85\xc0\x7e\x0d\x8b\x17\x50\x8b\xcf\xff\x52\x40",17);
    const uint32_t recovery=0x88190e;seed(0x7a1f94,reinterpret_cast<const char*>(&recovery),4);
    const uint32_t getter=0x5ba69f;seed(0x7a1f9c,reinterpret_cast<const char*>(&getter),4);
    call(0x607ba8,0x5aa8e8);call(0x60c9d8,0x5aa8e8);call(0x615fe0,0x5aa8e8);call(0x5fa926,0x5b57db);
    seed(0x5aa8e8,"\x8b\x01\xc3",3); // return the original HP through ECX
    DWORD old=0;assert(VirtualProtect(reinterpret_cast<void*>(0x5aa000),4096,PAGE_EXECUTE_READWRITE,&old));
    unsigned char before[5];std::memcpy(before,reinterpret_cast<void*>(0x607ba8),5);
    *reinterpret_cast<unsigned char*>(0x615fde)=0x90;
    assert(!QqtDifficultyNative::Install());
    assert(!std::memcmp(before,reinterpret_cast<void*>(0x607ba8),5));
    *reinterpret_cast<unsigned char*>(0x615fde)=0x8b;
    *reinterpret_cast<unsigned char*>(0x60c9d8)=0x90;
    assert(!QqtDifficultyNative::Install());
    assert(!std::memcmp(before,reinterpret_cast<void*>(0x607ba8),5));
    call(0x60c9d8,0x5aa8e8);
    assert(QqtDifficultyNative::Install() && QqtDifficultyNative::Install());
    std::puts("PASS exact ABI preflight and atomic install");
    field<void*>(layer,0x7d4)=game;field<void*>(game,0x4ea4)=rule;field<uint32_t>(rule,8)=12;
    field<uint32_t>(game,0x14)=333;field<uint32_t>(game,0x18)=1624;
    field<void*>(npc,0x3fc)=game+0x1310;field<void*>(player,0x3fc)=game+0x1310;
    field<void*>(npc,0x400)=stats;field<void*>(player,0x400)=stats;field<int>(stats,0)=1000;
    field<uintptr_t>(npc,0)=0x7a1f54;field<int>(npc,0x938)=100;
    using Defense=int(__thiscall*)(void*);
    auto defense=reinterpret_cast<Defense>(*reinterpret_cast<uintptr_t*>(0x7a1f9c));
    for(unsigned level=0;level<=9;++level) {
        arm(level);assert(defense(npc)==100+int(500*level));
        int output[4]={};const int def=100+500*int(level);
        const int net=(10000-def)*(100-10*int(level))/100;
        invoke(target(0x607ba8),npc,10000,output);
        assert(output[0]-def==net && output[2]==1000 && output[3]==output[0]);
        invoke(target(0x60c9d8),npc,10000,output);
        assert(output[1]-def==net && output[2]==1000);
        invoke(target(0x615fe0),player,100,output);
        assert(output[0]==100+20*int(level) && output[2]==1000);
        invoke(target(0x607ba8),player,100,output);
        assert(output[0]==100+20*int(level));
        QqtDifficultyNative::ScriptDamage(player,100);
        assert(scriptActor==player && scriptValue==100+20*int(level));
        QqtDifficultyNative::ScriptDamage(npc,100);
        assert(scriptActor==npc && scriptValue==100-10*int(level));
    }
    std::puts("PASS levels 0-9 real x86 wrappers defense blast trap contact script");
    arm(9);int output[4]={};
    invoke(target(0x607ba8),npc,1000,output);assert(output[0]==1000); // defended hit stays defended
    assert(QqtDifficulty::Taken(1,9,true)==1 && QqtDifficulty::Taken(-10,9,true)==-10);
    assert(QqtDifficulty::Taken(INT_MAX,9,false)==INT_MAX);
    assert(QqtDifficulty::BeforeDefense(INT_MAX,INT_MIN,9,true)<0); // no signed overflow
    assert(QqtDifficulty::Defense(INT_MAX,9)==INT_MAX);
    field<uint32_t>(game,0x14)=334;assert(defense(npc)==100);
    invoke(target(0x607ba8),npc,1000,output);assert(output[0]==1000);
    field<uint32_t>(game,0x14)=333;field<uint32_t>(game,0x18)=1625;assert(defense(npc)==100);
    field<uint32_t>(game,0x18)=1624;field<unsigned char>(layer,0x56f04)=1;assert(defense(npc)==100);
    field<unsigned char>(layer,0x56f04)=0;field<uint32_t>(rule,8)=7;assert(defense(npc)==100);
    field<uint32_t>(rule,8)=12;assert(defense(npc)==4600);
    assert(!QqtDifficulty::Control("QQT_DIFFICULTY|ARM|1|77|333|1624|10"));assert(defense(npc)==4600);
    assert(!QqtDifficulty::Control("QQT_DIFFICULTY|ARM|1|77|333|1624|9|extra"));
    assert(!QqtDifficulty::Control("QQT_DIFFICULTY|ARM|1|0|333|1624|9"));
    arm(0);assert(defense(npc)==100);
    std::puts("PASS overflow minimum hit old stage competitive practice malformed and level-zero controls");
    return 0;
}
