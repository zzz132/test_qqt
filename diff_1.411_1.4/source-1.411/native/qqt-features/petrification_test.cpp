#include <cassert>
#include <cstdio>
#include "petrification_native.h"
#include "petrification_events.h"
#include "adventure_notices.h"

using namespace QqtPetrification;
static const std::string nonce(32,'a');
static std::string arm="QQT_PETRIFY|A|"+nonce+"|77|511";
static std::string frame(uint64_t tick,const char* rows) {return "QQT_PETRIFY|F|"+nonce+"|77|511|"+std::to_string(tick)+rows;}
static void clockAt(uint64_t server,DWORD local) {
    Sync(local);Control("QQT_PETRIFY|S|"+std::to_string(local)+"|"+std::to_string(server),local);
}
static void clockTests() {
    Reset();assert(Sync(99)=="/qqt petrify sync 99 3");assert(Control(arm,100));clockAt(100000,100);
    assert(Control(frame(100000,"|1,2,30001,103000,108000,140,100"),100));
    uint64_t now=0;auto s=Get(now,3099);assert(now==102999&&Phase(s.casts[0],now)==1);
    s=Get(now,3100);assert(Phase(s.casts[0],now)==2);
    s=Get(now,8100);assert(Phase(s.casts[0],now)==0);
    // Delayed/duplicate full snapshots cannot restart or extend a cast.
    Control(frame(99999,"|2,2,30001,103000,109000,140,100"),200);
    s=Get(now,200);assert(s.casts[0].sequence==1&&s.casts[0].end==108000);
    Control(frame(100001,"|2,2,30001,103000,108000,140,100|3,2,30001,103000,108000,140,100"),200);
    s=Get(now,200);assert(s.snapshot==100000);
    Cancel();Control(frame(100002,"|1,2,30001,103000,108000,140,100"),200);
    s=Get(now,200);assert(!s.casts[0].sequence);
    // A different stage must ARM before it may supply state.
    Control("QQT_PETRIFY|F|"+std::string(32,'b')+"|78|513|200000",200);
    s=Get(now,200);assert(s.game==77);
    // Local tick wrap is not a five-second pause or a backward jump.
    Reset();clockAt(100000,0xfffffff0);Get(now,0x20);assert(now==100048);
    // The fallback anchor must advance even before a successful clock probe.
    Reset();Control(arm,100);Control(frame(100000,"|1,2,30001,103000,108000,140,100"),100);
    s=Get(now,8100);assert(now==108000&&Phase(s.casts[0],now)==0);
    // Separate receivers with different local clock origins and latencies
    // still cross the same measured server deadline, not receive+3000ms.
    for(const auto local: {DWORD(100),DWORD(200000)}) {
        Reset();Control(arm,local);clockAt(100000,local);
        Control(frame(100010,"|1,2,30001,103000,140,100"),local+500);
        s=Get(now,local+3000);assert(Phase(s.casts[0],now)==2&&now==103000);
    }
}
static void authenticatedReceiverTests() {
    Reset();unsigned char data[1100]={};const uint16_t length=uint16_t(arm.size());
    std::memcpy(data+4,&length,2);std::memcpy(data+6,arm.data(),arm.size());
    uint32_t source=1000001,identity=0x4000;
    std::memcpy(data+0x406,&source,4);std::memcpy(data+0x40a,&identity,4);
    assert(!QqtAdventureNotices::Capture(data)&&!Armed(77,511));
    source=0;identity=0;std::memcpy(data+0x406,&source,4);std::memcpy(data+0x40a,&identity,4);
    assert(!QqtAdventureNotices::Capture(data)&&!Armed(77,511));
    identity=0x4000;std::memcpy(data+0x40a,&identity,4);
    assert(QqtAdventureNotices::Capture(data)&&Armed(77,511));
    assert(QqtAdventureNotices::Pop().empty()); // control is never public UI chat
    const uint16_t oversized=501;std::memcpy(data+4,&oversized,2);
    assert(QqtAdventureNotices::Capture(data)); // malformed controls stay private
}
static unsigned char layer[0x57000],game[0x5000],actor[0x800],sprite[0x340],control[32],normal[8],stone[8],dead[8];
static void* roster[2];static void* tables[3][14];static unsigned entries=0,recoveries=0;
static int __thiscall normalID(void*){return 2;}
static int __thiscall stoneID(void*){return 11;}
static int terminalID=8;
static int __thiscall deadID(void*){return terminalID;}
static void __thiscall enterStub(void* c){++entries;QqtPetrificationNative::Field<void*>(c,4)=stone;}
static void __thiscall recoverStub(void* p){
 using namespace QqtPetrificationNative;
 ++recoveries;Field<void*>(Field<void*>(p,0x36c),4)=normal;Field<int>(Field<void*>(p,0x31c),0x268)=1;
}
static void __thiscall actionStub(void* s,int a,int){QqtPetrificationNative::Field<int>(s,0x268)=a;}
static void __thiscall directionStub(void* s,int d){QqtPetrificationNative::Field<int>(s,0x26c)=d;}
static void nativeTests() {
    using namespace QqtPetrificationNative;
    tables[0][13]=reinterpret_cast<void*>(&normalID);tables[1][13]=reinterpret_cast<void*>(&stoneID);tables[2][13]=reinterpret_cast<void*>(&deadID);
    Field<void**>(normal,0)=tables[0];Field<void**>(stone,0)=tables[1];Field<void**>(dead,0)=tables[2];
    Field<void*>(layer,0x7d4)=game;Field<uint32_t>(game,0x14)=77;Field<uint32_t>(game,0x18)=511;
    Field<int>(game,8)=1;
    roster[0]=actor;Field<void**>(game,0x264c)=roster;Field<void**>(game,0x2650)=roster+1;
    Field<uint16_t>(actor,0x328)=2;Field<void*>(actor,0x31c)=sprite;Field<void*>(actor,0x36c)=control;Field<void*>(control,4)=normal;
    Field<int>(sprite,0x26c)=90;
    Field<int>(sprite,0x260)=340;Field<int>(sprite,0x264)=300;
    Field<float>(actor,0x338)=330;Field<float>(actor,0x33c)=270;
    Field<void*>(game,0x4b34)=actor;
    enter=enterStub;recover=recoverStub;setAction=actionStub;setDirection=directionStub;
    Reset();Control(arm);const DWORD local=GetTickCount();clockAt(104000,local);
    Control(frame(104000,"|1,2,30001,103000,108000,140,100"),local);
    Tick(layer,game,true);assert(entries==1&&Status(actor)==11&&Frozen(sprite));
    Field<float>(actor,0x338)=300;Field<int>(sprite,0x260)=300;Field<int>(sprite,0x268)=1;
    Tick(layer,game,true);assert(Field<float>(actor,0x338)==330&&Field<float>(actor,0x33c)==270&&Field<int>(sprite,0x260)==340&&Field<int>(sprite,0x264)==300&&Field<int>(sprite,0x268)==3);
    assert(FreezeReport(layer,game,true).find(" 1 330 270")!=std::string::npos);
    // Every peer accepts the target's one confirmed position, not the old
    // movement/spawn coordinates. Updates cannot locally restart the cast.
    Control("QQT_PETRIFY|F2|"+nonce+"|77|511|104001|1,2,30001,103000,342,301,1",local);
    Tick(layer,game,true);assert(Field<float>(actor,0x338)==342&&Field<float>(actor,0x33c)==301&&Field<int>(sprite,0x260)==352&&Field<int>(sprite,0x264)==331);
    assert(FreezeReport(layer,game,true).empty());
    unsigned short target=2;assert(BlockBubble(game,&target));
    // Complete empty snapshot cancels once and restores the pre-stone facing.
    Control(frame(104002,""),local);Tick(layer,game,true);
    assert(recoveries==1&&Status(actor)==2&&!Frozen(sprite)&&Field<int>(sprite,0x26c)==90);
    Tick(layer,game,true);assert(recoveries==1);
    Control(frame(104003,"|2,2,30001,103000,108000,140,100"),local);Tick(layer,game,true);assert(entries==2);
    Field<void*>(control,4)=dead;Control(frame(104004,""),local);Tick(layer,game,true);
    assert(recoveries==1&&Status(actor)==8); // never resurrect a dead target
    terminalID=5; // trapped in a normal bubble must also win over stone
    Control(frame(104005,"|3,2,30001,103000,108000,140,100"),local);Tick(layer,game,true);
    assert(entries==2&&recoveries==1&&Status(actor)==5&&!Frozen(sprite));
    Field<void*>(control,4)=normal;
    Control(frame(104006,"|4,2,30001,103000,108000,140,100"),local);Tick(layer,game,true);
    assert(entries==3);
    Field<void*>(control,4)=normal; // another native path recovered control first
    Control(frame(104007,""),local);Tick(layer,game,true);
    assert(Field<int>(sprite,0x268)==1&&recoveries==2); // clear residual stone action/flags
    Control(frame(104008,"|5,2,30001,103000,108000,140,100"),local);Tick(layer,game,true);
    Field<int>(game,8)=2;Tick(layer,game,true);
    assert(recoveries==3&&Status(actor)==2&&View(layer,game,true).empty());
    Field<void*>(layer,0x7d4)=nullptr;Tick(layer,game,true);assert(!scene); // no stale actor access
}

static unsigned reliableReports=0;
static bool reliableStub(void* l,void* body){
 assert(l==layer);uint16_t id=0,skill=0;std::memcpy(&id,body,2);std::memcpy(&skill,static_cast<unsigned char*>(body)+10,2);
 assert(id==2&&skill==2);++reliableReports;return true;
}
static void nativeEventTests(){
 using namespace QqtPetrificationNative;
 namespace E=QqtPetrificationEvents;
 Reset();Control(arm);const DWORD local=GetTickCount();clockAt(100000,local);
 Field<void*>(layer,0x7d4)=game;Field<int>(game,8)=1;
 Field<void*>(game,0x4b34)=actor;Field<void*>(game,0x4b40)=actor;
 Field<void*>(control,4)=normal;roster[0]=actor;Field<void**>(game,0x2650)=roster+1;
 E::installed=true;E::send=&reliableStub;
 unsigned char body[13]={};uint16_t target=2,skill=2;uint32_t cast=1000;
 std::memcpy(body,&target,2);std::memcpy(body+2,&cast,4);std::memcpy(body+10,&skill,2);
 // A one-player scene is sufficient: no peer table or recipient is consulted.
 E::ObserveSkill(layer,game,0x1169,body);E::Tick(layer,game);assert(reliableReports==1);
 E::ObserveSkill(layer,game,0x1169,body);E::Tick(layer,game);assert(reliableReports==1);
 Field<void*>(game,0x4b40)=nullptr;cast=2000;std::memcpy(body+2,&cast,4);
 E::ObserveSkill(layer,game,0x1169,body);E::Tick(layer,game);assert(reliableReports==1);
 Field<void*>(game,0x4b40)=actor;
 // No native speech was delivered: the authoritative warning supplies it once.
 Control(frame(100001,"|1,2,30001,103000,108000,140,100"),local);
 E::Tick(layer,game);assert(!E::PopTalk(layer,game).empty());E::Tick(layer,game);assert(E::PopTalk(layer,game).empty());
 assert(E::fallbackTalk==1&&E::Diagnostic(layer,game).find("/qqt petrify diag ")==0);
 // A late raw speech for this same Boss must not make a second blue label.
 unsigned char boss[0x800]={};Field<uint16_t>(boss,0x328)=30001;roster[1]=boss;Field<void**>(game,0x2650)=roster+2;
 unsigned char talk[10]={};uint16_t bossID=30001,length=6;
 std::memcpy(talk,&bossID,2);std::memcpy(talk+2,&length,2);
 const unsigned char words[]={0xca,0xaf,0xbb,0xaf,0xb2,0xa8};std::memcpy(talk+4,words,6);
 E::ObserveTalk(layer,game,0x116a,talk,GetTickCount());assert(E::PopTalk(layer,game).empty());
 E::lastTalkAt=GetTickCount()-4000;E::ObserveTalk(layer,game,0x116a,talk,GetTickCount());assert(!E::PopTalk(layer,game).empty()&&E::nativeTalk==1);
 Field<int>(game,8)=2;E::ObserveSkill(layer,game,0x1169,body);E::Tick(layer,game);assert(E::PopTalk(layer,game).empty()&&reliableReports==1);
 Field<void*>(layer,0x7d4)=nullptr;
}
static unsigned normalizedReports=0;
static std::array<unsigned char,13> expectedReport{};
static bool normalizedReportStub(void* l,void* body){
 assert(l==layer&&body);
 assert(!std::memcmp(body,expectedReport.data(),expectedReport.size()));
 ++normalizedReports;return true;
}
static void inheritedItemReportTests(){
 using namespace QqtPetrificationNative;
 namespace E=QqtPetrificationEvents;
 unsigned char other[0x800]={};
 // The second page catches any attempt to copy inherited scene-item records:
 // the observer is allowed to read only the thirteen-byte skill header.
 auto* pages=static_cast<unsigned char*>(VirtualAlloc(nullptr,8192,MEM_COMMIT|MEM_RESERVE,PAGE_READWRITE));
 assert(pages);DWORD old=0;
 assert(VirtualProtect(pages+4096,4096,PAGE_NOACCESS,&old));
 auto* body=pages+4096-expectedReport.size();
 unsigned cases=0;
 for(const auto ids:{std::array<uint16_t,2>{1,2},{9,400},{152,399},{19998,19999}})
 for(const uint32_t map:{511u,212u})for(const unsigned players:{1u,2u})
 for(unsigned targetIndex=0;targetIndex<players;++targetIndex)for(const unsigned char count:{0,5}){
  const uint16_t target=ids[targetIndex];
  Reset();Control("QQT_PETRIFY|A|"+nonce+"|77|"+std::to_string(map));
  clockAt(100000,GetTickCount());
  Field<void*>(layer,0x7d4)=game;Field<int>(game,8)=1;
  Field<uint32_t>(game,0x14)=77;Field<uint32_t>(game,0x18)=map;
  Field<void*>(game,0x4b34)=actor;Field<void*>(game,0x4b40)=actor;
  Field<uint16_t>(actor,0x328)=ids[0];Field<uint16_t>(other,0x328)=ids[1];
  roster[0]=actor;roster[1]=other;Field<void**>(game,0x2650)=roster+players;
  E::installed=true;E::nonce.clear();E::send=&normalizedReportStub;
  normalizedReports=0;expectedReport={};
  const uint16_t skill=2;const uint32_t cast=31000;
  std::memcpy(expectedReport.data(),&target,2);
  std::memcpy(expectedReport.data()+2,&cast,4);
  std::memcpy(expectedReport.data()+10,&skill,2);
  std::memcpy(body,expectedReport.data(),expectedReport.size());body[12]=count;
  std::array<unsigned char,13> original{};std::memcpy(original.data(),body,original.size());
  E::ObserveSkill(layer,game,0x1169,body);E::Tick(layer,game);
  assert(normalizedReports==1&&E::observed==1&&E::reported==1);
  assert(!std::memcmp(body,original.data(),original.size())); // native callback's input is untouched
  body[12]=count?0:5; // the native broadcast and normalized mirror are the same cast
  E::ObserveSkill(layer,game,0x1169,body);E::Tick(layer,game);
  assert(normalizedReports==1&&E::observed==1);
  uint32_t next=cast+30000;std::memcpy(body+2,&next,4);body[12]=5;
  Field<void*>(game,0x4b40)=nullptr;
  E::ObserveSkill(layer,game,0x1169,body);E::Tick(layer,game);
  assert(normalizedReports==1);
  Field<void*>(game,0x4b40)=actor;
  std::memcpy(expectedReport.data()+2,&next,4);
  E::ObserveSkill(layer,game,0x1169,body);
  assert(E::observed==2);
  Field<void*>(game,0x4b40)=nullptr;E::Tick(layer,game);
  Field<void*>(game,0x4b40)=actor;E::Tick(layer,game);
  assert(normalizedReports==1); // handoff cannot replay an old pending report
  ++cases;
 }
 assert(cases==48);VirtualFree(pages,0,MEM_RELEASE);
 Field<void*>(layer,0x7d4)=nullptr;
 std::printf("PASS %u solo/multiplayer inherited-item report cases, header-only reads, dedup and owner handoff\n",cases);
}
static void coordinateRegressionTests() {
 using namespace QqtPetrificationNative;
 static unsigned char peerActor[0x800]={};
 unsigned cases=0;
 for(const auto ids:{std::array<uint16_t,2>{2,1},{400,152},{19999,399}})
 for(unsigned map:{511u,212u})for(unsigned participants:{1u,2u})for(bool localTarget:{true,false}) {
  if(participants==1&&!localTarget)continue;
  for(const auto point:{std::array<int,2>{20,20},{580,20},{20,500},{185,490}}) {
   Reset();runtime={};scene=nullptr;sceneNonce.clear();
   Field<void*>(layer,0x7d4)=game;Field<unsigned char>(layer,0x56f04)=0;
   Field<int>(game,8)=1;Field<uint32_t>(game,0x14)=77;Field<uint32_t>(game,0x18)=map;
   roster[0]=actor;roster[1]=peerActor;Field<void**>(game,0x264c)=roster;Field<void**>(game,0x2650)=roster+participants;
   Field<uint16_t>(actor,0x328)=ids[0];Field<uint16_t>(peerActor,0x328)=ids[1];
   Field<void*>(actor,0x31c)=sprite;Field<void*>(actor,0x36c)=control;Field<void*>(control,4)=normal;
   Field<void*>(game,0x4b34)=localTarget?actor:peerActor;
   Field<float>(actor,0x338)=float(point[0]);Field<float>(actor,0x33c)=float(point[1]);
   Field<int>(sprite,0x260)=point[0]+10;Field<int>(sprite,0x264)=point[1]+30;
   const std::string scope="|"+nonce+"|77|"+std::to_string(map);
   const DWORD tick=GetTickCount();Control("QQT_PETRIFY|A"+scope,tick);clockAt(104000,tick);
   const std::string cast="1,"+std::to_string(ids[0])+",30001,103000,";
   Control("QQT_PETRIFY|F"+scope+"|104000|"+cast+"108000,20,20",tick);
   Tick(layer,game,true);
   assert(Status(actor)==11&&Frozen(sprite)&&BlockBubble(game,&ids[0]));
   assert(Field<float>(actor,0x338)==point[0]&&Field<float>(actor,0x33c)==point[1]);
   assert(Field<int>(sprite,0x260)==point[0]+10&&Field<int>(sprite,0x264)==point[1]+30);
   const auto report=FreezeReport(layer,game,true);
   assert(localTarget?report.find(" 1 "+std::to_string(point[0])+" "+std::to_string(point[1]))!=std::string::npos:report.empty());
   // The target's echoed coordinate is simulation space on every receiver.
   Control("QQT_PETRIFY|F2"+scope+"|104001|"+cast+std::to_string(point[0])+","+std::to_string(point[1])+",1",tick);
   for(unsigned frameIndex=0;frameIndex<8;++frameIndex) {
    Field<int>(sprite,0x260)=point[0]+10;Field<int>(sprite,0x264)=point[1]+30;
    Tick(layer,game,true);
    assert(Field<float>(actor,0x338)==point[0]&&Field<float>(actor,0x33c)==point[1]);
    assert(Field<int>(sprite,0x260)==point[0]+10&&Field<int>(sprite,0x264)==point[1]+30);
   }
   clockAt(108001,tick);Tick(layer,game,true);
   assert(Status(actor)==2&&!Frozen(sprite)&&!BlockBubble(game,&ids[0])&&Field<int>(sprite,0x268)==1);
   assert(Field<float>(actor,0x338)==point[0]&&Field<float>(actor,0x33c)==point[1]);
   assert(Field<int>(sprite,0x260)==point[0]+10&&Field<int>(sprite,0x264)==point[1]+30);
   ++cases;
  }
 }
 Field<void*>(layer,0x7d4)=nullptr;
 std::printf("PASS %u solo/multiplayer map-edge coordinate and recovery cases\n",cases);
}
static std::vector<uint16_t> wideReports;
static bool wideReportStub(void* l,void* body){
 assert(l==layer);uint16_t id=0,skill=0;
 std::memcpy(&id,body,2);std::memcpy(&skill,static_cast<unsigned char*>(body)+10,2);
 assert(HumanPlayer(id)&&skill==2&&static_cast<unsigned char*>(body)[12]==0);
 wideReports.push_back(id);return true;
}
static void onlineIdentityTests(){
 using namespace QqtPetrificationNative;
 namespace E=QqtPetrificationEvents;
 const std::array<uint16_t,8> ids={1,8,9,152,399,400,19998,19999};
 static unsigned char actors[8][0x800]={},sprites[8][0x340]={},controls[8][32]={};
 static void* players[8];
 Reset();runtime={};scene=nullptr;sceneNonce.clear();wideReports.clear();E::nonce.clear();
 Field<void*>(layer,0x7d4)=game;Field<int>(game,8)=1;
 Field<uint32_t>(game,0x14)=77;Field<uint32_t>(game,0x18)=511;
 Field<void**>(game,0x264c)=players;Field<void**>(game,0x2650)=players+8;
 Field<void*>(game,0x4b34)=actors[5];Field<void*>(game,0x4b40)=actors[5];
 for(unsigned i=0;i<8;++i){
  players[i]=actors[i];Field<uint16_t>(actors[i],0x328)=ids[i];
  Field<void*>(actors[i],0x31c)=sprites[i];Field<void*>(actors[i],0x36c)=controls[i];Field<void*>(controls[i],4)=normal;
  Field<float>(actors[i],0x338)=float(20+40*i);Field<float>(actors[i],0x33c)=100;
  Field<int>(sprites[i],0x260)=30+40*i;Field<int>(sprites[i],0x264)=130;
  Field<int>(sprites[i],0x26c)=90;Field<int>(sprites[i],0x268)=1;
 }
 const DWORD tick=GetTickCount();Control(arm,tick);clockAt(100000,tick);
 E::installed=true;E::send=wideReportStub;
 for(unsigned i=0;i<8;++i){
  unsigned char body[13]={};const uint16_t skill=2;const uint32_t nativeTick=31000+i;
  std::memcpy(body,&ids[i],2);std::memcpy(body+2,&nativeTick,4);std::memcpy(body+10,&skill,2);body[12]=5;
  E::ObserveSkill(layer,game,0x1169,body);E::ObserveSkill(layer,game,0x1169,body);
 }
 E::Tick(layer,game);assert(E::observed==8&&E::reported==8&&wideReports.size()==8);
 for(const auto id:ids)assert(std::count(wideReports.begin(),wideReports.end(),id)==1);
 // A free report slot must never admit an NPC or an absent human identity.
 for(uint16_t id:{uint16_t(0),uint16_t(401),uint16_t(20000),uint16_t(30001),uint16_t(65535)}){
  unsigned char body[13]={};uint16_t skill=2;std::memcpy(body,&id,2);std::memcpy(body+10,&skill,2);
  E::ObserveSkill(layer,game,0x1169,body);
 }
 assert(E::observed==8);
 auto rows=[&](bool reverse,uint64_t start=103000){
  std::string text;
  for(unsigned n=0;n<8;++n){const unsigned i=reverse?7-n:n;text+="|"+std::to_string(i+1)+","+std::to_string(ids[i])+",30001,"+std::to_string(start)+",20,20,0";}
  return text;
 };
 const std::string prefix="QQT_PETRIFY|F2|"+nonce+"|77|511|";
 Control(prefix+"100000"+rows(false),tick);E::Tick(layer,game);
 assert(!E::PopTalk(layer,game).empty()&&E::fallbackTalk==1);
 Control(prefix+"100001"+rows(true),tick);E::Tick(layer,game);
 assert(E::PopTalk(layer,game).empty()&&E::fallbackTalk==1);
 const unsigned entered=entries,recovered=recoveries;
 clockAt(104000,tick);Tick(layer,game,true);assert(entries==entered+8&&appliedCount==8);
 for(unsigned i=0;i<8;++i){assert(Status(actors[i])==11&&Frozen(sprites[i])&&BlockBubble(game,&ids[i]));}
 assert(FreezeReport(layer,game,true).find(" 6 220 100")!=std::string::npos);
 for(unsigned i=0;i<8;++i){
  Field<float>(actors[i],0x338)=900;Field<float>(actors[i],0x33c)=900;
  Field<int>(sprites[i],0x260)=910;Field<int>(sprites[i],0x264)=930;
  Field<uint32_t>(controls[i],8)=7;
 }
 Control(prefix+"104001"+rows(false),tick);Tick(layer,game,true);
 assert(entries==entered+8&&recoveries==recovered); // row order cannot restart or release a cast
 for(unsigned i=0;i<8;++i){
  assert(Field<float>(actors[i],0x338)==20+40*i&&Field<float>(actors[i],0x33c)==100);
  assert(Field<int>(sprites[i],0x260)==30+40*int(i)&&Field<int>(sprites[i],0x264)==130);
  assert(Field<uint32_t>(controls[i],8)==0);
 }
 Control(prefix+"104002|6,400,30001,103000,185,490,1",tick);Tick(layer,game,true);
 assert(recoveries==recovered+7&&Frozen(sprites[5])&&FreezeReport(layer,game,true).empty());
 assert(Field<float>(actors[5],0x338)==185&&Field<float>(actors[5],0x33c)==490);
 assert(Field<int>(sprites[5],0x260)==195&&Field<int>(sprites[5],0x264)==520);
 clockAt(108001,tick);Tick(layer,game,true);
 assert(recoveries==recovered+8);
 for(unsigned i=0;i<8;++i)assert(Status(actors[i])==2&&!Frozen(sprites[i])&&!BlockBubble(game,&ids[i]));
 // Invalid wire identities reject the entire snapshot without replacing state.
 for(uint32_t id:{0u,20000u,30001u,65535u,65536u}){
  Control(prefix+"108002|9,"+std::to_string(id)+",30001,109000,20,20,0",tick);
  uint64_t now=0;assert(Get(now,tick).snapshot==104002);
 }
 // Reuse the slots after expiry, then cancel by actor identity (not slot index).
 Control(prefix+"108003"+rows(true,109000),tick);clockAt(110000,tick);Tick(layer,game,true);
 assert(appliedCount==16);QqtPetrificationNative::Cancel(layer,game,true);
 for(unsigned i=0;i<8;++i)assert(Status(actors[i])==2&&!Frozen(sprites[i]));
 // Trap/death remains authoritative for a large ID; match completion recovers
 // the living statue by its identity even when it occupies a different slot.
 const std::string nextNonce(32,'b');Control("QQT_PETRIFY|A|"+nextNonce+"|77|511",tick);clockAt(120000,tick);
 Control("QQT_PETRIFY|F2|"+nextNonce+"|77|511|120000|9,400,30001,119000,185,490,0",tick);
 terminalID=5;Field<void*>(controls[5],4)=dead;Tick(layer,game,true);Tick(layer,game,true);
 assert(Status(actors[5])==5&&!Frozen(sprites[5])&&skippedCount==1&&appliedCount==0);
 Field<void*>(controls[5],4)=normal;Tick(layer,game,true);assert(Status(actors[5])==11&&Frozen(sprites[5]));
 Field<int>(game,8)=2;Tick(layer,game,true);
 assert(Status(actors[5])==2&&!Frozen(sprites[5])&&FreezeReport(layer,game,true).empty());
 Field<void*>(layer,0x7d4)=nullptr;
 std::puts("PASS eight simultaneous online IDs 1/8/9/152/399/400/19998/19999: reports, reordering, freeze, expiry, cancellation, trap priority, match end and invalid identities");
}

static unsigned char sliding[8];static void* slideTable[14];static unsigned slides=0;
static int __thiscall slideID(void*){return 3;}
static void __thiscall slideStub(void* c,int direction){
 using namespace QqtPetrificationNative;++slides;
 Field<void*>(c,4)=sliding;assert(Field<unsigned char>(actor,0x3b7)==1);
 Field<unsigned char>(actor,0x3b4)=static_cast<unsigned char>(direction);Field<unsigned char>(actor,0x3b8)=2;
}
static void nativeSlideTests(){
 using namespace QqtPetrificationNative;
 slideTable[13]=reinterpret_cast<void*>(&slideID);Field<void**>(sliding,0)=slideTable;startSlide=slideStub;
 auto setup=[](unsigned map,uint16_t id){
  Reset();runtime={};scene=nullptr;sceneNonce.clear();
  Field<void*>(layer,0x7d4)=game;Field<unsigned char>(layer,0x56f04)=0;Field<int>(game,8)=1;
  Field<uint32_t>(game,0x10)=810129515;Field<uint32_t>(game,0x14)=77;Field<uint32_t>(game,0x18)=map;
  Field<void*>(game,0x4b34)=actor;Field<void*>(game,0x4b38)=actor;
  roster[0]=actor;Field<void**>(game,0x264c)=roster;Field<void**>(game,0x2650)=roster+1;
  Field<uint16_t>(actor,0x328)=id;Field<void*>(actor,0x31c)=sprite;Field<void*>(actor,0x36c)=control;Field<void*>(control,4)=normal;
  Field<float>(actor,0x338)=400;Field<float>(actor,0x33c)=400;
  Field<int>(sprite,0x260)=410;Field<int>(sprite,0x264)=430;Field<int>(sprite,0x268)=1;
 };
 unsigned cases=0;
 for(unsigned map:{511u,212u,513u,910u})for(uint16_t id:{uint16_t(9),uint16_t(400),uint16_t(19999)})for(unsigned facing=0;facing<4;++facing)for(unsigned participants:{1u,2u})for(bool localTarget:{true,false}){
  if(participants==1&&!localTarget)continue;
  setup(map,id);static unsigned char viewer[0x800]={};Field<uint16_t>(viewer,0x328)=2;roster[1]=viewer;
  Field<void**>(game,0x2650)=roster+participants;Field<void*>(game,0x4b38)=localTarget?actor:viewer;Field<void*>(game,0x4b34)=localTarget?actor:viewer;const DWORD tick=GetTickCount();const auto scope="|"+nonce+"|77|"+std::to_string(map);
  Control("QQT_PETRIFY|A"+scope,tick);clockAt(103100,tick);
  const auto row="|1,"+std::to_string(id)+",30001,103000,400,400,3,"+std::to_string(facing)+",0,0,0";
  Control("QQT_PETRIFY|F3"+scope+"|103100"+row,tick);Tick(layer,game,true);
  assert(Status(actor)==11&&Frozen(sprite));
  assert(View(layer,game,true).find(",2,20,")!=std::string::npos);
  clockAt(112900,tick);Tick(layer,game,true);assert(Status(actor)==11);
  assert(View(layer,game,true).find(",2,11,")!=std::string::npos);
  const auto before=slides;clockAt(113000,tick);Tick(layer,game,true);
  assert(Status(actor)==3&&slides==before+1&&Field<unsigned char>(actor,0x3b4)==facing&&Frozen(sprite));
  assert(View(layer,game,true).find(",3,10,")!=std::string::npos);
  assert(Field<unsigned char>(actor,0x3b7)==10&&Field<unsigned char>(actor,0x3b8)==2);
  Field<float>(actor,0x338)=440;Field<int>(sprite,0x260)=450;Tick(layer,game,true);
  assert(Field<float>(actor,0x338)==440&&slides==before+1); // no per-frame origin snap
  Field<void*>(control,4)=normal;Field<unsigned char>(actor,0x3b8)=1; // native wall stop
  clockAt(120000,tick);
  for(uint32_t seed:{3652085196u,1454371099u,1621652470u}){
   Field<uint32_t>(game,0x10)=seed;Tick(layer,game,true);
   assert(Status(actor)==2&&Frozen(sprite)&&slides==before+1);
   assert(Field<float>(actor,0x338)==440&&Field<int>(sprite,0x260)==450);
  }
  unsigned short target=id;assert(BlockBubble(game,&target));assert(SlideReport(layer,game,true).empty()!=localTarget);
  const auto recovered=recoveries;clockAt(123000,tick);Tick(layer,game,true);
  assert(!Frozen(sprite)&&Status(actor)==2&&Field<int>(sprite,0x268)==1&&recoveries==recovered+1);
  assert(View(layer,game,true).empty());
  ++cases;
 }
 for(bool rescue:{false,true}){
  setup(511,400);const DWORD tick=GetTickCount();Control(arm,tick);clockAt(104000,tick);
  const std::string row="|1,400,30001,103000,400,400,3,0,0,0,0";
  Control("QQT_PETRIFY|F3|"+nonce+"|77|511|104000"+row,tick);Tick(layer,game,true);
  terminalID=5;Field<void*>(control,4)=dead;Field<int>(sprite,0x268)=6;const auto recovered=recoveries;
  Tick(layer,game,true);assert(Status(actor)==5&&Frozen(sprite)&&Field<int>(sprite,0x268)==6&&SlideReport(layer,game,true).empty());
  if(rescue){
   Field<void*>(control,4)=normal;Field<int>(sprite,0x268)=1;Tick(layer,game,true);assert(!Frozen(sprite));
   Field<uint32_t>(game,0x10)=3652085196u;Tick(layer,game,true);
   assert(Status(actor)==2&&!Frozen(sprite));
  }
  clockAt(123000,tick);Tick(layer,game,true);assert(!Frozen(sprite)&&recoveries==recovered);
  if(!rescue)assert(Status(actor)==5&&Field<int>(sprite,0x268)==6); // expiry reveals native jelly, never rescues
 }

 // Kungfu 10: a skipped cast must remain skipped when its later trap
 // flag arrives after the native controller has already entered a bubble.
 setup(910,400);{
  const DWORD skippedTick=GetTickCount();const auto scope="|"+nonce+"|77|910";
  Control("QQT_PETRIFY|A"+scope,skippedTick);clockAt(104000,skippedTick);
  terminalID=8;Field<void*>(control,4)=dead;
  Control("QQT_PETRIFY|F3"+scope+"|104000|1,400,30001,103000,400,400,3,0,0,0,0",skippedTick);
  Tick(layer,game,true);
  assert(runtime[0].sequence==1&&runtime[0].suppressed&&!runtime[0].applied);
  assert(!runtime[0].actor&&!runtime[0].sprite&&skippedCount==1&&appliedCount==0);
  terminalID=5;Field<int>(sprite,0x268)=6;
  const auto entered=entries,recovered=recoveries;
  Control("QQT_PETRIFY|F3"+scope+"|104001|1,400,30001,103000,400,400,7,0,0,0,0",skippedTick);
  Tick(layer,game,true);
  // Assert lifecycle first: a null-check in the renderer cannot hide reactivation.
  assert(runtime[0].suppressed&&!runtime[0].applied&&!runtime[0].wasTrapped);
  assert(!runtime[0].actor&&!runtime[0].sprite&&appliedCount==0&&skippedCount==1);
  assert(Status(actor)==5&&Field<int>(sprite,0x268)==6&&entries==entered&&recoveries==recovered);
  assert(!Frozen(sprite)&&FrozenRuntime(sprite)==nullptr);
  // Defensive renderer case: an invalid applied slot must not read actor+0x404.
  runtime[0].applied=true;runtime[0].suppressed=false;
  assert(FrozenRuntime(sprite)==nullptr);
  runtime[0]={};
 }

 // A first snapshot in the slide phase rehydrates even the target from its
 // previously authenticated sample, rather than treating a reconnect spawn as origin.
 setup(511,400);{const DWORD lateTick=GetTickCount();Control(arm,lateTick);clockAt(118000,lateTick);
 Control("QQT_PETRIFY|F3|"+nonce+"|77|511|118000|1,400,30001,103000,400,400,3,0,5000,550,400",lateTick);
 Tick(layer,game,true);assert(Status(actor)==3&&Frozen(sprite)&&Field<float>(actor,0x338)==550&&Field<int>(sprite,0x260)==560);
 }
 // Late observers must show a stone overlay over an already trapped actor.
 setup(511,400);const DWORD tick=GetTickCount();Control(arm,tick);clockAt(114000,tick);
 terminalID=5;Field<void*>(control,4)=dead;Field<int>(sprite,0x268)=6;
 Control("QQT_PETRIFY|F3|"+nonce+"|77|511|114000|1,400,30001,103000,400,400,7,0,0,0,0",tick);
 Tick(layer,game,true);assert(Status(actor)==5&&Frozen(sprite));
 const auto recovered=recoveries;QqtPetrificationNative::Cancel(layer,game,true);assert(Status(actor)==5&&!Frozen(sprite)&&recoveries==recovered);
 Field<void*>(game,0x4b38)=nullptr;
 std::printf("PASS %u native slide phase cases: four maps/directions, solo/duo targets and observers, online IDs, wall stop, expiry; trap overlay, rescue, boss cancellation and late observers\n",cases);
}

static void slideFrameBoundsTests(){
 Reset();Control(arm,100);
 std::string text="QQT_PETRIFY|F3|"+nonce+"|77|511|1793456642999";
 for(unsigned i=0;i<8;++i)text+="|"+std::to_string(4294967288u+i)+","+std::to_string(19992+i)+",30001,1793456623000,1599,1599,7,3,10000,1599,1599";
 assert(text.size()>500&&text.size()<=900);
 unsigned char data[1100]={};uint16_t length=uint16_t(text.size());uint32_t identity=0x4000;
 std::memcpy(data+4,&length,2);std::memcpy(data+6,text.data(),text.size());std::memcpy(data+0x40a,&identity,4);
 assert(QqtAdventureNotices::Capture(data));uint64_t now=0;auto snapshot=Get(now,100);
 for(unsigned i=0;i<8;++i)assert(snapshot.casts[i].player==19992+i&&snapshot.casts[i].nativeSlide);
 length=901;std::memcpy(data+4,&length,2);assert(QqtAdventureNotices::Capture(data));
 snapshot=Get(now,100);assert(snapshot.snapshot==1793456642999ULL);
 std::puts("PASS authenticated F3 record with eight maximal identities over 500 bytes; oversized private records rejected");
}

static unsigned drawnRole,stoneAllocations;
static int stoneX,stoneY;
static void* stoneMethods[9];
static unsigned char stoneParts[201][0x50],stoneClips[201][0x18];
static void __thiscall drawStatueStub(void* part) {
    drawnRole=QqtPetrificationNative::Field<unsigned>(part,0x30);
}
static void __thiscall constructStatueStub(void* copy,unsigned role,unsigned variant) {
    using namespace QqtPetrificationNative;
    assert(variant==0);
    ++stoneAllocations;
    Field<unsigned>(copy,0x258)=role;
    Field<void*>(copy,0x278+13*4)=stoneParts[role];
    Field<void**>(stoneParts[role],0)=stoneMethods;
    Field<unsigned>(stoneParts[role],0x30)=role;
    Field<void*>(stoneParts[role],0x3c+3*4)=stoneClips[role];
    if(role!=8)Field<void*>(stoneClips[role],0x10)=stoneParts[role];
}
static void __thiscall positionStatueStub(void* copy,int x,int y) {
    using namespace QqtPetrificationNative;
    assert(Field<int>(copy,0x268)==3&&Field<int>(copy,0x26c)==270);
    stoneX=x;stoneY=y;
}
static void statueSelectionTests() {
    using namespace QqtPetrificationNative;
    stoneMethods[8]=reinterpret_cast<void*>(&drawStatueStub);
    stoneConstructor=constructStatueStub;
    stonePosition=positionStatueStub;
    for(unsigned role:{1u,2u,3u,4u,5u,6u,7u,9u,10u,11u,13u,14u,15u,16u,18u,19u,20u,21u,22u,200u}) {
        Field<unsigned>(sprite,0x258)=role;
        DrawStone(sprite);
        assert(drawnRole==role);
    }
    const auto allocated=stoneAllocations;
    DrawStone(sprite);
    assert(drawnRole==200&&stoneAllocations==allocated);
    for(unsigned role:{8u,17u,41u,300u}) {
        Field<unsigned>(sprite,0x258)=role;
        DrawStone(sprite);
        assert(drawnRole==1);
    }

    static unsigned char avatar[0x38],transformed[0x330],other[0x330];
    Field<void*>(actor,0x404)=avatar;
    Field<void*>(avatar,4)=transformed;
    Field<void*>(actor,0x31c)=sprite;
    Field<void*>(control,4)=normal;
    Field<void*>(game,0x4b34)=actor;
    Field<void*>(game,0x4b38)=actor;
    Field<int>(game,8)=1;
    Field<void*>(layer,0x7d4)=game;
    Field<uint32_t>(game,0x18)=511;
    Field<uint16_t>(actor,0x328)=2;
    Field<unsigned>(sprite,0x258)=200;
    Field<unsigned>(transformed,0x258)=41;
    Field<int>(transformed,0x260)=417;
    Field<int>(transformed,0x264)=358;
    Reset();runtime={};scene=nullptr;
    const DWORD tick=GetTickCount();
    Control(arm,tick);clockAt(104000,tick);
    Control("QQT_PETRIFY|F3|"+nonce+"|77|511|104000|1,2,30001,103000,400,320,3,0,0,0,0",tick);
    Tick(layer,game,true);
    assert(Frozen(sprite)&&Frozen(transformed)&&!Frozen(other));
    DrawStone(transformed);
    assert(drawnRole==200&&stoneX==417&&stoneY==358);
    clockAt(113000,tick);Tick(layer,game,true);
    assert(Frozen(transformed));
    Field<void*>(actor,0x404)=nullptr; // Native hit consumes the transformation.
    assert(!Frozen(transformed)&&Frozen(sprite));
    DrawStone(sprite);assert(drawnRole==200);
    clockAt(123000,tick);Tick(layer,game,true);
    assert(!Frozen(sprite)&&!Frozen(transformed));
    std::puts("PASS role-specific statues, cache reuse, missing clip fallback, transform draw position, native transform removal and expiry");
}
int main(){clockTests();authenticatedReceiverTests();nativeTests();nativeEventTests();inheritedItemReportTests();coordinateRegressionTests();onlineIdentityTests();nativeSlideTests();slideFrameBoundsTests();statueSelectionTests();std::puts("PASS petrification native freeze/recovery, solo owner report, duplicate/proxy rejection, native/fallback speech and cancellation");}
