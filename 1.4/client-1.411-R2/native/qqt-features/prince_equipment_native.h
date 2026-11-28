#pragma once
#include <windows.h>
#include <algorithm>
#include <array>
#include <cmath>
#include <cstdint>
#include <cstdio>
#include <cstring>
#include "scene_landing.h"

// The retail factory does not support these authored IDs. The server-selected
// drop uses a private generic-item vtable and its own icon.
// No retail global vtable, account inventory or equipment timer is patched.
namespace QqtPrinceEquipmentNative {
template<class T> inline T read(const void* p,unsigned at){T v{};std::memcpy(&v,static_cast<const unsigned char*>(p)+at,sizeof(v));return v;}
template<class T> inline void write(void* p,unsigned at,T v){std::memcpy(static_cast<unsigned char*>(p)+at,&v,sizeof(v));}
inline bool darkMap(unsigned map) { return map==217 || map==311; }
inline bool goldenMap(unsigned map) { return map==218 || map==310; }
inline bool allowed(unsigned map,uint32_t id) {
    if(!darkMap(map) && !goldenMap(map))return false;
    const unsigned color=goldenMap(map)?0:1;
    return (id>=32990 && id<=32999 && (id-32990)%2==color) || id==34000+color;
}
struct Ground {void* object=nullptr;uint32_t id=0;uint8_t row=0,col=0;bool consumed=false,reported=false;};
inline void* currentGame=nullptr;
inline uint32_t currentID=0;
inline Ground drop{};
inline std::array<uintptr_t,13> table{};
inline uintptr_t originalDestroy=0;
constexpr uint16_t Candidates=0x4c00,Placement=0x4c01,Placed=0x4c02;
struct Cell {uint8_t row=0,col=0;};
struct Planned {uint32_t id=0;uint8_t row=0,col=0;};
inline uint32_t pendingID=0;
inline Planned selected{},confirmed{};
inline std::array<Cell,64> candidates{};
inline unsigned candidateCount=0;
inline uint32_t planTick=0,lastReport=0;
inline short originRow=-1,originCol=-1;

inline void* layer(){return reinterpret_cast<void*>(0x806a78);}
inline bool scope(void* game) {
    if(!game || read<void*>(layer(),0x7d4)!=game || read<int>(game,8)!=1)return false;
    const unsigned map=read<unsigned>(game,0x18);
    if(!darkMap(map) && !goldenMap(map))return false;
    const auto id=read<uint32_t>(game,0x14);
    if(game!=currentGame || id!=currentID){currentGame=game;currentID=id;drop={};pendingID=0;selected={};confirmed={};
        candidateCount=0;planTick=lastReport=0;originRow=originCol=-1;}
    return true;
}
// Protocol actor IDs are allocated across the district, independently of the
// eight room seats. Resolve the current scene actor before consuming a reward.
inline void* humanPlayer(void* game,uint16_t id) {
    if(!game || !id || id>=20000)return nullptr;
    using Lookup=void* (__thiscall*)(void*,uint16_t);
    void* actor=reinterpret_cast<Lookup>(0x5a287f)(static_cast<unsigned char*>(game)+0x1310,id);
    return actor && read<uint16_t>(actor,0x328)==id?actor:nullptr;
}
inline bool humanOccupies(void* game,unsigned row,unsigned col) {
    auto** begin=read<void**>(game,0x264c);auto** end=read<void**>(game,0x2650);
    if(!begin && !end)return false;
    if(!begin || !end || end<begin || end-begin>256)return true;
    for(auto** at=begin;at!=end;++at) {
        void* actor=*at;
        if(!actor)continue;
        const auto id=read<uint16_t>(actor,0x328);
        if(!id || id>=20000)continue;
        const float x=read<float>(actor,0x338),y=read<float>(actor,0x33c);
        if(std::isfinite(x) && std::isfinite(y) && x>=0 && x<600 && y>=0 && y<520 &&
           unsigned(y/40)==row && unsigned(x/40)==col)return true;
    }
    return false;
}
inline Ground* find(void* object){return object && drop.object==object?&drop:nullptr;}
inline void* __fastcall destroy(void* object,void*,unsigned flags) {
    if(auto* d=find(object))d->object=nullptr;
    return reinterpret_cast<void* (__thiscall*)(void*,unsigned)>(originalDestroy)(object,flags);
}
inline void __fastcall pickup(void* object,void*,void* actor) {
    if(!actor || !scope(currentGame))return;
    auto* d=find(object);
    if(!d || d->consumed)return;
    const auto player=read<uint16_t>(actor,0x328);
    if(humanPlayer(currentGame,player)!=actor)return;
    d->consumed=true;
    if(void* manager=read<void*>(object,0x1c))
        reinterpret_cast<void (__thiscall*)(void*,void*)>(0x5d9a97)(manager,object);
}
using LoadImage=void* (__cdecl*)(const char*,int,int);
using FrameLookup=void* (__thiscall*)(void*,int,int);
using DrawQuad=DWORD (__thiscall*)(void*,float*,DWORD,DWORD,DWORD);
inline std::array<float,20> iconQuad(int centerX,int centerY,float sourceWidth=56,float sourceHeight=53,float size=36.0f) {
    const float scale=size/std::max(sourceWidth,sourceHeight);
    const float width=sourceWidth*scale,height=sourceHeight*scale;
    const float left=float(centerX)-width/2-400,top=300-float(centerY)+height/2;
    const float right=left+width,bottom=top-height;
    return {left,bottom,1,0,sourceHeight,left,top,1,0,0,
        right,top,1,sourceWidth,0,right,bottom,1,sourceWidth,sourceHeight};
}
inline void paintCellIcon(void* image,int centerX,int centerY,float size=36.0f) {
    void* data=reinterpret_cast<FrameLookup>(0x407ae5)(image,0,0);
    void* renderer=read<void*>(reinterpret_cast<void*>(0x7fa3c0),0);
    if(!data || !renderer)return;
    const auto texture=read<DWORD>(data,0x14);
    const auto width=read<int>(data,8),height=read<int>(data,12);
    if(!texture || width<=0 || height<=0)return;
    auto vertices=iconQuad(centerX,centerY,float(width),float(height),size);
    reinterpret_cast<DrawQuad>(read<uintptr_t*>(renderer,0)[70])(renderer,vertices.data(),texture,0xffffffff,0);
}
// The renderer batches image draws. Releasing the last image reference in
// the same frame destroys its texture before that batch is flushed. Bound
// these process-lifetime pins to the twelve reviewed authored icons.
inline std::array<void*,12> icons{};
inline void drawIcon(const Ground& d,const void* look) {
    if(QqtSceneLanding::waiting && QqtSceneLanding::waiting(d.object))return;
    const unsigned color=d.id==34001 || (d.id<34000 && d.id%2)?1:0;
    const char* category=d.id>=34000?"bg":d.id>=32998?"bomb":d.id>=32996?"npack":d.id>=32994?"fpack":d.id>=32992?"cladorn":"cap";
    char path[96]{};
    std::snprintf(path,sizeof(path),"res\\uiRes\\icon\\%s\\%s%u.img",category,category,1500+color);
    auto& image=icons[d.id>=34000?10+d.id-34000:d.id-32990];
    if(!image)image=reinterpret_cast<LoadImage>(0x4047e1)(path,-1,-1);
    if(!image)return;
    const bool landed=read<uint8_t>(d.object,0x18)==1;
    const int x=(landed?40*read<short>(d.object,0x12)+20:read<int>(look,0x14))+8-read<int>(layer(),0x56fec);
    const int y=(landed?40*read<short>(d.object,0x10)+20:read<int>(look,0x18))+20-read<int>(layer(),0x56ff0);
    paintCellIcon(image,x,y);
}
inline void __fastcall drawLook(void* look,void*) {
    if(!scope(currentGame))return;
    if(drop.object && !drop.consumed && read<void*>(drop.object,8)==look)drawIcon(drop,look);
}
inline void bindLook(void* object) {
    // The generic item's slot 3 calls the look's slot 3 after native scene
    // sorting and visibility checks. Preserve the other ten-entry table methods.
    constexpr uintptr_t RetailLookTable=0x7a22e0;
    static std::array<uintptr_t,10> methods{};
    void* look=read<void*>(object,8);
    if(!look || read<uintptr_t>(look,0)!=RetailLookTable)return;
    if(!methods[0]) {
        std::copy_n(reinterpret_cast<const uintptr_t*>(RetailLookTable),methods.size(),methods.begin());
        methods[3]=reinterpret_cast<uintptr_t>(&drawLook);
    }
    write(look,0,methods.data());
}
inline bool place(void* game,uint32_t id,uint8_t row,uint8_t col,short fromRow,short fromCol) {
    if(!scope(game) || drop.id || !allowed(read<unsigned>(game,0x18),id))return false;
    auto* manager=static_cast<unsigned char*>(game)+0x2220;
    if(row>=read<int>(manager,0x18) || col>=read<int>(manager,0x14))return false;
    void* factory=reinterpret_cast<void* (__cdecl*)()>(0x5cb087)();
    void* object=reinterpret_cast<void* (__thiscall*)(void*,uint32_t,int)>(0x5cb79a)(factory,451,0);
    if(!object)return false;
    if(!table[0]) {
        std::copy_n(read<uintptr_t*>(object,0),table.size(),table.begin());
        originalDestroy=table[0];
        table[0]=reinterpret_cast<uintptr_t>(&destroy);table[8]=reinterpret_cast<uintptr_t>(&pickup);
    }
    write(object,0,table.data());write(object,0xc,id);
    drop={object,id,row,col,false,false};
    bindLook(object);
    if(fromRow<0 || fromCol<0){fromRow=row;fromCol=col;}
    reinterpret_cast<void (__thiscall*)(void*,short,short)>(0x5cce0a)(object,fromRow,fromCol);
    reinterpret_cast<void (__thiscall*)(void*,void*)>(0x5d9a79)(manager,object);
    if(goldenMap(read<unsigned>(game,0x18)) && QqtSceneLanding::bossFlight)QqtSceneLanding::bossFlight(game,object,row,col,400,0);
    else reinterpret_cast<void (__thiscall*)(void*,void*,short,short,int,int)>(0x5d9bbf)(manager,object,row,col,400,0);
    return true;
}

inline bool stage(void* game,uint32_t id,short fromRow,short fromCol) {
    if(!scope(game) || !allowed(read<unsigned>(game,0x18),id))return false;
    if(pendingID)return pendingID==id;
    pendingID=id;originRow=fromRow;originCol=fromCol;return true;
}
inline bool freeCell(void* game,Cell cell) {
    if(goldenMap(read<unsigned>(game,0x18)) && QqtSceneLanding::bossCellFree)
        return QqtSceneLanding::bossCellFree(game,cell.row,cell.col);
    auto* world=static_cast<unsigned char*>(game)+0x1310;
    using Tile=unsigned (__thiscall*)(void*,int,int);
    auto tile=reinterpret_cast<Tile>(0x5d865c);
    if(tile(world+0xe2c,cell.row,cell.col) || tile(world+0xe78,cell.row,cell.col))return false;
    using Lookup=void* (__thiscall*)(void*,int,int);
    for(void* contents: {reinterpret_cast<Lookup>(0x5d9b59)(static_cast<unsigned char*>(game)+0x2220,cell.row,cell.col),
                        reinterpret_cast<Lookup>(0x5d3bd3)(world+0xf40,cell.row,cell.col)}) {
        if(contents){auto** a=read<void**>(contents,4);auto** z=read<void**>(contents,8);if(a && z && z>a)return false;}
    }
    using Actor=void* (__thiscall*)(void*,uint16_t);
    auto occupied=[&](uint16_t id){void* p=reinterpret_cast<Actor>(0x5a287f)(world,id);if(!p)return false;
        const float x=read<float>(p,0x338),y=read<float>(p,0x33c);
        return x>=0 && x<600 && y>=0 && y<520 && int(x/40)==cell.col && int(y/40)==cell.row;};
    if(humanOccupies(game,cell.row,cell.col))return false;
    for(uint16_t id=30001;id<30001+15*13;++id)if(occupied(id))return false;
    return true;
}
inline void resolvePlacement(void* game) {
    if(!scope(game) || !pendingID || drop.id)return;
    if(confirmed.id) {
        if(confirmed.id==pendingID)place(game,confirmed.id,confirmed.row,confirmed.col,originRow,originCol);
        return;
    }
    if(!candidateCount || read<void*>(game,0x4b34)!=read<void*>(game,0x4b40))return;
    if(!selected.id) {
        const auto end=candidates.begin()+candidateCount;
        const auto cell=std::find_if(candidates.begin(),end,[game](Cell c){return freeCell(game,c);});
        if(cell==end)return;
        selected={pendingID,cell->row,cell->col};
    }
    const auto now=read<uint32_t>(game,0x4b48);
    if(lastReport && uint32_t(now-lastReport)<1000)return;
    constexpr unsigned char signature[]={0x51,0x9c,0x89,0xac,0x24,0x04,0,0,0,0x9d};
    if(std::memcmp(reinterpret_cast<void*>(0x886494),signature,sizeof(signature)))return;
    std::array<unsigned char,19> report{};
    write(report.data(),0,uint16_t(30001));write(report.data(),2,planTick);
    write(report.data(),6,uint16_t(currentID));write(report.data(),8,uint16_t(currentID>>16));
    write(report.data(),10,Placement);report[12]=1;
    write(report.data(),13,selected.id);report[17]=selected.row;report[18]=selected.col;
    lastReport=now;
    reinterpret_cast<void (__thiscall*)(void*,int,const void*)>(0x886494)(layer(),0x1169,report.data());
}
inline bool skill(void* receiver,int schema,const void* body) {
    if(schema!=0x1169 || !body)return false;
    const auto kind=read<uint16_t>(body,10);if(kind<Candidates || kind>Placed)return false;
    if(kind==Placement)return true;
    void* game=receiver?read<void*>(receiver,4):nullptr;
    if(!scope(game) || read<uint16_t>(body,0)!=30001 ||
       (uint32_t(read<uint16_t>(body,6)) | uint32_t(read<uint16_t>(body,8))<<16)!=currentID)return true;
    const auto count=read<uint8_t>(body,12);const auto map=read<unsigned>(game,0x18);
    const auto tick=read<uint32_t>(body,2);if(planTick && planTick!=tick)return true;
    if(kind==Candidates) {
        if(!count || count>candidates.size() || confirmed.id || candidateCount)return true;
        for(unsigned i=0;i<count;++i)if(read<uint32_t>(body,13+6*i)!=1 || read<uint8_t>(body,17+6*i)>=13 || read<uint8_t>(body,18+6*i)>=15)return true;
        planTick=tick;candidateCount=count;
        for(unsigned i=0;i<count;++i)candidates[i]={read<uint8_t>(body,17+6*i),read<uint8_t>(body,18+6*i)};
    } else {
        if(count!=1 || confirmed.id)return true;
        const auto id=read<uint32_t>(body,13);const auto row=read<uint8_t>(body,17),col=read<uint8_t>(body,18);
        if(!allowed(map,id) || row>=13 || col>=15)return true;
        planTick=tick;confirmed={id,row,col};
    }
    resolvePlacement(game);return true;
}

// Capture before the original FAD callback, then send the exact native receipt
// only if that callback consumed this tracked object. Peer and TCP dedup keys
// remain identical. Authored IDs are outside the retail reliable whitelist.
inline Ground* receipt(void* game,const void* body) {
    if(!body || !scope(game) || read<void*>(game,0x4b34)!=read<void*>(game,0x4b40))return nullptr;
    const auto player=read<uint16_t>(body,0),x=read<uint16_t>(body,10),y=read<uint16_t>(body,12);
    if(!humanPlayer(game,player))return nullptr;
    const bool inner=goldenMap(read<unsigned>(game,0x18));
    if(drop.object && !drop.consumed && !drop.reported && drop.id==read<uint32_t>(body,6) &&
        (inner?read<short>(drop.object,0x10):drop.row)==y/40 && (inner?read<short>(drop.object,0x12):drop.col)==x/40)return &drop;
    return nullptr;
}
inline void forward(Ground* d,const void* body) {
    if(!d || !d->consumed || d->reported)return;
    d->reported=true;
    const auto send=reinterpret_cast<void (__thiscall*)(void*,int,const void*)>(0x886494);
    if(goldenMap(read<unsigned>(currentGame,0x18)) &&
       (read<uint16_t>(body,10)/40!=d->col || read<uint16_t>(body,12)/40!=d->row)) {
        std::array<unsigned char,14> receipt{};
        std::memcpy(receipt.data(),body,receipt.size());
        write(receipt.data(),10,uint16_t(40*d->col+20));write(receipt.data(),12,uint16_t(40*d->row+20));
        send(layer(),0xfad,receipt.data());
    } else send(layer(),0xfad,body);
}
} // namespace QqtPrinceEquipmentNative
