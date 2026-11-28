#pragma once
#include <memory>
#include <string>
#include <vector>
#include "screen_content_rect.h"

// Receive owns one immutable decoded JPEG, including its labels/geometry.
// The reader borrows it under the state lock; pixel copying/painting is local
// and does not block the next receive/reset while it runs.
namespace QqtScreenFrameSnapshot {
inline constexpr size_t Pixels=600*520;
struct Frame {
 std::vector<uint32_t> pixels;
 std::string names;
 QqtScreenContentRect::Rect rect;
};
using Pointer=std::shared_ptr<const Frame>;
struct Exclusive {
 SRWLOCK& lock;explicit Exclusive(SRWLOCK& value):lock(value){AcquireSRWLockExclusive(&lock);}
 ~Exclusive(){ReleaseSRWLockExclusive(&lock);}Exclusive(const Exclusive&)=delete;Exclusive& operator=(const Exclusive&)=delete;
};
inline Pointer Make(std::vector<uint32_t>&& pixels,std::string names,const unsigned char* jpeg,size_t size){
 if(pixels.size()!=Pixels)return {};
 QqtScreenContentRect::Rect rect;
 if(QqtScreenContentRect::Read(jpeg,size,rect)!=QqtScreenContentRect::Valid)rect=QqtScreenContentRect::Legacy();
 try{return std::make_shared<const Frame>(Frame{std::move(pixels),std::move(names),rect});}catch(...){return {};}
}
template<class State,class Clock>
inline bool Publish(State& s,unsigned generation,Pointer frame,std::string roster,Clock clock){
 if(!frame||frame->pixels.size()!=Pixels)return false;
 Pointer retired;
 {Exclusive held(s.lock);if(generation!=s.generation.load()||s.mode!=2)return false;
  retired.swap(s.incoming);s.incoming=std::move(frame);s.incomingNames.clear();
  ++s.incomingVersion;s.frameAt=clock();++s.count;s.status=2;
  if(s.incomingRoster!=roster){s.incomingRoster.swap(roster);++s.rosterVersion;}
 }
 return true;
}
struct CopyPixels {
 void operator()(uint32_t* output,const uint32_t* input,size_t size) const {std::memcpy(output,input,size*sizeof(uint32_t));}
};
template<class State,class Key,class Paint,class Clock,class Copy=CopyPixels>
inline int Read(State& s,uint32_t* pixels,unsigned* version,int* contentRect,bool focused,bool down,Key key,Paint paint,Clock clock,Copy copy={}){
 Pointer frame;unsigned observed=0,generation=0;int result=0;bool namesVisible=false;
 {Exclusive held(s.lock);
  const auto now=clock(),at=s.frameAt.load();
  if(!pixels||!version||s.mode!=2||(!s.replayComplete.load()&&(now<at||now-at>2000))){s.f8Down=true;return 0;}
  key(s,focused,down);
  if(!s.incoming||s.incoming->pixels.size()!=Pixels)return 0;
  frame=s.incoming;observed=s.incomingVersion;generation=s.generation.load();namesVisible=s.namesVisible;
  result=*version==observed?1:2;
 }
 if(result==2){
  copy(pixels,frame->pixels.data(),Pixels);
  if(namesVisible&&!frame->names.empty()){try{paint(pixels,frame->names);}catch(...){return 0;}}
 }
 // Stop/new session during an out-of-lock copy cannot return an old overlay.
 if(s.mode!=2||s.generation.load()!=generation)return 0;
 if(result==2)*version=observed;
 if(contentRect){
  auto rect=frame->rect;if(!QqtScreenContentRect::IsValid(rect))rect=QqtScreenContentRect::Legacy();
  contentRect[0]=rect.x;contentRect[1]=rect.y;contentRect[2]=rect.width;contentRect[3]=rect.height;
 }
 return result;
}
}
