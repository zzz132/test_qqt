#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <winsock2.h>
#include <windows.h>
#include <algorithm>
#include <cassert>
#include <cstdio>
#include <thread>
#include <mutex>
#include <chrono>
struct PyObject;
static int (__cdecl* parse)(PyObject*, const char*, ...);
static PyObject* (__cdecl* integer)(long);
static PyObject* (__cdecl* buildValue)(const char*, ...);
#include "spectator_screen.h"

static std::atomic<unsigned> queries{0}, scenes{0}, damages{0}, invalid{0}, produced{0};
static std::atomic<bool> producing{true};
static std::vector<uint64_t> sceneAt;
static std::vector<uint32_t> sceneSequence;
static void LE16(std::vector<unsigned char>& b,size_t at,unsigned x){b[at]=x;b[at+1]=x>>8;}
static void LE32(std::vector<unsigned char>& b,size_t at,unsigned x){for(unsigned i=0;i<4;++i)b[at+i]=x>>(i*8);}
static std::vector<unsigned char> ClearFrame(unsigned seq){
    std::vector<unsigned char> b(86,0);memcpy(b.data(),"QSC2",4);LE32(b,4,seq);
    LE16(b,8,800);LE16(b,10,600);LE16(b,12,1);LE16(b,22,16);
    LE32(b,36,0xff102030u);LE16(b,44,800);LE16(b,46,600);
    QqtSceneData::Frame checked;assert(QqtSceneData::Parse(b,checked));return b;
}
static bool Transfer(SOCKET s,void* p,int n,bool send){return QqtScreen::Transfer(s,p,n,send);}
static unsigned BE(const unsigned char* p){return QqtSceneData::BE32(p);}
static void Serve(SOCKET listener,const std::string& mode){
    SOCKET s=accept(listener,nullptr,nullptr);if(s==INVALID_SOCKET){++invalid;return;}
    DWORD timeout=2000;setsockopt(s,SOL_SOCKET,SO_RCVTIMEO,reinterpret_cast<char*>(&timeout),sizeof(timeout));
    std::vector<unsigned char> compressed,raw(2*1024*1024);
    uint32_t transfer=0,total=0;
    for(;;){
        uint32_t net=0;if(!Transfer(s,&net,4,false))break;const unsigned size=ntohl(net);
        if(size<73||size>60087){++invalid;break;}
        std::vector<unsigned char> b(size-4);if(!Transfer(s,b.data(),int(b.size()),false))break;
        if(memcmp(b.data(),"QSV1",4)){++invalid;break;}
        unsigned char answer=mode=="idle"?'N':mode=="damage"?'A':'S';
        if(b[4]=='Q')++queries;
        else if(b[4]=='D')++damages;
        else if(b[4]=='G'){
            if(b.size()<82||b[69]!='S'){++invalid;break;}
            unsigned id=BE(b.data()+70),wanted=BE(b.data()+74),offset=BE(b.data()+78);
            if(offset==0){compressed.clear();transfer=id;total=wanted;}
            if(id!=transfer||total!=wanted||total>2*1024*1024||offset!=compressed.size()||b.size()-82>total-offset){++invalid;break;}
            compressed.insert(compressed.end(),b.begin()+82,b.end());
            if(compressed.size()==total){
                using Inflate=int(__cdecl*)(unsigned char*,unsigned long*,const unsigned char*,unsigned long);
                auto inflate=reinterpret_cast<Inflate>(GetProcAddress(GetModuleHandleW(L"zlib1.dll"),"uncompress"));
                unsigned long n=static_cast<unsigned long>(raw.size());
                if(!inflate||inflate(raw.data(),&n,compressed.data(),static_cast<unsigned long>(compressed.size()))!=0){++invalid;break;}
                QqtSceneData::Bytes body(raw.begin(),raw.begin()+n);QqtSceneData::Frame checked;
                if(!QqtSceneData::Parse(body,checked)||(!sceneSequence.empty()&&checked.sequence<=sceneSequence.back())){++invalid;break;}
                if(sceneAt.size()>=512){++invalid;break;}
                sceneAt.push_back(QqtScreen::Microseconds());sceneSequence.push_back(checked.sequence);++scenes;
            }
        }else {++invalid;break;}
        unsigned char response[5]{0,0,0,5,answer};if(!Transfer(s,response,5,true))break;
    }
    closesocket(s);
}
int main(int argc,char**argv){
    const std::string mode=argc>1?argv[1]:"scene";
    if(mode!="scene"&&mode!="idle"&&mode!="damage")return 90;
    wchar_t module[32768];DWORD length=GetModuleFileNameW(nullptr,module,32768);if(!length||length>=32768)return 91;
    std::wstring path(module,length);path.resize(path.find_last_of(L"\\/")+1);path+=L"zlib1.dll";
    if(!LoadLibraryExW(path.c_str(),nullptr,LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|LOAD_LIBRARY_SEARCH_DEFAULT_DIRS))return 92;
    WSADATA ws{};if(WSAStartup(MAKEWORD(2,2),&ws))return 93;
    SOCKET listener=socket(AF_INET,SOCK_STREAM,IPPROTO_TCP);sockaddr_in addr{};addr.sin_family=AF_INET;addr.sin_addr.s_addr=htonl(INADDR_LOOPBACK);addr.sin_port=0;
    if(bind(listener,reinterpret_cast<sockaddr*>(&addr),sizeof(addr))||listen(listener,1))return 94;
    int addrlen=sizeof(addr);getsockname(listener,reinterpret_cast<sockaddr*>(&addr),&addrlen);
    auto& state=QqtScreen::Get();state.ticket=std::string(64,'a');state.endpoint=addr;state.mode=1;state.heartbeat=GetTickCount64();
    std::thread server(Serve,listener,mode);
    HANDLE worker=CreateThread(nullptr,0,QqtScreen::Worker,nullptr,0,nullptr);if(!worker)return 95;
    std::thread producer([&](){
        while(producing){
            state.heartbeat=GetTickCount64();
            if(mode=="scene"&&QqtSceneRequest()){
                auto frame=ClearFrame(++produced);QqtSceneSubmit(frame.data(),unsigned(frame.size()));
            }
            Sleep(1);
        }
    });
    if(mode=="damage"){
        QqtContest::Set("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",2);
        for(unsigned i=1;i<=20;++i)QqtContest::Record(i,1);
    }
    const uint64_t start=QqtScreen::Microseconds();
    Sleep(mode=="scene"?3200:mode=="idle"?1200:700);
    producing=false;producer.join();QqtScreen::Stop();
    server.join();closesocket(listener);
    const uint64_t closeStart=QqtScreen::Microseconds();
    while(state.socket.load()!=INVALID_SOCKET&&QqtScreen::Microseconds()-closeStart<2000000)Sleep(1);
    unsigned afterStop=scenes;Sleep(150);const bool stopped=state.mode==0&&state.socket.load()==INVALID_SOCKET&&scenes==afterStop;
    CloseHandle(worker); // Production Worker remains idle until this owned process exits; no TerminateThread.
    double fps=sceneAt.size()>1?double(sceneAt.size()-1)*1000000.0/double(sceneAt.back()-sceneAt.front()):0;
    unsigned long long minGap=0,maxGap=0;
    if(sceneAt.size()>1){minGap=~0ull;for(size_t i=1;i<sceneAt.size();++i){auto g=sceneAt[i]-sceneAt[i-1];minGap=std::min(minGap,static_cast<unsigned long long>(g));maxGap=std::max(maxGap,static_cast<unsigned long long>(g));}}
    bool success=!invalid&&stopped;
    if(mode=="scene")success=success&&scenes>=26&&scenes<=36&&fps>=8.5&&fps<=10.8&&minGap>=75000;
    if(mode=="idle")success=success&&scenes==0&&queries>=2&&queries<=4;
    if(mode=="damage")success=success&&damages==20&&QqtContest::Get().hits.empty();
    std::printf("{\"mode\":\"%s\",\"full_original_worker\":true,\"owned_loopback_socket\":true,\"produced\":%u,\"uploaded_scenes\":%u,\"queries\":%u,\"damage_acknowledged\":%u,\"invalid\":%u,\"stop_verified\":%s,\"measured_upload_fps\":%.8f,\"min_gap_us\":%llu,\"max_gap_us\":%llu,\"elapsed_us\":%llu,\"passed\":%s}\n",mode.c_str(),produced.load(),scenes.load(),queries.load(),damages.load(),invalid.load(),stopped?"true":"false",fps,minGap,maxGap,static_cast<unsigned long long>(QqtScreen::Microseconds()-start),success?"true":"false");
    return success?0:23;
}
