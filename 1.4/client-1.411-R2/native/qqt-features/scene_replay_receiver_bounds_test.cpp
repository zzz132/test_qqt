#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <atomic>
#include <cstdio>
#include <cstring>
#include <stdexcept>
#include <thread>
#include "scene_replay_inflate.h"
namespace Gate {
static thread_local int id=-1;
static HANDLE entered[2],release[2];
inline bool Inflate(const std::vector<unsigned char>& input,size_t limit,std::vector<unsigned char>& output){
    if(id>=0){const int selected=id;id=-1;SetEvent(entered[selected]);
        if(WaitForSingleObject(release[selected],3000)!=WAIT_OBJECT_0)throw std::runtime_error("owned gate timeout");}
    return QqtSceneCodec::Inflate(input,limit,output);
}
}
namespace QqtSceneCodec {inline bool IndependentInflate(const std::vector<unsigned char>& i,size_t l,std::vector<unsigned char>& o){return Gate::Inflate(i,l,o);}}
#define Inflate IndependentInflate
#include "scene_replay_receiver.h"
#undef Inflate
#include "scene_codec.h"
using QqtSceneData::Bytes;using QqtSceneData::Digest;
static unsigned checks=0,failed=0;
static void Check(bool okay,const char* label){++checks;if(!okay){++failed;std::fprintf(stderr,"FAIL %s\n",label);}}
static void Need(bool okay,const char* message){if(!okay)throw std::runtime_error(message);}
static void LE16(Bytes& b,size_t p,unsigned n){b[p]=static_cast<unsigned char>(n);b[p+1]=static_cast<unsigned char>(n>>8);}
static void LE32(Bytes& b,size_t p,unsigned n){for(unsigned i=0;i<4;++i)b[p+i]=static_cast<unsigned char>(n>>(8*i));}
static void BE32(Bytes& b,size_t p,unsigned n){for(unsigned i=0;i<4;++i)b[p+3-i]=static_cast<unsigned char>(n>>(8*i));}
static unsigned Random(unsigned& n){n^=n<<13;n^=n>>17;n^=n<<5;return n;}
static Bytes Asset(unsigned edge,unsigned seed,bool noise=false){
    Bytes b(44+size_t(edge)*edge*4);std::memcpy(b.data(),"QSA2",4);LE16(b,36,edge);LE16(b,38,edge);std::memcpy(b.data()+40,"RGBA",4);
    unsigned state=seed;for(size_t p=44;p<b.size();p+=4){unsigned value=noise?Random(state):seed;
        b[p]=static_cast<unsigned char>(value);b[p+1]=static_cast<unsigned char>(value>>8);b[p+2]=static_cast<unsigned char>(value>>16);
        b[p+3]=noise?static_cast<unsigned char>((value>>24)|1u):255;}
    Digest hash{};Need(QqtSceneReplay::Hash(b.data()+36,b.size()-36,hash),"real asset digest");std::memcpy(b.data()+4,hash.data(),32);return b;
}
static Digest Key(const Bytes& b){Digest key{};std::memcpy(key.data(),b.data()+4,32);return key;}
static bool Feed(unsigned kind,unsigned seq,const Bytes& raw,unsigned epoch,bool* seen=nullptr){
    const auto encoded=QqtSceneCodec::Deflate(raw.data(),raw.size());Need(!encoded.empty(),"real deflate");
    bool observed=false;for(size_t offset=0;offset<encoded.size();offset+=58000){size_t count=std::min(size_t(58000),encoded.size()-offset);
        Bytes p(15+count);p[0]='C';p[1]=static_cast<unsigned char>(kind);p[2]=kind=='S'&&offset+count==encoded.size()?1:2;
        BE32(p,3,seq);BE32(p,7,unsigned(encoded.size()));BE32(p,11,unsigned(offset));std::memcpy(p.data()+15,encoded.data()+offset,count);
        bool published=false;if(!QqtSceneReplay::Receive(p.data(),p.size(),epoch,published)){if(seen)*seen=observed;return false;}observed|=published;}
    if(seen)*seen=observed;return true;
}
static Bytes Frame(unsigned sequence,const std::vector<Digest>& references){
    Bytes raw(86+references.size()*90);std::memcpy(raw.data(),"QSC2",4);LE32(raw,4,sequence);LE16(raw,8,800);LE16(raw,10,600);LE16(raw,12,unsigned(references.size()+1));
    LE16(raw,22,16);LE16(raw,44,800);LE16(raw,46,600);
    for(size_t i=0;i<references.size();++i){const auto p=86+i*90;raw[p]=1;raw[p+1]=1;LE16(raw,p+2,16);
        for(unsigned n:{4u,5u,6u,7u})raw[p+n]=1;raw[p+9]=36;raw[p+10]=2;raw[p+13]=1;
        LE16(raw,p+24,800);LE16(raw,p+26,600);std::memcpy(raw.data()+p+32,references[i].data(),32);LE16(raw,p+64,1);}
    QqtSceneData::Frame check;Need(QqtSceneData::Parse(raw,check),"valid frame fixture");return raw;
}
static Bytes Read(){unsigned version=0;unsigned n=QqtSceneReplay::Read(nullptr,0,&version,true);Bytes b(n);if(n)Need(QqtSceneReplay::Read(b.data(),n,&version,true)==n,"frame copy");return b;}
static void CompressedBacking(){
    QqtSceneReplay::Reset();auto& s=QqtSceneReplay::Get();const auto epoch=s.epoch.load();
    for(unsigned i=1;i<=3;++i)Need(Feed('A',i,Asset(1024,i,true),epoch),"large valid noisy asset admitted");
    size_t sizes=0,capacities=0;for(const auto& pair:s.assets){sizes+=pair.second.encoded->size();capacities+=pair.second.encoded->capacity();}
    std::printf("{\"case\":\"compressed_owned_backing\",\"assets\":%zu,\"accounted_bytes\":%zu,\"vector_sizes\":%zu,\"vector_capacities\":%zu,\"limit\":16777216}\n",s.assets.size(),s.bytes,sizes,capacities);
    Check(s.bytes==sizes&&sizes<=16777216,"compressed logical bytes correct");
    Check(capacities<=16777216,"compressed retained backing bounded");
    const auto before=s.bytes;Check(!Feed('A',4,Asset(1024,4,true),epoch),"logical compressed budget rejects fourth noisy asset");
    Check(s.assets.size()==3&&s.bytes==before&&!s.decoding,"compressed rejection retains prior assets and releases lease");
}
static void PixelReferencesAndReset(){
    QqtSceneReplay::Reset();auto& s=QqtSceneReplay::Get();const auto epoch=s.epoch.load();std::vector<Digest> keys;Bytes oldest;
    for(unsigned i=1;i<=9;++i){auto b=Asset(1024,i);keys.push_back(Key(b));if(i==1)oldest=b;
        Need(Feed('A',i,b,epoch),"flat asset admitted");}
    std::vector<Digest> eight(keys.begin(),keys.begin()+8);auto valid=Frame(100,eight);bool published=false;
    Check(Feed('S',10,valid,epoch,&published)&&published,"exact32MiB unique reference pixels accepted");
    Check(!Feed('S',11,Frame(101,keys),epoch,&published)&&!published&&Read()==valid,"over32MiB references refused without replacing frame");
    std::vector<Digest> duplicated(9,keys.front());Check(Feed('S',11,Frame(102,duplicated),epoch,&published)&&published,"repeated references charged once per material");
    Digest absent{};absent[1]=1;Check(!Feed('S',12,Frame(103,{absent}),epoch)&&Read()==Frame(102,duplicated),"missing asset cannot commit frame");
    auto mismatch=oldest;mismatch[44]^=1;Check(!Feed('A',12,mismatch,epoch)&&s.assets.size()==9,"actual SHA mismatch refused");
    Need(!s.assets.at(keys.front()).decoded,"first raw genuinely evicted");
    unsigned result=999;Bytes output(oldest.size(),0xaa);std::thread cold([&]{Gate::id=0;result=QqtSceneReplay::Asset(keys.front().data(),output.data(),unsigned(output.size()));});
    Need(WaitForSingleObject(Gate::entered[0],2000)==WAIT_OBJECT_0,"cold Asset paused outside lock");
    QqtSceneReplay::Reset();const auto next=s.epoch.load();Need(Feed('A',1,oldest,next),"new stream admits same digest");
    auto replacement=s.assets.at(keys.front()).decoded;SetEvent(Gate::release[0]);cold.join();
    Check(result==0&&output==Bytes(output.size(),0xaa),"reset revokes cold old decode before output copy");
    Check(s.assets.size()==1&&s.assets.at(keys.front()).decoded==replacement,"old cold completion cannot pollute new cache same digest");
}
static void OperationLease(){
    for(unsigned i=0;i<2;++i){ResetEvent(Gate::entered[i]);ResetEvent(Gate::release[i]);}
    QqtSceneReplay::Reset();auto& s=QqtSceneReplay::Get();const auto old=s.epoch.load();const auto one=Asset(1,31),two=Asset(1,32);
    bool oldResult=true,newResult=false;std::thread oldWorker([&]{Gate::id=0;oldResult=Feed('A',1,one,old);});
    Need(WaitForSingleObject(Gate::entered[0],2000)==WAIT_OBJECT_0,"old receive decode gate");
    QqtSceneReplay::Reset();const auto current=s.epoch.load();std::thread newWorker([&]{Gate::id=1;newResult=Feed('A',1,two,current);});
    Need(WaitForSingleObject(Gate::entered[1],2000)==WAIT_OBJECT_0,"new receive decode gate");SetEvent(Gate::release[0]);oldWorker.join();
    Check(!oldResult,"old Receive completion refused");
    {QqtSceneReplay::Exclusive held(s.lock);Check(s.decoding,"old lease destruction cannot unlock new epoch decode");}
    Check(!Feed('S',2,Frame(1,{}),current),"second receive rejected during active new operation");
    SetEvent(Gate::release[1]);newWorker.join();
    Check(newResult&&!s.decoding&&s.assets.count(Key(two))==1&&s.assets.count(Key(one))==0,"only new operation commits, lease then releases");
}
int wmain(int argc,wchar_t** argv){try{
    Need(argc==2,"one exact zlib path");HMODULE z=LoadLibraryExW(argv[1],nullptr,LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|LOAD_LIBRARY_SEARCH_DEFAULT_DIRS);Need(z!=nullptr,"pinned zlib");
    for(unsigned i=0;i<2;++i){Gate::entered[i]=CreateEventW(nullptr,TRUE,FALSE,nullptr);Gate::release[i]=CreateEventW(nullptr,TRUE,FALSE,nullptr);}
    CompressedBacking();PixelReferencesAndReset();OperationLease();
    QqtSceneReplay::Reset();for(unsigned i=0;i<2;++i){CloseHandle(Gate::entered[i]);CloseHandle(Gate::release[i]);}FreeLibrary(z);
    std::printf("{\"checks\":%u,\"failures\":%u,\"real_win32_threads_zlib_SHA\":true,\"game_network_original_engine\":false}\n",checks,failed);return failed?23:0;
}catch(const std::exception& e){std::fprintf(stderr,"fixture failure: %s\n",e.what());return 24;}}
