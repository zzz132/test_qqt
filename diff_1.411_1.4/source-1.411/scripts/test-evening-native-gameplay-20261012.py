"""Evening gameplay, delivery and private UI Win32 x86 acceptance.

Reads the preserved Client.exe only for exact patch-site bytes. The compiled
fixture runs the production headers against synthetic scene objects and explicit
native-call stand-ins. It never loads or runs the game or a production DLL.
"""
import argparse
import hashlib
import json
from pathlib import Path
import struct
import re
import subprocess
import shutil
import time

ROOT = Path(__file__).resolve().parents[1]
HEADERS = ('forest_grass_visibility', 'trap_speed_balance', 'hero_barrel_chain')
HARNESS = r'''
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <cassert>
#include <array>
#include <cstdint>
#include <cstring>
#include <iostream>
#include <vector>
static unsigned writeCall=0, failWrite=0;
static BOOL WINAPI TestProtect(LPVOID p,SIZE_T n,DWORD mode,PDWORD old) {
    if(mode==PAGE_EXECUTE_READWRITE && ++writeCall==failWrite) return FALSE;
    return ::VirtualProtect(p,n,mode,old);
}
#define VirtualProtect TestProtect
#include "native/qqt-features/forest_grass_visibility.h"
#include "native/qqt-features/trap_speed_balance.h"
#include "native/qqt-features/hero_barrel_chain.h"
#undef VirtualProtect
using QqtHeroBarrelChain::Field;
static void Jump(uintptr_t at,void* target) {
    auto* p=reinterpret_cast<unsigned char*>(at);p[0]=0xe9;
    const int32_t displacement=static_cast<int32_t>(reinterpret_cast<uintptr_t>(target)-at-5);std::memcpy(p+1,&displacement,4);
}
struct Cell {void* grid;short row,col;void* object;};
static std::vector<Cell> cells;
static void* __fastcall Lookup(void* grid,void*,short row,short col) {
    for(auto& c:cells)if(c.grid==grid&&c.row==row&&c.col==col)return c.object;return nullptr;
}
static unsigned avatarDraw=0,alternateDraw=0,bubbleDraw=0,originalAttributes=0,initializes=0,destroys=0,rebuilds=0,expands=0;
static int64_t speedDelta=0;
static void __fastcall Avatar(void*,void*){++avatarDraw;}
static void __fastcall Alternate(void*,void*){++alternateDraw;}
static void __fastcall Bubble(void*,void*){++bubbleDraw;}
static bool __cdecl Equal(const char* a,const void* b){return !std::strcmp(a,static_cast<const char*>(b));}
static void __fastcall Attribute(void*,void*,const void* name,const void* value,void*){
    ++originalAttributes;if(!std::strcmp(static_cast<const char*>(name),"SpeedDel"))speedDelta+=*static_cast<const int*>(value);
}
static void __fastcall Init(void*,void*){++initializes;}
static void* __fastcall Destroy(void* p,void*,unsigned char flags){assert(flags==1);++destroys;return p;}
static unsigned short baseReach=5;
static unsigned short __fastcall Reach(void*,void*,void*,unsigned char){return baseReach;}
static void __fastcall Next(void** p,void*){*p=Field<void*>(*p,0);}
static void __fastcall Rebuild(void* manager,void*) {
    ++rebuilds;auto* head=Field<void*>(manager,0x18);auto* p=Field<void*>(head,0);
    for(unsigned n=0;n<Field<unsigned>(manager,0x20);++n){assert(Field<void*>(p,0x18)==Field<void*>(p,0x1c));p=Field<void*>(p,0);}
}
static void __fastcall Expand(void*,void*,void* a,void* b,void* c,void* d){assert(a==reinterpret_cast<void*>(1)&&b==reinterpret_cast<void*>(2)&&c==reinterpret_cast<void*>(3)&&d==reinterpret_cast<void*>(4));++expands;}
static void __fastcall Move(void* grid,void*,void* element,short row,short col,int duration,int flags) {
    assert(duration==200&&flags==7);
    for(auto& cell:cells)if(cell.grid==grid&&cell.object==element)cell.object=nullptr;
    bool placed=false;for(auto& cell:cells)if(cell.grid==grid&&cell.row==row&&cell.col==col){cell.object=element;placed=true;break;}if(!placed)cells.push_back({grid,row,col,element});Field<short>(element,8)=row;Field<short>(element,10)=col;
    Field<int>(element,0xc)=3;Field<void*>(element,0x18)=element;
}
static void CallBytes(uintptr_t site,uintptr_t target) {
    auto* p=reinterpret_cast<unsigned char*>(site);p[0]=0xe8;const uint32_t displacement=static_cast<uint32_t>(target-site-5);std::memcpy(p+1,&displacement,4);
}
struct Site {uintptr_t at,target;unsigned length;};
static const std::vector<Site> grass={{0x7a1bc0,0x5ac4c8,4},{0x7a1d20,0x5ac4c8,4},{0x7a1f48,0x5ac4c8,4},{0x7a1e54,0x5b9fa1,4},{0x7a35d8,0x5df543,4}};
static const std::vector<Site> trap={{0x5fa35d,0x5fa37a,5},{0x5f994c,0x5fa37a,5},{0x5fad03,0x5fa37a,5},{0x7a3e1c,0x5f96cd,4},{0x7a3e0c,0x5f945b,4}};
static const std::vector<Site> hero={{0x6042bb,0x5d88d4,5},{0x5d3f49,0x5d476f,5},{0x5d444e,0x5d476f,5},{0x5d44ac,0x5d476f,5},{0x5d450e,0x5d476f,5},{0x5d456f,0x5d476f,5},{0x60e82f,0x5d4937,5}};
static void Seed(const std::vector<Site>& sites) {
    for(auto s:sites){if(s.length==5)CallBytes(s.at,s.target);else *reinterpret_cast<uint32_t*>(s.at)=static_cast<uint32_t>(s.target);}
}
static std::vector<unsigned char> Snapshot(const std::vector<Site>& sites) {
    std::vector<unsigned char> out;for(auto s:sites){const auto* p=reinterpret_cast<unsigned char*>(s.at);out.insert(out.end(),p,p+s.length);}return out;
}
static void InstallChecks(const std::vector<Site>& sites,bool& installed,bool (*install)()) {
    for(size_t bad=0;bad<sites.size();++bad){Seed(sites);installed=false;*reinterpret_cast<unsigned char*>(sites[bad].at)^=1;const auto before=Snapshot(sites);assert(!install()&&!installed&&Snapshot(sites)==before);}
    for(unsigned failure=1;failure<=sites.size();++failure){Seed(sites);installed=false;const auto before=Snapshot(sites);writeCall=0;failWrite=failure;assert(!install()&&!installed&&Snapshot(sites)==before);failWrite=0;}
    Seed(sites);installed=false;assert(install()&&installed);const auto after=Snapshot(sites);assert(install()&&Snapshot(sites)==after);
}
int main(){
    static_assert(sizeof(void*)==4,"requires x86");
    const uintptr_t pages[]={0x5a0000,0x5b0000,0x5d0000,0x5f0000,0x600000,0x7a0000,0x800000,0x860000};
    for(auto page:pages){auto* memory=VirtualAlloc(reinterpret_cast<void*>(page),0x10000,MEM_RESERVE|MEM_COMMIT,PAGE_READWRITE);if(memory!=reinterpret_cast<void*>(page))std::cerr<<"fixture reservation failed "<<std::hex<<page<<" error "<<GetLastError()<<std::endl;assert(memory==reinterpret_cast<void*>(page));}
    InstallChecks(grass,QqtForestGrassVisibility::installed,QqtForestGrassVisibility::Install);
    InstallChecks(trap,QqtTrapSpeedBalance::installed,QqtTrapSpeedBalance::Install);
    InstallChecks(hero,QqtHeroBarrelChain::installed,QqtHeroBarrelChain::Install);
    for(auto page:pages){DWORD old=0;assert(VirtualProtect(reinterpret_cast<void*>(page),0x10000,PAGE_EXECUTE_READWRITE,&old));}
    Jump(0x5d865c,reinterpret_cast<void*>(&Lookup));Jump(0x5ac4c8,reinterpret_cast<void*>(&Avatar));Jump(0x5b9fa1,reinterpret_cast<void*>(&Alternate));Jump(0x5df543,reinterpret_cast<void*>(&Bubble));
    Jump(0x5fa37a,reinterpret_cast<void*>(&Attribute));Jump(0x5f96cd,reinterpret_cast<void*>(&Init));Jump(0x5f945b,reinterpret_cast<void*>(&Destroy));*reinterpret_cast<uintptr_t*>(0x862050)=reinterpret_cast<uintptr_t>(&Equal);
    Jump(0x5d476f,reinterpret_cast<void*>(&Reach));Jump(0x5d605c,reinterpret_cast<void*>(&Next));Jump(0x5d3fee,reinterpret_cast<void*>(&Rebuild));Jump(0x5d4937,reinterpret_cast<void*>(&Expand));Jump(0x5d88d4,reinterpret_cast<void*>(&Move));
    std::array<unsigned char,0x6000> game{};auto* actors=game.data()+0x1310;auto* bombs=actors+0xf40;auto* canopy=actors+0xe2c;auto* obstacle=actors+0xe78;auto* layer=reinterpret_cast<void*>(0x806a78);
    Field<void*>(layer,0x7d4)=game.data();Field<int>(layer,0x12)=112;Field<int>(actors,0x3b78)=15;Field<int>(actors,0x3b7c)=13;Field<void*>(bombs,0x44)=actors;
    std::array<unsigned char,0x500> self{},other{},bubble{},element{},stats{},replacement{};
    Field<int>(element.data(),4)=6003;cells.push_back({canopy,2,3,element.data()});
    for(auto* actor:{self.data(),other.data()}){Field<void*>(actor,0xe4)=actors;Field<float>(actor,0x20)=140;Field<float>(actor,0x24)=100;assert(QqtForestGrassVisibility::HiddenAvatar(actor));QqtForestGrassVisibility::DrawAvatar(actor,nullptr);}
    assert(avatarDraw==0);QqtForestGrassVisibility::DrawAlternateAvatar(other.data(),nullptr);assert(alternateDraw==0);
    Field<void*>(bubble.data(),0x34)=bombs;Field<short>(bubble.data(),0x28)=2;Field<short>(bubble.data(),0x2a)=3;QqtForestGrassVisibility::DrawBubble(bubble.data(),nullptr);assert(bubbleDraw==0);
    Field<float>(self.data(),0x20)=180;QqtForestGrassVisibility::DrawAvatar(self.data(),nullptr);assert(avatarDraw==1);
    Field<int>(element.data(),4)=0;QqtForestGrassVisibility::DrawAlternateAvatar(other.data(),nullptr);QqtForestGrassVisibility::DrawBubble(bubble.data(),nullptr);assert(alternateDraw==1&&bubbleDraw==1);
    cells.clear();std::array<int,15> row{};std::array<int*,13> ids{};ids[2]=row.data();row[3]=6003;Field<int**>(obstacle,0x2c)=ids.data();assert(QqtForestGrassVisibility::HiddenAvatar(other.data()));row[3]=0;assert(!QqtForestGrassVisibility::HiddenAvatar(other.data()));
    row[3]=6003;Field<int>(layer,0x12)=111;assert(!QqtForestGrassVisibility::HiddenAvatar(other.data()));Field<int>(layer,0x12)=112;Field<void*>(other.data(),0xe4)=nullptr;assert(!QqtForestGrassVisibility::HiddenAvatar(other.data()));Field<void*>(other.data(),0xe4)=actors;
    Field<float>(other.data(),0x20)=-1;assert(!QqtForestGrassVisibility::HiddenAvatar(other.data()));Field<float>(other.data(),0x20)=600;assert(!QqtForestGrassVisibility::HiddenAvatar(other.data()));
    for(short coord:{short(-1),short(13),short(32767)})assert(!QqtForestGrassVisibility::Grass(actors,coord,3));
    std::cout<<"PASS C26 self/remote/alternate/bubble enter-leave destruction ID-grid fallback nonforest owner/bounds\n";
    Field<void*>(self.data(),0x400)=stats.data();Field<void*>(other.data(),0x400)=replacement.data();int minus=-3,plus=3,large=8;auto* t1=element.data();auto* t2=bubble.data();
    using QqtTrapSpeedBalance::Apply;using QqtTrapSpeedBalance::Undo;
    Undo(t1,nullptr,"SpeedDel",&plus,self.data());assert(speedDelta==0&&originalAttributes==0);
    Apply(t1,nullptr,"SpeedDel",&minus,self.data());Apply(t2,nullptr,"SpeedDel",&minus,self.data());assert(speedDelta==-6);
    Undo(t1,nullptr,"SpeedDel",&large,self.data());assert(speedDelta==-3);Undo(t1,nullptr,"SpeedDel",&plus,self.data());assert(speedDelta==-3);
    Undo(t2,nullptr,"SpeedDel",&plus,self.data());assert(speedDelta==0&&QqtTrapSpeedBalance::debts.empty());
    Apply(t1,nullptr,"SpeedDel",&minus,self.data());Undo(t1,nullptr,"SpeedDel",&plus,other.data());assert(speedDelta==-3);Undo(t1,nullptr,"SpeedDel",&plus,self.data());assert(speedDelta==0);
    Apply(t1,nullptr,"SpeedDel",&minus,self.data());Apply(t1,nullptr,"SpeedDel",&minus,self.data());Undo(t1,nullptr,"SpeedDel",&plus,self.data());Undo(t1,nullptr,"SpeedDel",&plus,self.data());assert(speedDelta==0);
    Apply(t1,nullptr,"SpeedDel",&minus,self.data());Field<void*>(self.data(),0x400)=replacement.data();Undo(t1,nullptr,"SpeedDel",&plus,self.data());assert(speedDelta==-3);QqtTrapSpeedBalance::Initialize(t1,nullptr);assert(initializes==1&&QqtTrapSpeedBalance::debts.empty());
    Field<void*>(self.data(),0x400)=stats.data();speedDelta=0;Apply(t1,nullptr,"SpeedDel",&minus,self.data());assert(QqtTrapSpeedBalance::Destroy(t1,nullptr,1)==t1&&destroys==1&&QqtTrapSpeedBalance::debts.empty());speedDelta=0;
    const unsigned before=originalAttributes;Apply(t1,nullptr,"Other",&minus,self.data());Undo(t1,nullptr,"Other",&plus,self.data());assert(originalAttributes==before+2);
    const int minimum=(-2147483647-1),maximum=2147483647,one=1;Apply(t1,nullptr,"SpeedDel",&minimum,self.data());Undo(t1,nullptr,"SpeedDel",&maximum,self.data());Undo(t1,nullptr,"SpeedDel",&one,self.data());assert(speedDelta==0&&QqtTrapSpeedBalance::debts.empty());
    std::cout<<"PASS C28 missing-apply duplicate-undo stacked-traps duplicate-apply player/stats replacement init/destroy reuse passthrough INT_MIN balance\n";
    Field<int>(layer,0x12)=1201;Field<uint32_t>(game.data(),0x10)=77;Field<void*>(obstacle,0x34)=actors;Field<int>(element.data(),4)=12004;Field<short>(element.data(),8)=5;Field<short>(element.data(),10)=5;
    std::array<unsigned char,0x40> head{},node{};std::array<void*,2> edges{};Field<void*>(bombs,0x18)=head.data();Field<unsigned>(bombs,0x20)=1;Field<void*>(head.data(),0)=node.data();Field<void*>(node.data(),0)=head.data();Field<void*>(node.data(),0x10)=bubble.data();Field<void*>(node.data(),0x18)=edges.data();Field<void*>(node.data(),0x1c)=edges.data()+1;Field<void*>(node.data(),0x20)=edges.data()+2;
    QqtHeroBarrelChain::Move(obstacle,nullptr,element.data(),5,6,200,7);assert(rebuilds==1&&QqtHeroBarrelChain::moving.size()==1&&Field<void*>(node.data(),0x1c)==edges.data());
    const short positions[][2]={{5,2},{8,5},{5,8},{2,5}};
    for(unsigned char direction=0;direction<4;++direction){Field<short>(bubble.data(),0x28)=positions[direction][0];Field<short>(bubble.data(),0x2a)=positions[direction][1];assert(QqtHeroBarrelChain::FlameReach(bombs,nullptr,bubble.data(),direction)==2);}
    assert(QqtHeroBarrelChain::FlameReach(bombs,nullptr,bubble.data(),4)==5);assert(QqtHeroBarrelChain::FlameReach(stats.data(),nullptr,bubble.data(),3)==5);
    QqtHeroBarrelChain::Move(obstacle,nullptr,element.data(),5,6,200,7);assert(QqtHeroBarrelChain::moving.size()==1);
    Field<int>(element.data(),0xc)=0;QqtHeroBarrelChain::ExpandChain(bombs,nullptr,reinterpret_cast<void*>(1),reinterpret_cast<void*>(2),reinterpret_cast<void*>(3),reinterpret_cast<void*>(4));assert(expands==1&&QqtHeroBarrelChain::moving.empty()&&rebuilds==3);assert(QqtHeroBarrelChain::FlameReach(bombs,nullptr,bubble.data(),3)==5);
    QqtHeroBarrelChain::Move(obstacle,nullptr,element.data(),5,7,200,7);assert(QqtHeroBarrelChain::moving.size()==1);++Field<uint32_t>(game.data(),0x10);QqtHeroBarrelChain::Retire(game.data());assert(QqtHeroBarrelChain::moving.empty());
    QqtHeroBarrelChain::Move(obstacle,nullptr,element.data(),5,8,200,7);assert(QqtHeroBarrelChain::moving.size()==1);for(auto& cell:cells)if(cell.object==element.data())cell.object=nullptr;QqtHeroBarrelChain::Retire(game.data());assert(QqtHeroBarrelChain::moving.empty());
    Field<void*>(node.data(),0x1c)=edges.data()+1;Field<void*>(node.data(),0x20)=edges.data();assert(!QqtHeroBarrelChain::Rebuild(bombs)&&Field<void*>(node.data(),0x1c)==edges.data()+1);
    Field<int>(layer,0x12)=112;assert(QqtHeroBarrelChain::HeroGame()==nullptr);
    std::cout<<"PASS C30 native-forwarding/rebuild-before-chain four-directions duplicate-move stop/release epoch/destruction malformed-vector preflight map/manager scope\n";
    std::cout<<"PASS 17 patch-site mismatches and 17 injected install failures rollback; all three idempotent installs\n";
    for(auto page:pages)VirtualFree(reinterpret_cast<void*>(page),0,MEM_RELEASE);return 0;
}
'''


DELIVERY_HARNESS = r'''
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <algorithm>
#include <array>
#include <cstdint>
#include <cstring>
#include <cassert>
#include <iostream>
#include <vector>
#include <cstdlib>
static std::array<unsigned char,0x60000> layer;
static std::array<unsigned char,16> emptyVector;
static unsigned visible=0,removed=0;
template<class T> T& field(void* p,unsigned off) { return *reinterpret_cast<T*>(static_cast<unsigned char*>(p)+off); }
static void* __thiscall emptyAt(void*,int,int) { return emptyVector.data(); }
static void* __thiscall nullAt(void*,int,int) { return nullptr; }
static void __thiscall removeObject(void*,void*) { ++removed; }
static void __thiscall show(void*) { ++visible; }
static void unexpected() { std::abort(); }
template<class T> T native(uintptr_t at) {
 if(at==0x5d865c) return reinterpret_cast<T>(reinterpret_cast<uintptr_t>(&nullAt));
 if(at==0x5d3bd3 || at==0x5e59e5 || at==0x5d9b59) return reinterpret_cast<T>(reinterpret_cast<uintptr_t>(&emptyAt));
 if(at==0x5d9a97) return reinterpret_cast<T>(reinterpret_cast<uintptr_t>(&removeObject));
 return reinterpret_cast<T>(reinterpret_cast<uintptr_t>(&unexpected));
}
static void* clientLayer() { return layer.data(); }
static bool inPractice() { return false; }
static bool writeCode(void*,const void*,size_t) { return false; }
struct PyObject {};
static PyObject* buildValue(const char*,...) { return nullptr; }
#include "native/qqt-features/workbook_dispatch_boundaries.h"
#include "native/qqt-features/adventure_notices.h"
#include "native/qqt-features/feature_commands.h"
using namespace qqt_workbook_dispatch;
static std::vector<unsigned char> game(0x6000),actor(0x400),object(0x80);
static void setup() {
 layer.fill(0); std::fill(game.begin(),game.end(),0); std::fill(actor.begin(),actor.end(),0);
 qqt_workbook_dispatch::round={};delivery={};installed=true;qqt_workbook_dispatch::round.game=game.data();qqt_workbook_dispatch::round.dispatcher=game.data()+0x4418;qqt_workbook_dispatch::round.wireID=7;qqt_workbook_dispatch::round.generation=1;qqt_workbook_dispatch::round.managed=true;
 field<void*>(clientLayer(),0x7d4)=qqt_workbook_dispatch::round.game;field<int>(qqt_workbook_dispatch::round.game,8)=1;field<void*>(qqt_workbook_dispatch::round.game,0x4b38)=actor.data();field<uint16_t>(actor.data(),0x328)=9;
 field<uint32_t>(world(),0x3838)=40000;field<unsigned>(clientLayer(),0x44e2c+0x12090)=2;
 delivery.enabled=true;delivery.journal.game=7;
}
static qqt_delivery::Frame epoch(unsigned cursor,unsigned e,unsigned author) { qqt_delivery::Frame f;f.kind=qqt_delivery::Epoch;f.game=7;f.epoch=e;f.author=uint16_t(author);f.cursor=cursor;return f; }
static void accept(const qqt_delivery::Frame& f) {assert(f.valid());deliveryAccept(f);assert(!delivery.fault);}
static void sync() {qqt_delivery::Frame f;f.kind=qqt_delivery::Synchronized;f.game=7;f.epoch=delivery.epoch;f.cursor=delivery.journal.cursor();accept(f);}
static qqt_delivery::Frame target(unsigned cursor,unsigned seq,unsigned count,unsigned slot) {
 qqt_delivery::Frame f;f.kind=qqt_delivery::Target;f.game=7;f.epoch=delivery.epoch;f.author=delivery.authority;f.sequence=seq;f.count=uint16_t(count);f.slot=uint16_t(slot);f.ordinal=uint16_t(slot+1);f.scene=2;f.due=100;f.time=40000;f.row=static_cast<unsigned char>(slot/15);f.col=static_cast<unsigned char>(slot%15);f.cursor=cursor;return f;
}
int main() {
 setup(); accept(epoch(1,1,9));sync();assert(deliveryWriter());
 for(unsigned i=0;i<64;++i)qqt_workbook_dispatch::round.quotas.push_back({2,100,Status::Pending});
 // Out-of-order target records do not apply before the missing cursor.
 auto wire=qqt_delivery::encode(target(2,1,2,0));qqt_delivery::Frame decoded;assert(qqt_delivery::decode(wire.data(),48,decoded));
 for(unsigned size=0;size<48;++size)assert(!qqt_delivery::decode(wire.data(),size,decoded));assert(!qqt_delivery::decode(wire.data(),49,decoded));
 for(unsigned off:{4u,7u,38u,39u}) {auto bad=wire;bad[off]=0xff;assert(!qqt_delivery::decode(bad.data(),48,decoded));}
 auto a=target(2,1,2,0),b=target(3,1,2,1);accept(b);assert(delivery.batches.empty());accept(a);assert(delivery.journal.cursor()==3);
 qqt_delivery::Frame admitted;admitted.kind=qqt_delivery::Accepted;admitted.game=7;admitted.epoch=1;admitted.author=9;admitted.sequence=1;admitted.count=2;admitted.cursor=4;accept(admitted);
 assert(qqt_workbook_dispatch::round.quotas[0].status==Status::Queued && qqt_workbook_dispatch::round.quotas[1].status==Status::Queued);
 assert(deliveryReserved(0,0));accept(a);assert(delivery.journal.cursor()==4);
 auto conflict=a;conflict.scene=3;assert(!delivery.journal.enqueue(conflict));
 auto &t=delivery.batches[a.key()].targets[0];t.physical=Physical::Flying;field<uint32_t>(object.data(),0xc)=2;
 void* methods[10]{};methods[9]=reinterpret_cast<void*>(&show);field<void**>(object.data(),0)=methods;
 deliveryMove(object.data(),0,0);assert(t.physical==Physical::Falling);assert(deliveryLanding(object.data()));assert(t.proof.outcome==qqt_delivery::Created && visible==0);
 // Authority changes retain the actual landing fact; old author cannot write.
 accept(epoch(5,2,10));sync();assert(!deliveryWriter());assert(t.proof.outcome==qqt_delivery::Created);
 field<uint16_t>(actor.data(),0x328)=10;assert(deliveryWriter());
 auto committed=a;committed.kind=qqt_delivery::Committed;committed.epoch=2;committed.outcome=qqt_delivery::Created;committed.cursor=6;accept(committed);assert(visible==1 && qqt_workbook_dispatch::round.quotas[0].status==Status::Landed);
 accept(committed);assert(visible==1);deliveryDestroyed(object.data());assert(t.retirement.kind==qqt_delivery::Retire);
 auto retired=committed;retired.kind=qqt_delivery::Retired;retired.cursor=7;accept(retired);assert(t.retired);
 auto returned=b;returned.kind=qqt_delivery::Committed;returned.epoch=2;returned.outcome=qqt_delivery::Returned;returned.cursor=8;accept(returned);assert(qqt_workbook_dispatch::round.quotas[1].status==Status::Pending);
 accept(returned);assert(delivery.journal.cursor()==8);assert(!deliveryReserved(0,1));
 auto farFrame=epoch(265,3,10);assert(!delivery.journal.enqueue(farFrame));auto stale=epoch(9,1,10);deliveryAccept(stale);assert(delivery.fault);
 // Shared 64 unresolved slots cover multiple batches; 65th cannot admit.
 setup();accept(epoch(1,1,9));sync();for(unsigned i=0;i<64;++i)qqt_workbook_dispatch::round.quotas.push_back({2,100,Status::Pending});
 for(unsigned i=0;i<64;++i)accept(target(i+2,1,64,i));admitted.epoch=1;admitted.author=9;admitted.count=64;admitted.cursor=66;accept(admitted);
 auto extra=target(67,2,1,0);extra.ordinal=0;extra.due=0;extra.row=12;extra.col=14;accept(extra);admitted.sequence=2;admitted.count=1;admitted.cursor=68;deliveryAccept(admitted);assert(delivery.fault);
 // Both private prefixes retain authenticated source and identity constraints.
 for(const char* prefix:{"QQT_PET_SALE|v1|hello","QQT_ROOM_SIGNUP|v1|hello","QQT_COMBINE|v1|hello!"}) {
  std::array<unsigned char,0x500> buf{};auto n=uint16_t(std::strlen(prefix));std::memcpy(buf.data()+4,&n,2);std::memcpy(buf.data()+6,prefix,n);uint32_t id=0x4000;std::memcpy(buf.data()+0x40a,&id,4);
  assert(QqtAdventureNotices::Capture(buf.data()));assert(QqtAdventureNotices::Pop()==prefix);buf[0x406]=1;assert(!QqtAdventureNotices::Capture(buf.data()));buf[0x406]=0;buf[0x40a]=1;assert(!QqtAdventureNotices::Capture(buf.data()));
 }
 for(const char* command:{"/qqt petsell list","/qqt room-signup ready"})assert(QqtFeatureCommands::Allowed(command));
 for(const char* command:{"/qqt petsellx list","/qqt room-signupX","hello","/qqt petsell\nhello"})assert(!QqtFeatureCommands::Allowed(command));
 std::vector<unsigned char> context(0xc600);assert(QqtFeatureCommands::Classify(context.data(),"/qqt petsell list")==0);
 QqtFeatureCommands::sending="/qqt petsell list";assert(QqtFeatureCommands::Classify(context.data(),QqtFeatureCommands::sending)==1);field<uint32_t>(context.data(),0xc5b0)=1;assert(QqtFeatureCommands::Classify(context.data(),QqtFeatureCommands::sending)==-1);QqtFeatureCommands::sending=nullptr;
 std::cout<<"PASS C7-C10 actual header journal reordering/replay/cursor conflicts/shared64/landing before commit/epoch migration/retirement/returned quota; C12 C15 private provenance and control scopes\n";
}
'''


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--compiler', required=True, type=Path)
    parser.add_argument('--powershell', default=shutil.which('pwsh'))
    parser.add_argument('--output', required=True, type=Path)
    parser.add_argument('--qdl-vectors', type=Path)
    parser.add_argument('--client', type=Path, default=ROOT/'build-assets/client-no-tp/Client.exe')
    args = parser.parse_args()
    if not args.powershell: parser.error('PowerShell 7 (pwsh) is required; pass --powershell with its installed path')
    out = args.output.resolve(); out.mkdir(parents=True, exist_ok=True)
    commands = json.loads((out/"commands.json").read_text(encoding="utf-8")) if (out/"commands.json").exists() else []
    def run(name, argv):
        start = time.time()
        result = subprocess.run(list(map(str, argv)), cwd=ROOT, capture_output=True, timeout=120)
        log = out/(str(len(commands)).zfill(3)+'-'+name+'.log'); log.write_bytes(result.stdout+result.stderr)
        commands.append(dict(name=name, argv=list(map(str, argv)), cwd=str(ROOT), exit_code=result.returncode, elapsed_seconds=time.time()-start, log=str(log), sha256=hashlib.sha256(log.read_bytes()).hexdigest()))
        (out/'commands.json').write_text(json.dumps(commands, ensure_ascii=False, indent=2), encoding='utf-8')
        print(name, 'exit', result.returncode, (result.stdout+result.stderr).decode(errors='replace'))
        if result.returncode: raise RuntimeError(name+' failed')
    import pefile
    pe = pefile.PE(str(args.client)); image = pe.get_memory_mapped_image(); base = pe.OPTIONAL_HEADER.ImageBase
    sites = [(a,b,4) for a,b in ((0x7a1bc0,0x5ac4c8),(0x7a1d20,0x5ac4c8),(0x7a1f48,0x5ac4c8),(0x7a1e54,0x5b9fa1),(0x7a35d8,0x5df543),(0x7a3e1c,0x5f96cd),(0x7a3e0c,0x5f945b))]
    sites += [(a,0x5fa37a,5) for a in (0x5fa35d,0x5f994c,0x5fad03)]
    sites += [(0x6042bb,0x5d88d4,5),(0x60e82f,0x5d4937,5)]
    sites += [(a,0x5d476f,5) for a in (0x5d3f49,0x5d444e,0x5d44ac,0x5d450e,0x5d456f)]
    # Ordinary gameplay call sites and producer-layout pins from the C7-C10 header.
    boundary=(ROOT/'native/qqt-features/workbook_dispatch_boundaries.h').read_text()
    for at,target in re.findall(r'\{(0x[0-9a-f]+),(0x[0-9a-f]+),(?:reinterpret_cast|producerReady|stubs)',boundary):
        sites.append((int(at,16),int(target,16),5))
    sites += [(0x7a1a84,0x5a23bc,4),(0x7a1a88,0x5a2544,4)]
    checks=[]
    for address,target,size in sites:
        want=struct.pack('<I',target) if size==4 else b'\xe8'+struct.pack('<I',(target-address-5)&0xffffffff)
        actual=image[address-base:address-base+size]
        checks.append(dict(address=hex(address),expected=want.hex(),actual=actual.hex(),passed=want==actual))
    for at,esc,length in re.findall(r'\{(0x[0-9a-f]+),"([^"]+)",(\d+)\}',boundary):
        want=bytes.fromhex(esc.replace('\\x','')); address=int(at,16)
        assert len(want)==int(length)
        actual=image[address-base:address-base+len(want)]
        checks.append(dict(address=hex(address),expected=want.hex(),actual=actual.hex(),passed=want==actual))
    address=0x5cd05b; want=bytes.fromhex('8b068bceff5024'); actual=image[address-base:address-base+len(want)]
    checks.append(dict(address=hex(address),expected=want.hex(),actual=actual.hex(),passed=want==actual))
    (out/'original-site-checks.json').write_text(json.dumps(dict(client=str(args.client.resolve()),sha256=hashlib.sha256(args.client.read_bytes()).hexdigest(),checks=checks),indent=2),encoding='utf-8')
    assert all(c['passed'] for c in checks), 'original Client.exe site mismatch'
    for relative,prefix in [('native/qqt-features/features.cpp',''),('native/qqt-features-adapted/features.cpp','../qqt-features/')]:
        text=(ROOT/relative).read_text(encoding='utf-8-sig')
        for header,namespace in zip(HEADERS,('QqtForestGrassVisibility','QqtTrapSpeedBalance','QqtHeroBarrelChain')):
            assert text.count('#include "'+prefix+header+'.h"')==1
            assert text.count('if (supported) '+namespace+'::Install();')==1
    # Retarget only absolute external game addresses into detached fixture pages.
    # Actual low addresses can already belong to the test process heap on Windows.
    # No decision, object offset, call signature or patch algorithm is replaced.
    def relocate(text):
        return re.sub(r'0x[0-9a-fA-F]+', lambda m: hex(int(m.group(),16)+0x20000000) if 0x500000 <= int(m.group(),16) < 0x880000 else m.group(), text)
    shadow=out/'fixture-include/native/qqt-features'; shadow.mkdir(parents=True,exist_ok=True)
    for header in HEADERS:
        (shadow/(header+'.h')).write_text(relocate((ROOT/'native/qqt-features'/(header+'.h')).read_text(encoding='utf-8')),encoding='utf-8')
    source=out/'gameplay_fixture.cpp'; source.write_text(relocate(HARNESS),encoding='utf-8')
    exe=out/'gameplay_fixture.exe'
    run('x86-header-compile',[args.compiler,'-std=c++17','-O2','-Wall','-Wextra','-Werror','-static','-iquote',out/'fixture-include',source,'-Wl,--image-base,0x10000000','-Wl,--disable-dynamicbase','-o',exe])
    run('x86-header-acceptance',[exe])
    vectors=args.qdl_vectors or out.parent/'maps/qdl-wire-vectors.json'
    vector_rows=json.loads(vectors.read_text(encoding='utf-8'))
    cross=[]
    fields=dict(kind='Kind',outcome='Outcome',game='GameID',epoch='Epoch',author='AuthorID',count='Count',sequence='Sequence',slot='Slot',ordinal='Ordinal',scene='SceneID',due='DueMS',row='Row',col='Col',cursor='Cursor',time='SceneTimeMS')
    for row in vector_rows:
        values=','.join(str(x) for x in bytes.fromhex(row['hex']))
        cross.append('{qqt_delivery::Bytes bytes{'+values+'};qqt_delivery::Frame decoded;assert(qqt_delivery::decode(bytes.data(),bytes.size(),decoded));assert(qqt_delivery::encode(decoded)==bytes);')
        cross.extend('assert(decoded.'+field+'=='+str(row['receipt'][name])+');' for field,name in fields.items())
        cross.append('}')
    delivery_source=out/'delivery_fixture.cpp'; delivery_source.write_text(DELIVERY_HARNESS.replace('int main() {','int main() {\n'+'\n'.join(cross)),encoding='utf-8')
    delivery_exe=out/'delivery_fixture.exe'
    run('x86-delivery-compile',[args.compiler,'-std=c++17','-O2','-Wall','-Wextra','-Werror','-Wno-unused-function','-static','-iquote',ROOT,delivery_source,'-o',delivery_exe])
    run('x86-delivery-acceptance',[delivery_exe])
    for variant in ('default','predictor'):
        run('build-'+variant,[r'C:\Users\海豚\.cache\codex-runtimes\codex-primary-runtime\dependencies\native\powershell\pwsh.exe','-NoProfile','-ExecutionPolicy','Bypass','-File',ROOT/'scripts/build-client-features.ps1','-Compiler',args.compiler,'-Variant',variant,'-OutputDirectory',out/variant])
    files=[ROOT/'native/qqt-features'/f'{name}.h' for name in HEADERS]+[ROOT/'native/qqt-features/features.cpp',ROOT/'native/qqt-features-adapted/features.cpp',Path(__file__).resolve(),exe,out/'default/qqtfeatures.pyd',out/'predictor/qqtfeatures.pyd']
    files += [ROOT/'native/qqt-features'/name for name in ('workbook_dispatch_boundaries.h','workbook_delivery_protocol.h','workbook_delivery_native.h','adventure_notices.h','feature_commands.h')]
    files += [delivery_exe,vectors]
    result=dict(status='passed',go_qdl_vectors=len(vector_rows),original_site_checks=len(checks),scope='Compiled production C26/C28/C30 header decisions, with only absolute external addresses relocated by +0x20000000, against synthetic x86 objects and native-call stand-ins; C26/C28/C30 17 exact original patch sites plus C7-C10 ordinary call/layout boundaries verified; actual C7-C10 headers tested for journal, shared 64 admission, landing evidence, host migration and retirement; C12/C15 provenance and controls tested; both production variants built. Not a full Client.exe scene or GPU/online test.',commands=commands,files=[dict(path=str(p),sha256=hashlib.sha256(p.read_bytes()).hexdigest()) for p in files],limits=['Original draw/collision/attribute callbacks are explicit stand-ins in this fixture.','Full real match/render/network behavior remains unverified.','C6 archived candidate contains tests only and does not fix complete hero mode.'])
    (out/'result.json').write_text(json.dumps(result,ensure_ascii=False,indent=2),encoding='utf-8')
    print('PASS evening native candidate acceptance')

if __name__=='__main__': main()
