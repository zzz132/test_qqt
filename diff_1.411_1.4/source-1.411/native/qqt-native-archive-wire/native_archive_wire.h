#pragma once
#include <array>
#include <cstddef>
#include <cstdint>
#include <cstring>

// Exact NUA1 bytes only. No socket, key storage, producer registration, game
// callbacks or source/apply authority is created by this header.
namespace QqtNativeArchiveWire {
constexpr size_t HeaderSize=208, TagSize=32, MaxChunk=32768;
constexpr size_t MaxFrame=HeaderSize+MaxChunk+TagSize;
constexpr uint64_t MaxArchive=64ull*1024*1024;
constexpr uint32_t MaxChunks=2048;
using ID=std::array<unsigned char,16>;
using Digest=std::array<unsigned char,32>;
enum class Kind : unsigned char {Begin=1,Chunk,Finish,Ack,Conflict,SourceEnd,ApplyEnd};
enum class Status : unsigned char {None=0,Pending,Durable,ArchiveReceived,Conflict,Closed,Retry};
enum class Direction : unsigned char {Upload=1,Notice=2};
enum class Error {None,Limit,Scope,Auth,Protocol,Conflict,Hash};
struct View {const unsigned char* data=nullptr;size_t size=0;};
inline bool Nonzero(const ID& value) noexcept {for(auto b:value)if(b)return true;return false;}
struct Scope {
    uint32_t uin=0;ID session{};uint64_t connectionGeneration=0;
    uint32_t game=0,stageGame=0,map=0;uint64_t stageEpoch=0;
    ID source{};uint64_t sourceEpoch=0;ID stream{},revision{},perspective{};
    uint64_t nativeEpoch=0;uint32_t nativeGame=0,nativeMap=0,itemSeed=0;uint16_t player=0;
    bool Valid() const noexcept {
        return uin&&Nonzero(session)&&connectionGeneration&&game&&stageGame&&map&&stageEpoch&&
            Nonzero(source)&&sourceEpoch&&Nonzero(stream)&&Nonzero(revision)&&Nonzero(perspective)&&
            nativeEpoch&&nativeGame&&nativeMap&&player;
    }
};
inline bool operator==(const Scope& a,const Scope& b) noexcept {
    return a.uin==b.uin&&a.session==b.session&&a.connectionGeneration==b.connectionGeneration&&
        a.game==b.game&&a.stageGame==b.stageGame&&a.map==b.map&&a.stageEpoch==b.stageEpoch&&
        a.source==b.source&&a.sourceEpoch==b.sourceEpoch&&a.stream==b.stream&&a.revision==b.revision&&
        a.perspective==b.perspective&&a.nativeEpoch==b.nativeEpoch&&a.nativeGame==b.nativeGame&&
        a.nativeMap==b.nativeMap&&a.itemSeed==b.itemSeed&&a.player==b.player;
}
struct Header {
    Kind kind=Kind::Begin;Status status=Status::None;Scope scope{};
    uint32_t index=0,count=0,chunkSize=0;uint64_t total=0;Digest digest{};
    uint32_t bodyLength=0,next=0;
};
struct Frame {Header header{};View body{};};
// All callbacks run synchronously. The host supplies the existing login's
// sign/verify capability; it retains account/socket/revocation responsibility.
// Hash is an ordinary SHA256 operation, never an origin or Apply witness.
using Sign=bool(*)(Direction,View,View,Digest&,void*);
using Verify=bool(*)(Direction,View,View,const Digest&,void*);
using Hash=bool(*)(View,Digest&,void*);
struct Crypto {Sign sign=nullptr;Verify verify=nullptr;Hash hash=nullptr;void* context=nullptr;};
inline bool DirectionValid(Direction value) noexcept {return value==Direction::Upload||value==Direction::Notice;}
inline bool BodyDigest(Kind kind) noexcept {return kind==Kind::Chunk||kind==Kind::SourceEnd||kind==Kind::ApplyEnd;}
inline Error Check(const Header& h) noexcept {
    if(!h.scope.Valid())return Error::Scope;
    if(h.total<8||h.total>MaxArchive||h.chunkSize<1024||h.chunkSize>MaxChunk||!h.count||h.count>MaxChunks||
        uint64_t(h.count)!=(h.total+uint64_t(h.chunkSize)-1)/uint64_t(h.chunkSize)||h.bodyLength>MaxChunk)return Error::Limit;
    const bool ack=h.kind==Kind::Ack||h.kind==Kind::Conflict;
    if(!ack&&h.status!=Status::None)return Error::Protocol;
    if(h.next>h.count||(!ack&&h.next))return Error::Protocol;
    switch(h.kind) {
    case Kind::Begin:if(h.index||h.bodyLength)return Error::Protocol;break;
    case Kind::Chunk: {
        if(h.index>=h.count)return Error::Limit;
        const uint64_t remaining=h.total-uint64_t(h.index)*h.chunkSize;
        const auto want=remaining<h.chunkSize?remaining:h.chunkSize;
        if(h.bodyLength!=want)return Error::Limit;
        break;
    }
    case Kind::Finish:if(h.index!=h.count||h.bodyLength)return Error::Protocol;break;
    case Kind::Ack:case Kind::Conflict:
        if(h.index>h.count||h.bodyLength||h.status<Status::Pending||h.status>Status::Retry)return Error::Protocol;
        if((h.kind==Kind::Conflict)!=(h.status==Status::Conflict))return Error::Protocol;
        break;
    case Kind::SourceEnd:case Kind::ApplyEnd:
        if(!h.bodyLength||h.bodyLength>4096)return Error::Limit;
        break;
    default:return Error::Protocol;
    }
    return Error::None;
}
namespace Detail {
inline void Put(unsigned char* out,uint64_t value,size_t bytes) noexcept {
    for(size_t i=0;i<bytes;++i){out[bytes-1-i]=static_cast<unsigned char>(value);value>>=8;}
}
inline uint64_t Get(const unsigned char* in,size_t bytes) noexcept {
    uint64_t value=0;for(size_t i=0;i<bytes;++i)value=(value<<8)|in[i];return value;
}
inline void Store(const Header& h,std::array<unsigned char,HeaderSize>& b) noexcept {
    b={};std::memcpy(b.data(),"NUA1",4);b[4]=1;b[5]=static_cast<unsigned char>(h.kind);b[7]=static_cast<unsigned char>(h.status);
    Put(b.data()+8,h.bodyLength,4);const auto& s=h.scope;
    Put(b.data()+12,s.uin,4);std::memcpy(b.data()+16,s.session.data(),16);Put(b.data()+32,s.connectionGeneration,8);
    Put(b.data()+40,s.game,4);Put(b.data()+44,s.stageGame,4);Put(b.data()+48,s.map,4);Put(b.data()+52,s.stageEpoch,8);
    std::memcpy(b.data()+60,s.source.data(),16);Put(b.data()+76,s.sourceEpoch,8);
    std::memcpy(b.data()+84,s.stream.data(),16);std::memcpy(b.data()+100,s.revision.data(),16);
    std::memcpy(b.data()+116,s.perspective.data(),16);Put(b.data()+132,s.nativeEpoch,8);
    Put(b.data()+140,s.nativeGame,4);Put(b.data()+144,s.nativeMap,4);Put(b.data()+148,s.itemSeed,4);
    Put(b.data()+152,s.player,2);Put(b.data()+154,h.next,2);Put(b.data()+156,h.index,4);
    Put(b.data()+160,h.count,4);Put(b.data()+164,h.chunkSize,4);Put(b.data()+168,h.total,8);
    std::memcpy(b.data()+176,h.digest.data(),32);
}
}
// A fixed-header parser for a bounded stream reader. Check this before reading
// a declared body. Scope must still be compared with a host-approved snapshot.
inline Error ParseHeader(View wire,Header& h) noexcept {
    h={};if(!wire.data||wire.size<HeaderSize)return Error::Protocol;
    const auto* b=wire.data;if(std::memcmp(b,"NUA1",4)||b[4]!=1||b[6])return Error::Protocol;
    h.kind=static_cast<Kind>(b[5]);h.status=static_cast<Status>(b[7]);h.bodyLength=uint32_t(Detail::Get(b+8,4));
    h.next=uint32_t(Detail::Get(b+154,2));auto& s=h.scope;
    s.uin=uint32_t(Detail::Get(b+12,4));std::memcpy(s.session.data(),b+16,16);s.connectionGeneration=Detail::Get(b+32,8);
    s.game=uint32_t(Detail::Get(b+40,4));s.stageGame=uint32_t(Detail::Get(b+44,4));s.map=uint32_t(Detail::Get(b+48,4));s.stageEpoch=Detail::Get(b+52,8);
    std::memcpy(s.source.data(),b+60,16);s.sourceEpoch=Detail::Get(b+76,8);
    std::memcpy(s.stream.data(),b+84,16);std::memcpy(s.revision.data(),b+100,16);std::memcpy(s.perspective.data(),b+116,16);
    s.nativeEpoch=Detail::Get(b+132,8);s.nativeGame=uint32_t(Detail::Get(b+140,4));s.nativeMap=uint32_t(Detail::Get(b+144,4));
    s.itemSeed=uint32_t(Detail::Get(b+148,4));s.player=uint16_t(Detail::Get(b+152,2));
    h.index=uint32_t(Detail::Get(b+156,4));h.count=uint32_t(Detail::Get(b+160,4));h.chunkSize=uint32_t(Detail::Get(b+164,4));
    h.total=Detail::Get(b+168,8);std::memcpy(h.digest.data(),b+176,32);return Check(h);
}
inline Error Encode(Header h,View body,Direction direction,const Crypto& crypto,
                    unsigned char* output,size_t capacity,size_t& written) {
    written=0;if(!DirectionValid(direction))return Error::Auth;
    if(body.size>MaxChunk)return Error::Limit;
    if((body.size&&!body.data)||!output)return Error::Protocol;
    h.bodyLength=uint32_t(body.size);
    const auto valid=Check(h);if(valid!=Error::None)return valid;
    const size_t size=HeaderSize+body.size+TagSize;if(capacity<size)return Error::Limit;
    if(BodyDigest(h.kind)) {
        if(!crypto.hash||!crypto.hash(body,h.digest,crypto.context))return Error::Hash;
    }
    std::array<unsigned char,HeaderSize> header{};Detail::Store(h,header);Digest tag{};
    if(!crypto.sign||!crypto.sign(direction,{header.data(),header.size()},body,tag,crypto.context))return Error::Auth;
    // Copy the borrowed body before the header so supported in-place overlap
    // cannot overwrite source bytes. Authentication already saw original bytes.
    if(body.size)std::memmove(output+HeaderSize,body.data,body.size);
    std::memcpy(output,header.data(),header.size());std::memcpy(output+HeaderSize+body.size,tag.data(),tag.size());
    written=size;return Error::None;
}
inline Error Decode(View wire,const Scope& expected,Direction direction,const Crypto& crypto,Frame& frame) {
    frame={};if(!DirectionValid(direction))return Error::Auth;
    if(wire.size>MaxFrame)return Error::Limit;
    Header h;const auto valid=ParseHeader(wire,h);if(valid!=Error::None)return valid;
    if(!expected.Valid()||!(h.scope==expected))return Error::Scope;
    if(wire.size!=HeaderSize+size_t(h.bodyLength)+TagSize)return Error::Protocol;
    const View body{wire.data+HeaderSize,h.bodyLength};Digest tag{};
    std::memcpy(tag.data(),wire.data+HeaderSize+h.bodyLength,tag.size());
    if(!crypto.verify||!crypto.verify(direction,{wire.data,HeaderSize},body,tag,crypto.context))return Error::Auth;
    if(BodyDigest(h.kind)) {
        Digest actual{};if(!crypto.hash||!crypto.hash(body,actual,crypto.context))return Error::Hash;
        if(actual!=h.digest){frame={h,body};return Error::Conflict;}
    }
    frame={h,body};return Error::None;
}
static_assert(MaxFrame==33008&&MaxChunks<65536,"NUA1 fixed format");
}
