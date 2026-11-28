#include <windows.h>
#include <cassert>
#include <cmath>
#include <cstdio>
#include <vector>
#include "golden_prince_native.h"
#include "jie_prince_ai.h"
#include "activity_pickups.h"

namespace G=QqtGoldenPrinceNative;
static unsigned char game[0x7000]{},actor[0x600]{},stats[0x400]{};
static std::vector<void*> objects;
static uintptr_t originalTable[13]{};
// Reserve the retail addresses in the PE image before Windows chooses the
// process stack/heap. This is test storage, never a live Client.exe mapping.
__attribute__((section(".qqtfixture"),used)) static unsigned char fixture[0x580000];
static int flights=0;
static int dartSpeed=0;
static int barsDrawn=0;
static int gearReceipts=0;
static int trappedContacts=0;
static int __fastcall trappedStatus(void*,void*) { return 5; }
static void __fastcall pursuitBossTick(void*,void*) {}
static int __fastcall pursuitSpeedLevel(void*,void*) { return 1; }
static float __cdecl pursuitDecodeSpeed(int) { return 1.0f; }
static unsigned char __fastcall cannotPlant(void*,void*,int,int) { return 0; }
static void* __fastcall emptyPursuitCell(void*,void*,int,int) {
    static unsigned char cell[12]{};
    return cell;
}
static void __fastcall nativeTrappedContact(void* listener,void*,void* boss) {
    assert(G::read<void*>(listener,4)==game&&boss==actor);
    ++trappedContacts;
}
static std::vector<std::string> iconPaths;
static std::vector<std::pair<int,int>> iconCenters;
static std::vector<int> iconFrames;
static std::vector<std::array<int,6>> nativeFrames;
static unsigned char iconFrame[0x18]{};
static uintptr_t rendererTable[71]{};
static void* renderer=rendererTable;
static void* __cdecl loadIcon(const char* path,int,int){iconPaths.emplace_back(path);return game;}
static void* __fastcall lookupIconFrame(void* image,void*,int action,int frame){
    assert(image==game && !action);
    iconFrames.push_back(frame);
    return iconFrame;
}
static void __fastcall drawRawFrame(void* image,void*,int group,int frame,int x,int y,int flags,int opacity) {
    assert(image==game);
    nativeFrames.push_back({group,frame,x,y,flags,opacity});
}
static void __fastcall drawItemThroughNativeFrame(void*,void*) {
    G::drawNativeFrame(game,nullptr,0,0,63,74,2,255);
}
static DWORD __fastcall drawIconQuad(void*,void*,float* quad,DWORD texture,DWORD color,DWORD flags){
    assert(texture==1 && color==0xffffffff && !flags);
    iconCenters.emplace_back(std::lround((quad[0]+quad[10])/2+400),std::lround(300-(quad[1]+quad[6])/2));
    return 0;
}
static void __fastcall drawNativeItem(void* object,void*) {
    void* look=G::read<void*>(object,8);
    reinterpret_cast<void (__fastcall*)(void*,void*)>(G::read<uintptr_t*>(look,0)[3])(look,nullptr);
}
static bool skillItemOccluded=false;
static void __fastcall drawVisibleItem(void* object,void*) {
    if(!skillItemOccluded)drawNativeItem(object,nullptr);
}
static void drawSceneItem(void* object) {
    reinterpret_cast<void (__fastcall*)(void*,void*)>(G::read<uintptr_t*>(object,0)[3])(object,nullptr);
}

static std::array<unsigned char,14> lastGearReceipt{};
static std::array<unsigned char,19> lastGearPlacement{};
static void __fastcall gearSend(void*,void*,int schema,const void* body){
    if(schema==0x1169){std::memcpy(lastGearPlacement.data(),body,lastGearPlacement.size());return;}
    assert(schema==0xfad);++gearReceipts;std::memcpy(lastGearReceipt.data(),body,lastGearReceipt.size());
}
static void* __fastcall lookup(void*,void*,uint16_t id){
    if(id==30001)return actor;
    auto** begin=G::read<void**>(game,0x264c);auto** end=G::read<void**>(game,0x2650);
    if(begin&&end&&end>=begin&&end-begin<=256)
        for(auto** at=begin;at!=end;++at)if(*at&&G::read<uint16_t>(*at,0x328)==id)return *at;
    return nullptr;
}
static short __fastcall health(void* p,void*){return G::read<short>(p,0);}
static void __fastcall drawHealth(void*,void*){++barsDrawn;}
static void __fastcall setHealth(void* p,void*,short n){G::write(p,0,n);}
static void* __cdecl factory(){return game;}
static void* __fastcall create(void*,void*,uint32_t,int){
    auto* p=static_cast<unsigned char*>(HeapAlloc(GetProcessHeap(),HEAP_ZERO_MEMORY,0x44+0x30));
    G::write(p,0,originalTable);G::write(p,8,p+0x44);G::write(p+0x44,0,uintptr_t(0x7a22e0));
    objects.push_back(p);return p;
}
static void __fastcall setCell(void* p,void*,short r,short c){G::write(p,0x10,r);G::write(p,0x12,c);}
static void __fastcall add(void* manager,void*,void* p){G::write(p,0x1c,manager);}
static void __fastcall fly(void*,void*,void* p,short r,short c,int speed,int){
    setCell(p,nullptr,r,c);G::write(p,0x18,uint8_t(1));if(speed!=400)dartSpeed=speed;++flights;
}
static unsigned char __fastcall pass(void*,void*,int,int,int){return 1;}
static void* __fastcall noBombs(void*,void*,int,int){return nullptr;}
static bool scarce=false;
static int openColumns=3;
static void* __fastcall netTiles(void*,void*,int row,int col){return scarce && (row!=0 || col>=openColumns)?game:nullptr;}
static unsigned char occupiedCell[12]{};
static void* occupiedObjects[1]={game};
static void* __fastcall fixtureFlames(void*,void*,int row,int col){return row==6 && col==7?occupiedCell:nullptr;}
static unsigned __fastcall fixtureTile(void*,void*,int row,int col){return row==1 && col==2;}
static void* __fastcall fixtureCoin(void*,void*,int row,int col){return row==1 && col==1?occupiedCell:nullptr;}
static void* __fastcall fixtureBomb(void*,void*,int row,int col){return row==1 && col==3?occupiedCell:nullptr;}
static unsigned char stackItems[2][0x20]{},stackCells[2][12]{};
static void* stackObjects[2]={stackItems[0],stackItems[1]};
static void* __fastcall fixtureStack(void*,void*,int row,int col){
    return row==0 && (col==1 || col==2)?stackCells[col-1]:nullptr;
}

static void __fastcall aim(void*,void*,short,short,uint32_t,int16_t,uint32_t){}
static void* __fastcall destroy(void* p,void*,unsigned){objects.erase(std::remove(objects.begin(),objects.end(),p),objects.end());HeapFree(GetProcessHeap(),0,p);return p;}
static void __fastcall removeGroundStub(void*,void*,void* p){reinterpret_cast<void* (__fastcall*)(void*,void*,unsigned)>(G::read<uintptr_t*>(p,0)[0])(p,nullptr,1);}
static void bind(uintptr_t at,void* fn){
    auto* p=reinterpret_cast<unsigned char*>(at);p[0]=0xe9;
    const auto jump=int32_t(reinterpret_cast<uintptr_t>(fn)-at-5);std::memcpy(p+1,&jump,4);
}
static std::array<unsigned char,397> message(uint16_t kind,uint32_t tick,const std::vector<G::SceneItem>& items={}){
    std::array<unsigned char,397> b{};G::write(b.data(),0,uint16_t(30001));G::write(b.data(),2,tick);
    G::write(b.data(),6,uint16_t(77));G::write(b.data(),10,kind);b[12]=uint8_t(items.size());
    for(unsigned i=0;i<items.size();++i){G::write(b.data(),13+6*i,items[i].id);b[17+6*i]=items[i].row;b[18+6*i]=items[i].col;}
    return b;
}
static void deliver(uint16_t kind,uint32_t tick,const std::vector<G::SceneItem>& items={}){
    auto b=message(kind,tick,items);unsigned char receiver[8]{};G::write(receiver,4,static_cast<void*>(game));
    assert(G::skill(receiver,0x1169,b.data()));
}
static void now(uint32_t tick){G::write(game,0x4b48,tick);}
static void testEquipmentHumanIdentities(){
    namespace P=QqtPrinceEquipmentNative;
    unsigned char human[0x600]{},peer[0x600]{},impostor[0x600]{};
    void* players[]={human,peer};
    G::write(game,0x264c,players);G::write(game,0x2650,players+2);
    G::write(game,0x4b34,static_cast<void*>(human));G::write(game,0x4b40,static_cast<void*>(human));
    G::write(human,0x338,300.0f);G::write(human,0x33c,260.0f);
    G::write(peer,0x338,340.0f);G::write(peer,0x33c,260.0f);
    bind(0x5d865c,reinterpret_cast<void*>(&noBombs));
    bind(0x5d9b59,reinterpret_cast<void*>(&noBombs));bind(0x5d3bd3,reinterpret_cast<void*>(&noBombs));
    bind(0x5e59e5,reinterpret_cast<void*>(&noBombs));
    const uint16_t ids[]={9,1,8,57,283,19999};
    unsigned cases=0;
    for(unsigned map:{217u,218u,310u,311u})for(uint16_t id:ids){
        G::write(game,0x18,map);G::write(game,0x14,uint32_t(1000+cases));assert(P::scope(game));
        G::write(human,0x328,id);G::write(peer,0x328,uint16_t(id==57?283:57));
        const unsigned color=P::goldenMap(map)?0:1;
        for(uint32_t item:{32990u+color,32992u+color,32994u+color,32996u+color,32998u+color,34000u+color}){
            P::drop={};assert(P::place(game,item,1,1,1,1));
            std::array<unsigned char,14> body{};
            G::write(body.data(),0,id);G::write(body.data(),2,uint32_t(32000));
            G::write(body.data(),6,item);G::write(body.data(),10,uint16_t(60));G::write(body.data(),12,uint16_t(60));
            auto* receipt=P::receipt(game,body.data());assert(receipt==&P::drop);
            const int before=gearReceipts;
            P::forward(receipt,body.data());assert(gearReceipts==before);
            // Both the owner and the peer may collect; only the current owner forwards.
            G::write(body.data(),0,G::read<uint16_t>(peer,0x328));
            G::write(game,0x4b40,static_cast<void*>(peer));assert(!P::receipt(game,body.data()));
            G::write(game,0x4b40,static_cast<void*>(human));
            assert(P::receipt(game,body.data())==receipt);
            G::write(body.data(),0,id);
            G::write(body.data(),10,uint16_t(100));assert(!P::receipt(game,body.data()));
            G::write(body.data(),10,uint16_t(60));
            for(uint16_t invalid:{uint16_t(0),uint16_t(20000),uint16_t(20001),uint16_t(30001),uint16_t(65535)}){
                G::write(impostor,0x328,invalid);
                P::pickup(P::drop.object,nullptr,impostor);assert(!P::drop.consumed);
                G::write(body.data(),0,invalid);assert(!P::receipt(game,body.data()));
            }
            G::write(impostor,0x328,id);P::pickup(P::drop.object,nullptr,impostor);assert(!P::drop.consumed);
            G::write(body.data(),0,uint16_t(19998));assert(!P::receipt(game,body.data()));
            const bool peerCollects=(cases%2)!=0;
            void* collector=peerCollects?static_cast<void*>(peer):static_cast<void*>(human);
            G::write(body.data(),0,G::read<uint16_t>(collector,0x328));
            assert(P::receipt(game,body.data())==receipt);
            P::pickup(P::drop.object,nullptr,collector);assert(P::drop.consumed&&!P::drop.object);
            P::forward(receipt,body.data());P::forward(receipt,body.data());
            assert(gearReceipts==before+1&&lastGearReceipt==body);
            assert(!P::receipt(game,body.data()));
            ++cases;
        }
        // The room roster is sparse and contains protocol IDs, not seat numbers.
        assert(!P::freeCell(game,{6,7}));
        assert(!G::freeCell(game,6,7));
        assert(!P::freeCell(game,{6,8}));
        assert(!G::freeCell(game,6,8));
        assert(P::freeCell(game,{5,7}));
        assert(G::freeCell(game,5,7));
    }
    assert(!P::place(game,34001,1,1,1,1)); // This round already issued its one item.
    G::write(game,0x14,uint32_t(2000));assert(P::scope(game));
    assert(P::place(game,34001,1,1,1,1));
    void* stale=P::drop.object;
    G::write(game,0x14,uint32_t(2001));P::pickup(stale,nullptr,human);
    assert(!P::drop.object&&!P::drop.id&&!P::drop.consumed);
    removeGroundStub(nullptr,nullptr,stale);
    G::write(game,0x264c,static_cast<void**>(nullptr));G::write(game,0x2650,static_cast<void**>(nullptr));
    G::write(game,0x14,uint32_t(2002));assert(P::scope(game));assert(!P::drop.object);
    std::printf("PASS: %u city equipment pickups with sparse human IDs and owner/peer receipts\n",cases);
}
int main(){
    assert(reinterpret_cast<uintptr_t>(fixture)<=0x4020ea && reinterpret_cast<uintptr_t>(fixture)+sizeof(fixture)>0x886494);
    DWORD protection=0;assert(VirtualProtect(fixture,sizeof(fixture),PAGE_EXECUTE_READWRITE,&protection));
    bind(0x5a287f,reinterpret_cast<void*>(&lookup));bind(0x5aa8e8,reinterpret_cast<void*>(&health));
    bind(0x5d2835,reinterpret_cast<void*>(&drawHealth));
    bind(0x5aa910,reinterpret_cast<void*>(&setHealth));bind(0x5cb087,reinterpret_cast<void*>(&factory));
    bind(0x5cb79a,reinterpret_cast<void*>(&create));bind(0x5cce0a,reinterpret_cast<void*>(&setCell));
    bind(0x5d9a79,reinterpret_cast<void*>(&add));bind(0x5d9bbf,reinterpret_cast<void*>(&fly));
    bind(0x5d8c3c,reinterpret_cast<void*>(&pass));bind(0x5d3bd3,reinterpret_cast<void*>(&noBombs));
    bind(0x5d9b59,reinterpret_cast<void*>(&noBombs));
    bind(0x5d865c,reinterpret_cast<void*>(&netTiles));bind(0x5e59e5,reinterpret_cast<void*>(&noBombs));
    bind(0x5f6d75,reinterpret_cast<void*>(&aim));
    bind(0x5cda61,reinterpret_cast<void*>(&destroy));
    bind(0x5cdbd1,reinterpret_cast<void*>(&destroy));bind(0x5d9a97,reinterpret_cast<void*>(&removeGroundStub));
    bind(0x886494,reinterpret_cast<void*>(&gearSend));originalTable[0]=0x5cdbd1;
    originalTable[3]=reinterpret_cast<uintptr_t>(&drawNativeItem);
    bind(0x4047e1,reinterpret_cast<void*>(&loadIcon));bind(0x407ae5,reinterpret_cast<void*>(&lookupIconFrame));
    G::write(reinterpret_cast<void*>(0x7a22e0),0,uintptr_t(0x5c467f));
    G::write(iconFrame,8,56);G::write(iconFrame,12,53);G::write(iconFrame,0x14,DWORD(1));
    rendererTable[70]=reinterpret_cast<uintptr_t>(&drawIconQuad);
    G::write(reinterpret_cast<void*>(0x7fa3c0),0,&renderer);

    G::write(reinterpret_cast<void*>(0x806a78),0x7d4,static_cast<void*>(game));
    G::write(game,8,1);G::write(game,0x14,uint32_t(77));G::write(game,0x18,uint32_t(218));
    G::write(game,0x2220+0x14,15);G::write(game,0x2220+0x18,13);
    G::write(game,0x1310+0x3b78,15);G::write(game,0x1310+0x3b7c,13);
    G::write(actor,0x394,uint8_t(202));G::write(actor,0x400,static_cast<void*>(stats));
    G::write(actor,0x338,300.0f);G::write(actor,0x33c,260.0f);G::write(stats,0,short(10));
    G::write(game,0x4b34,static_cast<void*>(actor));G::write(game,0x4b40,static_cast<void*>(actor));
    QqtJiePrinceNative::installed=true;now(2000);assert(G::scope(game));deliver(G::Ready,2000);
    {
        namespace J = QqtJiePrinceNative;
        bind(0x4020ea,reinterpret_cast<void*>(&drawRawFrame));
        G::write(game,0x18,uint32_t(217));
        unsigned char receiver[8]{};
        G::write(receiver,4,static_cast<void*>(game));
        auto smoke = message(J::Smoke,1000,{{1,3,5}});
        assert(J::skill(receiver,0x1169,smoke.data()));
        J::draw(game);
        assert(nativeFrames.size()==100);
        for(unsigned i=0;i<100;++i) {
            const std::array<int,6> expected{0,0,196+40*int(i%10),100+40*int(i/10),0,255};
            assert(nativeFrames[i]==expected);
        }
        nativeFrames.clear();
        now(4500);J::draw(game);
        assert(nativeFrames.size()==100 && nativeFrames.front()[1]==3 && nativeFrames.front()[5]==127);
        nativeFrames.clear();
        now(7000);J::draw(game);
        auto outside = message(J::Smoke,6000,{{1,4,5}});
        assert(J::skill(receiver,0x1169,outside.data()));
        J::draw(game);
        assert(nativeFrames.empty());
        auto dartWarning=message(J::SkillWarnings::Warn+J::Dart-J::Glue,10000);
        assert(J::skill(receiver,0x1169,dartWarning.data()));
        deliver(J::PlacementBase,7000,{{43,1,2}});
        assert(J::round.warnings.view(7000,0)=="1,3" && J::presentation(game).notices.empty());
        const auto before=objects.size();
        bind(0x5d865c,reinterpret_cast<void*>(&fixtureTile));
        deliver(J::PlacedBase,7000,{{43,1,2}});
        deliver(J::PlacedBase,7000,{{43,1,2}});
        assert(objects.size()==before+1 && J::presentation(game).notices=="18962,30001,1,0");
        assert(G::read<short>(objects.back(),0x10)==1 && G::read<short>(objects.back(),0x12)==2);
        assert(!G::finishFlight(objects.back()));
        G::remove(objects.back());flights=0;
        bind(0x5d865c,reinterpret_cast<void*>(&netTiles));
        iconPaths.clear();
        G::write(game,0x18,uint32_t(218));now(2000);
    }
    {
        std::string notices;
        deliver(G::PlacementBase,2100,{{43,1,2}});
        G::round.glueNotice.append(notices,2100);
        assert(notices.empty());
        now(2200);
        bind(0x5d865c,reinterpret_cast<void*>(&fixtureTile));
        deliver(G::CastBase+G::Glue,2100,{{43,1,2}});
        G::round.glueNotice.append(notices,2200);
        assert(notices=="19280,30001,1,0");
        assert(G::read<short>(objects.back(),0x10)==1 && G::read<short>(objects.back(),0x12)==2);
        assert(!G::finishFlight(objects.back()));
        G::remove(objects.back());flights=0;now(2000);
        bind(0x5d865c,reinterpret_cast<void*>(&netTiles));
    }
    assert(!G::freeCell(game,6,7));assert(G::freeCell(game,0,0));
    G::round.plans[0].offer.selectedCount=1;G::round.plans[0].offer.selected[0]={43,0,0};
    assert(!G::freeCell(game,0,0));G::round.plans[0]={};assert(G::freeCell(game,0,0));
    {
        bind(0x5ccc77,reinterpret_cast<void*>(&drawItemThroughNativeFrame));
        bind(0x4020ea,reinterpret_cast<void*>(&drawRawFrame));
        unsigned char item[0x34]{};
        G::write(item,0x1c,game+0x2220);
        G::write(item,0x18,uint8_t(1));
        G::write(item,0x10,short(1));
        G::write(item,0x12,short(2));
        for(const auto kind:{1u,2u,5u,41u,43u,82u,88u}) {
            G::write(item,0xc,kind);
            G::nativeDraw(item,nullptr);
        }
        assert(iconCenters.empty() && nativeFrames.size()==7);
        for(const auto& frame:nativeFrames) {
            const std::array<int,6> original{0,0,63,74,2,255};
            assert(frame==original);
        }
        G::write(item,0xc,uint32_t(43));
        G::write(item,0,G::table.data());
        G::nativeDraw(item,nullptr);
        G::write(item,0xc,uint32_t(41));
        G::write(item,0,G::netTable.data());
        G::nativeDraw(item,nullptr);
        assert(iconCenters.size()==2 && nativeFrames.size()==7);
        assert(iconCenters.back()==std::make_pair(108,80));
        bind(0x5ccc77,reinterpret_cast<void*>(&drawVisibleItem));
        assert(G::place(game,{G::Blood,1,2},2000));
        void* blood=objects.back();
        assert(G::place(game,{G::Question,1,3},2000));
        void* question=objects.back();
        iconFrames.clear();
        skillItemOccluded=true;
        drawSceneItem(blood);drawSceneItem(question);G::draw(game);
        assert(iconFrames.empty());
        skillItemOccluded=false;
        G::write(blood,0x18,uint8_t(0));
        void* look=G::read<void*>(blood,8);
        G::write(look,0x14,92);G::write(look,0x18,53);
        drawSceneItem(blood);
        assert(iconCenters.back()==std::make_pair(100,73));
        G::write(blood,0x18,uint8_t(1));
        drawSceneItem(blood);
        assert(iconCenters.back()==std::make_pair(108,80));
        for(int frame=0;frame<=6;++frame) {
            now(2000+frame*300);
            drawSceneItem(question);
        }
        G::draw(game);
        assert((iconPaths==std::vector<std::string>{"object\\misc\\golden_prince_blood.img","object\\item\\item5_stand.img"}));
        assert((iconFrames==std::vector<int>{0,0,0,1,2,3,4,5,0}));
        G::remove(blood);G::remove(question);
        flights=0;
        iconPaths.clear();
        iconCenters.clear();
        now(2000);
    }
    {
        using namespace QqtJiePrinceNative;
        ArenaRoutes corridor;
        for (int c = 17; c < 20; ++c) {
            corridor.edges[c] |= 1;
            corridor.edges[c + 1] |= 4;
        }
        corridor.players.set(18);
        assert(corridor.placementEscape(17, 2, 60, 60, 1) < 0);
        assert(corridor.placementEscape(17, 2, 60, 60, 2) == 0);
        corridor.occupied.set(17);
        corridor.bombs.push_back({17, BubbleFuseMS, corridor.blast(17, 2)});
        const auto armed = corridor.blastTimes();
        assert(corridor.route(17, corridor.players, corridor.danger(armed) | corridor.occupied) < 0);
        assert(corridor.escape(17, armed, corridor.occupied, 60, 60, 2) == 0);
        corridor.bombs.clear();
        corridor.occupied.reset();
        corridor.playerPower[18] = 1;
        assert(corridor.placementEscape(17, 2, 60, 60, 2) < 0);
        assert(corridor.route(17, corridor.players) == 0);
        corridor.flames.set(18);
        assert(corridor.route(17, corridor.players, corridor.flames) < 0);
        assert(corridor.route(17, corridor.players) == 0);
        corridor.bombs.push_back({17, 250, corridor.blast(17, 1)});
        corridor.bombs.push_back({18, 2000, corridor.blast(18, 2)});
        assert(corridor.blastTimes()[20] == 250);
        corridor.bombs[1].plantedAt = 300;
        assert(corridor.blastTimes()[20] == 2000);

        ArenaRoutes walls;
        walls.openedEdges = corridor.edges;
        walls.players.set(20);
        walls.plantable.set(17);
        walls.plantable.set(19);
        assert(walls.route(17, walls.breachGoals({})) == IdleDirection);
        walls.edges[17] = 1;
        walls.edges[18] = 5;
        walls.edges[19] = 4;
        walls.plantable.set(18);
        assert(walls.route(17, walls.breachGoals({})) == 0);
        walls.edges = walls.openedEdges;
        assert(walls.breachGoals({}).none() && walls.route(17, walls.players) == 0);

        corridor.edges[17] |= 8;
        corridor.edges[33] = 2;
        corridor.players.set(33);
        assert(corridor.route(17, corridor.players, corridor.flames) == 3);
    }
    {
        using namespace QqtJiePrinceNative;
        ArenaRoutes arena;
        const int start = 35, mouth = 36, pocket = 37, side = 51, exit = 52;
        arena.edges[start] = 1 | 8;
        arena.edges[mouth] = 1 | 4;
        arena.edges[pocket] = 4;
        arena.edges[side] = 1 | 2 | 8;
        arena.edges[exit] = 4;
        arena.edges[side + AiStride] = 2 | 1;
        arena.edges[side + AiStride + 1] = 4;
        arena.plantable.set(mouth).set(pocket).set(side).set(exit);
        arena.players.set(mouth);
        arena.playerPower[mouth] = 1;
        const auto guarded = arena.guardedEntries(start);
        assert(guarded[mouth] && guarded[pocket] && !guarded[side]);
        auto fuses = arena.blastTimes();
        int selected = -1;
        assert(arena.attackPosition(start, fuses, guarded, 140, 100, 4, 1, 0, selected) == 3);
        assert(selected == side);
        assert(arena.attackPosition(side, fuses, guarded, 140, 140, 4, 1, 0, selected) == IdleDirection);
        assert(arena.attackPosition(start, fuses, guarded, 140, 100, 4, 1, 0, selected) == 3);
        CellMask sealedSide = guarded;
        sealedSide.set(side);
        assert(arena.attackPosition(start, fuses, sealedSide, 140, 100, 4, 1, 0, selected) < 0);
        assert(selected < 0);
        CellMask goal;
        goal.set(side);
        fuses[side] = 900;
        assert(arena.escape(start, fuses, guarded, 140, 100, 4, 0, -1, 0, nullptr, &goal) == 3);
        fuses[side] = 450;
        assert(arena.escape(start, fuses, guarded, 140, 100, 4, 0, -1, 0, nullptr, &goal) < 0);
        arena.bodyEdge = 4;
        fuses[side] = 510;
        assert(arena.escape(start, fuses, guarded, 140, 100, 4, 0, -1, 0, nullptr, &goal) < 0);
    }
    {
        using namespace QqtJiePrinceNative;
        ArenaRoutes desert;
        desert.desert = true;
        const int start = 9 * AiStride + 7, stance = start - 1, box = start - 2, dest = start - 3;
        desert.ground[start] = desert.ground[stance] = desert.ground[dest] =
            desert.ground[box + AiStride] = ArenaRoutes::Floor;
        desert.ground[box] = ArenaRoutes::Movable;
        desert.edges[start] = 1 << 2;
        desert.edges[stance] = 1;
        CellMask blast;
        blast.set(start).set(stance);
        desert.occupied.set(start);
        desert.bombs.push_back({start, 3000, blast, 9});
        const auto push = desert.pushEscape(start, 300, 380, 6);
        assert(push.stance == stance && push.direction == 2 && push.walk == 2);
        desert.bombs[0].fuse = 500;
        assert(desert.pushEscape(start, 300, 380, 6).stance < 0);
        desert.bombs[0].fuse = 3000;
        desert.items.set(dest);
        assert(desert.pushEscape(start, 300, 380, 6).stance < 0);
    }
    std::array<unsigned char,33> explosion{};
    G::round.breachPlanted=3000;G::round.breachSerial=2850;now(6000);
    explosion[6]=1;G::write(explosion.data(),7,G::Boss);G::write(explosion.data(),9,uint32_t(2850));
    assert(G::protectedOwnExplosion(game,0xfa4,explosion.data()));
    explosion[6]=2;G::write(explosion.data(),20,G::Boss);
    assert(G::protectedOwnExplosion(game,0xfa4,explosion.data()));
    G::write(explosion.data(),20,uint16_t(1));
    assert(!G::protectedOwnExplosion(game,0xfa4,explosion.data()));
    explosion[6]=1;G::write(explosion.data(),7,uint16_t(1));
    assert(!G::protectedOwnExplosion(game,0xfa4,explosion.data()));
    G::write(explosion.data(),7,G::Boss);G::write(explosion.data(),9,uint32_t(3990));
    G::write(stats,0,short(9));assert(!G::protectedOwnExplosion(game,0xfa4,explosion.data()));
    G::write(stats,0,short(10));assert(!G::protectedOwnExplosion(game,0xfa4,explosion.data()));
    bind(0x5e59e5,reinterpret_cast<void*>(&fixtureFlames));
    G::write(occupiedCell,4,occupiedObjects);G::write(occupiedCell,8,occupiedObjects+1);
    G::round.breachFlamesUntil=7000;G::round.breachFlames={game};
    assert(G::onlyBreachFlames(game,actor));
    occupiedObjects[0]=stats;assert(!G::onlyBreachFlames(game,actor));
    occupiedObjects[0]=game;now(7000);assert(!G::onlyBreachFlames(game,actor));
    bind(0x5e59e5,reinterpret_cast<void*>(&noBombs));
    // Owner-confirmed state applies without requiring a native harm packet.
    deliver(G::State,8000,{{9,0,0}});assert(G::hp(game)==9);
    deliver(G::State,7000,{{8,0,0}});assert(G::hp(game)==9);
    // The three-HP cast finishes all ten four-way waves after entering two HP.
    constexpr auto warning=G::SkillWarnings::Inner+G::Nets;
    now(8000);
    deliver(G::SkillWarnings::Warn+warning,12000); // Server clock one second ahead.
    assert(G::round.warnings.view(8000,G::SkillWarnings::Inner)=="11,3");
    assert(G::round.warnings.view(9000,G::SkillWarnings::Inner)=="11,2");
    assert(G::round.warnings.view(10000,G::SkillWarnings::Inner)=="11,1");
    deliver(G::SkillWarnings::Cancel+warning,12000);
    assert(G::round.warnings.view(9000,G::SkillWarnings::Inner).empty());
    deliver(G::SkillWarnings::Warn+warning,11000);
    now(10999);G::tick(game);assert(flights==0);
    assert(G::round.warnings.view(10999,G::SkillWarnings::Inner)=="11,1");
    deliver(G::CastBase+G::Nets,11000);
    assert(G::round.warnings.view(10999,G::SkillWarnings::Inner).empty());
    scarce=true;now(11000);G::tick(game);assert(flights==0 && G::round.netRound==0 && G::round.netAt==11000);
    G::Plan question;
    question.count=1;
    question.candidates[0]={G::Question,0,1};
    assert(G::chooseItems(game,question,G::Question)==3);
    assert(question.offer.selected[0].col==1 && question.offer.selected[1].col==0 && question.offer.selected[2].col==2);
    openColumns=5;
    for(unsigned i=0;i<2;++i){
        G::write(stackCells[i],4,stackObjects+i);G::write(stackCells[i],8,stackObjects+i+1);
        G::write(stackItems[i],0xc,uint32_t(i==0?43:41));
        G::write(stackItems[i],0x18,uint8_t(1));
    }
    bind(0x5d9b59,reinterpret_cast<void*>(&fixtureStack));
    const auto trackedBefore=G::round.ground.size();
    G::round.ground.push_back({stackObjects[0],G::Blood,0,0,0,0,1});
    G::round.ground.push_back({stackObjects[1],41,0,0,0,0,2});
    G::Placement stackedNet;
    assert(G::chooseNets(game,stackedNet));
    assert(stackedNet.selected[4].col==1);
    assert(std::none_of(stackedNet.selected.begin()+1,stackedNet.selected.end(),[](G::SceneItem item){return item.col==2;}));
    G::Plan darkSlow;
    darkSlow.count=1;darkSlow.candidates[0]={42,0,1};
    G::write(game,0x18,uint32_t(217));
    assert(G::chooseItems(game,darkSlow,42)==5);
    assert(darkSlow.offer.selected[0].col==0 && darkSlow.offer.selected[3].col==1);
    G::write(game,0x18,uint32_t(218));
    G::round.ground.resize(trackedBefore);
    bind(0x5d9b59,reinterpret_cast<void*>(&noBombs));
    scarce=false;
    for(unsigned i=0;i<10;++i){
        const auto tick=11250+i*250;now(tick);G::tick(game);
        auto& offer=G::round.netOffer;
        assert(offer.selectedCount==5 && flights==int(i*4));
        auto items=std::vector<G::SceneItem>(offer.selected.begin(),offer.selected.end());
        for(unsigned n=1;n<items.size();++n)assert(G::reservedCell(game,items[n].row,items[n].col));
        deliver(uint16_t(G::NetWaveBase+i),tick,items);
        deliver(uint16_t(G::NetWaveBase+i),tick,items);
        assert(flights==int((i+1)*4));
        if(!i)deliver(G::State,11251,{{2,0,0}});
    }
    assert(G::round.netRound==10 && G::round.netAt==0);
    deliver(G::CastBase+G::Nets,11000);now(20000);G::tick(game);assert(flights==40);
    // A duplicate blood consume cannot heal; only a heal response sets HP.
    deliver(G::Heal,21000,{{19000,2,3},{3,0,0}});assert(G::hp(game)==3);
    deliver(G::State,22000,{{2,0,0}});deliver(G::Heal,21000,{{19000,2,3},{3,0,0}});assert(G::hp(game)==2);
    deliver(G::CastBase+G::Invisible,23000);assert(G::round.invisibleUntil==28000);
    G::write(actor,0x348,static_cast<void*>(stats));now(23001);
    assert(G::hideGuard(stats) && !G::hideGuard(actor));
    unsigned char bar[8]{},otherBar[8]{};
    G::write(bar,4,static_cast<void*>(actor));G::write(otherBar,4,static_cast<void*>(game));
    G::drawHealthBar(bar,nullptr);G::drawHealthBar(otherBar,nullptr);
    assert(barsDrawn==1);
    deliver(G::State,24000,{{1,0,0}});assert(G::round.invisibleUntil==28000);
    G::write(actor,0x338,20.0f);G::write(actor,0x33c,20.0f);
    deliver(G::CastBase+G::Darts,26000);now(25999);G::tick(game);assert(flights==40);
    now(26000);G::tick(game);assert(flights==44 && G::round.cycleUntil==31000 && dartSpeed==500);
    now(28000);assert(!G::hideGuard(stats));
    G::drawHealthBar(bar,nullptr);assert(barsDrawn==2);
    // A first blood offer survives a phase change. The expiry record is
    // metadata, and the bags use its deadline even if the cast arrives late.
    const std::vector<G::SceneItem> bags{{G::Blood,0,1},{G::Blood,0,2},{G::Blood,0,3},
        {G::Blood,0,4},{G::Blood,0,5}};
    deliver(G::FirstBlood,28000,bags);
    assert(G::round.plans[G::Bags].first && G::round.plans[G::Bags].count==5);
    deliver(G::State,29000,{{1,0,0}});
    assert(G::round.plans[G::Bags].offer.tick==28000);
    const auto liveBags=[] {
        return std::count_if(G::round.ground.begin(),G::round.ground.end(),[](const G::Ground& item){
            return item.object && item.kind==G::Blood;
        });
    };
    now(34000);
    auto confirmed=bags;
    confirmed.push_back({46000,0,0});
    deliver(G::CastBase+G::Bags,28000,confirmed);
    assert(liveBags()==5 && !G::round.plans[G::Bags].count);
    confirmed.back().id=48000;
    deliver(G::CastBase+G::Bags,28000,confirmed);
    now(45999);G::tick(game);assert(liveBags()==5);
    now(46000);G::tick(game);assert(!liveBags());
    deliver(G::CastBase+G::Bags,31000,{{G::Blood,0,1},{46000,0,0}});
    assert(!liveBags());
    // Death removes the boss's traps/bags/questions without removing rewards
    // or sending destruction reports for bags that can no longer be consumed.
    assert(G::place(game,{G::Blood,1,1},26000));
    G::write(objects.back(),0x18,uint8_t(2)); // Still airborne at death.
    assert(G::place(game,{G::Question,1,2},26000));
    assert(G::place(game,{43,1,3},26000));
    deliver(G::Victory,30000,{{28086,2,0},{28085,2,1}});
    assert(G::round.lootCount==0);
    deliver(G::Victory,30000,{{88,2,1},{82,2,2},{28086,2,3}});
    deliver(G::CastBase+G::Nets,30000);
    auto death=message(0,30001);G::write(death.data(),6,int16_t(300));G::write(death.data(),8,int16_t(260));
    G::prepareDeath(game,death.data());
    assert(G::round.dead && !G::round.netAt && !G::round.invisibleUntil && !G::round.cycleUntil);
    assert(std::none_of(G::round.ground.begin(),G::round.ground.end(),[](const G::Ground& item){return item.object;}));
    assert(G::round.lootCount==3 && !G::round.victoryPlaced);
    assert(G::round.loot[0].id==88 && G::round.loot[1].id==82 && G::round.loot[2].id==28086);
    assert(objects.size()==4); // Untracked native darts still belong to the scene.
    assert(G::keepRewardDuringClear(game,82) && G::keepRewardDuringClear(game,88));
    assert(!G::keepRewardDuringClear(game,43) && !G::keepRewardDuringClear(game,G::Blood));
    G::write(game,0x18,uint32_t(217));assert(!G::keepRewardDuringClear(game,82));
    G::write(game,0x18,uint32_t(218));
    // Changing the round discards all prior casts/HP/loot state.
    G::write(game,0x14,uint32_t(78));assert(G::scope(game));assert(!G::round.ready && !G::round.invisibleUntil);
    // Both city gear pools use generic backing objects, private vtables and
    // exact native pickup receipts; boss collisions and observers cannot mint one.
    namespace P=QqtPrinceEquipmentNative;
    for(int center: {20,300,580}) {
        const auto quad=P::iconQuad(center,center);
        const float left=quad[0]+400,right=quad[10]+400,top=300-quad[6],bottom=300-quad[1];
        assert(left>=center-18.01f && right<=center+18.01f);
        assert(top>=center-18.01f && bottom<=center+18.01f);
        assert(std::fabs((right-left)/(bottom-top)-56.0f/53.0f)<0.001f);
        assert(quad[3]==0 && quad[4]==53 && quad[8]==0 && quad[9]==0 && quad[13]==56 && quad[14]==0);
    }
    G::write(game,0x4b34,static_cast<void*>(actor));G::write(game,0x4b40,static_cast<void*>(actor));
    G::write(actor,0x328,uint16_t(1));
    void* gearPlayers[]={actor};G::write(game,0x264c,gearPlayers);G::write(game,0x2650,gearPlayers+1);
    unsigned char receiver[8]{};G::write(receiver,4,static_cast<void*>(game));
    const auto innerBefore=objects.size();
    assert(G::place(game,{32990,1,1},0));
    assert(P::pendingID==32990 && !P::stage(game,34000,-1,-1));
    P::resolvePlacement(game);assert(objects.size()==innerBefore);
    auto innerApproved=message(P::Placed,100000,{{32990,1,1}});G::write(innerApproved.data(),6,uint16_t(78));
    assert(P::skill(receiver,0x1169,innerApproved.data()));
    assert(objects.size()==innerBefore+1 && !P::place(game,34000,2,2,-1,-1));
    assert(G::read<uintptr_t*>(P::drop.object,0)!=originalTable);
    drawSceneItem(P::drop.object);
    assert(iconCenters.size()==1 && iconCenters[0]==std::make_pair(68,80));
    assert(iconPaths==std::vector<std::string>({"res\\uiRes\\icon\\cap\\cap1500.img"}));
    void* flying=P::drop.object;
    void* look=G::read<void*>(flying,8);
    G::write(flying,0x18,uint8_t(3));G::write(look,0x14,42);G::write(look,0x18,63);
    drawSceneItem(flying);assert(iconCenters.back()==std::make_pair(50,83));
    G::write(flying,0x18,uint8_t(1));
    std::array<unsigned char,14> receipt{};G::write(receipt.data(),0,uint16_t(1));G::write(receipt.data(),2,uint32_t(32000));
    G::write(receipt.data(),6,uint32_t(32990));G::write(receipt.data(),10,uint16_t(60));G::write(receipt.data(),12,uint16_t(60));
    auto* observed=P::receipt(game,receipt.data());assert(observed==&P::drop);
    P::forward(observed,receipt.data());assert(!gearReceipts);
    G::write(actor,0x328,uint16_t(30001));P::pickup(observed->object,nullptr,actor);assert(!observed->consumed);
    G::write(actor,0x328,uint16_t(1));G::write(game,0x4b40,static_cast<void*>(stats));assert(!P::receipt(game,receipt.data()));
    G::write(game,0x4b40,static_cast<void*>(actor));
    G::write(game,0x18,uint32_t(216));drawSceneItem(P::drop.object);assert(iconCenters.size()==2);
    G::write(game,0x18,uint32_t(218));
    P::pickup(observed->object,nullptr,actor);assert(observed->consumed && !observed->object);
    P::forward(observed,receipt.data());P::forward(observed,receipt.data());assert(gearReceipts==1 && lastGearReceipt==receipt);
    for(uint32_t id: {32991u,32993u,32995u,32997u,32999u,34001u})assert(P::allowed(217,id) && !P::allowed(218,id));
    assert(!P::allowed(216,32990));
    // Owner selection excludes coins, walls, bombs and NPCs. Neither an
    // offered item nor a candidate notice creates a local-only drop.
    G::write(game,0x18,uint32_t(217));G::write(game,0x14,uint32_t(80));assert(P::scope(game));
    G::write(occupiedCell,4,occupiedObjects);G::write(occupiedCell,8,occupiedObjects+1);
    bind(0x5d865c,reinterpret_cast<void*>(&fixtureTile));bind(0x5d9b59,reinterpret_cast<void*>(&fixtureCoin));bind(0x5d3bd3,reinterpret_cast<void*>(&fixtureBomb));
    G::write(actor,0x338,180.0f);G::write(actor,0x33c,60.0f);
    const auto before=objects.size();
    // Match the retail send guard, then discard the saved register before
    // jumping to the fixture's send function.
    constexpr unsigned char sendStub[]={0x51,0x9c,0x89,0xac,0x24,0x04,0,0,0,0x9d,0x8d,0x64,0x24,0x04};
    std::memcpy(reinterpret_cast<void*>(0x886494),sendStub,sizeof(sendStub));
    bind(0x886494+sizeof(sendStub),reinterpret_cast<void*>(&gearSend));
    assert(QqtJiePrinceNative::place(game,{34001,1,1},{}));assert(objects.size()==before);
    auto plan=message(P::Candidates,100000,{{1,1,1},{1,1,2},{1,1,3},{1,1,4},{1,1,5}});G::write(plan.data(),6,uint16_t(80));
    assert(P::skill(receiver,0x1169,plan.data()));
    auto report=message(P::Placement,100000,{{34001,1,5}});G::write(report.data(),6,uint16_t(80));
    assert(std::equal(lastGearPlacement.begin(),lastGearPlacement.end(),report.begin()));
    assert(objects.size()==before);
    auto approved=message(P::Placed,100000,{{34001,1,5}});G::write(approved.data(),6,uint16_t(80));
    assert(P::skill(receiver,0x1169,approved.data()));assert(objects.size()==before+1);
    assert(P::drop.col==5 && P::drop.id==34001);
    assert(P::skill(receiver,0x1169,approved.data()));assert(objects.size()==before+1);
    drawSceneItem(P::drop.object);assert(iconPaths.back()=="res\\uiRes\\icon\\bg\\bg1501.img");
    for(void* p:objects)HeapFree(GetProcessHeap(),0,p);
    {
        // Crowded authenticated cells must retain their server pickup identity.
        namespace A=qqt_activity_pickups;
        G::write(game,0x18,uint32_t(218));G::write(game,0x14,uint32_t(83));assert(G::scope(game));
        bind(0x5d865c,reinterpret_cast<void*>(&fixtureTile));bind(0x5d9b59,reinterpret_cast<void*>(&fixtureCoin));
        G::write(occupiedCell,4,occupiedObjects);G::write(occupiedCell,8,occupiedObjects+1);
        for(uint32_t id:{32738U,34990U,28028U}) {
            auto* object=create(nullptr,nullptr,id,0);
            G::write(object,0xc,id);add(game+0x2220,nullptr,object);setCell(object,nullptr,1,1);
            A::batches.clear();A::Batch batch;batch.game=83;batch.time=99;batch.started=true;batch.items={{id,1,1}};A::batches.push_back(batch);
            const int beforeFlights=flights;
            assert(!G::finishFlight(object)&&"A reward must keep its server-authorized cell at landing");
            G::routeFlight(game,object,1,1,400,0);
            assert(flights==beforeFlights+1&&G::read<short>(object,0x10)==1&&G::read<short>(object,0x12)==1);
            A::batches.clear();
            assert(G::finishFlight(object)&&"Unregistered objects must retain ordinary relocation");
            G::remove(object);
        }
    }
    {
        // Drive the real pursuit entry with an already-reached trapped target.
        // Contact liveness now belongs to the common scene tick. An idle
        // specialized AI must not issue a second native contact request.
        namespace J=QqtJiePrinceNative;
        unsigned char trapped[0x600]{},control[16]{},state[8]{},controller[8]{};
        uintptr_t stateMethods[14]{};stateMethods[13]=reinterpret_cast<uintptr_t>(&trappedStatus);
        G::write(state,0,stateMethods);G::write(control,4,static_cast<void*>(state));
        G::write(trapped,0x36c,static_cast<void*>(control));
        G::write(trapped,0x338,300.0f);G::write(trapped,0x33c,260.0f);
        void* players[]={trapped};
        G::write(game,0x264c,players);G::write(game,0x2650,players+1);
        G::write(game,0x4b34,static_cast<void*>(trapped));G::write(game,0x4b40,static_cast<void*>(trapped));
        G::write(game,0x18,uint32_t(218));G::write(game,0x14,uint32_t(81));
        G::write(actor,0x328,uint16_t(30001));G::write(actor,0x394,uint8_t(202));
        G::write(actor,0x338,300.0f);G::write(actor,0x33c,260.0f);
        G::write(controller,4,static_cast<void*>(actor));
        bind(0x5b0baf,reinterpret_cast<void*>(&pursuitBossTick));
        bind(0x87e6ca,reinterpret_cast<void*>(&pursuitSpeedLevel));
        bind(0x5c450f,reinterpret_cast<void*>(&pursuitDecodeSpeed));
        bind(0x5b792d,reinterpret_cast<void*>(&cannotPlant));
        bind(0x5d865c,reinterpret_cast<void*>(&noBombs));bind(0x5d3bd3,reinterpret_cast<void*>(&emptyPursuitCell));
        bind(0x5e59e5,reinterpret_cast<void*>(&noBombs));bind(0x60c148,reinterpret_cast<void*>(&nativeTrappedContact));
        J::pursuitInstalled=true;G::round={};now(20000);
        assert(J::choosePursuit(controller,nullptr)==J::IdleDirection);
        assert(trappedContacts==0&&"Specialized pursuit must not duplicate common scene contact");
        G::write(trapped,0x338,340.0f);
        J::choosePursuit(controller,nullptr);
        assert(trappedContacts==0&&"Pursuit leaves contact to the common scene tick");
        G::write(trapped,0x338,300.0f);
        G::write(game,0x18,uint32_t(217));G::write(game,0x14,uint32_t(82));
        G::write(actor,0x394,uint8_t(203));
        assert(J::choosePursuit(controller,nullptr)==J::IdleDirection);
        assert(trappedContacts==0&&"The dark prince must not duplicate common scene contact");
    }
    testEquipmentHumanIdentities();
    std::puts("PASS: gold prince native ordering, round isolation and pursuit without duplicate contact checks");
}
