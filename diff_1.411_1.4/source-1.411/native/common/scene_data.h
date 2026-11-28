#pragma once
#include <array>
#include <vector>
#include <set>
#include <cstdint>
#include <cstring>
#include <cmath>

namespace QqtSceneData {
using Bytes=std::vector<unsigned char>;
using Digest=std::array<unsigned char,32>;
constexpr size_t MaxFrame=2*1024*1024,MaxAsset=4*1024*1024+4096;
inline unsigned U16(const unsigned char* p){return unsigned(p[0])|(unsigned(p[1])<<8);}
inline uint32_t U32(const unsigned char* p){return uint32_t(p[0])|(uint32_t(p[1])<<8)|(uint32_t(p[2])<<16)|(uint32_t(p[3])<<24);}
inline uint32_t BE32(const unsigned char* p){return (uint32_t(p[0])<<24)|(uint32_t(p[1])<<16)|(uint32_t(p[2])<<8)|p[3];}
inline float Float(const unsigned char* p){float out=0;std::memcpy(&out,p,4);return out;}
struct Command{size_t offset=0;unsigned kind=0,primitive=0,flags=0,vertices=0;};
struct Frame{uint32_t sequence=0;std::vector<Command> commands;std::vector<Digest> references;size_t metadata=0;unsigned names=0,roster=0;};
inline bool Asset(const Bytes& raw,Digest& key,unsigned& width,unsigned& height){
 if(raw.size()<44||raw.size()>MaxAsset||std::memcmp(raw.data(),"QSA2",4)||std::memcmp(raw.data()+40,"RGBA",4))return false;
 width=U16(raw.data()+36);height=U16(raw.data()+38);
 if(!width||!height||width>1024||height>1024||raw.size()!=44+size_t(width)*height*4)return false;
 std::memcpy(key.data(),raw.data()+4,32);
 for(size_t at=44;at<raw.size();at+=4)if(!raw[at+3]&&(raw[at]||raw[at+1]||raw[at+2]))return false;
 return true;
}
inline bool Parse(const Bytes& raw,Frame& out){
 out=Frame{};
 if(raw.size()<20||raw.size()>MaxFrame||std::memcmp(raw.data(),"QSC2",4)||U16(raw.data()+8)!=800||U16(raw.data()+10)!=600||U16(raw.data()+18))return false;
 out.sequence=U32(raw.data()+4);unsigned count=U16(raw.data()+12);out.names=U16(raw.data()+14);out.roster=U16(raw.data()+16);
 if(!out.sequence||!count||count>4096||out.names>512||out.roster>512||raw.size()<20+out.names+out.roster)return false;
 size_t end=raw.size()-out.names-out.roster,at=20;unsigned total=0;bool complete=false;std::set<Digest> seen;
 for(unsigned i=0;i<count;++i){
  if(at+66>end)return false;const auto* p=raw.data()+at;
  Command cmd{at,p[0],p[1],U16(p+2),U16(p+64)};
  unsigned x=U16(p+20),y=U16(p+22),w=U16(p+24),h=U16(p+26);float depth=Float(p+28);
  if(x+w>800||y+h>600||!std::isfinite(depth)||depth<0||depth>1)return false;
  at+=66;
  if(cmd.kind==0){
   if(cmd.primitive||cmd.vertices||(cmd.flags&~48u)||!(cmd.flags&48u))return false;
   if((cmd.flags&16)&&!x&&!y&&w==800&&h==600)complete=true;
  }else if(cmd.kind==1){
   if(!complete||(cmd.flags&~63u)||(cmd.flags>>4)<1||(cmd.flags>>4)>3||cmd.primitive<1||cmd.primitive>6||!cmd.vertices||cmd.vertices>8192)return false;
   if((cmd.primitive==2&&cmd.vertices%2)||(cmd.primitive==4&&cmd.vertices%3)||((cmd.primitive==5||cmd.primitive==6)&&cmd.vertices<3))return false;
   if(p[4]<1||p[4]>11||p[5]<1||p[5]>11||p[6]<1||p[6]>8||p[7]<1||p[7]>8||(p[9]&2)||((p[9]>>2)&7)<1||((p[9]>>2)&7)>4||(p[9]>>5)<1||(p[9]>>5)>4||p[10]<2||p[10]>7||p[13]<1||p[13]>7)return false;
   for(unsigned n:{11u,12u,14u,15u})if((p[n]&15)>3||(p[n]&~63u))return false;
   total+=cmd.vertices;if(total>32768||at+size_t(cmd.vertices)*24>end)return false;
   for(unsigned v=0;v<cmd.vertices;++v)for(unsigned f=0;f<5;++f){float value=Float(raw.data()+at+v*24+f*4);float limit=f>2?1000.f:100000.f;if(!std::isfinite(value)||std::fabs(value)>limit)return false;}
   Digest key{};std::memcpy(key.data(),p+32,32);
   if(key!=Digest{}&&seen.insert(key).second)out.references.push_back(key);
   at+=size_t(cmd.vertices)*24;
  }else return false;
  out.commands.push_back(cmd);
 }
 if(!complete||at!=end)return false;
 for(size_t i=end;i<raw.size();++i)if(raw[i]<32||raw[i]>126)return false;
 out.metadata=end;return true;
}
}
