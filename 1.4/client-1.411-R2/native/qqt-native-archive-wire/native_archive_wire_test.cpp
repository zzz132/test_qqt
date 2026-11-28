#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <bcrypt.h>
#include <algorithm>
#include <cstdio>
#include <stdexcept>
#include <string>
#include <vector>
#include "native_archive_wire.h"
#include "golden_fixture.h"
using namespace QqtNativeArchiveWire;
namespace {
size_t checks=0,cases=0;
void Need(bool value,const char* what){++checks;if(!value)throw std::runtime_error(what);}
struct Context {
    std::array<unsigned char,32> key{};ID identity{};
    size_t signs=0,verifies=0,hashes=0;
    bool revoked=false,failHash=false,failSign=false;
    Context(){key.fill(0xa5);identity[0]=1;}
};
bool DigestParts(bool mac,const unsigned char* key,size_t nkey,
                 const std::vector<View>& parts,Digest& out){
    BCRYPT_ALG_HANDLE algorithm=nullptr;BCRYPT_HASH_HANDLE hash=nullptr;
    if(BCryptOpenAlgorithmProvider(&algorithm,BCRYPT_SHA256_ALGORITHM,nullptr,
                                  mac?BCRYPT_ALG_HANDLE_HMAC_FLAG:0)<0)return false;
    DWORD objectSize=0,got=0;
    bool ok=BCryptGetProperty(algorithm,BCRYPT_OBJECT_LENGTH,
         reinterpret_cast<PUCHAR>(&objectSize),sizeof(objectSize),&got,0)>=0;
    std::vector<unsigned char> object(objectSize);
    if(ok)ok=BCryptCreateHash(algorithm,&hash,object.data(),objectSize,
        mac?const_cast<PUCHAR>(key):nullptr,mac?static_cast<ULONG>(nkey):0,0)>=0;
    for(auto part:parts){
        if(!ok)break;
        if(part.size)ok=part.data&&part.size<=UINT32_MAX&&
            BCryptHashData(hash,const_cast<PUCHAR>(part.data),static_cast<ULONG>(part.size),0)>=0;
    }
    if(ok)ok=BCryptFinishHash(hash,out.data(),static_cast<ULONG>(out.size()),0)>=0;
    if(hash)BCryptDestroyHash(hash);BCryptCloseAlgorithmProvider(algorithm,0);return ok;
}
bool Mac(Direction direction,View header,View body,Digest& out,Context& ctx){
    static constexpr char upload[]="QQTang native archive upload command v1";
    static constexpr char notice[]="QQTang native archive upload notice v1";
    if(ctx.revoked||ctx.failSign||!DirectionValid(direction))return false;
    const View domain=direction==Direction::Upload?
        View{reinterpret_cast<const unsigned char*>(upload),sizeof(upload)}:
        View{reinterpret_cast<const unsigned char*>(notice),sizeof(notice)};
    return DigestParts(true,ctx.key.data(),ctx.key.size(),{domain,{ctx.identity.data(),ctx.identity.size()},header,body},out);
}
bool SignCallback(Direction direction,View header,View body,Digest& out,void* raw){
    auto& ctx=*static_cast<Context*>(raw);++ctx.signs;return Mac(direction,header,body,out,ctx);
}
bool VerifyCallback(Direction direction,View header,View body,const Digest& tag,void* raw){
    auto& ctx=*static_cast<Context*>(raw);++ctx.verifies;Digest want{};
    if(!Mac(direction,header,body,want,ctx))return false;
    unsigned char difference=0;for(size_t i=0;i<tag.size();++i)difference|=want[i]^tag[i];return difference==0;
}
bool HashCallback(View bytes,Digest& out,void* raw){
    auto& ctx=*static_cast<Context*>(raw);++ctx.hashes;
    return !ctx.failHash&&DigestParts(false,nullptr,0,{bytes},out);
}
Scope Trusted(){
    Scope s;s.uin=10001;s.session[0]=1;s.connectionGeneration=3;
    s.game=11;s.stageGame=12;s.map=1601;s.stageEpoch=4;s.source[0]=2;s.sourceEpoch=7;
    s.stream[0]=3;s.revision[0]=4;s.perspective[0]=5;s.nativeEpoch=99;
    s.nativeGame=23;s.nativeMap=1601;s.itemSeed=81;s.player=1;return s;
}
Header Small(Kind kind){Header h;h.scope=Trusted();h.kind=kind;h.total=8;h.chunkSize=32768;h.count=1;return h;}
std::vector<unsigned char> Hex(const char* text){
    std::vector<unsigned char> out;for(size_t i=0;text[i];i+=2){
        auto nibble=[](char c)->unsigned{if(c>='0'&&c<='9')return c-'0';if(c>='a'&&c<='f')return c-'a'+10;throw std::runtime_error("hex digit");};
        Need(text[i+1]!=0,"hex pair");out.push_back(static_cast<unsigned char>((nibble(text[i])<<4)|nibble(text[i+1])));
    }return out;
}
void Empty(const Frame& frame){Need(!frame.body.data&&!frame.body.size&&!frame.header.scope.uin,"rejected frame must be empty");}
void Save(const std::wstring& directory,const wchar_t* name,View bytes){
    const auto path=directory+L"\\"+name;
    HANDLE file=CreateFileW(path.c_str(),GENERIC_WRITE,0,nullptr,CREATE_NEW,FILE_ATTRIBUTE_NORMAL,nullptr);
    Need(file!=INVALID_HANDLE_VALUE,"CreateNew fixture");DWORD count=0;
    const bool ok=WriteFile(file,bytes.data,static_cast<DWORD>(bytes.size),&count,nullptr)&&
        count==bytes.size&&FlushFileBuffers(file);const bool closed=CloseHandle(file)!=FALSE;Need(ok&&closed,"fixture write+flush+close");
}
template<typename F> void Case(const char* name,F test){test();++cases;std::printf("{\"case\":\"%s\",\"status\":\"PASS\"}\n",name);}
}
int wmain(int argc,wchar_t** argv){
    try{
        Need(argc==2,"owned output directory required");const std::wstring directory=argv[1];
        Context ctx;Crypto crypto{SignCallback,VerifyCallback,HashCallback,&ctx};
        const auto goldenHeader=Hex(GoldenHeader),goldenBody=Hex(GoldenBody),goldenTag=Hex(GoldenUploadTag);
        std::vector<unsigned char> golden=goldenHeader;golden.insert(golden.end(),goldenBody.begin(),goldenBody.end());golden.insert(golden.end(),goldenTag.begin(),goldenTag.end());
        std::array<unsigned char,MaxFrame> buffer{};size_t written=0;Frame frame;
        Case("independent-python-golden-encode-decode",[&]{
            Need(Encode(Small(Kind::Chunk),{goldenBody.data(),goldenBody.size()},Direction::Upload,crypto,buffer.data(),buffer.size(),written)==Error::None,"golden encode");
            Need(written==golden.size()&&std::equal(golden.begin(),golden.end(),buffer.begin()),"exact Python header+body+tag");
            Need(Decode({golden.data(),golden.size()},Trusted(),Direction::Upload,crypto,frame)==Error::None,"golden decode");
            Need(frame.header.scope==Trusted()&&frame.body.data==golden.data()+HeaderSize&&frame.body.size==8,"borrow exact body");
            Save(directory,L"cpp-small-chunk.bin",{buffer.data(),written});
        });
        Case("notice-direction-and-old-kdf-reject",[&]{
            Need(Decode({golden.data(),golden.size()},Trusted(),Direction::Notice,crypto,frame)==Error::Auth,"cross direction reject");Empty(frame);
            const auto old=Hex(GoldenOldTag);auto bad=golden;std::copy(old.begin(),old.end(),bad.end()-TagSize);
            Need(Decode({bad.data(),bad.size()},Trusted(),Direction::Upload,crypto,frame)==Error::Auth,"old KDF reject");Empty(frame);
            auto altered=ctx.identity;ctx.identity[1]=1;
            Need(Decode({golden.data(),golden.size()},Trusted(),Direction::Upload,crypto,frame)==Error::Auth,"borrowed session identity independent");ctx.identity=altered;
            Need(Encode(Small(Kind::Chunk),{goldenBody.data(),goldenBody.size()},Direction::Notice,crypto,buffer.data(),buffer.size(),written)==Error::None,"notice encode");
            const auto notice=Hex(GoldenNoticeTag);Need(std::equal(notice.begin(),notice.end(),buffer.begin()+written-TagSize),"notice domain exact Python tag");
        });
        Case("every-header-byte-mutation-rejected",[&]{
            for(size_t i=0;i<HeaderSize;++i){auto bad=golden;bad[i]^=1;
                Need(Decode({bad.data(),bad.size()},Trusted(),Direction::Upload,crypto,frame)!=Error::None,"mutated header reject");Empty(frame);}
        });
        Case("body-and-every-tag-byte-mutation-rejected",[&]{
            for(size_t i=HeaderSize;i<golden.size();++i){auto bad=golden;bad[i]^=1;
                Need(Decode({bad.data(),bad.size()},Trusted(),Direction::Upload,crypto,frame)==Error::Auth,"mutated authenticated byte reject");Empty(frame);}
        });
        Case("strict-framing-and-fixed-header-limit-before-crypto",[&]{
            for(size_t n=0;n<golden.size();++n){const auto before=ctx.verifies;
                Need(Decode({golden.data(),n},Trusted(),Direction::Upload,crypto,frame)!=Error::None,"all truncations reject");Empty(frame);Need(ctx.verifies==before,"truncated before MAC");}
            auto trailing=golden;trailing.push_back(0);const auto before=ctx.verifies;
            Need(Decode({trailing.data(),trailing.size()},Trusted(),Direction::Upload,crypto,frame)==Error::Protocol,"trailing reject");Empty(frame);
            Need(Decode({nullptr,10},Trusted(),Direction::Upload,crypto,frame)==Error::Protocol,"null reject");
            Need(Decode({golden.data(),MaxFrame+1},Trusted(),Direction::Upload,crypto,frame)==Error::Limit,"oversized View reject without pointer read");
            Need(ctx.verifies==before,"framing before MAC");
            auto bad=goldenHeader;Detail::Put(bad.data()+8,0xffffffff,4);Header parsed;
            Need(ParseHeader({bad.data(),bad.size()},parsed)==Error::Limit,"oversized fixed declaration reject before body");
        });
        Case("trusted-scope-is-not-reconstructed-from-wire",[&]{
            auto wrong=Trusted();wrong.sourceEpoch++;const auto before=ctx.verifies;
            Need(Decode({golden.data(),golden.size()},wrong,Direction::Upload,crypto,frame)==Error::Scope,"different trusted epoch");Empty(frame);
            wrong=Trusted();wrong.session={};Need(Decode({golden.data(),golden.size()},wrong,Direction::Upload,crypto,frame)==Error::Scope,"invalid trusted identity");
            Need(ctx.verifies==before,"scope before MAC");
            Header h=Small(Kind::Chunk);h.scope.itemSeed=0;
            Need(Encode(h,{goldenBody.data(),8},Direction::Upload,crypto,buffer.data(),buffer.size(),written)==Error::None,"known seed zero valid");
            Need(Decode({buffer.data(),written},h.scope,Direction::Upload,crypto,frame)==Error::None,"independent zero seed scope valid");
        });
        Case("authenticated-body-digest-contradiction-distinct-from-auth",[&]{
            auto bad=golden;bad[176]^=1;Digest tag{};
            Need(Mac(Direction::Upload,{bad.data(),HeaderSize},{bad.data()+HeaderSize,8},tag,ctx),"retag deliberate contradictory hash");
            std::copy(tag.begin(),tag.end(),bad.end()-TagSize);
            Need(Decode({bad.data(),bad.size()},Trusted(),Direction::Upload,crypto,frame)==Error::Conflict,"signed contradictory body");
            Need(frame.body.data==bad.data()+HeaderSize&&frame.body.size==8,"conflict retains authenticated evidence bytes");
        });
        Case("fixed-output-capacity-and-canaries",[&]{
            std::array<unsigned char,MaxFrame+2> guarded{};guarded.fill(0xcd);const auto before=ctx.signs;
            written=123;Need(Encode(Small(Kind::Chunk),{goldenBody.data(),8},Direction::Upload,crypto,guarded.data()+1,golden.size()-1,written)==Error::Limit,"small output reject");
            Need(!written&&ctx.signs==before&&std::all_of(guarded.begin(),guarded.end(),[](unsigned char v){return v==0xcd;}),"reject no output/crypto");
            Need(Encode(Small(Kind::Chunk),{goldenBody.data(),8},Direction::Upload,crypto,guarded.data()+1,golden.size(),written)==Error::None,"exact capacity encode");
            Need(guarded.front()==0xcd&&guarded[golden.size()+1]==0xcd,"write canaries");
        });
        Case("in-place-body-overlap",[&]{
            for(size_t offset:{size_t(0),size_t(8),HeaderSize,HeaderSize+1}){
                std::fill(buffer.begin(),buffer.end(),0);std::copy(goldenBody.begin(),goldenBody.end(),buffer.begin()+offset);
                Need(Encode(Small(Kind::Chunk),{buffer.data()+offset,8},Direction::Upload,crypto,buffer.data(),buffer.size(),written)==Error::None,"overlapping encode");
                Need(written==golden.size()&&std::equal(golden.begin(),golden.end(),buffer.begin()),"overlap exact bytes");}
        });
        Case("max-frame-and-2048-chunk-prefix-not-uint16-overflow",[&]{
            std::array<unsigned char,MaxChunk> body{};for(size_t i=0;i<body.size();++i)body[i]=static_cast<unsigned char>(i*29+7);
            auto h=Small(Kind::Chunk);h.total=MaxArchive;h.count=MaxChunks;h.index=MaxChunks-1;
            Need(Encode(h,{body.data(),body.size()},Direction::Upload,crypto,buffer.data(),buffer.size(),written)==Error::None&&written==MaxFrame,"maximum frame");
            Need(Decode({buffer.data(),written},Trusted(),Direction::Upload,crypto,frame)==Error::None&&frame.header.index==2047,"max chunk decode");
            Save(directory,L"cpp-max-last-chunk.bin",{buffer.data(),written});
            h.kind=Kind::Ack;h.status=Status::ArchiveReceived;h.index=MaxChunks;h.next=MaxChunks;
            Need(Encode(h,{},Direction::Notice,crypto,buffer.data(),buffer.size(),written)==Error::None,"ACK next2048");
            Need(Decode({buffer.data(),written},Trusted(),Direction::Notice,crypto,frame)==Error::None&&frame.header.next==2048,"ACK uint16 big endian");
            Save(directory,L"cpp-max-ack.bin",{buffer.data(),written});
            h.total++;Need(Encode(h,{},Direction::Notice,crypto,buffer.data(),buffer.size(),written)==Error::Limit,"archive above64MiB reject");
        });
        Case("begin-finish-ack-conflict-all-kinds-byte-contract",[&]{
            for(auto kind:{Kind::Begin,Kind::Finish,Kind::Ack,Kind::Conflict}){
                auto h=Small(kind);Need(HashCallback({goldenBody.data(),goldenBody.size()},h.digest,&ctx),"small whole-archive digest");
                const auto direction=(kind==Kind::Ack||kind==Kind::Conflict)?Direction::Notice:Direction::Upload;
                if(kind==Kind::Finish)h.index=1;
                if(kind==Kind::Ack){h.status=Status::ArchiveReceived;h.index=h.next=1;}
                if(kind==Kind::Conflict)h.status=Status::Conflict;
                Need(Encode(h,{},direction,crypto,buffer.data(),buffer.size(),written)==Error::None,"control kind encode");
                Need(written==HeaderSize+TagSize&&Decode({buffer.data(),written},Trusted(),direction,crypto,frame)==Error::None,"control kind decode");
                const wchar_t* name=kind==Kind::Begin?L"cpp-small-begin.bin":kind==Kind::Finish?L"cpp-small-finish.bin":kind==Kind::Ack?L"cpp-small-ack.bin":L"cpp-conflict.bin";
                Save(directory,name,{buffer.data(),written});
            }
        });
        Case("end-evidence-wire-only-no-witness-authority",[&]{
            std::array<unsigned char,4096> body{};body.fill(0x6d);
            for(auto kind:{Kind::SourceEnd,Kind::ApplyEnd}){
                Need(Encode(Small(kind),{body.data(),body.size()},Direction::Upload,crypto,buffer.data(),buffer.size(),written)==Error::None,"end evidence bound encode");
                Need(Decode({buffer.data(),written},Trusted(),Direction::Upload,crypto,frame)==Error::None&&frame.body.size==4096,"end evidence wire only decode");
                Save(directory,kind==Kind::SourceEnd?L"cpp-source-end.bin":L"cpp-apply-end.bin",{buffer.data(),written});
                Need(Encode(Small(kind),{},Direction::Upload,crypto,buffer.data(),buffer.size(),written)==Error::Limit,"empty end rejected");
            }
        });
        Case("null-callbacks-failures-revocation-no-fallback",[&]{
            Crypto nil{};Need(Encode(Small(Kind::Chunk),{goldenBody.data(),8},Direction::Upload,nil,buffer.data(),buffer.size(),written)==Error::Hash&&!written,"no hash callback");
            Need(Decode({golden.data(),golden.size()},Trusted(),Direction::Upload,nil,frame)==Error::Auth,"no verifier");Empty(frame);
            auto missingSign=crypto;missingSign.sign=nullptr;Need(Encode(Small(Kind::Chunk),{goldenBody.data(),8},Direction::Upload,missingSign,buffer.data(),buffer.size(),written)==Error::Auth&&!written,"no signer");
            ctx.failHash=true;Need(Encode(Small(Kind::Chunk),{goldenBody.data(),8},Direction::Upload,crypto,buffer.data(),buffer.size(),written)==Error::Hash&&!written,"hash failure");
            Need(Decode({golden.data(),golden.size()},Trusted(),Direction::Upload,crypto,frame)==Error::Hash,"decode hash failure");Empty(frame);ctx.failHash=false;
            ctx.revoked=true;Need(Encode(Small(Kind::Chunk),{goldenBody.data(),8},Direction::Upload,crypto,buffer.data(),buffer.size(),written)==Error::Auth&&!written,"revoked signer");
            Need(Decode({golden.data(),golden.size()},Trusted(),Direction::Upload,crypto,frame)==Error::Auth,"revoked verifier");Empty(frame);ctx.revoked=false;
            Need(Decode({golden.data(),golden.size()},Trusted(),static_cast<Direction>(3),crypto,frame)==Error::Auth,"unknown direction");
        });
        Case("invalid-shapes-refused-before-sign",[&]{
            std::vector<Header> bad;auto add=[&](Header h){bad.push_back(h);};auto h=Small(Kind::Begin);
            h.total=7;add(h);h=Small(Kind::Begin);h.chunkSize=1023;add(h);h.chunkSize=32769;add(h);
            h=Small(Kind::Begin);h.count=0;add(h);h.count=2;add(h);h.count=2049;add(h);
            h=Small(Kind::Begin);h.next=1;add(h);h=Small(Kind::Begin);h.index=1;add(h);
            h=Small(Kind::Finish);h.index=0;add(h);h=Small(Kind::Ack);h.status=Status::None;add(h);
            h=Small(Kind::Conflict);h.status=Status::Pending;add(h);h=Small(Kind::Ack);h.status=Status::Conflict;add(h);
            h=Small(Kind::Ack);h.status=Status::Durable;h.next=2;add(h);h.next=0;h.index=2;add(h);
            h=Small(static_cast<Kind>(255));add(h);h=Small(Kind::Begin);h.scope.uin=0;add(h);
            const auto before=ctx.signs;for(auto invalid:bad)Need(Encode(invalid,{},Direction::Upload,crypto,buffer.data(),buffer.size(),written)!=Error::None&&!written,"invalid shape");
            Need(ctx.signs==before,"shape before sign");
            Need(Encode(Small(Kind::Chunk),{nullptr,8},Direction::Upload,crypto,buffer.data(),buffer.size(),written)==Error::Protocol,"null input");
            Need(Encode(Small(Kind::Chunk),{goldenBody.data(),MaxChunk+1},Direction::Upload,crypto,buffer.data(),buffer.size(),written)==Error::Limit,"oversized input without reading");
        });
        std::printf("{\"status\":\"PASS_WIRE_COMPONENT_ONLY\",\"cases\":%zu,\"checks\":%zu,\"pointer_bits\":%zu,\"production_login_bound\":false,\"socket_used\":false,\"native_game_started\":false}\n",cases,checks,sizeof(void*)*8);
        return 0;
    }catch(const std::exception& ex){std::fprintf(stderr,"FAIL: %s (checks=%zu cases=%zu)\n",ex.what(),checks,cases);return 1;}
}
