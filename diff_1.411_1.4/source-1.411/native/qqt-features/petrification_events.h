#pragma once
#include "petrification_native.h"
#include "jie_prince_native.h"
#include "golden_prince_native.h"

// Observe the existing NPC callbacks, never synthesize a Boss AI decision.
// The scene owner supplies a normal authenticated REQUEST_PLAY mirror even
// when a solo round has no peer multicast target. Other peers cannot report.
namespace QqtPetrificationEvents {
using namespace QqtPetrificationNative;
using Handler=void (__thiscall*)(void*,int,void*);
inline Handler originalSkill=reinterpret_cast<Handler>(0x5fdb18);
inline Handler originalTalk=reinterpret_cast<Handler>(0x5fda38);
inline bool installed=false;
struct Report { uint16_t player=0;bool pending=false,seen=false;uint32_t tick=0;std::array<unsigned char,13> body{}; };
inline std::array<Report,QqtPetrification::MaxPlayers> reports{};
inline std::string nonce;
inline uint32_t observed=0,reported=0,nativeTalk=0,fallbackTalk=0,talkSerial=0,pendingTalk=0;
inline uint16_t lastTalkBoss=0;
inline DWORD lastTalkAt=0;
inline bool hasTalk=false;
struct SeenCast {uint16_t player=0;uint32_t sequence=0;};
inline std::array<SeenCast,QqtPetrification::MaxPlayers> seenCasts{};
inline bool Scope(void* layer,void* game) {
 if(!installed||!Current(layer,game)||Field<int>(game,8)!=1)return false;
 uint64_t now=0;const auto s=QqtPetrification::Get(now);
 if(s.cancelled)return false;
 if(nonce!=s.nonce){
  nonce=s.nonce;reports={};seenCasts={};observed=reported=nativeTalk=fallbackTalk=talkSerial=pendingTalk=0;lastTalkBoss=0;lastTalkAt=0;hasTalk=false;
 }
 return true;
}
inline bool Owner(void* game) {
 void* local=Field<void*>(game,0x4b34);
 return local&&local==Field<void*>(game,0x4b40);
}
inline bool RealSend(void* layer,void* body) {
 constexpr unsigned char signature[]={0x51,0x9c,0x89,0xac,0x24,0x04,0,0,0,0x9d};
 if(std::memcmp(reinterpret_cast<void*>(0x886494),signature,sizeof(signature)))return false;
 // Same thiscall(schema,decodedBody) used by the retail coin receipt path.
 reinterpret_cast<Handler>(0x886494)(layer,0x1169,body);
 return true;
}
inline bool (*send)(void*,void*)=&RealSend;
inline void ObserveSkill(void* layer,void* game,int schema,void* body) {
 if(schema!=0x1169||!body||!Scope(layer,game)||!Owner(game))return;
 uint16_t target=0,skill=0;uint32_t tick=0;
 std::memcpy(&target,body,2);std::memcpy(&tick,static_cast<unsigned char*>(body)+2,4);
 std::memcpy(&skill,static_cast<unsigned char*>(body)+10,2);
 if(skill!=2||!QqtPetrification::HumanPlayer(target)||!Find(game,target))return;
 Report* slot=nullptr;
 for(auto& r:reports)if(r.player==target){slot=&r;break;}
 if(!slot)for(auto& r:reports)if(!r.player||!Find(game,r.player)){r={};r.player=target;slot=&r;break;}
 if(!slot)return;
 auto& r=*slot;
 if(r.seen&&static_cast<int32_t>(tick-r.tick)<=0)return;
 r.seen=r.pending=true;r.tick=tick;std::memcpy(r.body.data(),body,r.body.size());
 // Retail AI reuses the slow-glue buffer for skill 2, retaining its item
 // count (usually five). Stone ignores those entries. Our reliable mirror
 // owns only the header, so normalize its count before the native encoder
 // can follow a nonexistent tail. Leave the original callback data intact.
 r.body[12]=0;++observed;
}
inline void QueueTalk(uint16_t boss,bool original,DWORD tick) {
 if(hasTalk&&lastTalkBoss==boss&&static_cast<DWORD>(tick-lastTalkAt)<3000)return;
 hasTalk=true;lastTalkBoss=boss;lastTalkAt=tick;pendingTalk=++talkSerial;
 if(original)++nativeTalk;else ++fallbackTalk;
}
inline void ObserveTalk(void* layer,void* game,int schema,void* body,DWORD tick=GetTickCount()) {
 if(schema!=0x116a||!body||!Scope(layer,game))return;
 uint16_t boss=0,length=0;std::memcpy(&boss,body,2);std::memcpy(&length,static_cast<unsigned char*>(body)+2,2);
 if(boss<20000||!length||length>511||!Find(game,boss))return;
 const auto* text=static_cast<unsigned char*>(body)+4;
 constexpr unsigned char stone[]={0xca,0xaf,0xbb,0xaf,0xb2,0xa8}; // GBK stone-wave literal
 for(unsigned i=0;i+sizeof(stone)<=length;++i)if(!std::memcmp(text+i,stone,sizeof(stone))){QueueTalk(boss,true,tick);return;}
}
inline void __fastcall Skill(void* receiver,void*,int schema,void* body) {
 if(QqtGoldenPrinceNative::skill(receiver,schema,body))return;
 if(QqtJiePrinceNative::skill(receiver,schema,body))return;
 void* layer=reinterpret_cast<void*>(0x806a78);
 ObserveSkill(layer,receiver?Field<void*>(receiver,4):nullptr,schema,body);
 originalSkill(receiver,schema,body);
}
inline void __fastcall Talk(void* receiver,void*,int schema,void* body) {
 void* layer=reinterpret_cast<void*>(0x806a78);
 ObserveTalk(layer,receiver?Field<void*>(receiver,4):nullptr,schema,body);
 originalTalk(receiver,schema,body);
}
inline void Tick(void* layer,void* game) {
 if(!Scope(layer,game)){reports={};pendingTalk=0;return;}
 if(Owner(game)){for(auto& r:reports)if(r.pending){
  if(!Find(game,r.player)){r={};continue;}
  if(send&&send(layer,r.body.data())){r.pending=false;++reported;}
 }}
 else {for(auto& r:reports)r.pending=false;} // Never replay a previous owner's unsent cast after a later handoff.
 uint64_t now=0;const auto s=QqtPetrification::Get(now);
 for(auto& seen:seenCasts){
  bool active=false;
  for(const auto& c:s.casts)if(c.player==seen.player&&c.sequence==seen.sequence&&QqtPetrification::Phase(c,now))active=true;
  if(!active)seen={};
 }
 for(const auto& c:s.casts)if(QqtPetrification::HumanPlayer(c.player)&&QqtPetrification::Phase(c,now)==1){
  bool seen=false;for(const auto& old:seenCasts)if(old.player==c.player&&old.sequence==c.sequence)seen=true;
  if(seen)continue;
  for(auto& old:seenCasts)if(!old.player){old.player=c.player;old.sequence=c.sequence;QueueTalk(c.boss,false,GetTickCount());break;}
 }
}
inline std::string PopTalk(void* layer,void* game) {
 if(!Scope(layer,game)){pendingTalk=0;return {};}
 const auto serial=pendingTalk;pendingTalk=0;
 return serial?std::to_string(serial):std::string{};
}
inline std::string Diagnostic(void* layer,void* game) {
 if(!Scope(layer,game))return {};
 uint64_t now=0;const auto s=QqtPetrification::Get(now);
 return "/qqt petrify diag "+s.nonce+" "+std::to_string(s.game)+" "+std::to_string(s.map)+" "+std::to_string(observed)+" "+std::to_string(reported)+" "+std::to_string(s.snapshots)+" "+std::to_string(nativeTalk)+" "+std::to_string(fallbackTalk)+" "+std::to_string(appliedCount)+" "+std::to_string(skippedCount);
}
} // namespace QqtPetrificationEvents
