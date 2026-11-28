#pragma once
#include "wire.h"

// Optional presentation sideband. Never delivered to the native message pump.
// Login MACs are kept on the server leg; no login key is shared with a peer.
namespace QqtNPCIntent {
using QqtPeerTransport::Bytes;
using QqtPeerTransport::Key;
using QqtPeerTransport::Frame;
using QqtPeerTransport::Read;
constexpr unsigned char Hello=1, Bind=2, Snapshot=3;
constexpr size_t HeaderSize=60, MACSize=32, MaxRecords=32, RecordSize=28;
constexpr size_t MaxSize=HeaderSize+MACSize+12+MaxRecords*RecordSize;
constexpr uint64_t FreshMs=350;
struct Record {
    uint16_t id=0;
    unsigned char flags=0, col=0, row=0, direction=0;
    uint32_t incarnation=0, sequence=0, x=0, y=0, speed=0;
};
inline bool Is(const unsigned char* p,size_t n) {return p && n>=4 && !std::memcmp(p,"QNI1",4);}
inline bool Valid(const Record& r) {
    return r.id>=20000 && !(r.flags&~3u) && r.incarnation && r.sequence &&
        r.x<1600u*1024 && r.y<1600u*1024 && r.col<40 && r.row<40 && r.direction<4 &&
        r.speed<4000u*1024 && (!(r.flags&1) || (r.flags&2));
}
inline bool DecodeRecord(const unsigned char* p,Record& r) {
    r.id=uint16_t(Read(p,2));r.flags=p[2];r.incarnation=uint32_t(Read(p+4,4));
    r.sequence=uint32_t(Read(p+8,4));r.x=uint32_t(Read(p+12,4));r.y=uint32_t(Read(p+16,4));
    r.col=p[20];r.row=p[21];r.direction=p[22];r.speed=uint32_t(Read(p+24,4));
    return !p[3] && !p[23] && Valid(r);
}
inline void EncodeRecord(unsigned char* p,const Record& r) {
    std::memset(p,0,RecordSize);QqtUDPRecovery::Put(p,r.id,2);p[2]=r.flags;
    QqtUDPRecovery::Put(p+4,r.incarnation,4);QqtUDPRecovery::Put(p+8,r.sequence,4);
    QqtUDPRecovery::Put(p+12,r.x,4);QqtUDPRecovery::Put(p+16,r.y,4);
    p[20]=r.col;p[21]=r.row;p[22]=r.direction;QqtUDPRecovery::Put(p+24,r.speed,4);
}
inline bool PayloadValid(const Frame& f) {
    if(f.kind==Hello) return f.payload.size()==8 && Read(f.payload.data(),8) && !f.room && !f.peer && !f.generation;
    if(f.kind==Bind) return f.payload.size()==16 && Read(f.payload.data(),8) && Read(f.payload.data()+8,4) &&
        Read(f.payload.data()+12,2) && Read(f.payload.data()+14,2)==FreshMs;
    if(f.kind!=Snapshot || f.payload.size()<12 || !Read(f.payload.data()+4,4) || f.payload[10] || f.payload[11]) return false;
    const auto count=Read(f.payload.data()+8,2);
    if(!count || count>MaxRecords || f.payload.size()!=12+count*RecordSize) return false;
    for(size_t n=0;n<count;++n) {
        Record r;if(!DecodeRecord(f.payload.data()+12+n*RecordSize,r)) return false;
        for(size_t j=0;j<n;++j) if(Read(f.payload.data()+12+j*RecordSize,2)==r.id) return false;
    }
    return true;
}
inline bool FrameValid(const Frame& f) {
    return QqtPeerTransport::Nonzero(f.identity) && f.uin && f.player && f.game && f.counter &&
        (f.kind==Hello || (f.room && f.generation)) && PayloadValid(f);
}
inline bool MAC(const Key& key,const unsigned char* p,size_t n,Key& out) {
    constexpr char domain[]="QQTang NPC intent v1";
    return QqtPeerTransport::HMAC(key,reinterpret_cast<const unsigned char*>(domain),sizeof(domain),p,n,out);
}
inline bool Seal(const Frame& f,const Key& key,Bytes& out) {
    if(!FrameValid(f) || f.payload.size()>MaxSize-HeaderSize-MACSize) return false;
    Bytes wire=QqtPeerTransport::Header(f,f.payload.size());std::memcpy(wire.data(),"QNI1",4);
    wire.insert(wire.end(),f.payload.begin(),f.payload.end());Key mac{};
    if(!MAC(key,wire.data(),wire.size(),mac)) return false;
    wire.insert(wire.end(),mac.begin(),mac.end());out=std::move(wire);return true;
}
inline bool Open(const unsigned char* p,size_t n,const Key& key,Frame& out) {
    if(n<HeaderSize+MACSize || n>MaxSize || !Is(p,n) || p[4]!=1 || p[6] || p[7] || p[58] || p[59] ||
       Read(p+56,2)!=n-HeaderSize-MACSize) return false;
    Key mac{};if(!MAC(key,p,n-MACSize,mac) || !QqtPeerTransport::Equal(mac.data(),p+n-MACSize,MACSize)) return false;
    Frame f;f.kind=p[5];std::memcpy(f.identity.data(),p+8,16);
    f.uin=uint32_t(Read(p+24,4));f.peer=uint32_t(Read(p+28,4));f.player=uint16_t(Read(p+32,2));
    f.room=uint16_t(Read(p+34,2));f.game=uint32_t(Read(p+36,4));f.generation=Read(p+40,8);f.counter=Read(p+48,8);
    f.payload.assign(p+HeaderSize,p+n-MACSize);if(!FrameValid(f)) return false;out=std::move(f);return true;
}
}
