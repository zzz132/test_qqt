// Candidate-only own Windows/socket tests. No hooks installed, game DLL,
// MFC, protected provider, VM, real account, external process or game queue.
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#define QQT_SOCKET_REGISTRATION_TEST
#include "socket_registration_observation.h"
#define wmain QqtOwnerCandidateReaderMain
#include "socket_observation_read.cpp"
#undef wmain
#include <atomic>
#include <cstdio>
#include <functional>
#include <future>
#include <stdexcept>
#include <thread>
#include <vector>

namespace O = QqtSocketRegistrationObservation;
namespace F = QqtSocketRegistration;
namespace Ch = qqt_snapshot_channel;
namespace QqtSocketRegistrationObservation {
struct TestAccess { static void PublishNow(Observer& o) { o.nextPublication_.store(0); o.MaybePublish(); } };
}
static void Need(bool value,const char* message) { if(!value) throw std::runtime_error(std::string("FIXTURE: ")+message); }
static void Require(bool value,const char* message) { if(!value) throw std::runtime_error(std::string("BUSINESS: ")+message); }
static void NoGame() {
    for(const auto* name:{L"QQTPPP.dll",L"QQTSection.dll",L"NetCenter.dll",L"TenQQt.dll",L"vqqsdl.dll",L"MFC42.dll"})
        Need(GetModuleHandleW(name)==nullptr,"game/MFC module is not loaded");
}
static O::Errors Seed(DWORD n) { SetLastError(n); WSASetLastError(static_cast<int>(n)); return O::Errors::Capture(); }
static bool Same(O::Errors a,O::Errors b) { return a.winsock==b.winsock && a.win32==b.win32; }
static std::atomic<unsigned> ownerQueries{0};
static DWORD WINAPI CountedOwner(HWND w,LPDWORD p) { ++ownerQueries; return GetWindowThreadProcessId(w,p); }
struct QueryCounter {
    QueryCounter() { O::windowOwnerQueryForTest=&CountedOwner; }
    ~QueryCounter() { O::windowOwnerQueryForTest=nullptr; }
};
struct Observation {
    O::Observer observer; O::Observer* previous=nullptr;
    Observation() { Need(observer.Open(),"own RSO2 observer channel"); previous=O::active.exchange(&observer); }
    ~Observation() { O::active.store(previous); observer.Retire(); }
    F::Snapshot Copy() { F::Snapshot s{}; Need(observer.core.Snapshot(s,GetTickCount64()),"own facts snapshot"); return s; }
};
static const F::SocketFacts& Find(const F::Snapshot& s,SOCKET socket) {
    for(const auto& row:s.sockets) if(row.generation && row.socket==static_cast<uint64_t>(socket)) return row;
    throw std::runtime_error("BUSINESS: missing socket row");
}
struct Window {
    static constexpr UINT message=WM_APP+791;
    HWND value=nullptr; ATOM atom=0; std::wstring name;
    std::atomic<SOCKET> receiver{INVALID_SOCKET};
    std::atomic<unsigned> reads{0}; std::atomic<int> readResult{-2};
    HANDLE arrived=nullptr;
    Window() {
        name=L"QQT.OwnOwner."+std::to_wstring(GetCurrentProcessId())+L"."+std::to_wstring(GetCurrentThreadId());
        WNDCLASSW wc{}; wc.lpfnWndProc=&Proc; wc.hInstance=GetModuleHandleW(nullptr); wc.lpszClassName=name.c_str();
        atom=RegisterClassW(&wc); Need(atom!=0,"own window class");
        arrived=CreateEventW(nullptr,TRUE,FALSE,nullptr); Need(arrived!=nullptr,"own receive signal");
        value=CreateWindowExW(0,name.c_str(),L"Own HWND owner sample",0,0,0,0,0,HWND_MESSAGE,nullptr,wc.hInstance,this);
        Need(value!=nullptr,"own message-only window");
    }
    void Destroy() { if(value) { Need(DestroyWindow(value)!=FALSE,"destroy own HWND on owner thread"); value=nullptr; } }
    ~Window() { if(value) DestroyWindow(value); if(arrived) CloseHandle(arrived); if(atom) UnregisterClassW(name.c_str(),GetModuleHandleW(nullptr)); }
    static LRESULT CALLBACK Proc(HWND w,UINT msg,WPARAM wp,LPARAM lp) {
        auto* self=reinterpret_cast<Window*>(GetWindowLongPtrW(w,GWLP_USERDATA));
        if(msg==WM_NCCREATE) {
            self=static_cast<Window*>(reinterpret_cast<CREATESTRUCTW*>(lp)->lpCreateParams);
            SetWindowLongPtrW(w,GWLP_USERDATA,reinterpret_cast<LONG_PTR>(self));
        }
        if(self && msg==message && static_cast<SOCKET>(wp)==self->receiver.load() &&
            WSAGETSELECTEVENT(lp)==FD_READ && WSAGETSELECTERROR(lp)==0) {
            char buffer[64]{}; const int got=::recvfrom(self->receiver.load(),buffer,sizeof(buffer),0,nullptr,nullptr);
            if(got>=0) {
                const char expected[]="own-owner-thread";
                self->readResult.store(got==static_cast<int>(sizeof(expected)) && !std::memcmp(buffer,expected,sizeof(expected))?got:-3);
                ++self->reads; SetEvent(self->arrived);
            }
            return 0;
        }
        return DefWindowProcW(w,msg,wp,lp);
    }
};
struct ThreadWindow {
    Window* window=nullptr; DWORD threadId=0; std::thread worker;
    ThreadWindow() {
        std::promise<std::pair<Window*,DWORD>> result; auto future=result.get_future();
        worker=std::thread([promise=std::move(result)]() mutable {
            try {
                Window owned; promise.set_value({&owned,GetCurrentThreadId()});
                MSG message{}; while(GetMessageW(&message,nullptr,0,0)>0) { TranslateMessage(&message); DispatchMessageW(&message); }
            } catch(...) { try { promise.set_exception(std::current_exception()); } catch(...) {} }
        });
        try { auto value=future.get(); window=value.first; threadId=value.second; }
        catch(...) { worker.join(); throw; }
    }
    ~ThreadWindow() { if(worker.joinable()) { PostThreadMessageW(threadId,WM_QUIT,0,0); worker.join(); } }
};
struct OwnSockets {
    SOCKET input=INVALID_SOCKET,output=INVALID_SOCKET; sockaddr_in address{};
    OwnSockets() {
        input=::socket(AF_INET,SOCK_DGRAM,IPPROTO_UDP); output=::socket(AF_INET,SOCK_DGRAM,IPPROTO_UDP);
        Need(input!=INVALID_SOCKET && output!=INVALID_SOCKET,"own UDP sockets");
        address.sin_family=AF_INET; address.sin_addr.s_addr=htonl(INADDR_LOOPBACK);
        Need(::bind(input,reinterpret_cast<sockaddr*>(&address),sizeof(address))==0,"own UDP bind");
        int size=sizeof(address); Need(::getsockname(input,reinterpret_cast<sockaddr*>(&address),&size)==0,"own UDP port");
    }
    ~OwnSockets() { if(input!=INVALID_SOCKET) ::closesocket(input); if(output!=INVALID_SOCKET) ::closesocket(output); }
    void Send() {
        const char text[]="own-owner-thread";
        Need(::sendto(output,text,sizeof(text),0,reinterpret_cast<sockaddr*>(&address),sizeof(address))==sizeof(text),"own UDP send");
    }
};
struct NativeCall {
    SOCKET socket=INVALID_SOCKET; HWND window=nullptr; UINT message=Window::message; long mask=FD_READ;
    unsigned calls=0; bool exact=true; int result=0; O::Errors entered{},returned{};
    bool fake=false;
};
static int Invoke(NativeCall& n,F::Source source=F::Source::WS2_32) {
    n.entered=Seed(20121); n.calls=0;
    const int result=O::Call(source,n.socket,n.window,n.message,n.mask,[&](SOCKET s,HWND w,UINT msg,long mask) {
        ++n.calls; n.exact&=s==n.socket && w==n.window && msg==n.message && mask==n.mask && Same(n.entered,O::Errors::Capture());
        if(n.fake) { n.returned=Seed(20222); return n.result; }
        n.result=::WSAAsyncSelect(s,w,msg,mask); n.returned=O::Errors::Capture(); return n.result;
    });
    Require(n.calls==1 && n.exact && result==n.result && Same(n.returned,O::Errors::Capture()),"native exactly once, original args, entry/return errors preserved");
    return result;
}
static std::pair<int,std::string> ReadSelf(bool registrationChannel=true) {
    wchar_t image[32768]{}; Need(GetModuleFileNameW(nullptr,image,32768)!=0,"own reader image");
    std::vector<std::wstring> strings={L"reader",L"--pid",std::to_wstring(GetCurrentProcessId()),L"--image",image};
    if(registrationChannel) { strings.push_back(L"--channel"); strings.push_back(L"registration"); }
    std::vector<wchar_t*> args; for(auto& s:strings) args.push_back(&s[0]);
    std::ostringstream capture; auto* old=std::cout.rdbuf(capture.rdbuf()); int result=0;
    try { result=QqtOwnerCandidateReaderMain(static_cast<int>(args.size()),args.data()); }
    catch(...) { std::cout.rdbuf(old); throw; }
    std::cout.rdbuf(old); return {result,capture.str()};
}
static void DefaultOff() {
    Require(O::Active()==nullptr,"default registration observer OFF");
    Need(SetEnvironmentVariableW(L"QQT_SOCKET_REGISTER_OBSERVE",L"0")!=FALSE,"own observer OFF option");
    const auto seed=Seed(20120); O::ConfigureFromEnvironment();
    Require(!O::Active() && Same(seed,O::Errors::Capture()),"default configuration preserves errors");
    Window window; QueryCounter count; const auto before=ownerQueries.load();
    for(int result:{0,SOCKET_ERROR}) {
        NativeCall call; call.socket=77; call.window=window.value; call.fake=true; call.result=result; Invoke(call);
    }
    Require(ownerQueries.load()==before,"OFF makes zero owner queries");
    std::printf("OWNER_OFF queries=%u native_calls=2 original_results=0,-1\n",ownerQueries.load()-before);
}
static void Abi() {
    Require(sizeof(F::Parameters)==24 && sizeof(F::WindowOwnerSample)==24 && sizeof(F::RegistrationFacts)==88 &&
        sizeof(F::SocketFacts)==240 && sizeof(F::Snapshot)==3904 && sizeof(O::Snapshot)==3936,"RSG2/RSO2 fixed sizes");
    Require(sizeof(F::Legacy::Snapshot)==3136 && sizeof(O::Legacy::Snapshot)==3168 &&
        sizeof(QqtSocketObservation::Snapshot)==4032 && sizeof(QqtSocketObservation::CapacitySnapshot)==4096,"legacy registration and RSV1/2 unchanged");
    Require(std::is_pod<F::Snapshot>::value && std::is_pod<O::Snapshot>::value,"new wire snapshots remain POD");
}
static void OwnSuccessAndDestroyedFailure() {
    Observation f; Window window; OwnSockets sockets; QueryCounter counter;
    O::Created(sockets.input); const auto before=ownerQueries.load(); const auto lower=GetTickCount64();
    NativeCall call; call.socket=sockets.input; call.window=window.value;
    Require(Invoke(call)==0,"own initial WSAAsyncSelect succeeds");
    auto snapshot=f.Copy(); const auto successful=Find(snapshot,sockets.input).lastObservedSuccessfulRegistration;
    Require(successful.windowOwner.known && successful.windowOwner.threadId==GetCurrentThreadId() &&
        successful.windowOwner.processId==GetCurrentProcessId() && successful.windowOwner.sampledAt>=lower &&
        successful.windowOwner.sampledAt<=successful.enteredAt && !successful.windowOwner.queryError,"same-thread owner sample/timing");
    const HWND stale=window.value; window.Destroy(); call.window=stale;
    Require(Invoke(call)==SOCKET_ERROR,"actual registration to destroyed HWND fails");
    snapshot=f.Copy(); const auto& row=Find(snapshot,sockets.input);
    const auto& failed=row.lastAttempt;
    Require(ownerQueries.load()==before+2 && !failed.windowOwner.known && !failed.windowOwner.threadId &&
        !failed.windowOwner.processId && failed.windowOwner.sampledAt>=successful.windowOwner.sampledAt &&
        failed.result==SOCKET_ERROR && row.failed==1,"destroyed HWND new query Unknown, native failure recorded");
    Require(row.lastObservedSuccessfulRegistration.known && row.lastObservedSuccessfulRegistration.serial==successful.serial &&
        row.lastObservedSuccessfulRegistration.windowOwner.threadId==successful.windowOwner.threadId,"failure preserves historical successful owner sample");
    const auto json=RegistrationCall(failed);
    Require(json.find("\"windowOwner\":{\"fieldsAvailable\":true,\"known\":false,\"threadId\":null,\"processId\":null")!=std::string::npos,
        "failed owner query renders Unknown/null not owner thread zero");
    std::printf("OWNER_DESTROYED queries=2 native_result=%d native_wsa=%d native_win32=%lu owner_known=%u owner_query_error=%u sample_tick=%llu historical_success_retained=1\n",
        call.result,call.returned.winsock,static_cast<unsigned long>(call.returned.win32),failed.windowOwner.known,failed.windowOwner.queryError,
        static_cast<unsigned long long>(failed.windowOwner.sampledAt));
}
static void UnknownOwnerDoesNotVetoNativeSuccess() {
    Observation f; Window window; const HWND stale=window.value; window.Destroy(); QueryCounter counter;
    const unsigned before=ownerQueries.load();
    NativeCall call; call.socket=701; call.window=stale; call.fake=true; call.result=0;
    Require(Invoke(call,F::Source::Other)==0,"Unknown owner query does not veto supplied original success");
    const auto s=f.Copy(); const auto& row=Find(s,701);
    Require(ownerQueries.load()==before+1 && row.succeeded==1 && row.lastAttempt.known &&
        row.lastObservedSuccessfulRegistration.known && !row.lastAttempt.windowOwner.known &&
        !row.lastObservedSuccessfulRegistration.windowOwner.known,
        "Unknown owner neither invalidates successful registration history nor invents owner");
    std::printf("OWNER_UNKNOWN_SUCCESS real_query_error=%u native_unit_calls=1 native_unit_return=0 actual_OS_registration=NOT_ATTEMPTED\n",
        row.lastAttempt.windowOwner.queryError);
}
static void CrossThread() {
    Observation f; ThreadWindow owner; OwnSockets sockets; QueryCounter count;
    Require(owner.threadId!=GetCurrentThreadId(),"separate actual owner and caller threads");
    owner.window->receiver.store(sockets.input); O::Created(sockets.input);
    NativeCall call; call.socket=sockets.input; call.window=owner.window->value;
    const auto before=ownerQueries.load(); Require(Invoke(call)==0,"cross-thread WSAAsyncSelect is legal and succeeds");
    sockets.Send(); Need(WaitForSingleObject(owner.window->arrived,1500)==WAIT_OBJECT_0,"own worker receives actual FD_READ");
    Require(owner.window->readResult.load()>0 && owner.window->reads.load()>=1,"own worker received exact data");
    const auto snap=f.Copy(); const auto& sample=Find(snap,sockets.input).lastAttempt;
    Require(sample.known && sample.result==0 && sample.parameters.threadId==GetCurrentThreadId() &&
        sample.windowOwner.known && sample.windowOwner.threadId==owner.threadId && sample.windowOwner.processId==GetCurrentProcessId() &&
        ownerQueries.load()==before+1,"distinct caller/owner sampled without rejecting registration");
    O::TestAccess::PublishNow(f.observer); auto reader=ReadSelf();
    Require(reader.first==0 && reader.second.find("ValidRSO2")!=std::string::npos &&
        reader.second.find("\"callerMatchesSampledOwnerThread\":false")!=std::string::npos &&
        reader.second.find("\"currentWindowOwner\":\"Unknown\"")!=std::string::npos,"actual RSO2 reader preserves legal cross-thread history");
    std::printf("OWNER_CROSS_THREAD caller=%lu sampled_owner=%lu owner_process=%lu native_calls=1 native_result=0 fd_read_data=1 no_thread_policy=1\n",
        static_cast<unsigned long>(GetCurrentThreadId()),static_cast<unsigned long>(owner.threadId),static_cast<unsigned long>(GetCurrentProcessId()));
    std::cout<<"CLI_RSO2_BEGIN\n"<<reader.second<<"CLI_RSO2_END\n";
    call.mask=0; Require(Invoke(call)==0,"own final cancellation succeeds");
}
static O::Snapshot Synthetic() {
    const uint64_t now=GetTickCount64(); F::Core core; core.SetEnabled(true,now); core.Created(71,now);
    F::Parameters parameters{88,WM_USER+7,FD_READ,91,F::Source::Other};
    const F::WindowOwnerSample owner{92,GetCurrentProcessId(),now,1,0};
    const auto token=core.Begin(71,parameters,now,owner); core.End(token,0,0,0,now);
    O::Snapshot s{}; s.schema=O::kSchema; s.version=O::kVersion; s.bytes=sizeof(s); core.Snapshot(s.registration,now); return s;
}
static Ch::Snapshot Wire(const O::Snapshot& p) {
    Ch::Snapshot w{}; w.schema=p.schema; w.size=sizeof(p); w.sourceSampleTick=p.registration.sampledAt; w.publishedTick=w.sourceSampleTick;
    std::memcpy(w.bytes.data(),&p,sizeof(p)); return w;
}
static void ReaderRejectsMalformedOwner() {
    auto good=Synthetic(); O::Snapshot decoded{}; Require(ValidateRegistration(Wire(good),decoded)==nullptr,"valid RSO2 owner shape");
    unsigned rejected=0;
    auto reject=[&](const std::function<void(F::WindowOwnerSample&)>& mutate) {
        auto bad=good; mutate(bad.registration.sockets[0].lastAttempt.windowOwner);
        Require(ValidateRegistration(Wire(bad),decoded)!=nullptr,"bad owner shape/time rejected"); ++rejected;
    };
    reject([](auto& p){p.known=2;}); reject([](auto& p){p.threadId=0;}); reject([](auto& p){p.processId=0;});
    reject([](auto& p){p.queryError=1400;}); reject([](auto& p){p.known=0;}); reject([](auto& p){++p.sampledAt;});
    good.registration.sockets[0].lastAttempt.known=0;
    const auto json=RegistrationCall(good.registration.sockets[0].lastAttempt);
    Require(json.find("\"windowOwner\":{\"fieldsAvailable\":true,\"known\":false,\"threadId\":null")!=std::string::npos,
        "incomplete retained historical owner never promoted to usable");
    std::printf("OWNER_READER malformed_cases_rejected=%u unavailable_history_owner=Unknown\n",rejected);
}
static O::Legacy::Snapshot Legacy(const O::Snapshot& p) {
    O::Legacy::Snapshot old{};
    std::memcpy(&old,&p,offsetof(O::Snapshot,registration));
    old.schema=O::Legacy::kSchema; old.version=O::Legacy::kVersion; old.bytes=sizeof(old);
    std::memcpy(&old.registration,&p.registration,offsetof(F::Snapshot,sockets));
    old.registration.schema=F::Legacy::kSchema; old.registration.version=F::Legacy::kVersion; old.registration.bytes=sizeof(old.registration);
    for(unsigned n=0;n<F::kSocketCapacity;++n) {
        auto& row=old.registration.sockets[n]; const auto& current=p.registration.sockets[n];
        std::memcpy(&row,&current,offsetof(F::SocketFacts,lastAttempt));
        std::memcpy(&row.lastAttempt,&current.lastAttempt,sizeof(row.lastAttempt));
        std::memcpy(&row.lastObservedSuccessfulRegistration,&current.lastObservedSuccessfulRegistration,sizeof(row.lastObservedSuccessfulRegistration));
    }
    return old;
}
static void OldReaderCompatibility() {
    auto old=Legacy(Synthetic()); Ch::Snapshot wire{};
    wire.schema=old.schema; wire.size=sizeof(old); wire.sourceSampleTick=wire.publishedTick=old.registration.sampledAt;
    std::memcpy(wire.bytes.data(),&old,sizeof(old)); O::Snapshot normalized{};
    Require(ValidateRegistration(wire,normalized)==nullptr,"exact RSO1/RSG1 still valid");
    Require(!normalized.registration.sockets[0].lastAttempt.windowOwner.known,"RSO1 normalization never invents owner");
    Ch::Publisher publisher; Need(publisher.Open(true,O::Legacy::kSchema,Ch::Channel::Registration).ok(),"own legacy producer");
    Need(publisher.Publish(&old,sizeof(old),old.registration.sampledAt).ok(),"own legacy publication");
    const auto actual=ReadSelf();
    Require(actual.first==0 && actual.second.find("ValidRSO1")!=std::string::npos &&
        actual.second.find("\"windowOwner\":{\"fieldsAvailable\":false,\"known\":false,\"threadId\":null,\"processId\":null")!=std::string::npos,
        "actual new CLI falls back to old RSO1, owner explicitly Unknown");
    std::cout<<"CLI_RSO1_BEGIN\n"<<actual.second<<"CLI_RSO1_END\n";
    old.version=2; Need(publisher.Publish(&old,sizeof(old),old.registration.sampledAt).ok(),"own malformed old publication");
    const auto invalid=ReadSelf();
    Require(invalid.first==4 && invalid.second.find("BadRegistrationWireHeader")!=std::string::npos &&
        invalid.second.find("\"countersPresented\":true")==std::string::npos,"legacy fallback never relaxes old version/header validation");
    std::printf("OWNER_LEGACY valid_exit=%d malformed_exit=%d owner=Unknown\n",actual.first,invalid.first);
}
static void ReceiveV2Unchanged() {
    const auto now=GetTickCount64(); QqtSocketObservation::Core core; core.SetEnabled(true,now);
    QqtSocketObservation::Snapshot original{}; Need(core.Snapshot(original,now),"own receive snapshot");
    const auto v2=QqtSocketObservation::ExtendCapacitySnapshot(original);
    Ch::Publisher publisher; Need(publisher.Open(true,QqtSocketObservation::kCapacitySchema).ok(),"own RSV2 producer");
    Need(publisher.Publish(&v2,sizeof(v2),now).ok(),"own RSV2 publication");
    const auto cli=ReadSelf(false); Require(cli.first==0 && cli.second.find("ValidRSV2")!=std::string::npos &&
        cli.second.find("windowOwner")==std::string::npos,"default RSV2 reader behavior unchanged");
}
static void CoreOwnerTokenBinding() {
    F::Core core; core.SetEnabled(true,1); F::Parameters p{88,99,FD_READ,4,F::Source::Other};
    const F::WindowOwnerSample owner{5,6,2,1,0}; const auto token=core.Begin(91,p,3,owner);
    Need(bool(token),"owner token Begin"); auto mutated=token; ++mutated.windowOwner.threadId;
    core.End(mutated,0,0,0,4); F::Snapshot snapshot{}; Need(core.Snapshot(snapshot,5),"owner token snapshot");
    Require(snapshot.invalidInputs && snapshot.incomplete && !Find(snapshot,91).lastAttempt.known,"token owner mutation cannot commit successful facts");
}
int wmain() {
    WSADATA wsa{}; if(WSAStartup(MAKEWORD(2,2),&wsa)) return 2;
    std::setvbuf(stdout,nullptr,_IONBF,0); NoGame();
    const std::pair<const char*,void(*)()> cases[]={
        {"default OFF performs no owner query",DefaultOff},{"new and legacy POD sizes",Abi},
        {"real success then destroyed HWND Unknown and native failure",OwnSuccessAndDestroyedFailure},
        {"Unknown owner cannot veto original success or success history",UnknownOwnerDoesNotVetoNativeSuccess},
        {"real cross-thread window registration legal and owner sampled",CrossThread},
        {"strict owner fields/time and historical Unknown",ReaderRejectsMalformedOwner},
        {"actual RSO1 CLI fallback strict and owner Unknown",OldReaderCompatibility},
        {"default RSV2 read ABI and behavior unchanged",ReceiveV2Unchanged},
        {"owner sample bound to exact Core token",CoreOwnerTokenBinding}};
    unsigned passed=0,failed=0;
    for(const auto& test:cases) {
        try { test.second(); ++passed; std::printf("PASS %s\n",test.first); }
        catch(const std::exception& e) { ++failed; std::printf("FAIL %s: %s WSA=%d Win32=%lu\n",test.first,e.what(),WSAGetLastError(),GetLastError()); }
    }
    NoGame(); WSACleanup(); std::printf("OWNER_SUMMARY pointer=%zu passed=%u failed=%u skipped=0 RSO2=3936 RSG2=3904 observations_only=1 real_game_matches=0\n",sizeof(void*),passed,failed);
    return failed?1:0;
}
