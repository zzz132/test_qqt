#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include "competitive_contacts.h"
#include <cassert>
#include <cstdio>

namespace C=QqtCompetitiveContacts;
namespace J=QqtJiePrinceNative;
// Reserve original native addresses before CRT heaps can occupy them.
__attribute__((section(".qqtfixture"),used)) static unsigned char fixture[0x580000];
static unsigned char layer[0x8000],game[0x5200],rule[32],boss[0x900],player[0x600],peer[0x600];
static unsigned char control[16],state[16],stats[16],cell[16],item[32],mapItem[16];
static void* players[]={player,peer};
static void* items[]={item};
static void* currentBoss=boss;
static unsigned contacts=0,walks=0;
static void* __fastcall lookup(void*,void*,uint16_t id){return id==30001?currentBoss:nullptr;}
static short __fastcall health(void* p,void*){return J::read<short>(p,0);}
static int __fastcall status(void* p,void*){return J::read<int>(p,4);}
static void* __fastcall grid(void*,void*,int,int){return cell;}
static void* __fastcall mapGrid(void*,void*,int,int){return mapItem;}
static void __fastcall contact(void* listener,void*,void* source){assert(J::read<void*>(listener,4)==game&&source==boss);++contacts;}
static void __fastcall walk(void* listener,void*,void* actor){assert(J::read<void*>(listener,4)==game&&actor==player);++walks;}
static void bind(uintptr_t address,void* callback) {
    assert(address>=reinterpret_cast<uintptr_t>(fixture)&&address+5<reinterpret_cast<uintptr_t>(fixture)+sizeof(fixture));
    auto* code=reinterpret_cast<unsigned char*>(address);DWORD old=0;
    assert(VirtualProtect(code,5,PAGE_EXECUTE_READWRITE,&old));code[0]=0xe9;
    const auto delta=int32_t(reinterpret_cast<uintptr_t>(callback)-address-5);std::memcpy(code+1,&delta,4);
}
int main() {
    static_assert(sizeof(void*)==4,"Use the real x86 ABI");
    bind(0x5a287f,reinterpret_cast<void*>(&lookup));bind(0x5aa8e8,reinterpret_cast<void*>(&health));
    bind(0x5d9b59,reinterpret_cast<void*>(&grid));bind(0x5dbd54,reinterpret_cast<void*>(&mapGrid));
    bind(0x60c148,reinterpret_cast<void*>(&contact));
    uintptr_t methods[14]{};methods[13]=reinterpret_cast<uintptr_t>(&status);
    J::write(state,0,methods);J::write(state,4,5);J::write(control,4,static_cast<void*>(state));
    J::write(player,0x36c,static_cast<void*>(control));J::write(peer,0x36c,static_cast<void*>(control));
    J::write(player,0x328,uint16_t(1));J::write(peer,0x328,uint16_t(2));
    J::write(player,0x338,300.0f);J::write(player,0x33c,260.0f);
    J::write(peer,0x338,500.0f);J::write(peer,0x33c,260.0f);
    J::write(boss,0x338,300.0f);J::write(boss,0x33c,260.0f);J::write(boss,0x328,uint16_t(30001));
    J::write(boss,0x400,static_cast<void*>(stats));J::write(stats,0,short(5));
    J::write(game,8,1);J::write(game,0x14,uint32_t(100));J::write(game,0x4ea4,static_cast<void*>(rule));
    J::write(game,0x4b34,static_cast<void*>(player));J::write(game,0x4b40,static_cast<void*>(player));
    J::write(game,0x264c,players);J::write(game,0x2650,players+2);J::write(layer,0x7d4,static_cast<void*>(game));
    J::write(cell,4,items);J::write(cell,8,items);
    for(int nativeRule:{1,2})for(unsigned role:{24U,28U,29U,30U,31U,32U,33U,34U,35U,36U,202U,203U}) {
        C::encounter={};J::write(rule,8,nativeRule);J::write(boss,0x394,uint8_t(role));
        const unsigned before=contacts;C::tick(layer,game,true,walk);assert(contacts==before+1);
        C::tick(layer,game,true,walk);assert(contacts==before+1);
    }
    J::write(game,0x4b48,uint32_t(200));J::write(player,0x338,340.0f);
    unsigned before=contacts;C::tick(layer,game,true,walk);assert(contacts==before+1);
    J::write(player,0x338,341.0f);before=contacts;C::tick(layer,game,true,walk);assert(contacts==before);
    J::write(player,0x338,300.0f);J::write(state,4,2);C::tick(layer,game,true,walk);assert(contacts==before);
    J::write(state,4,5);J::write(game,0x4b40,static_cast<void*>(peer));C::tick(layer,game,true,walk);assert(contacts==before);
    J::write(game,0x4b40,static_cast<void*>(player));C::tick(layer,game,false,walk);assert(contacts==before);
    // First pickup on a standing player, even with no earlier request.
    J::write(cell,8,items+1);J::write(item,0xc,uint32_t(1));J::write(item,0x18,uint8_t(1));C::pickup={};
    C::tick(layer,game,true,walk);assert(walks==1);
    C::tick(layer,game,true,walk);assert(walks==1);
    J::write(game,0x4b48,uint32_t(300));C::tick(layer,game,true,walk);assert(walks==2);
    // Reward collection remains enabled after the registered Boss disappears.
    currentBoss=nullptr;J::write(game,0x4b48,uint32_t(400));C::tick(layer,game,true,walk);assert(walks==3);
    J::write(game,0x14,uint32_t(101));J::write(game,0x4b48,uint32_t(500));C::tick(layer,game,true,walk);assert(walks==3);
    currentBoss=boss;J::write(boss,0x394,uint8_t(9));C::tick(layer,game,true,walk);assert(walks==3);
    // Predictor uses its reviewed 64 Hz contact pass and this shared pickup
    // path. Turning off our contact must retain pickup without a duplicate kill.
    J::write(boss,0x394,uint8_t(203));C::encounter={};C::pickup={};
    before=contacts;C::tick(layer,game,true,walk,false);
    assert(contacts==before&&walks==4);
    std::puts("PASS: 12 Boss models, rule 1/2, idle contact, boundary/state/owner gates, first standing pickup, death loot and round reset");
}
