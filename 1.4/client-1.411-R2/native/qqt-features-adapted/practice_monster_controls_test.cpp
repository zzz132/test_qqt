// Production practice monster hook fixture. Uses exact retail instructions
// up to SetPosition's coordinate writes, then an owned epilogue instead of
// engine services. No game, renderer, network or external process is started.
#ifndef QQT_POSITION_WRITER_WITNESS
#define QQT_POSITION_WRITER_WITNESS 1
#endif
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#define QQT_PRACTICE_LATENCY_INSTALL_TEST
#include <windows.h>
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <fstream>
#include <vector>
#include "practice_monster_controls.h"
namespace control=qqt_practice_monster;
static unsigned checks=0;
static void need(bool value,const char* label){++checks;if(!value){std::fprintf(stderr,"FAIL %s\n",label);std::exit(1);}}
template<class T> static T& field(void* obj,unsigned off){return *reinterpret_cast<T*>(static_cast<unsigned char*>(obj)+off);}
static bool supported=true,practiceAdventure=true,fakePractice=true;
static bool inPractice(){return fakePractice;}
static unsigned char layerBytes[0x1000]={},gameBytes[0x7000]={},otherGame[0x7000]={},npc[0xa00]={},player[0xa00]={},pet[0xa00]={};
static void* clientLayer(){return layerBytes;}
static void* activeConstructedGame=gameBytes;
static uint64_t practiceSceneGeneration=1;
static bool practiceExtraScene(void* game){return supported && inPractice() && practiceAdventure && game &&
 field<void*>(clientLayer(),0x7d4)==game && field<int>(game,8)==1;}
static bool practiceMonsterNoSkills=false;
namespace QqtPetrificationEvents {
static unsigned forwarded=0;
static void Skill(void*,void*,int,void*){++forwarded;}
}
// QQT_SCOPE_EXTRACT_BEGIN
// QQT_SCOPE_EXTRACT_END
static bool frozen=false,noSkills=false;
static unsigned skills=0;static int lastSkill=-1;
static unsigned observed=0;static void* observedActor=nullptr;static float observedX=0,observedY=0;static uintptr_t observedCaller=0;
static void observePosition(void* actor,float x,float y,uintptr_t caller){
 ++observed;observedActor=actor;observedX=x;observedY=y;observedCaller=caller;
}
static void expectObserved(unsigned expected,void* actor,float x,float y,const char* label){
 need(observed==expected,label);need(observedActor==actor,label);need(observedX==x&&observedY==y,label);
}
static void __thiscall skillStub(void* actor,int skill){need(actor!=nullptr,"skill actor retained");++skills;lastSkill=skill;}
static control::SetPosition entry=nullptr;
static uintptr_t* skillSlot=nullptr;
static void setupScope(){
 supported=practiceAdventure=fakePractice=true;activeConstructedGame=gameBytes;practiceSceneGeneration=1;
 field<void*>(layerBytes,0x7d4)=gameBytes;field<int>(gameBytes,8)=1;
 field<void*>(gameBytes,0x4b34)=player;
 field<uintptr_t>(npc,0)=0x7a1f54;field<uint16_t>(npc,0x328)=30001;
 field<void*>(npc,0x3fc)=gameBytes+0x1310;
 field<uintptr_t>(player,0)=0x7a1e60;field<uint16_t>(player,0x328)=1;field<void*>(player,0x3fc)=gameBytes+0x1310;
 field<uintptr_t>(pet,0)=0x7a1f54;field<uint16_t>(pet,0x328)=501;field<void*>(pet,0x3fc)=gameBytes+0x1310;
 static void* roster[3]={npc,player,pet};field<void**>(gameBytes,0x264c)=roster;field<void**>(gameBytes,0x2650)=roster+3;
 frozen=noSkills=false;skills=0;lastSkill=-1;
}
static void engineSet(void* actor,float x,float y){
 uintptr_t before=0,after=0;
 __asm__ volatile("movl %%esp,%0":"=r"(before));
 control::applyPosition(actor,x,y,0x5cf999);
 __asm__ volatile("movl %%esp,%0":"=r"(after));
 need(before==after,"native thiscall bridge ret8 preserves ESP");
}
static void skill(void* actor,int id){
 auto fn=reinterpret_cast<control::Skill>(*skillSlot);
 uintptr_t before=0,after=0;
 __asm__ volatile("movl %%esp,%0":"=r"(before));fn(actor,id);
 __asm__ volatile("movl %%esp,%0":"=r"(after));need(before==after,"skill thiscall/fastcall ret4 preserves ESP");
}
int main(int argc,char** argv){
 need(argc==2,"mapped fixture path supplied");
 std::ifstream input(argv[1],std::ios::binary);
 std::vector<unsigned char> bytes((std::istreambuf_iterator<char>(input)),{});need(!bytes.empty(),"retail mapped image read");
 auto* imageBase=static_cast<unsigned char*>(VirtualAlloc(nullptr,bytes.size(),MEM_RESERVE|MEM_COMMIT,PAGE_EXECUTE_READWRITE));
 need(imageBase!=nullptr,"owned dynamically mapped retail image");std::memcpy(imageBase,bytes.data(),bytes.size());
 qqt_practice_latency::Image image{imageBase,bytes.size()};need(control::preflight(image),"real retail skill/position signatures and vtable slot match");
 // Malformed ABI/capability fails closed with no partial change.
 for(uintptr_t address:{control::kSetPosition,control::kSkillDispatch,control::kSkillSlot}){
  auto* at=image.at(address,1);const auto saved=*at;*at^=1;
  qqt_practice_latency::Transaction tx(image);need(!control::plan(image,0x10001000,0x10002000,tx),"changed entry/slot rejects whole plan");*at=saved;
 }
 qqt_practice_latency::Transaction rollback(image);need(control::plan(image,0x10001000,0x10002000,rollback),"transaction planned both controls");
 skillSlot=reinterpret_cast<uintptr_t*>(image.at(control::kSkillSlot,4));
 entry=reinterpret_cast<control::SetPosition>(image.at(control::kSetPosition,1));
 const uint32_t slotBefore=*skillSlot;
 need(!rollback.commit(1),"forced second mutation failure rolls back first");
 need(control::preflight(image) && *skillSlot==slotBefore,"rollback leaves original ABI and slot intact");
 setupScope();need(control::install(image,{&practiceMonsterActor,&frozen,&noSkills}),"actual production installer owns both hooks");
 need(control::state.installed,"both capabilities active together");control::state.skill=&skillStub;
 // The shared observer is a read-only side channel. It must see each original
 // request and must not consume the freeze decision or setter arguments.
 QqtNativePositionObserver::positionObserver=&observePosition;
 // Replace only external engine-dependent tail with owned balanced epilogue.
 const unsigned char epilogue[]={0x5f,0x5e,0x5b,0xc9,0xc2,0x08,0x00};
 std::memcpy(image.at(0x5ad360,sizeof(epilogue)),epilogue,sizeof(epilogue));
 // Production applyPosition receives one of the independently checked EXE
 // return addresses; its native target is the real installed bridge. The
 // restore case below calls the actual installed entry from this module.
 FlushInstructionCache(GetCurrentProcess(),nullptr,0);
 for(bool freeze:{false,true})for(bool forbid:{false,true}){
  setupScope();frozen=freeze;noSkills=forbid;field<float>(npc,0x338)=100;field<float>(npc,0x33c)=200;
  field<float>(npc,0x3a8)=11;field<float>(npc,0x3ac)=22;
  const unsigned before=observed;
  engineSet(npc,123.5f,234.5f);
  expectObserved(before+1,npc,123.5f,234.5f,"observer sees exactly one original request");
  need(observedCaller==0x5cf999,"observer receives the engine return address, not a replacement");
  need(field<float>(npc,0x338)==(freeze?100.f:123.5f) && field<float>(npc,0x33c)==(freeze?200.f:234.5f),"independent movement switch reaches actual retail coordinate writes");
  need(field<float>(npc,0x3a8)==(freeze?11.f:100.f) && field<float>(npc,0x3ac)==(freeze?22.f:200.f),"setter previous position is written exactly once by the original prefix");
  skill(npc,21072);need(skills==(forbid?0u:1u),"independent skill switch reaches actual NPC vtable path");
  if(!forbid)need(lastSkill==21072,"full skill id passed unchanged");
  // Explicit native position/F9 calls from the module remain usable while frozen.
  const unsigned direct=observed;
  entry(npc,180,240);
  expectObserved(direct+1,npc,180,240,"installed entry observes the module restore request");
  need(!control::enginePositionCaller(observedCaller),"module restore caller bypasses the engine-only freeze whitelist");
  need(field<float>(npc,0x338)==180 && field<float>(npc,0x33c)==240,"explicit module restore may set frozen monster position");
  need(field<float>(npc,0x3a8)==(freeze?100.f:123.5f) && field<float>(npc,0x3ac)==(freeze?200.f:234.5f),"module restore performs one original prefix write");
 }
 for(unsigned variant=0;variant<12;++variant){
  setupScope();frozen=noSkills=true;void* actor=npc;
  switch(variant){
   case 0:fakePractice=false;break;
   case 1:practiceAdventure=false;break;
   case 2:supported=false;break;
   case 3:activeConstructedGame=otherGame;break;
   case 4:practiceSceneGeneration=0;break;
   case 5:field<void*>(npc,0x3fc)=otherGame+0x1310;break;
   case 6:field<uintptr_t>(npc,0)=0x7a1e60;break;
   case 7:field<void**>(gameBytes,0x2650)=field<void**>(gameBytes,0x264c);break;
   case 8:actor=player;break;
   case 9:actor=pet;break;
   case 10:field<int>(gameBytes,8)=2;break;
   case 11:field<void**>(gameBytes,0x2650)=field<void**>(gameBytes,0x264c)+257;break;
  }
  field<float>(actor,0x3a8)=11;field<float>(actor,0x3ac)=22;
  const unsigned before=observed;
  engineSet(actor,17.25f,18.5f);skill(actor,21074);
  expectObserved(before+1,actor,17.25f,18.5f,"observer runs for every native setter request");
  need(observedCaller==0x5cf999,"observer preserves the caller for rejected scopes too");
  need(field<float>(actor,0x338)==17.25f && field<float>(actor,0x33c)==18.5f && skills==1,"online/competitive/invalid/old scene/player/pet/unregistered actors pass unchanged");
 }
 // Independent namespace table: a forbid switch must not consume HP/loot,
 // cancellation, Ready or an old net wave and leak an existing lifecycle.
 for(uint16_t kind:{0x4a12,0x4a13,0x4a14,0x4a15,0x4a16,0x4a17,0x4c11,0x4c15})
  need(control::customSkillFamily(kind)==1,"Jie new casts/warnings classified");
 for(uint16_t kind:{0x4b50,0x4b55,0x4b60,0x4b62,0x4c17,0x4c1b})
  need(control::customSkillFamily(kind)==2,"Golden new casts/placement offers/warnings classified");
 for(uint16_t kind:{0,1,2,0x4a00,0x4a11,0x4a20,0x4b00,0x4b30,0x4b31,0x4b40,0x4b41,0x4b70,0x4b79,0x4c21,0x4c25,0x4c27,0x4c2b})
  need(control::customSkillFamily(kind)==0,"lifecycle, loot, cancel, old net wave are never classified as new casts");
 // Exercise the verbatim production custom receiver wrapper with substituted
 // prince lookup/forwarding services. Real actor scope above is unchanged.
 unsigned char receiver[8]={},body[16]={};field<void*>(receiver,4)=gameBytes;
 for(uint16_t kind:{0x4a12,0x4a17,0x4b50,0x4b55,0x4b60,0x4b62,0x4c11,0x4c17}){
  setupScope();practiceMonsterNoSkills=true;QqtPetrificationEvents::forwarded=0;
  field<uint8_t>(npc,0x394)=control::customSkillFamily(kind)==1?203:202;
  field<uint16_t>(body,10)=kind;practiceMonsterSkillEvent(receiver,nullptr,0x1169,body);
  need(QqtPetrificationEvents::forwarded==0,"custom new cast blocked by actual practice receiver wrapper");
  practiceMonsterNoSkills=false;practiceMonsterSkillEvent(receiver,nullptr,0x1169,body);
  need(QqtPetrificationEvents::forwarded==1,"same custom cast passes when no-skills switch off");
  practiceMonsterNoSkills=true;fakePractice=false;practiceMonsterSkillEvent(receiver,nullptr,0x1169,body);
  need(QqtPetrificationEvents::forwarded==2,"online custom receiver remains unchanged");
 }
 for(uint16_t kind:{0x4a00,0x4a11,0x4b00,0x4b30,0x4b40,0x4b41,0x4b70,0x4b79,0x4c21,0x4c27}){
  setupScope();practiceMonsterNoSkills=true;QqtPetrificationEvents::forwarded=0;
  field<uint16_t>(body,10)=kind;practiceMonsterSkillEvent(receiver,nullptr,0x1169,body);
  need(QqtPetrificationEvents::forwarded==1,"custom cleanup, state, loot, old waves and cancel still forwarded");
 }
 need(!control::enginePositionCaller(0x10001000) && control::enginePositionCaller(0x5b1fb3),"module/native movement caller distinction");
 need(control::state.blockedMoves>0 && control::state.blockedSkills>0,"actual gate counters witnessed both controls");
 // Removing the observer must leave the same production path available.
 QqtNativePositionObserver::positionObserver=nullptr;
 setupScope();field<float>(npc,0x338)=5;field<float>(npc,0x33c)=6;field<float>(npc,0x3a8)=1;field<float>(npc,0x3ac)=2;
 const unsigned silent=observed;
 engineSet(npc,9,10);
 need(observed==silent,"null observer is not called");
 need(field<float>(npc,0x338)==9&&field<float>(npc,0x33c)==10&&field<float>(npc,0x3a8)==5&&field<float>(npc,0x3ac)==6,"null observer leaves the original prefix unchanged");
 std::printf("PASS practice monster controls: %u checks; exact retail position prefix/body, ESP ret8/ret4, atomic rollback, independent switches, restored positions, 12 scope negatives, observed setter prefix once. Engine services substituted; no game process.\n",checks);
}
