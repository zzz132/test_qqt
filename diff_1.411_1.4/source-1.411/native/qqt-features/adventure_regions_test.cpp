#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include "adventure_regions.h"
#include <cassert>
#include <array>

namespace region = QqtAdventureRegions;
static unsigned char layer[0x57000], game[0x5000], rule[12], player[0x330], manager[0xa8];
static uint32_t rectangles[6][4] = {{4,1,12,11},{19,2,19,11},{22,13,16,11},{1,11,20,17},{2,2,9,9},{3,3,8,8}};
static unsigned sends = 0, advances = 0;
template<class T> static void Set(void* p, size_t at, T value) {std::memcpy(static_cast<unsigned char*>(p)+at,&value,sizeof(value));}
static bool Send(int, const char*) {++sends;return true;}
static void Advance(void* p) {++advances;Set(p,4,region::Read<unsigned>(p,4)+1);}

int main() {
    // Valid legacy structures; no Client.exe, game process or hooks are loaded.
    Set(layer,0x7d4,static_cast<void*>(game));Set(game,8,1);Set(game,0x10,123U);
    Set(game,0x14,88U);Set(game,0x18,1602U);Set(game,0x4b38,static_cast<void*>(player));
    Set(game,0x4ea4,static_cast<void*>(rule));Set(rule,0,uintptr_t(0x7a429c));
    Set(rule,4,static_cast<void*>(game));Set(rule,8,12);Set(player,0x328,uint16_t(2));
    Set(game,0x1310+0x3b80,static_cast<void*>(manager));
    Set(manager,0x1c,static_cast<void*>(game+0x1310));Set(manager,0x0c,rectangles);Set(manager,0x10,rectangles+6);
    std::memcpy(manager+0x20,rectangles[0],16);
    region::state={77,88,1602,1,2,6,3};
    const auto oldState=region::Get();
    std::array<unsigned char,sizeof(manager)> before{};
    std::memcpy(before.data(),manager,before.size());
    for(unsigned now : {1U,1000U,2000U,9000U}) region::Tick(layer,game,true,now,Send,Advance);
    assert(sends==0 && advances==0 && !std::memcmp(before.data(),manager,before.size()));
    assert(!region::Control("QQT_REGION|1|77|88|1602|1|2|6|6"));
    const auto after=region::Get();
    assert(after.stable==oldState.stable && after.cleared==oldState.cleared);
    assert(!region::Install() && !region::installed);
    std::printf("PASS: withdrawn region feature sends nothing, ignores old notices and never advances valid scene memory\n");
}
