#pragma once
#include "jie_prince_native.h"
#include "scene_landing.h"
#include "activity_pickups.h"
#include <vector>

// Independent map, model, protocol range and state. Do not merge these with
// the outer prince: its dark model and five-HP encounter are separate work.
namespace QqtGoldenPrinceNative {
using QqtJiePrinceNative::read;
using QqtJiePrinceNative::write;
using QqtJiePrinceNative::Cell;
using QqtJiePrinceNative::SceneItem;
using QqtJiePrinceNative::SkillWarnings;
constexpr uint16_t Boss=30001, Ready=0x4b00, HitBase=0x4b10, Heal=0x4b30,
    Consume=0x4b31, State=0x4b40, Victory=0x4b41, CastBase=0x4b50, PlacementBase=0x4b60,
    FirstBlood=0x4b63, NetWaveBase=0x4b70;
constexpr uint32_t Blood=0x4b80, Question=0x4b81, GuardMS=5000;
constexpr unsigned NetRounds=10, NetSize=4, MaxCandidates=64;
enum Skill { Glue, Negative, Bags, Darts, Invisible, Nets, SkillCount };
struct Ground {
    void* object=nullptr;
    uint32_t kind=0, cast=0, expires=0, requestAt=0;
    uint8_t row=0,col=0;
    bool consumed=false;
    uint8_t wireRow=0,wireCol=0;
};
struct WaitingDrop {
    void* object=nullptr;
    Cell preferred{};
    int speed=400,flags=0;
};
struct Placement {
    uint32_t tick=0,lastSent=0;
    unsigned selectedCount=0;
    std::array<SceneItem,5> selected{};
};
struct Plan {
    Placement offer{};
    unsigned count=0;
    bool first=false;
    std::array<SceneItem,MaxCandidates> candidates{};
};
struct Round {
    void* game=nullptr;
    uint32_t id=0,lastReady=0,hitUntil=0,cycleUntil=0,invisibleUntil=0;
    uint32_t stateTick=0,dartAt=0,netAt=0;
    unsigned netRound=0;
    uint32_t breachPlanted=0,breachSerial=0,breachFlamesUntil=0;
    uint32_t explosionTick=0;
    bool applyingBreach=false;
    std::vector<void*> breachFlames{};
    Placement netOffer{};
    std::array<Plan,3> plans{};
    bool ready=false,dead=false,victoryPlaced=false,hasState=false;
    Cell deathCell{};
    std::array<uint32_t,SkillCount> casts{};
    SkillWarnings warnings{};
    QqtJiePrinceNative::SkillNotice glueNotice{};
    QqtJiePrinceNative::Pursuit pursuit{};
    std::vector<Ground> ground{};
    std::vector<WaitingDrop> waiting{};
    // Eight players can contribute 32 coin/experience drops, plus equipment and one pet card.
    std::array<SceneItem,34> loot{};
    unsigned lootCount=0;
};
inline Round round{};
struct OuterPlacements {
    void* game=nullptr;
    uint32_t id=0;
    std::array<Plan,QqtJiePrinceNative::PlacementCount> plans{};
    std::array<uint32_t,QqtJiePrinceNative::PlacementCount> confirmed{};
    std::vector<void*> flights{};
};
inline OuterPlacements outerPlacements{};
inline std::array<uintptr_t,13> table{}, netTable{};
inline bool before(uint32_t now,uint32_t end) {return end && int32_t(now-end)<0;}
inline void* layer(){return QqtJiePrinceNative::layer();}
inline uint32_t clock(void* game){return QqtJiePrinceNative::clock(game);}
inline void* boss(void* game);
inline bool scope(void* game) {
    if(!QqtJiePrinceNative::installed || !game || read<void*>(layer(),0x7d4)!=game || read<int>(game,8)!=1)return false;
    const auto map=read<unsigned>(game,0x18);
    if(!QqtPrinceEquipmentNative::goldenMap(map))return false;
    const auto id=read<uint32_t>(game,0x14);
    if(round.game!=game || round.id!=id){
        if(map!=218 && !boss(game))return false;
        round={};round.game=game;round.id=id;
    }
    return true;
}
inline bool outerScope(void* game) {
    namespace J=QqtJiePrinceNative;
    if(!J::scope(game))return false;
    if(outerPlacements.game!=game || outerPlacements.id!=J::round.id) {
        outerPlacements={};
        outerPlacements.game=game;
        outerPlacements.id=J::round.id;
    }
    return true;
}
inline void* boss(void* game) {
    void* p=QqtJiePrinceNative::actor(game,Boss);
    return p && read<uint8_t>(p,0x394)==202?p:nullptr;
}
inline bool owner(void* game){return QqtJiePrinceNative::owns(game);}
inline short hp(void* game){return QqtJiePrinceNative::hp(boss(game));}
inline void setHP(void* game,short value) {
    void* p=boss(game);void* stats=p?read<void*>(p,0x400):nullptr;
    if(stats && value>=1 && value<=10)
        reinterpret_cast<void (__thiscall*)(void*,short)>(0x5aa910)(stats,value);
}
inline bool sendItems(uint16_t skill,uint32_t now,const SceneItem* items=nullptr,unsigned count=0) {
    constexpr unsigned char signature[]={0x51,0x9c,0x89,0xac,0x24,0x04,0,0,0,0x9d};
    if(std::memcmp(reinterpret_cast<void*>(0x886494),signature,sizeof(signature)))return false;
    std::array<unsigned char,43> body{};
    write(body.data(),0,Boss);write(body.data(),2,now);
    write(body.data(),6,uint16_t(round.id));write(body.data(),8,uint16_t(round.id>>16));write(body.data(),10,skill);
    body[12]=uint8_t(count);
    for(unsigned i=0;i<count;++i){
        write(body.data(),13+6*i,items[i].id);
        body[17+6*i]=items[i].row;body[18+6*i]=items[i].col;
    }
    reinterpret_cast<QqtJiePrinceNative::Event>(0x886494)(layer(),0x1169,body.data());return true;
}
inline bool send(uint16_t skill,uint32_t now,const Ground* item=nullptr) {
    if(!item)return sendItems(skill,now);
    const SceneItem identity{item->cast,item->wireRow,item->wireCol};
    return sendItems(skill,now,&identity,1);
}
inline void showGuard(void* game) {
    void* p=boss(game);if(!p || !read<void*>(p,0x31c))return;
    const auto now=clock(game);
    uint32_t left=before(now,round.hitUntil)?round.hitUntil-now:0;
    if(before(now,round.cycleUntil))left=std::max(left,round.cycleUntil-now);
    if(left)reinterpret_cast<bool (__thiscall*)(void*,int)>(0x5b5202)(static_cast<unsigned char*>(p)+0x318,int(left));
}
inline Ground* ground(void* object) {
    for(auto& item:round.ground)if(item.object==object)return &item;
    return nullptr;
}
inline void remove(void* object) {
    void* manager=read<void*>(object,0x1c);
    if(manager)reinterpret_cast<void (__thiscall*)(void*,void*)>(0x5d9a97)(manager,object);
}
inline void __fastcall pickup(void* object,void*,void* actor) {
    auto* item=ground(object);void* game=round.game;
    if(!item || !actor || !scope(game) || round.dead || item->consumed)return;
    const auto id=read<uint16_t>(actor,0x328);
    if(item->kind==Blood) {
        if(!owner(game) || (id==Boss && hp(game)>=10))return;
        const auto now=clock(game);
        if(!item->requestAt || uint32_t(now-item->requestAt)>=1000)
            if(send(id==Boss?Heal:Consume,now,item))item->requestAt=now;
        return; // Only the server response changes HP and removes the bag.
    }
    if(id==Boss || id>=30000)return;
    if(item->kind==Question) {
        using Get=int (__thiscall*)(void*);
        using Change=void (__thiscall*)(void*,int);
        constexpr uintptr_t getters[]={0x5a96fb,0x5a97ae,0x5a9861};
        constexpr uintptr_t lower[]={0x5ad861,0x5ad8dd,0x5ad959};
        void* stats=read<void*>(actor,0x400);
        unsigned eligible[3]{},count=0;
        for(unsigned i=0;i<3;++i)if(reinterpret_cast<Get>(getters[i])(stats)>1)eligible[count++]=i;
        if(count){const auto choice=(item->cast^(unsigned(item->row)*31+item->col)^id)%count;
            reinterpret_cast<Change>(lower[eligible[choice]])(actor,1);}
        item->consumed=true;remove(object);
    } else if(item->kind==43) {
        reinterpret_cast<void (__thiscall*)(void*,void*)>(0x5cdbf8)(object,actor);
    }
}
inline void* __fastcall destroyGround(void* object,void*,unsigned flags) {
    const bool net=read<uintptr_t*>(object,0)==netTable.data();
    if(auto* item=ground(object)) {
        if(item->kind==Blood && !item->consumed && scope(round.game) && !round.dead && owner(round.game))
            send(Consume,clock(round.game),item);
        *item={};
    }
    return reinterpret_cast<void* (__thiscall*)(void*,unsigned)>(net?0x5cda61:0x5cdbd1)(object,flags);
}
inline void imageAt(void*& image,const char* path,int x,int y,int frame=0) {
    using Load=void* (__cdecl*)(const char*,int,int);
    using Draw=void (__thiscall*)(void*,int,int,int,int,int,int);
    if(!image)image=reinterpret_cast<Load>(0x4047e1)(path,-1,-1);
    // The renderer still needs this texture when it flushes the frame.
    if(image)reinterpret_cast<Draw>(0x4020ea)(image,0,frame,x,y,0,255);
}
inline bool waiting(void* object);
inline void __fastcall nativeDraw(void* object,void*);
inline bool fitImage(void* image,int group,int frame,int x,int y,int opacity) {
    if(!image)return false;
    namespace P=QqtPrinceEquipmentNative;
    const void* data=reinterpret_cast<P::FrameLookup>(0x407ae5)(image,group,frame);
    if(!data)return false;
    const int width=read<int>(data,8),height=read<int>(data,12);
    const auto texture=read<DWORD>(data,0x14);
    void* renderer=read<void*>(reinterpret_cast<void*>(0x7fa3c0),0);
    if(!renderer || !texture || width<=0 || height<=0 || width>512 || height>512)return false;
    auto vertices=P::iconQuad(x,y,float(width),float(height));
    const auto color=(DWORD(uint8_t(opacity))<<24)|0x00ffffff;
    reinterpret_cast<P::DrawQuad>(read<uintptr_t*>(renderer,0)[70])(renderer,vertices.data(),texture,color,0);
    return true;
}
inline void drawGround(const Ground& item) {
    if(waiting(item.object))return;
    static void *blood=nullptr,*question=nullptr;
    void* look=read<uint8_t>(item.object,0x18)==1?nullptr:read<void*>(item.object,8);
    const int worldX=look?read<int>(look,0x14):40*item.col+20;
    const int worldY=look?read<int>(look,0x18):40*item.row+20;
    const int x=worldX+8-read<int>(layer(),0x56fec);
    const int y=worldY+20-read<int>(layer(),0x56ff0);
    const bool isBlood=item.kind==Blood;
    auto*& image=isBlood?blood:question;
    const auto path=isBlood?"object\\misc\\golden_prince_blood.img":"object\\item\\item5_stand.img";
    // The original question clip has six frames at the retail item cadence.
    constexpr unsigned questionFrames=6, questionFrameMS=300;
    const int frame=isBlood?0:int(((clock(round.game)-item.cast)/questionFrameMS)%questionFrames);
    if(!image)image=reinterpret_cast<void* (__cdecl*)(const char*,int,int)>(0x4047e1)(path,-1,-1);
    if(!fitImage(image,0,frame,x,y,255))imageAt(image,path,x-16,y-18,frame);
}
inline void __fastcall drawSkillLook(void* look,void*) {
    for(const auto& item:round.ground)
        if(item.object && !item.consumed && (item.kind==Blood || item.kind==Question) && read<void*>(item.object,8)==look) {
            drawGround(item);
            return;
        }
}
inline void routeFlight(void* game,void* object,short row,short col,int speed,int flags);
inline void launch(void* game,void* object,Cell at,int speed,int flags);
inline void tickWaiting(void* game);
inline bool place(void* game,SceneItem scene,uint32_t cast,Cell origin={},uint32_t expires=0) {
    const auto* dimensions=static_cast<const unsigned char*>(game)+0x2220;
    if(scene.row>=read<int>(dimensions,0x18) || scene.col>=read<int>(dimensions,0x14))return false;
    if(QqtPrinceEquipmentNative::allowed(218,scene.id))
        return QqtJiePrinceNative::place(game,scene,origin);
    const bool net=scene.id==41;
    const bool custom=net || scene.id==Blood || scene.id==Question || scene.id==43;
    auto* manager=static_cast<unsigned char*>(game)+0x2220;
    if(origin.row<0 || origin.col<0)origin={scene.row,scene.col};
    void* object=QqtJiePrinceNative::createItem(custom?(net?41:43):scene.id);
    if(!object)return false;
    if(custom) {
        auto slot=std::find_if(round.ground.begin(),round.ground.end(),[](const Ground& i){return !i.object;});
        if(slot==round.ground.end()){round.ground.emplace_back();slot=round.ground.end()-1;}
        auto& methods=net?netTable:table;
        if(!methods[0]) {
            std::copy_n(read<uintptr_t*>(object,0),methods.size(),methods.begin());
            methods[0]=reinterpret_cast<uintptr_t>(&destroyGround);
            if(!net) {
                methods[3]=reinterpret_cast<uintptr_t>(&nativeDraw);
                methods[8]=reinterpret_cast<uintptr_t>(&pickup);
            }
        }
        write(object,0,methods.data());
        *slot={object,scene.id,cast,expires,0,scene.row,scene.col,false,scene.row,scene.col};
        if(scene.id==Blood || scene.id==Question) {
            // Replace only the look draw, after native item sorting and visibility checks.
            constexpr uintptr_t RetailLookTable=0x7a22e0;
            static std::array<uintptr_t,10> skillLook{};
            void* look=read<void*>(object,8);
            if(look && read<uintptr_t>(look,0)==RetailLookTable) {
                if(!skillLook[0]) {
                    std::copy_n(reinterpret_cast<const uintptr_t*>(RetailLookTable),skillLook.size(),skillLook.begin());
                    skillLook[3]=reinterpret_cast<uintptr_t>(&drawSkillLook);
                }
                write(look,0,skillLook.data());
            }
        }
    }
    reinterpret_cast<void (__thiscall*)(void*,short,short)>(0x5cce0a)(object,origin.row,origin.col);
    reinterpret_cast<void (__thiscall*)(void*,void*)>(0x5d9a79)(manager,object);
    if(custom) {
        // The scene owner already checked the broadcast destination. Use it on
        // every peer, including peers whose board advanced during flight.
        if(QqtSceneLanding::excludeBossDropFromBird)QqtSceneLanding::excludeBossDropFromBird(game,object);
        launch(game,object,{scene.row,scene.col},400,0);
    } else routeFlight(game,object,scene.row,scene.col,400,0);
    return true;
}
inline Cell bossCell(void* game) {
    void* p=boss(game);return p?QqtJiePrinceNative::cellAt(game,read<float>(p,0x338),read<float>(p,0x33c)):Cell{};
}
using CellLookup=void* (__thiscall*)(void*,int,int);
inline void* flamesAt(void* game,int row,int col) {
    return reinterpret_cast<CellLookup>(0x5e59e5)(static_cast<unsigned char*>(game)+0x229c,row,col);
}
inline std::vector<void*> sceneFlames(void* game) {
    std::vector<void*> result;
    auto* manager=static_cast<unsigned char*>(game)+0x2220;
    for(int row=0;row<read<int>(manager,0x18);++row)
        for(int col=0;col<read<int>(manager,0x14);++col)
            if(const void* cell=flamesAt(game,row,col))
                for(auto** it=read<void**>(cell,4);it!=read<void**>(cell,8);++it)
                    result.push_back(*it);
    return result;
}
inline bool protectedOwnExplosion(void* game,int schema,const void* body) {
    if(schema!=0x0fa4 || !body || !scope(game) || !owner(game))return false;
    const unsigned count=read<uint8_t>(body,6);
    if(!count || count>64)return false;
    bool breach=false;
    for(unsigned i=0;i<count;++i) {
        const unsigned offset=7+13*i;
        if(read<uint16_t>(body,offset)!=Boss)return false;
        breach|=read<uint32_t>(body,offset+2)==round.breachSerial;
    }
    // Only the forced breach bubble is protected. A chain containing any
    // player's bubble still hits.
    return breach && round.breachPlanted && before(clock(game),round.breachPlanted+8000);
}
inline std::array<Cell,5> flameFootprint(void* game,void* actor) {
    const float x=read<float>(actor,0x338),y=read<float>(actor,0x33c);
    const float edge=read<float>(reinterpret_cast<void*>(0x7a1b28),0);
    const auto at=[&](float dx,float dy){return QqtJiePrinceNative::cellAt(game,x+dx,y+dy);};
    return {at(0,0),at(-edge,-edge),at(edge,-edge),at(-edge,edge),at(edge,edge)};
}
inline bool clearOfForeignFlames(void* game,void* actor,bool& found) {
    found=false;
    if(!actor)return false;
    const bool active=before(clock(game),round.breachFlamesUntil);
    for(const auto cell:flameFootprint(game,actor))
        if(cell.row>=0)
            if(const void* flames=flamesAt(game,cell.row,cell.col))
                for(auto** it=read<void**>(flames,4);it!=read<void**>(flames,8);++it) {
                    if(!active || std::find(round.breachFlames.begin(),round.breachFlames.end(),*it)==round.breachFlames.end())return false;
                    found=true;
                }
    return true;
}
inline void __fastcall explode(void* receiver,void*,int schema,void* body) {
    auto original=reinterpret_cast<QqtJiePrinceNative::Event>(0x606f28);
    void* game=receiver?read<void*>(receiver,4):nullptr;
    const auto previous=round.explosionTick;
    const bool inner=schema==0x0fa4 && body && scope(game);
    if(inner)round.explosionTick=read<uint32_t>(body,2);
    if(!protectedOwnExplosion(game,schema,body)){
        original(receiver,schema,body);
        if(inner)round.explosionTick=previous;
        return;
    }
    for(unsigned i=0;i<read<uint8_t>(body,6);++i)
        if(read<uint32_t>(body,9+13*i)==round.breachSerial)round.breachPlanted=0;
    const auto old=sceneFlames(game);
    const bool existing=before(clock(game),round.breachFlamesUntil);
    // Some damage is dispatched synchronously by the retail explosion
    // handler before the new flames can be identified in the scene grid.
    bool known=false;
    round.applyingBreach=clearOfForeignFlames(game,boss(game),known);
    original(receiver,schema,body);
    round.applyingBreach=false;
    auto flames=sceneFlames(game);
    flames.erase(std::remove_if(flames.begin(),flames.end(),[&](void* item) {
        return std::find(old.begin(),old.end(),item)!=old.end() &&
            (!existing || std::find(round.breachFlames.begin(),round.breachFlames.end(),item)==round.breachFlames.end());
    }),flames.end());
    round.breachFlames=std::move(flames);
    round.breachFlamesUntil=clock(game)+1000;
    round.explosionTick=previous;
}
inline bool trapRecycles(uint32_t seed,uint32_t time,uint32_t kind,unsigned row,unsigned col) {
    uint32_t h=seed^(time*0x9e3779b9u)^(kind<<16)^(row<<8)^col;
    h=(h^(h>>16))*0x7feb352du;
    h=(h^(h>>15))*0x846ca68bu;
    return ((h^(h>>16))&1)!=0;
}
inline void __fastcall nativeRecycle(void* dispatcher,void*,uint32_t kind) {
    void* game=read<void*>(layer(),0x7d4);
    if(QqtSceneLanding::desertBird && QqtSceneLanding::desertBird(game,nullptr))return;
    if((kind==41 || kind==43) && scope(game) && dispatcher==static_cast<unsigned char*>(game)+0x4418)return;
    reinterpret_cast<void (__thiscall*)(void*,uint32_t)>(0x5e2b40)(dispatcher,kind);
}
inline void __fastcall removeExploded(void* manager,void*,void* object) {
    void* game=read<void*>(layer(),0x7d4);
    const bool desert=object && game && manager==static_cast<unsigned char*>(game)+0x2220 &&
        QqtSceneLanding::desertBird && QqtSceneLanding::desertBird(game,object);
    if(!desert && object && scope(game) && !round.dead && manager==static_cast<unsigned char*>(game)+0x2220 &&
       read<uint8_t>(object,0x18)==1) {
        const auto kind=read<uint32_t>(object,0xc);
        const auto* tracked=ground(object);
        if((kind==41 || kind==43) && (!tracked || tracked->kind==kind) &&
           trapRecycles(round.id,round.explosionTick?round.explosionTick:clock(game),kind,
                        read<uint16_t>(object,0x10),read<uint16_t>(object,0x12)))
            reinterpret_cast<void (__thiscall*)(void*,uint32_t)>(0x5e2b40)(static_cast<unsigned char*>(game)+0x4418,kind);
    }
    reinterpret_cast<void (__thiscall*)(void*,void*)>(0x5d9a97)(manager,object);
}
inline bool onlyBreachFlames(void* game,void* actor) {
    bool found=false;
    return before(clock(game),round.breachFlamesUntil) && clearOfForeignFlames(game,actor,found) && found;
}
inline void placeVictory(void* game) {
    if(!round.dead || round.victoryPlaced || !round.lootCount)return;
    round.victoryPlaced=true;
    for(unsigned i=0;i<round.lootCount;++i)place(game,round.loot[i],0,round.deathCell);
}
inline bool keepRewardDuringClear(void* game,uint32_t itemID) {
    return (itemID==82 || itemID==88) && scope(game);
}
inline void prepareDeath(void* game,const void* body) {
    if(!scope(game))return;
    round.deathCell=QqtJiePrinceNative::cellAt(game,read<int16_t>(body,6),read<int16_t>(body,8));
    round.dead=true;round.invisibleUntil=round.dartAt=round.netAt=0;
    round.cycleUntil=round.hitUntil=0;
    round.netOffer={};round.plans={};
    // Dead encounters no longer tick bag expiry or accept trap pickups. Remove
    // only this boss's tracked skill objects before placing the victory loot.
    for(auto& item:round.ground)if(item.object) {
        item.consumed=true;
        remove(item.object);
    }
}
inline void afterDeath(void* game,uint16_t id){if(id==Boss && scope(game)){round.dead=true;placeVictory(game);}}
inline void* invisibleBoss() {
    void* game=read<void*>(layer(),0x7d4);
    return scope(game) && !round.dead && before(clock(game),round.invisibleUntil) ? boss(game) : nullptr;
}
inline bool hideSprite(void* sprite) {
    void* actor=invisibleBoss();
    return actor && read<void*>(actor,0x31c)==sprite;
}
inline bool hideGuard(void* effect) {
    void* actor=invisibleBoss();
    return actor && read<void*>(actor,0x348)==effect;
}
inline void __fastcall drawGuard(void* effect,void*) {
    if(!hideGuard(effect))
        reinterpret_cast<void (__thiscall*)(void*)>(0x4053a8)(effect);
}
inline void __fastcall drawHealthBar(void* bar,void*) {
    // The ten-frame HP widget owns the actor at +4. Its Draw (vtable +0xc)
    // reads the live stats before choosing a frame, so only skip drawing.
    void* actor=invisibleBoss();
    if(!actor || read<void*>(bar,4)!=actor)
        reinterpret_cast<void (__thiscall*)(void*)>(0x5d2835)(bar);
}
inline void __fastcall harm(void* receiver,void* edx,int schema,void* body) {
    void* game=receiver?read<void*>(receiver,4):nullptr;
    if(schema!=0x10f4 || !body || read<uint16_t>(body,0)!=Boss || !scope(game)) {
        QqtJiePrinceNative::harm(receiver,edx,schema,body);return;
    }
    const auto now=clock(game);
    if(round.dead || !round.ready || !owner(game) || before(now,round.hitUntil) ||
       before(now,round.cycleUntil) || round.applyingBreach || onlyBreachFlames(game,boss(game)))return;
    const short old=hp(game);if(old<1 || old>10)return;
    if(old==1){reinterpret_cast<QqtJiePrinceNative::Event>(0x601fec)(receiver,schema,body);return;}
    if(send(uint16_t(HitBase+old-1),read<uint32_t>(body,2))) {
        // Throttle an unconfirmed request locally. Only the authoritative
        // State applies the native shield: a replay can carry an already
        // expired guard, which must not leave a fresh native shield behind.
        round.hitUntil=now+GuardMS;
    }
}
inline void tickPlacements(void* game,uint32_t now);
inline void tickOuterPlacements(void* game);
inline void tick(void* game) {
    if(!scope(game)){tickOuterPlacements(game);return;}
    tickWaiting(game);
    if(round.dead)return;
    const auto now=clock(game);
    if(owner(game) && !round.ready && now>=2000 && hp(game)>0 &&
       (!round.lastReady || uint32_t(now-round.lastReady)>=1000) && send(Ready,now))round.lastReady=now;
    if(!round.ready)return;
    if(round.dartAt && !before(now,round.dartAt)) {
        round.cycleUntil=round.dartAt+GuardMS;round.dartAt=0;showGuard(game);
        QqtJiePrinceNative::throwDarts(game,now,boss(game));
    }
    if(owner(game))tickPlacements(game,now);
    const Cell at=bossCell(game);
    for(auto& item:round.ground) {
        if(!item.object)continue;
        if(item.expires && !before(now,item.expires)){item.consumed=true;remove(item.object);continue;}
        if(item.kind==Blood && owner(game) && at.row==item.row && at.col==item.col && read<uint8_t>(item.object,0x18)==1)
            pickup(item.object,nullptr,boss(game));
    }
}
inline void draw(void* game) {
    if(!scope(game) || round.dead)return;
    if(before(clock(game),round.invisibleUntil))return;
    void* p=boss(game);if(!p)return;
    static void *flame=nullptr,*lightning=nullptr;
    const auto now=clock(game);
    const int cameraX=read<int>(layer(),0x56fec),cameraY=read<int>(layer(),0x56ff0);
    if(round.dartAt || before(now,round.cycleUntil))
        QqtJiePrinceNative::drawHeadMarker(flame,"object\\misc\\jie_prince_flame.img",p,cameraX,cameraY);
    if(round.netAt)
        QqtJiePrinceNative::drawHeadMarker(lightning,"object\\misc\\golden_prince_lightning.img",p,cameraX,cameraY);
}
inline bool waiting(void* object) {
    return std::any_of(round.waiting.begin(),round.waiting.end(),[object](const WaitingDrop& drop){return drop.object==object;});
}
inline void retire(void* object) {
    round.waiting.erase(std::remove_if(round.waiting.begin(),round.waiting.end(),[object](const WaitingDrop& drop){return drop.object==object;}),round.waiting.end());
    auto& flights=outerPlacements.flights;
    flights.erase(std::remove(flights.begin(),flights.end(),object),flights.end());
}
inline bool reservedCell(void* game,unsigned row,unsigned col,void* except,bool allowSettled=false) {
    auto matches=[=](const SceneItem& cell){return cell.row==row && cell.col==col;};
    if(!scope(game)) {
        if(!outerScope(game))return false;
        for(const auto& offer:QqtJiePrinceNative::round.rewards)
            if(offer.sent)
                for(unsigned i=0;i<offer.items.count;++i)
                    if(matches(offer.items.items[i]))return true;
        for(const auto& plan:outerPlacements.plans)
            for(unsigned i=0;i<plan.offer.selectedCount;++i)
                if(matches(plan.offer.selected[i]))return true;
        for(auto* flight:outerPlacements.flights)
            if(flight!=except && read<uint8_t>(flight,0x18)!=1 &&
               read<short>(flight,0x10)==int(row) && read<short>(flight,0x12)==int(col))return true;
        return false;
    }
    for(const auto& item:round.ground)
        if(item.object && item.object!=except && item.row==row && item.col==col && !waiting(item.object) &&
           (!allowSettled || read<uint8_t>(item.object,0x18)!=1))return true;
    for(const auto& plan:round.plans)
        for(unsigned i=0;i<plan.offer.selectedCount;++i)
            if(matches(plan.offer.selected[i]))return true;
    for(unsigned i=1;i<round.netOffer.selectedCount;++i)
        if(matches(round.netOffer.selected[i]))return true;
    return false;
}
inline bool reservedCell(void* game,unsigned row,unsigned col) {return reservedCell(game,row,col,nullptr);}
enum class LandingCell { Blocked, Empty, Stackable };
inline bool stackableSkill(uint32_t kind) {
    return kind==41 || kind==43 || kind==42 || kind==24 || kind==Blood || kind==Question;
}
inline LandingCell landingCell(void* game,unsigned row,unsigned col,void* except,bool actors,uint32_t skill=0) {
    if(reservedCell(game,row,col,except,stackableSkill(skill)) ||
       (QqtSceneLanding::birdReserved && QqtSceneLanding::birdReserved(game,row,col)))return LandingCell::Blocked;
    auto* world=static_cast<unsigned char*>(game)+0x1310;
    if(int(row)>=read<int>(world,0x3b7c) || int(col)>=read<int>(world,0x3b78))return LandingCell::Blocked;
    using Lookup=void* (__thiscall*)(void*,int,int);
    const auto tile=reinterpret_cast<Lookup>(0x5d865c);
    if(tile(world+0xe78,row,col) || tile(world+0xe2c,row,col))return LandingCell::Blocked;
    if(actors) {
        const auto occupied=[&](uint16_t id){
            const auto* p=QqtJiePrinceNative::actor(game,id);
            if(!p)return false;
            const auto at=QqtJiePrinceNative::cellAt(game,read<float>(p,0x338),read<float>(p,0x33c));
            return at.row==int(row) && at.col==int(col);
        };
        if(QqtPrinceEquipmentNative::humanOccupies(game,row,col))return LandingCell::Blocked;
        if(occupied(Boss))return LandingCell::Blocked;
    }
    for(void* contents:{reinterpret_cast<Lookup>(0x5d3bd3)(world+0xf40,row,col),
                        reinterpret_cast<Lookup>(0x5e59e5)(world+0xf8c,row,col)}) {
        if(contents && read<void**>(contents,4)!=read<void**>(contents,8))return LandingCell::Blocked;
    }
    auto result=LandingCell::Empty;
    if(void* contents=reinterpret_cast<Lookup>(0x5d9b59)(world+0xf10,row,col)) {
        const bool inner=round.game==game && QqtPrinceEquipmentNative::goldenMap(read<unsigned>(game,0x18));
        for(auto** it=read<void**>(contents,4);it!=read<void**>(contents,8);++it) {
            if(*it==except || waiting(*it))continue;
            const auto scene=read<uint32_t>(*it,0xc);
            if(scene==44)continue;
            const auto* tracked=inner?ground(*it):nullptr;
            const auto kind=tracked?tracked->kind:scene;
            if(!stackableSkill(skill) || kind==skill || !stackableSkill(kind) || read<uint8_t>(*it,0x18)!=1)
                return LandingCell::Blocked;
            result=LandingCell::Stackable;
        }
    }
    return result;
}
inline bool openCell(void* game,unsigned row,unsigned col,void* except,bool actors) {
    return landingCell(game,row,col,except,actors)==LandingCell::Empty;
}
inline bool freeCell(void* game,unsigned row,unsigned col) {return openCell(game,row,col,nullptr,true);}
inline Cell chooseLanding(void* game,Cell preferred,void* object) {
    if(preferred.row>=0 && preferred.col>=0 && openCell(game,preferred.row,preferred.col,object,false))return preferred;
    const auto* manager=static_cast<const unsigned char*>(game)+0x2220;
    int best=29;
    Cell result{};
    for(short row=0;row<read<int>(manager,0x18);++row)
        for(short col=0;col<read<int>(manager,0x14);++col) {
            const int distance=std::abs(row-preferred.row)+std::abs(col-preferred.col);
            if(distance<best && openCell(game,row,col,object,false)){result={row,col};best=distance;}
        }
    return result;
}
inline void launch(void* game,void* object,Cell at,int speed,int flags) {
    if(round.game==game && QqtPrinceEquipmentNative::goldenMap(read<unsigned>(game,0x18))) {
        if(auto* item=ground(object)){item->row=uint8_t(at.row);item->col=uint8_t(at.col);}
    }
    reinterpret_cast<void (__thiscall*)(void*,void*,short,short,int,int)>(0x5d9bbf)(
        static_cast<unsigned char*>(game)+0x2220,object,at.row,at.col,speed,flags);
}
inline bool authorizedActivityCell(void* game,void* object,short row,short col) {
    if(row<0||col<0||row>255||col>255)return false;
    uint32_t instance=0;
    return qqt_activity_pickups::instanceAt(read<uint32_t>(game,0x14),read<uint32_t>(object,0xc),
        uint8_t(row),uint8_t(col),instance);
}
inline void routeFlight(void* game,void* object,short row,short col,int speed,int flags) {
    // Activity identity includes this exact server-selected cell. The activity
    // creator checks terrain/bombs and permits ordinary landed loot to share it;
    // moving the object locally would make its authenticated pickup impossible.
    if(authorizedActivityCell(game,object,row,col)){launch(game,object,{row,col},speed,flags);return;}
    if(QqtSceneLanding::excludeBossDropFromBird)QqtSceneLanding::excludeBossDropFromBird(game,object);
    const auto at=chooseLanding(game,{row,col},object);
    if(at.row>=0){launch(game,object,at,speed,flags);return;}
    // Retain the object in its native manager for round cleanup. State 2
    // neither ticks flight nor accepts pickup until a destination opens.
    write(object,0x18,uint8_t(2));
    round.waiting.push_back({object,{row,col},speed,flags});
}
inline void tickWaiting(void* game) {
    for(auto it=round.waiting.begin();it!=round.waiting.end();) {
        const auto at=chooseLanding(game,it->preferred,it->object);
        if(at.row<0){++it;continue;}
        const auto drop=*it;
        it=round.waiting.erase(it);
        launch(game,drop.object,at,drop.speed,drop.flags);
    }
}
inline bool finishFlight(void* object) {
    void* game=read<void*>(layer(),0x7d4);
    if(!scope(game)) {
        if(outerPlacements.game==game) {
            auto& flights=outerPlacements.flights;
            const auto landed=std::find(flights.begin(),flights.end(),object);
            if(landed!=flights.end())flights.erase(landed);
        }
        return false;
    }
    if(read<void*>(object,0x1c)!=static_cast<unsigned char*>(game)+0x2220 ||
       read<uint32_t>(object,0xc)==44 || ground(object))return false;
    const short row=read<short>(object,0x10),col=read<short>(object,0x12);
    if(authorizedActivityCell(game,object,row,col))return false;
    if(row>=0 && col>=0 && openCell(game,row,col,object,false))return false;
    routeFlight(game,object,row,col,400,0);
    return true;
}
inline void __fastcall nativeFlight(void* manager,void*,void* object,short row,short col,int speed,int flags) {
    void* game=read<void*>(layer(),0x7d4);
    if(object && scope(game) && manager==static_cast<unsigned char*>(game)+0x2220 && read<uint32_t>(object,0xc)!=44) {
        routeFlight(game,object,row,col,speed,flags);
        return;
    }
    reinterpret_cast<void (__thiscall*)(void*,void*,short,short,int,int)>(0x5d9bbf)(manager,object,row,col,speed,flags);
}
inline void __fastcall nativeDrop(void* manager,void*,void* object) {
    reinterpret_cast<void (__thiscall*)(void*,void*)>(0x5d9a79)(manager,object);
    if(object && read<uint8_t>(object,0x18)==1)finishFlight(object);
}
inline void* drawingItem=nullptr;
inline void __fastcall nativeDraw(void* object,void*) {
    void* game=read<void*>(layer(),0x7d4);
    const bool inner=scope(game) && read<void*>(object,0x1c)==static_cast<unsigned char*>(game)+0x2220;
    if(inner && waiting(object))return;
    void* old=drawingItem;
    const auto* methods=read<uintptr_t*>(object,0);
    // Only the Boss's tracked skill items use these vtables.
    drawingItem=inner && read<uint8_t>(object,0x18)==1 &&
        (methods==table.data() || methods==netTable.data())?object:nullptr;
    reinterpret_cast<void (__thiscall*)(void*)>(0x5ccc77)(object);
    drawingItem=old;
}
inline void __fastcall drawNativeFrame(void* image,void*,int group,int frame,int x,int y,int flags,int opacity) {
    if(drawingItem) {
        const int centerX=40*read<short>(drawingItem,0x12)+28-read<int>(layer(),0x56fec);
        const int centerY=40*read<short>(drawingItem,0x10)+40-read<int>(layer(),0x56ff0);
        if(fitImage(image,group,frame,centerX,centerY,opacity))return;
    }
    reinterpret_cast<void (__thiscall*)(void*,int,int,int,int,int,int)>(0x4020ea)(image,group,frame,x,y,flags,opacity);
}
inline unsigned chooseItems(void* game,Plan& plan,uint32_t kind,unsigned limit=5) {
    unsigned found=0;
    const auto* manager=static_cast<const unsigned char*>(game)+0x2220;
    for(const auto wanted:{LandingCell::Empty,LandingCell::Stackable}) {
        const auto consider=[&](unsigned row,unsigned col) {
            if(landingCell(game,row,col,nullptr,true,kind)!=wanted)return;
            const auto end=plan.offer.selected.begin()+found;
            if(std::none_of(plan.offer.selected.begin(),end,[=](SceneItem item){return item.row==row && item.col==col;}))
                plan.offer.selected[found++]={kind,uint8_t(row),uint8_t(col)};
        };
        for(unsigned i=0;i<plan.count && found<limit;++i)
            consider(plan.candidates[i].row,plan.candidates[i].col);
        // Crates may have opened more floor since the static pool was built.
        for(int row=0;row<read<int>(manager,0x18) && found<limit;++row)
            for(int col=0;col<read<int>(manager,0x14) && found<limit;++col)
                consider(unsigned(row),unsigned(col));
    }
    return found;
}
inline bool chooseNets(void* game,Placement& offer) {
    const Cell origin=bossCell(game);
    if(origin.row<0)return false;
    auto* world=static_cast<unsigned char*>(game)+0x1310;
    const int rows=read<int>(world,0x3b7c),cols=read<int>(world,0x3b78);
    if(rows<=0 || rows>13 || cols<=0 || cols>15)return false;
    std::array<SceneItem,13*15> empty{},stackable{};
    unsigned count=0,stackCount=0;
    for(int r=0;r<rows;++r)
        for(int c=0;c<cols;++c)
            switch(landingCell(game,unsigned(r),unsigned(c),nullptr,true,41)) {
            case LandingCell::Empty: empty[count++]={41,uint8_t(r),uint8_t(c)};break;
            case LandingCell::Stackable: stackable[stackCount++]={41,uint8_t(r),uint8_t(c)};break;
            case LandingCell::Blocked: break;
            }
    if(count+stackCount<NetSize)return false;
    offer.selected[0]={round.casts[Nets],uint8_t(origin.row),uint8_t(origin.col)};
    // Prefer a different quadrant for each net. A sparse quadrant borrows
    // from the remaining whole-map pool, without reusing a destination.
    uint32_t seed=round.id^round.casts[Nets]^(round.netRound+1)*0x9e3779b9u;
    for(unsigned i=0;i<NetSize;++i) {
        auto& cells=count?empty:stackable;
        auto& remaining=count?count:stackCount;
        seed=seed*1664525u+1013904223u;
        unsigned chosen=seed%remaining;
        for(unsigned n=0;n<remaining;++n) {
            const unsigned index=(seed%remaining+n)%remaining;
            const auto cell=cells[index];
            const unsigned quadrant=(cell.row>=rows/2?2:0)+(cell.col>=cols/2?1:0);
            if(quadrant==i){chosen=index;break;}
        }
        offer.selected[i+1]=cells[chosen];
        cells[chosen]=cells[--remaining];
    }
    return true;
}
inline bool selectPlacement(void* game,Plan& plan,uint32_t now,uint32_t kind,unsigned limit) {
    auto& offer=plan.offer;
    if(!plan.count)return false;
    if(!before(now,offer.tick+10000)){plan={};return false;}
    if(offer.lastSent && now-offer.lastSent<1000)return false;
    offer.lastSent=now;
    if(!offer.selectedCount)offer.selectedCount=chooseItems(game,plan,kind,limit);
    return offer.selectedCount!=0;
}
inline void tickPlacements(void* game,uint32_t now) {
    constexpr uint32_t kinds[]={43,Question,Blood};
    for(const unsigned s:{unsigned(Bags),unsigned(Negative),unsigned(Glue)}) {
        auto& plan=round.plans[s];
        if(!selectPlacement(game,plan,now,kinds[s],5))continue;
        const auto& offer=plan.offer;
        sendItems(uint16_t(PlacementBase+s),offer.tick,offer.selected.data(),offer.selectedCount);
    }
    if(!round.netAt || before(now,round.netAt))return;
    auto& offer=round.netOffer;
    if(offer.lastSent && now-offer.lastSent<(offer.selectedCount?1000u:250u))return;
    offer.lastSent=now;
    if(!offer.selectedCount) {
        if(!chooseNets(game,offer))return;
        offer.selectedCount=NetSize+1;
        offer.tick=now;
    }
    sendItems(uint16_t(NetWaveBase+round.netRound),offer.tick,offer.selected.data(),offer.selectedCount);
}
inline void receivePlacement(Plan& plan,const void* body,uint32_t last,bool first=false) {
    const auto count=read<uint8_t>(body,12);
    const auto time=read<uint32_t>(body,2);
    if(!count || count>MaxCandidates || (plan.offer.tick && int32_t(time-plan.offer.tick)<=0) ||
       (last && int32_t(time-last)<=0))return;
    plan={};
    plan.offer.tick=time;
    plan.count=count;
    plan.first=first;
    for(unsigned i=0;i<count;++i) {
        const unsigned off=13+6*i;
        plan.candidates[i]={read<uint32_t>(body,off),read<uint8_t>(body,off+4),read<uint8_t>(body,off+5)};
    }
}
inline constexpr std::array<std::pair<uint32_t,unsigned>,QqtJiePrinceNative::PlacementCount>
    outerSupplies{{{43,5},{42,5},{24,1},{24,2}}};
inline void tickOuterRewards(void* game) {
    namespace J=QqtJiePrinceNative;
    const auto* manager=static_cast<const unsigned char*>(game)+0x2220;
    const auto now=GetTickCount();
    for(unsigned index=0;index<J::round.rewards.size();++index) {
        auto& offer=J::round.rewards[index];
        if(!offer.items.count || offer.sent || (index==0)!=J::round.dead || before(now,offer.nextAttempt))continue;
        offer.nextAttempt=now+250;
        auto selected=offer.items;
        unsigned placed=0;
        const auto available=[&](short row,short col) {
            const auto end=selected.items.begin()+placed;
            return openCell(game,row,col,nullptr,false) &&
                std::none_of(selected.items.begin(),end,[&](const SceneItem& item) {
                    return item.row==row && item.col==col;
                });
        };
        for(;placed<selected.count;++placed) {
            auto& item=selected.items[placed];
            Cell target{item.row,item.col};
            if(!available(target.row,target.col)) {
                target={};
                int best=read<int>(manager,0x18)+read<int>(manager,0x14);
                for(short row=0;row<read<int>(manager,0x18);++row)
                    for(short col=0;col<read<int>(manager,0x14);++col) {
                        const int distance=std::abs(row-item.row)+std::abs(col-item.col);
                        if(distance<best && available(row,col)){target={row,col};best=distance;}
                    }
            }
            if(target.row<0)break;
            item.row=uint8_t(target.row);
            item.col=uint8_t(target.col);
        }
        if(placed==selected.count && J::send(uint16_t(J::RewardBase+index),offer.tick,Boss,
                                             selected.items.data(),selected.count)) {
            offer.items=selected;
            offer.sent=true;
        }
    }
}
inline void tickOuterPlacements(void* game) {
    namespace J=QqtJiePrinceNative;
    if(!outerScope(game) || !owner(game))return;
    tickOuterRewards(game);
    if(J::round.dead)return;
    const auto now=clock(game);
    for(unsigned i=0;i<outerPlacements.plans.size();++i) {
        auto& plan=outerPlacements.plans[i];
        const auto [kind,limit]=outerSupplies[i];
        if(!selectPlacement(game,plan,now,kind,limit))continue;
        const auto& offer=plan.offer;
        J::send(uint16_t(J::PlacementBase+i),offer.tick,Boss,offer.selected.data(),offer.selectedCount);
    }
}
inline void confirmedOuterFlight(void* game,void* object,short row,short col,int speed,int flags) {
    if(QqtSceneLanding::excludeBossDropFromBird)QqtSceneLanding::excludeBossDropFromBird(game,object);
    outerPlacements.flights.push_back(object);
    launch(game,object,{row,col},speed,flags);
}
inline bool outerPlacement(void* game,const void* body,unsigned kind) {
    namespace J=QqtJiePrinceNative;
    const auto id=uint32_t(read<uint16_t>(body,6)) | uint32_t(read<uint16_t>(body,8))<<16;
    if(!outerScope(game) || J::round.dead || id!=outerPlacements.id || read<uint16_t>(body,0)!=Boss)return true;
    const auto time=read<uint32_t>(body,2);
    const bool placed=kind>=J::PlacedBase;
    const auto index=kind-(placed?J::PlacedBase:J::PlacementBase);
    auto& last=outerPlacements.confirmed[index];
    auto& plan=outerPlacements.plans[index];
    if(!placed) {
        if(owner(game))receivePlacement(plan,body,last);
        return true;
    }
    const auto count=read<uint8_t>(body,12);
    const auto [expected,limit]=outerSupplies[index];
    if(!count || count>limit || (last && int32_t(time-last)<=0))return true;
    for(unsigned i=0;i<count;++i)if(read<uint32_t>(body,13+6*i)!=expected)return true;
    last=time;
    if(plan.offer.tick==time)plan={};
    void* prince=J::prince(game);
    const auto origin=prince?J::cellAt(game,read<float>(prince,0x338),read<float>(prince,0x33c)):Cell{};
    for(unsigned i=0;i<count;++i) {
        const unsigned off=13+6*i;
        if(J::place(game,{expected,read<uint8_t>(body,off+4),read<uint8_t>(body,off+5)},origin,confirmedOuterFlight) && index==0)
            J::round.notices[0]={J::Glue,Boss,clock(game)};
    }
    return true;
}
inline void clearPhasePlacements() {
    round.plans[Negative]={};
    if(!round.plans[Bags].first)round.plans[Bags]={};
}
inline void receiveNetWave(void* game,const void* body,unsigned wave,uint32_t time) {
    if(!round.netAt || wave!=round.netRound || read<uint8_t>(body,12)!=NetSize+1 ||
       read<uint32_t>(body,13)!=round.casts[Nets])return;
    const Cell origin{read<uint8_t>(body,17),read<uint8_t>(body,18)};
    for(unsigned i=1;i<=NetSize;++i) {
        const unsigned off=13+6*i;
        if(read<uint32_t>(body,off)!=41)return;
    }
    round.netOffer={};
    for(unsigned i=1;i<=NetSize;++i) {
        const unsigned off=13+6*i;
        place(game,{41,read<uint8_t>(body,off+4),read<uint8_t>(body,off+5)},time,origin);
    }
    round.netAt=++round.netRound==NetRounds?0:time+250;
}
inline bool skill(void* receiver,int schema,void* body) {
    if(QqtPrinceEquipmentNative::skill(receiver,schema,body))return true;
    if(schema!=0x1169 || !body)return false;
    const auto kind=read<uint16_t>(body,10);
    void* game=receiver?read<void*>(receiver,4):nullptr;
    namespace J=QqtJiePrinceNative;
    if(kind>=J::RewardBase && kind<J::RewardBase+J::RewardCount) {
        if(!outerScope(game) || !owner(game) || read<uint16_t>(body,0)!=Boss ||
           (uint32_t(read<uint16_t>(body,6)) | uint32_t(read<uint16_t>(body,8))<<16)!=outerPlacements.id)return true;
        const auto index=kind-J::RewardBase;
        const auto count=read<uint8_t>(body,12);
        auto& offer=J::round.rewards[index];
        if(!count || count>J::Batch::Capacity || (index!=0 && (count!=2 || J::round.dead)) || offer.items.count)return true;
        offer.tick=read<uint32_t>(body,2);
        offer.items.count=count;
        for(unsigned i=0;i<count;++i) {
            const auto off=13+6*i;
            offer.items.items[i]={read<uint32_t>(body,off),read<uint8_t>(body,off+4),read<uint8_t>(body,off+5)};
        }
        tickOuterRewards(game);
        return true;
    }
    if(kind>=QqtJiePrinceNative::PlacementBase && kind<QqtJiePrinceNative::PlacedBase+QqtJiePrinceNative::PlacementCount)
        return outerPlacement(game,body,kind);
    const bool warning=SkillWarnings::accepts(kind,SkillWarnings::Inner);
    if(!warning && (kind<Ready || kind>=NetWaveBase+NetRounds))return false;
    if(!scope(game))return true;
    const auto id=uint32_t(read<uint16_t>(body,6)) | uint32_t(read<uint16_t>(body,8))<<16;
    if(id!=round.id || read<uint16_t>(body,0)!=Boss)return true;
    const auto count=read<uint8_t>(body,12);
    const auto time=read<uint32_t>(body,2);
    if(warning) {
        if(!round.dead && !count)round.warnings.receive(kind,time,SkillWarnings::Inner,clock(game));
        return true;
    }
    if(kind>=NetWaveBase){if(!round.dead)receiveNetWave(game,body,kind-NetWaveBase,time);return true;}
    if(kind>=PlacementBase){
        if(!round.dead && kind<=FirstBlood) {
            const auto s=kind==FirstBlood?unsigned(Bags):unsigned(kind-PlacementBase);
            round.warnings.pending[s]={};
            if(owner(game))receivePlacement(round.plans[s],body,round.casts[s],kind==FirstBlood);
        }
        return true;
    }
    if(kind==Ready){if(!count)round.ready=true;return true;}
    if(kind==State) {
        if(round.dead || (count!=1 && count!=3) || (round.hasState && int32_t(time-round.stateTick)<=0))return true;
        const auto value=read<uint32_t>(body,13);if(value<1 || value>9)return true;
        clearPhasePlacements();
        round.hasState=true;round.stateTick=time;setHP(game,short(value));round.hitUntil=time+GuardMS;showGuard(game);
        for(unsigned i=1;i<count;++i){const unsigned off=13+6*i;const auto item=read<uint32_t>(body,off);
            if(item==82 || item==88)place(game,{item,read<uint8_t>(body,off+4),read<uint8_t>(body,off+5)},time,bossCell(game));}
        return true;
    }
    if(kind==Heal || kind==Consume) {
        if(count!=2 || round.dead)return true;
        const auto cast=read<uint32_t>(body,13),value=read<uint32_t>(body,19);
        if(value<1 || value>10)return true;
        for(auto& item:round.ground)if(item.object && item.kind==Blood && item.cast==cast && item.wireRow==read<uint8_t>(body,17) && item.wireCol==read<uint8_t>(body,18)) {
            item.consumed=true;remove(item.object);break;
        }
        if(kind==Heal && (!round.hasState || int32_t(time-round.stateTick)>=0)) {
            clearPhasePlacements();
            round.hasState=true;round.stateTick=time;setHP(game,short(value));
        }
        return true;
    }
    if(kind==Victory) {
        if(count==0 || count>round.loot.size() || round.lootCount)return true;
        bool hasPetCard=false;
        for(unsigned i=0;i<count;++i) {
            const unsigned off=13+6*i;
            const auto item=read<uint32_t>(body,off);
            const bool petCard=item>=28001 && item<=28086;
            if(petCard) {
                if(hasPetCard)return true;
                hasPetCard=true;
            } else if(item!=82 && item!=88 && !QqtPrinceEquipmentNative::allowed(218,item)) {
                return true;
            }
            round.loot[i]={item,read<uint8_t>(body,off+4),read<uint8_t>(body,off+5)};
        }
        round.lootCount=count;placeVictory(game);return true;
    }
    if(kind<CastBase || kind>=CastBase+SkillCount || round.dead)return true;
    const auto s=kind-CastBase;auto& last=round.casts[s];if(last && int32_t(time-last)<=0)return true;
    const unsigned itemCount=s==Bags && count?count-1:count;
    const uint32_t expected=s==Glue?43:s==Negative?Question:Blood;
    if(s<=Bags) {
        if(!itemCount || itemCount>5)return true;
        for(unsigned i=0;i<itemCount;++i)if(read<uint32_t>(body,13+6*i)!=expected)return true;
    }
    last=time;
    round.warnings.pending[s]={};
    if(s==Darts){if(!count)round.dartAt=time;return true;}
    if(s==Invisible){if(!count)round.invisibleUntil=time+GuardMS;return true;}
    if(s==Nets){if(!count){round.netAt=time;round.netRound=0;round.netOffer={};}return true;}
    round.plans[s]={};
    const uint32_t expires=s==Bags?read<uint32_t>(body,13+6*itemCount):0;
    if(s==Bags && !before(clock(game),expires))return true;
    const auto origin=bossCell(game);
    for(unsigned i=0;i<itemCount;++i){const unsigned off=13+6*i;
        if(place(game,{expected,read<uint8_t>(body,off+4),read<uint8_t>(body,off+5)},time,origin,expires) && s==Glue)
            round.glueNotice={kind,Boss,clock(game)};
    }
    return true;
}
} // namespace QqtGoldenPrinceNative
