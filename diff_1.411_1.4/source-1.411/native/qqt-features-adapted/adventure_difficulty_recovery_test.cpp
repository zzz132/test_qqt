#include <windows.h>
#include <cassert>
#include <cstdio>
#include <cstring>
#include <cstdint>
#include <algorithm>
#include "practice_latency_install.h"

static bool supported=true;
static unsigned char layer[0x57000],game[0x5200],rule[16],npc[0xa00],player[0xa00],other[0xa00];
template<class T> static T& field(void* p,unsigned offset) {return *reinterpret_cast<T*>(static_cast<unsigned char*>(p)+offset);}
static void* clientLayer() {return layer;}
static bool isRoomPlayer(void*,void* actor) {return actor==player;}
static void* recoveredActor=nullptr;
static int recoveredAmount=0,recoveryCalls=0,hp=0,maximumHP=0;
static void __thiscall recoveryOriginal(void* actor,int amount) {
    recoveredActor=actor;recoveredAmount=amount;++recoveryCalls;
    hp=int(std::max<int64_t>(INT32_MIN,std::min<int64_t>(maximumHP,int64_t(hp)+amount)));
}
static void __cdecl scriptOriginal(void*,int) {}
template<class T> static T native(uintptr_t address) {
    assert(address==0x88190e || address==0x5b57db);
    const uintptr_t target=address==0x88190e ? reinterpret_cast<uintptr_t>(&recoveryOriginal)
                                           : reinterpret_cast<uintptr_t>(&scriptOriginal);
    return reinterpret_cast<T>(target);
}
#include "adventure_difficulty_native.h"
__attribute__((section(".qqtfixture"),used)) static unsigned char fixture[0x470000];

static void seed(uintptr_t address,const char* bytes,size_t length) {
    assert(address>=reinterpret_cast<uintptr_t>(fixture) && address+length<=reinterpret_cast<uintptr_t>(fixture)+sizeof(fixture));
    std::memcpy(reinterpret_cast<void*>(address),bytes,length);
}
static void pointer(uintptr_t address,uint32_t value) {seed(address,reinterpret_cast<const char*>(&value),4);}
static void branch(uintptr_t address,uintptr_t target) {
    unsigned char code[5]={0xe8};uint32_t delta=uint32_t(target-address-5);
    std::memcpy(code+1,&delta,4);seed(address,reinterpret_cast<const char*>(code),5);
}
static void prepare() {
    seed(0x5ba69f,"\x8b\x81\x38\x09\x00\x00\xc3",7);
    seed(0x607b9c,"\x8b\x8e\x00\x04\x00\x00\x0f\xb7\xfa\x89\x7d\x08",12);
    seed(0x60c9cf,"\x8b\x8e\x00\x04\x00\x00\x0f\xb7\xdf",9);
    seed(0x615fc8,"\x8b\x86\x00\x04\x00\x00\x89\x45\xe4\x8b\x07\x8b\xcf\xff\x90\xd8\x00\x00\x00\x8b\x4d\xe4\x8b\xf8",24);
    seed(0x5fa922,"\xf7\xd8\x50\x57",4);
    seed(0x5fa90c,"\x8b\x45\x0c\x8b\x00\x85\xc0\x7e\x0d\x8b\x17\x50\x8b\xcf\xff\x52\x40",17);
    pointer(0x7a1f94,0x88190e);pointer(0x7a1f9c,0x5ba69f);
    pointer(0x7a1f60,0x87af85); // absolute HP callback, never replaced
    branch(0x607ba8,0x5aa8e8);branch(0x60c9d8,0x5aa8e8);branch(0x615fe0,0x5aa8e8);branch(0x5fa926,0x5b57db);
    field<void*>(layer,0x7d4)=game;field<void*>(game,0x4ea4)=rule;field<uint32_t>(rule,8)=12;
    field<uint32_t>(game,0x14)=333;field<uint32_t>(game,0x18)=1624;
    for(void* actor:{static_cast<void*>(npc),static_cast<void*>(player),static_cast<void*>(other)})
        field<void*>(actor,0x3fc)=game+0x1310;
    field<uintptr_t>(npc,0)=0x7a1f54;
    field<uintptr_t>(player,0)=0x7a1b7c;
    field<uintptr_t>(other,0)=0x7a1b7c;field<uint16_t>(other,0x328)=30001;
}
static void arm(unsigned level) {
    assert(QqtDifficulty::Control("QQT_DIFFICULTY|ARM|1|77|333|1624|"+std::to_string(level)));
}
static void recover(void* actor,int amount) {
    auto target=*reinterpret_cast<uintptr_t*>(0x7a1f94);
    // The original target is a controlled stand-in. Never execute Client.exe,
    // QQTPPP, a protected implementation or captured native function bytes.
    if(target==0x88190e) recoveryOriginal(actor,amount);
    else reinterpret_cast<void(__thiscall*)(void*,int)>(target)(actor,amount);
}
static void expect(void* actor,int amount,int expected) {
    const int before=recoveryCalls;hp=0;maximumHP=INT32_MAX;
    recover(actor,amount);
    assert(recoveredActor==actor && recoveredAmount==expected && recoveryCalls==before+1);
}
int main(int argc,char** argv) {
    assert(reinterpret_cast<uintptr_t>(GetModuleHandleW(nullptr))==0x400000);
    prepare();
    const bool regressionOnly=argc==2 && std::strcmp(argv[1],"--regression-only")==0;
    if(!regressionOnly) {
        auto* pin=reinterpret_cast<unsigned char*>(0x5fa91a);
        const unsigned char before=*pin;*pin=0x90;
        assert(!QqtDifficultyNative::Install());
        assert(*reinterpret_cast<uintptr_t*>(0x7a1f9c)==0x5ba69f && *reinterpret_cast<uintptr_t*>(0x7a1f94)==0x88190e);
        *pin=before;pointer(0x7a1f94,0x12345678);
        assert(!QqtDifficultyNative::Install());
        assert(*reinterpret_cast<uintptr_t*>(0x7a1f9c)==0x5ba69f);
        pointer(0x7a1f94,0x88190e);
        std::puts("PASS recovery call ABI and vtable mismatch leave all hooks untouched");
    }
    assert(QqtDifficultyNative::Install() && QqtDifficultyNative::Install());
    assert(*reinterpret_cast<uintptr_t*>(0x7a1f60)==0x87af85);
    arm(1);hp=0;maximumHP=1000;recover(npc,100);
    if(recoveredAmount!=85) {
        std::printf("FAIL level1 recovery actual=%d expected=85\n",recoveredAmount);return 1;
    }
    if(regressionOnly) {std::puts("PASS level1 recovery actual=85 expected=85");return 0;}
    const int percentages[]={100,85,75,65,55,45,35,25,15,5};
    for(unsigned level=0;level<=9;++level) {
        arm(level);expect(npc,100,percentages[level]);
        expect(player,100,100);expect(other,100,100);
        expect(npc,0,0);expect(npc,-100,-100);expect(npc,INT32_MIN,INT32_MIN);
    }
    std::puts("PASS levels0-9 native callback x86 ABI, NPC-only positive gains, signed damage unchanged");
    arm(9);expect(npc,1,0);expect(npc,19,0);expect(npc,20,1);expect(npc,101,5);expect(npc,INT32_MAX,107374182);
    arm(1);expect(npc,INT32_MAX,1825361099);
    arm(9);hp=50;maximumHP=100;recover(npc,100);assert(hp==55 && recoveredAmount==5);
    hp=99;maximumHP=100;recover(npc,100);assert(hp==100 && recoveredAmount==5);
    hp=100;maximumHP=100;recover(npc,100);assert(hp==100 && recoveredAmount==5);
    // Repeated callbacks always scale the raw gain, not the accumulated HP.
    hp=0;maximumHP=1000;for(int i=0;i<10;++i)recover(npc,100);assert(hp==50);
    std::puts("PASS floor-to-zero, integer extremes, scale-before-max-clamp and repeated relative gains");
    field<uint32_t>(game,0x14)=334;expect(npc,100,100);
    field<uint32_t>(game,0x14)=333;field<uint32_t>(game,0x18)=1625;expect(npc,100,100);
    field<uint32_t>(game,0x18)=1624;field<unsigned char>(layer,0x56f04)=1;expect(npc,100,100);
    field<unsigned char>(layer,0x56f04)=0;field<uint32_t>(rule,8)=7;expect(npc,100,100);
    field<uint32_t>(rule,8)=12;supported=false;expect(npc,100,100);supported=true;
    field<void*>(npc,0x3fc)=nullptr;expect(npc,100,100);field<void*>(npc,0x3fc)=game+0x1310;
    QqtDifficulty::installed=false;expect(npc,100,100);QqtDifficulty::installed=true;
    assert(!QqtDifficulty::Control("QQT_DIFFICULTY|ARM|1|77|333|1624|10"));expect(npc,100,5);
    arm(0);expect(npc,100,100);
    std::puts("PASS old-stage, old-map, practice, competitive, support and scene guards, ordinary level0");
    // Peer absolute HP application is not a relative-recovery event and the
    // native setter slot remains the original pointer throughout this test.
    hp=55;assert(*reinterpret_cast<uintptr_t*>(0x7a1f60)==0x87af85 && hp==55);
    std::puts("PASS absolute HP setter slot remains untouched (no game receiver execution)");
    return 0;
}
