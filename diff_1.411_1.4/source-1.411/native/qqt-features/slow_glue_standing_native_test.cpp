#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include "competitive_contacts.h"
#include "golden_prince_native.h"
#include <cstdio>
#include <cstdlib>
#include <fstream>
#include <iterator>
#include <vector>

namespace C=QqtCompetitiveContacts;
__attribute__((section(".qqtfixture"),used)) static unsigned char fixture[0x580000];
static unsigned char game[0x5200],player[0x600],peer[0x600],cell[16],emptyCell[16],slow[32],ordinary[32],mapObject[16];
static void* items[2];static uintptr_t methods[7];
static unsigned requests=0,checks=0;static uint32_t lastItem=0;
static bool hasMap=false;
static unsigned mapRequests=0;
template<class T>static void put(void* p,unsigned offset,T value){std::memcpy(static_cast<unsigned char*>(p)+offset,&value,sizeof(value));}
static void need(bool v,const char* message){++checks;if(!v){std::fprintf(stderr,"FAIL: %s\n",message);std::exit(2);}}
static void own(uintptr_t at,unsigned size){
    const auto first=reinterpret_cast<uintptr_t>(fixture);
    need(at>=first&&at+size<=first+sizeof(fixture),"owned fixture native address");
    DWORD old=0;need(VirtualProtect(reinterpret_cast<void*>(at),size,PAGE_EXECUTE_READWRITE,&old)!=FALSE,"fixture writable");
}
static void jump(uintptr_t at,void* target){own(at,5);auto* p=reinterpret_cast<unsigned char*>(at);p[0]=0xe9;const auto rel=int32_t(reinterpret_cast<uintptr_t>(target)-at-5);std::memcpy(p+1,&rel,4);}
static void copy(const std::vector<unsigned char>& file,uintptr_t at,unsigned size){
    const auto* dos=reinterpret_cast<const IMAGE_DOS_HEADER*>(file.data());
    const auto* nt=reinterpret_cast<const IMAGE_NT_HEADERS32*>(file.data()+dos->e_lfanew);
    const auto* sections=IMAGE_FIRST_SECTION(nt);const auto rva=at-0x400000;
    for(unsigned i=0;i<nt->FileHeader.NumberOfSections;++i)if(rva>=sections[i].VirtualAddress&&rva+size<=sections[i].VirtualAddress+sections[i].SizeOfRawData){
        own(at,size);std::memcpy(reinterpret_cast<void*>(at),file.data()+sections[i].PointerToRawData+rva-sections[i].VirtualAddress,size);return;
    }
    need(false,"pinned instruction section");
}
static bool __fastcall canPickup(void*,void*){return true;}
static int __fastcall kind(void*,void*){return 0;}
static void* __fastcall grid(void*,void*,int row,int col){return row==2&&col==3?cell:emptyCell;}
static void* __fastcall mapGrid(void*,void*,int,int){return hasMap?mapObject:nullptr;}
static void __fastcall mapPickup(void*,void*,void*){
    if(hasMap&&C::allowMapPickup(game,C::read<uint32_t>(mapObject,4)))++mapRequests;
}
static void* __cdecl sender(){return game;}
static void __fastcall send(void*,void*,int schema,void* body){
    need(schema==0xfac,"native pickup request schema");++requests;lastItem=C::read<uint32_t>(body,6);
}
static void* __fastcall receiver(void*,void*){return game;}
static void __fastcall mirror(void*,void*,int,void*){}
static void __fastcall walk(void* listener,void*,void* actor){
    if(C::stationaryNativeWalk(game,actor)) {
        C::standingPickup(game,actor,&walk);return;
    }
    auto** first=C::read<void**>(cell,4);auto** end=C::read<void**>(cell,8);C::rotateReady(first,end);
    reinterpret_cast<void(__thiscall*)(void*,void*)>(0x60c357)(listener,actor);
}
static void setup(bool host=false){
    std::memset(game,0,sizeof(game));std::memset(player,0,sizeof(player));std::memset(peer,0,sizeof(peer));
    std::memset(slow,0,sizeof(slow));std::memset(ordinary,0,sizeof(ordinary));
    put(game,0x14,uint32_t(77));put(game,0x4b48,uint32_t(1000));
    put(game,0x4b34,static_cast<void*>(player));put(game,0x4b40,host?static_cast<void*>(player):static_cast<void*>(peer));
    put(player,0x328,uint16_t(511));put(player,0x338,140.0f);put(player,0x33c,100.0f);
    put(slow,0,methods);put(slow,0xc,uint32_t(43));put(slow,0x18,uint8_t(1));
    put(ordinary,0,methods);put(ordinary,0xc,uint32_t(1));put(ordinary,0x18,uint8_t(1));
    items[0]=slow;items[1]=ordinary;put(cell,4,items);put(cell,8,items+1);
    C::pickup={};C::walkPosition={};C::encounter={};requests=0;lastItem=0;hasMap=false;mapRequests=0;
}
int wmain(int argc,wchar_t** argv){
    static_assert(sizeof(void*)==4,"native x86 ABI");need(argc==2,"pinned Client path");
    std::ifstream f(argv[1],std::ios::binary);const std::vector<unsigned char> file{std::istreambuf_iterator<char>(f),{}};need(file.size()>0x400,"read Client");
    copy(file,0x60c357,0x1c1);copy(file,0x6200ce,6);
    const auto ftolIAT=C::read<uintptr_t>(reinterpret_cast<void*>(0x6200ce),2);own(ftolIAT,4);
    HMODULE crt=LoadLibraryW(L"msvcrt.dll");need(crt!=nullptr,"native CRT");put(reinterpret_cast<void*>(ftolIAT),0,GetProcAddress(crt,"_ftol"));
    jump(0x87d188,reinterpret_cast<void*>(&canPickup));jump(0x60c518,reinterpret_cast<void*>(&mapPickup));
    jump(0x5d9b59,reinterpret_cast<void*>(&grid));jump(0x5dbd54,reinterpret_cast<void*>(&mapGrid));
    jump(0x5a1de1,reinterpret_cast<void*>(&sender));jump(0x5a2f4c,reinterpret_cast<void*>(&send));
    jump(0x5c8794,reinterpret_cast<void*>(&receiver));jump(0x87960b,reinterpret_cast<void*>(&mirror));
    methods[6]=reinterpret_cast<uintptr_t>(&kind);
    // The retail rule calls OnWalk even when neither coordinate changed.
    // A net landing between those calls must not become a new grid entry.
    for(uint32_t field:{41u,42u,43u,99999u})for(bool host:{false,true}) {
        setup(host);C::encounter={game,77,0,202};put(slow,0xc,field);
        put(cell,8,items);void* listener[]={nullptr,game};walk(listener,nullptr,player);
        put(cell,8,items+1);put(game,0x4b48,uint32_t(1100));walk(listener,nullptr,player);
        need(requests==0,"unchanged-position retail callbacks must not trigger a landed field");
        put(cell,8,items+2);put(game,0x4b48,uint32_t(1200));walk(listener,nullptr,player);
        need(requests==1&&lastItem==1,"unchanged-position retail callback must retain its co-located reward");
        items[0]=slow;items[1]=ordinary; // The request endpoint does not delete the collected reward.
        put(player,0x338,141.0f);walk(listener,nullptr,player);
        need(requests==2&&lastItem==field,"actual movement, including within the cell, remains native");
        C::encounter={};put(game,0x4b48,uint32_t(1300));walk(listener,nullptr,player);
        need(requests==3,"ordinary modes must retain their original native callback");
    }
    // The same native listener must not turn a standing retry into a trap
    // contact. The real walk entry remains untouched for every placed field.
    for(uint32_t field:{41u,42u,43u,99999u})for(bool host:{false,true}) {
        setup(host);put(slow,0xc,field);
        C::standingPickup(game,player,&walk);
        need(requests==0,"placed fields and unknown kinds must not get standing pickup");
        C::retryPickup(game,player,&walk);
        need(requests==0,"activity retry must use the same classification");
        put(cell,8,items+2);C::pickup={};C::standingPickup(game,player,&walk);
        need(requests==1&&lastItem==1,"blocked head must not block a co-located reward");
        need(C::read<uint8_t>(slow,0x18)==1,"retry must restore the excluded object");
        requests=0;items[0]=slow;items[1]=ordinary;
        void* listener[]={nullptr,game};walk(listener,nullptr,player);
        need(requests==1&&lastItem==field,"real native walk keeps its original eligibility");
    }
    for(uint32_t id:{1u,8u,21u,23u,24u,25u,26u,27u,28u,47u,61u,62u,
                     81u,82u,83u,84u,85u,86u,87u,88u,89u,93u,94u,
                     101u,104u,107u,108u,109u,110u,114u,115u,402u,1000u,9001u,28084u,32738u}) {
        setup();put(slow,0xc,id);C::standingPickup(game,player,&walk);
        need(requests==1&&lastItem==id,"reviewed pickups must retain standing pickup");
    }
    for(uint32_t field:{41u,42u,43u,99999u}) {
        setup();put(slow,0xc,uint32_t(1));hasMap=true;put(mapObject,4,field);
        C::retryPickup(game,player,&walk);
        need(mapRequests==0&&requests==1,"map-element retry filter must preserve scene reward");
        need(C::retryGame==nullptr,"map filtering must end with the synthetic call");
        void* listener[]={nullptr,game};walk(listener,nullptr,player);
        need(mapRequests==1,"real movement must preserve native map-element behavior");
    }
    setup();put(cell,8,items);hasMap=true;put(mapObject,4,uint32_t(1));
    C::standingPickup(game,player,&walk);
    need(mapRequests==1&&requests==0,"reviewed map-element-only pickup must remain eligible");
    // Golden Prince uses a slow-field object for two different logical items.
    // Only the tracked current-scene identity may make those eligible.
    namespace G=QqtGoldenPrinceNative;
    for(uint32_t kind:{G::Blood,G::Question}) {
        setup();G::round={};G::round.game=game;G::round.id=77;
        G::round.ground.push_back({slow,kind,1000});
        C::standingPickup(game,player,&walk);
        need(requests==1&&lastItem==43,"Boss logical pickup must survive its slow-field backing ID");
        setup();G::round.id=76;C::standingPickup(game,player,&walk);
        need(requests==0,"old-scene Boss identity must not authorize a new slow field");
        G::round={};
    }
    for(bool host:{false,true})for(unsigned hz:{64u,128u,256u,512u,1024u}){
        setup(host);
        for(unsigned ms=0;ms<1000;ms+=1000/hz?1000/hz:1){put(game,0x4b48,uint32_t(1000+ms));C::standingPickup(game,player,&walk);}
        need(requests==0,"standing retries must not pick freshly placed slow glue");
        need(C::read<uint8_t>(slow,0x18)==1,"slow glue remains landed for a real walk");
        put(player,0x338,159.0f);put(game,0x4b48,uint32_t(2100));C::standingPickup(game,player,&walk);
        need(requests==0,"movement within the same cell is not a new entry");
        put(player,0x338,180.0f);void* listener[]={nullptr,game};walk(listener,nullptr,player);
        need(requests==0,"leaving the field does not trigger it");
        put(player,0x338,140.0f);walk(listener,nullptr,player);
        need(requests==1&&lastItem==43,"native re-entry can pick the player's own slow glue");
        setup(host);put(cell,8,items+2);C::standingPickup(game,player,&walk);
        need(requests==1&&lastItem==1,"regular rewards sharing the slow-glue cell still get idle pickup");
        need(C::read<uint8_t>(slow,0x18)==1,"mixed-cell retry restores the slow field state");
        setup(host);C::retryPickup(game,player,&walk);
        need(requests==0&&C::read<uint8_t>(slow,0x18)==1,"activity acknowledgement retry preserves slow-glue entry rule");
        put(game,0x14,uint32_t(78));put(slow,0x18,uint8_t(1));C::pickup={};C::standingPickup(game,player,&walk);
        need(requests==0,"same-address new scene and field retain protection without stale state");
        setup(host);put(player,0x328,uint16_t(18117));walk(listener,nullptr,player);
        need(requests==1&&lastItem==43,"other players' actual entry remains native");
    }
    std::printf("{\"status\":\"PASS\",\"checks\":%u,\"native_listener_executed\":true,\"live_game_tested\":false}\n",checks);
}
