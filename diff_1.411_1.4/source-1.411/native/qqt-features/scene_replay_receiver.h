#pragma once
#include <windows.h>
#include <bcrypt.h>
#include <map>
#include <list>
#include <memory>
#include <string>
#include <atomic>
#include "scene_replay_inflate.h"
#include "../common/scene_data.h"

namespace QqtSceneReplay {
using QqtSceneData::Bytes;using QqtSceneData::Digest;
// Keep the existing 16MiB compressed/4096-material admission limits. The
// optional decoded LRU is independently bounded and cleared with the epoch.
inline constexpr size_t MaxDecodedBytes=32*1024*1024+4096*44;
struct Material {
 std::shared_ptr<const Bytes> encoded,decoded;unsigned size=0,pixels=0;
 std::list<Digest>::iterator lru;
};
struct State {
 SRWLOCK lock=SRWLOCK_INIT;std::atomic<unsigned> epoch{1};unsigned version=1;
 std::map<Digest,Material> assets;size_t bytes=0,decodedBytes=0;
 std::list<Digest> decodedLRU;
 Bytes partial,frame;unsigned kind=0,total=0;uint32_t sequence=0,lastSequence=0;
 ULONGLONG at=0;std::string roster;
 bool decoding=false;uint64_t decodeOperation=0;
};
inline State& Get(){static auto* state=new State;return *state;}
struct Exclusive {
 SRWLOCK& lock;explicit Exclusive(SRWLOCK& value):lock(value){AcquireSRWLockExclusive(&lock);}
 ~Exclusive(){ReleaseSRWLockExclusive(&lock);}Exclusive(const Exclusive&)=delete;Exclusive& operator=(const Exclusive&)=delete;
};
inline void Reset(){
 auto& s=Get();std::map<Digest,Material> retired;std::list<Digest> lru;Bytes partial,frame;std::string roster;
 {Exclusive held(s.lock);++s.epoch;++s.version;++s.decodeOperation;s.decoding=false;
  retired.swap(s.assets);lru.swap(s.decodedLRU);s.bytes=s.decodedBytes=0;
  partial.swap(s.partial);frame.swap(s.frame);roster.swap(s.roster);
  s.kind=s.total=s.sequence=s.lastSequence=0;s.at=0;}
 // Free potentially large immutable buffers after releasing the display lock.
}
inline bool Hash(const unsigned char* bytes,size_t length,Digest& digest){
 struct Crypto {
  BCRYPT_ALG_HANDLE algorithm=nullptr;BCRYPT_HASH_HANDLE hash=nullptr;
  std::vector<unsigned char> object;
  ~Crypto(){if(hash)BCryptDestroyHash(hash);if(algorithm)BCryptCloseAlgorithmProvider(algorithm,0);}
 } crypto;
 try{
  if(!bytes||length>0xffffffffu||BCryptOpenAlgorithmProvider(&crypto.algorithm,BCRYPT_SHA256_ALGORITHM,nullptr,0)<0)return false;
  DWORD size=0,actual=0;
  if(BCryptGetProperty(crypto.algorithm,BCRYPT_OBJECT_LENGTH,reinterpret_cast<PUCHAR>(&size),sizeof(size),&actual,0)<0||actual!=sizeof(size)||!size)return false;
  crypto.object.resize(size);
  return BCryptCreateHash(crypto.algorithm,&crypto.hash,crypto.object.data(),size,nullptr,0,0)>=0&&
   BCryptHashData(crypto.hash,const_cast<PUCHAR>(bytes),static_cast<ULONG>(length),0)>=0&&
   BCryptFinishHash(crypto.hash,digest.data(),32,0)>=0;
 }catch(...){return false;}
}
// Caller holds s.lock and has reserved retired for all4096 admitted materials.
// A cache allocation failure does not invalidate a correctly verified asset.
// Charge retained vector capacity; Inflate scratch can be much larger than size.
inline void CacheDecoded(State& s,const Digest& key,Material& material,const std::shared_ptr<const Bytes>& raw,
                         std::vector<std::shared_ptr<const Bytes>>& retired){
 if(material.decoded){s.decodedLRU.splice(s.decodedLRU.begin(),s.decodedLRU,material.lru);return;}
 if(!raw||raw->capacity()>MaxDecodedBytes)return;
 try{s.decodedLRU.push_front(key);}catch(...){return;}
 while(s.decodedBytes>MaxDecodedBytes-raw->capacity()){
  const auto victim=s.assets.find(s.decodedLRU.back());
  if(victim==s.assets.end()||!victim->second.decoded){s.decodedLRU.pop_back();continue;}
  s.decodedBytes-=victim->second.decoded->capacity();retired.push_back(std::move(victim->second.decoded));s.decodedLRU.pop_back();
 }
 material.lru=s.decodedLRU.begin();material.decoded=raw;s.decodedBytes+=raw->capacity();
}
struct DecodeLease {
 State& state;unsigned epoch;uint64_t operation;
 ~DecodeLease(){Exclusive held(state.lock);if(state.epoch.load()==epoch&&state.decodeOperation==operation)state.decoding=false;}
};
inline bool Receive(const unsigned char* data,size_t length,unsigned epoch,bool& published){
 published=false;if(!data||length<16||data[0]!='C'||(data[1]!='A'&&data[1]!='S')||(data[2]!=1&&data[2]!=2))return false;
 const uint32_t sequence=QqtSceneData::BE32(data+3),total=QqtSceneData::BE32(data+7),offset=QqtSceneData::BE32(data+11);const size_t part=length-15;
 if(!sequence||!total||total>QqtSceneData::MaxAsset||offset>total||part>total-offset||!part||(data[1]=='A'&&data[2]!=2)||(data[1]=='S'&&((offset+part==total)!=(data[2]==1))))return false;
 auto& s=Get();Bytes encoded,initial;uint64_t operation=0;
 try{
  // Reserve one exact transfer outside the display lock. Geometric insert
  // growth must not retain a backing larger than the maximum pending blob.
  if(offset==0){initial.reserve(total);if(initial.capacity()>QqtSceneData::MaxAsset)return false;}
  {Exclusive held(s.lock);
   if(epoch!=s.epoch.load()||s.decoding||sequence<s.lastSequence||(sequence==s.lastSequence&&data[1]!='S'))return false;
   if(offset==0){if(!s.partial.empty())return false;s.partial.swap(initial);s.kind=data[1];s.sequence=sequence;s.total=total;}
   if(s.kind!=data[1]||s.sequence!=sequence||s.total!=total||offset!=s.partial.size())return false;
   s.partial.insert(s.partial.end(),data+15,data+length);if(s.partial.size()<total)return true;
   encoded.swap(s.partial);s.decoding=true;operation=++s.decodeOperation;
  }
  DecodeLease lease{s,epoch,operation};Bytes raw;
  // The socket worker validates its owned complete blob without the display
  // lock. A reset/new epoch can proceed; only this lease may later commit.
  if(!QqtSceneCodec::Inflate(encoded,data[1]=='A'?QqtSceneData::MaxAsset:QqtSceneData::MaxFrame,raw))return false;
  if(data[1]=='A'){
   Digest key{},actual{};unsigned width=0,height=0;
   if(!QqtSceneData::Asset(raw,key,width,height)||!Hash(raw.data()+36,raw.size()-36,actual)||key!=actual)return false;
   auto compressed=std::make_shared<const Bytes>(encoded.begin(),encoded.end());
   auto decoded=std::make_shared<const Bytes>(raw.begin(),raw.end());
   std::vector<std::shared_ptr<const Bytes>> retired;retired.reserve(4096);
   {Exclusive held(s.lock);
    if(epoch!=s.epoch.load()||s.decodeOperation!=operation||!s.decoding)return false;
    auto found=s.assets.find(key);
    if(found==s.assets.end()){
     if(s.assets.size()>=4096||compressed->capacity()>16*1024*1024-s.bytes)return false;
     Material material;material.encoded=compressed;material.size=unsigned(decoded->size());material.pixels=width*height*4;
     found=s.assets.emplace(key,std::move(material)).first;s.bytes+=compressed->capacity();
    }
    CacheDecoded(s,key,found->second,decoded,retired);
   }
  }else{
   QqtSceneData::Frame frame;if(!QqtSceneData::Parse(raw,frame))return false;
   std::string roster(reinterpret_cast<const char*>(raw.data()+frame.metadata+frame.names),frame.roster);
   {Exclusive held(s.lock);
    if(epoch!=s.epoch.load()||s.decodeOperation!=operation||!s.decoding)return false;
    // Exact retries remain idempotent and cannot replace/count the last view.
    if(sequence==s.lastSequence)return raw==s.frame;
    size_t pixels=0;for(const auto& key:frame.references){auto found=s.assets.find(key);if(found==s.assets.end())return false;pixels+=found->second.pixels;}
    if(pixels>32*1024*1024)return false;
    s.roster.swap(roster);s.frame.swap(raw);s.lastSequence=sequence;s.at=GetTickCount64();++s.version;published=true;
   }
  }
  return true;
 }catch(...){return false;}
}
inline unsigned Read(unsigned char* output,unsigned capacity,unsigned* version,bool completed=false){
 if(!version)return 0;auto& s=Get();AcquireSRWLockShared(&s.lock);
 unsigned size=0;if(s.at&&(completed||GetTickCount64()-s.at<=2000)&&!s.frame.empty()){size=unsigned(s.frame.size());*version=s.version;if(output&&capacity>=size)std::memcpy(output,s.frame.data(),size);}
 ReleaseSRWLockShared(&s.lock);return size;
}
inline unsigned Asset(const unsigned char* hash,unsigned char* output,unsigned capacity){
 if(!hash)return 0;Digest key{};std::memcpy(key.data(),hash,32);auto& s=Get();
 std::shared_ptr<const Bytes> decoded,encoded;unsigned size=0,epoch=0;
 try{
  {Exclusive held(s.lock);const auto found=s.assets.find(key);if(found==s.assets.end())return 0;
   size=found->second.size;if(!output||capacity<size)return size;epoch=s.epoch.load();
   decoded=found->second.decoded;encoded=found->second.encoded;
   if(decoded)s.decodedLRU.splice(s.decodedLRU.begin(),s.decodedLRU,found->second.lru);
  }
  if(!decoded){
   Bytes raw;if(!encoded||!QqtSceneCodec::Inflate(*encoded,QqtSceneData::MaxAsset,raw)||raw.size()!=size)return 0;
   decoded=std::make_shared<const Bytes>(raw.begin(),raw.end());
   std::vector<std::shared_ptr<const Bytes>> retired;retired.reserve(4096);
   {Exclusive held(s.lock);const auto found=s.assets.find(key);
    if(s.epoch.load()!=epoch||found==s.assets.end()||found->second.encoded!=encoded)return 0;
    CacheDecoded(s,key,found->second,decoded,retired);
   }
  }
  std::memcpy(output,decoded->data(),size);return s.epoch.load()==epoch?size:0;
 }catch(...){return 0;}
}
inline std::string Roster(){auto& s=Get();AcquireSRWLockShared(&s.lock);auto value=s.roster;ReleaseSRWLockShared(&s.lock);return value;}
}
