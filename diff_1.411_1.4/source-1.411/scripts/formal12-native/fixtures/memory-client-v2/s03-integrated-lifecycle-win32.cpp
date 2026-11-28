// Proposed OWN-PROCESS Win32 test. NOT RUN by the author.
// Exact candidate Timer/Monitor/BCrypt; inert view/modules/point reader,
// native-hook facade and native sender. No original game PE or other process.
#define QQT_INTEGRITY15_FIXTURE 1
#define QQT_MEMORY_RUNTIME_FIXTURE 1
#ifndef NOMINMAX
#define NOMINMAX
#endif
#include <windows.h>
#include <atomic>
#include <cstdint>
#include <cstdio>
#include <sstream>
#include <string>
#include <vector>
namespace S03Synthetic {
inline std::atomic<unsigned> noticeInstallCalls{0};
inline std::atomic<uint64_t> noticeGeneration{1};
bool NativeSend(int,const char*);
}
namespace QqtScreen {
struct State {std::atomic<int> mode{0};};
inline State& Get(){static State state;return state;}
}
#include "memory_monitor_runtime.h"
#include "memory_command_contract.h"
static_assert(sizeof(void*)==4,"Keep the actual Windows x86 runtime ABI");
namespace S03Synthetic {
unsigned checks=0,failures=0,reads=0,sources=0,moduleCalls=0,scopeSends=0,readySends=0,reports=0;
DWORD providerThread=0,senderThread=0;
int failuresRemaining=0;
std::array<unsigned char,32> key{};
std::array<unsigned char,16> identity{};
std::array<unsigned char,15> inertBytes{};
QqtIntegrity15::NativeView view;
std::vector<std::string> commands;
void Check(bool ok,const char* label){++checks;if(!ok){++failures;std::printf("FAIL %s\n",label);}}
std::vector<std::string> Words(const std::string& text){std::istringstream in(text);std::string item;std::vector<std::string> out;while(in>>item)out.push_back(item);return out;}
QqtIntegrity15::NativeView Native(){++sources;providerThread=GetCurrentThreadId();return view;}
std::array<QqtIntegrity15::ModuleView,2> Modules(){++moduleCalls;return {{{0x00400000,true},{0x10000000,true}}};}
bool Points(uintptr_t address,unsigned char& value,void*){
    ++reads;
    for(size_t i=0;i<QqtIntegrity15::pointSpecs.size();++i){
        const auto& point=QqtIntegrity15::pointSpecs[i];const uintptr_t base=point.module==1?0x00400000:0x10000000;
        if(address==base+point.rva){value=inertBytes[i];return true;}
    }
    Check(false,"point request left the fixed own inert table");return false;
}
bool Profile(){return false;}
bool Deliver(const std::string& content){return QqtIntegrity15::Instance().Control(0,0x4000,content+'|'+QqtIntegrity15::NoticeMAC(key,identity,content));}
bool NativeSend(int room,const char* input){
    senderThread=GetCurrentThreadId();const std::string text=input?input:"";commands.push_back(text);
    Check(senderThread==QqtMemoryRuntime::ownerThread.load(),"sender uses the registered owner TID");
    Check(QqtMemoryCommand::Allowed(input),"real private-command contract accepts emitted command");
    const auto fields=Words(text);const auto split=text.rfind(' ');
    if(fields.size()<3||split==std::string::npos){Check(false,"invalid command shape");return false;}
    Check(QqtIntegrity15::EqualMAC(QqtIntegrity15::CommandMAC(key,identity,text.substr(5,split-5)),fields.back()),"actual BCrypt outbound HMAC");
    if(fields[1]=="integrity15"&&fields[2]=="scope"){
        ++scopeSends;if(fields.size()!=6){Check(false,"scope arity");return false;}
        Check(room==0||room==1,"scope route remains bounded");
        return Deliver("QQT_I15|1000777|SCOPE|"+fields[4]+"|17|11|9|1500|playing|2");
    }
    if(fields[1]=="integrity15"&&fields[2]=="ready"){
        ++readySends;if(fields.size()!=15){Check(false,"ready arity");return false;}
        Check(room==1,"READY uses room route");
        return Deliver("QQT_I15|1000777|READY|"+std::string(32,'a')+"|11|9|"+fields[3]+"|"+fields[4]+"|17");
    }
    if(fields[1]=="integrity15"&&fields[2]=="report"){
        ++reports;if(fields.size()!=11){Check(false,"report arity");return false;}
        Check(room==1,"REPORT uses room route");
        return Deliver("QQT_I15|1000777|ACK|"+fields[3]+"|"+fields[7]+"|monitor_recorded|"+std::string(64,'b'));
    }
    Check(false,"unexpected private command");return false;
}
void PumpFor(DWORD duration){
    const auto begin=GetTickCount64();MSG message{};
    while(GetTickCount64()-begin<duration){
        while(PeekMessageW(&message,nullptr,0,0,PM_REMOVE)){TranslateMessage(&message);DispatchMessageW(&message);}
        Sleep(2);
    }
}
bool PumpUntilReports(unsigned expected,DWORD timeout){const auto begin=GetTickCount64();while(reports<expected&&GetTickCount64()-begin<timeout)PumpFor(10);return reports>=expected;}
UINT_PTR WINAPI FaultTimer(HWND window,UINT_PTR id,UINT duration,TIMERPROC callback){
    if(failuresRemaining<0)return 0;
    if(failuresRemaining){--failuresRemaining;return 0;}
    return SetTimer(window,id,duration,callback);
}
void SetMaterial(){
    QqtAdventureSecurity::SessionMaterial material{};material.magic=0x31415351;material.uin=1000777;
    std::memcpy(material.identity,identity.data(),identity.size());std::memcpy(material.key,key.data(),key.size());
    QqtMemoryRuntime::InstallSession(material,true);SecureZeroMemory(&material,sizeof(material));
    Check(QqtIntegrity15::Instance().HasSession(),"owned synthetic QSA1 material installed");
}
struct WrongThreadResult {bool stopped=false,retried=false,installed=false;DWORD tid=0;};
DWORD WINAPI WrongThread(void* argument){
    auto& result=*static_cast<WrongThreadResult*>(argument);result.tid=GetCurrentThreadId();
    QqtMemoryRuntime::Timer(QqtMemoryRuntime::ownerWindow.load(),WM_TIMER,QqtMemoryRuntime::timer.load(),0);
    result.stopped=QqtMemoryRuntime::StopOnOwner();result.retried=QqtMemoryRuntime::RetryOnOwner();result.installed=QqtMemoryRuntime::InstallOnUI();return 0;
}
DWORD WINAPI Watchdog(void* event){if(WaitForSingleObject(static_cast<HANDLE>(event),20000)==WAIT_TIMEOUT){std::fputs("FAIL fixture watchdog\n",stderr);std::fflush(stderr);ExitProcess(90);}return 0;}
}
int main(){
    using namespace S03Synthetic;using namespace QqtMemoryRuntime;
    const HANDLE done=CreateEventW(nullptr,TRUE,FALSE,nullptr);if(!done)return 91;
    const HANDLE watchdog=CreateThread(nullptr,0,&Watchdog,done,0,nullptr);if(!watchdog){CloseHandle(done);return 92;}
    MSG message{};(void)PeekMessageW(&message,nullptr,0,0,PM_NOREMOVE);
    key.fill(0x71);identity[0]=0x19;
    for(size_t i=0;i<inertBytes.size();++i)inertBytes[i]=QqtIntegrity15::pointSpecs[i].expected;
    inertBytes[0]^=1;
    view.known=true;view.nativeUIN=1000777;view.sectionId=1;view.transportOwner=0x1000;
    view.gamePtr=0x2000;view.mode=1;view.nativeStage=9;view.noticeGeneration=1;
    fixtureFailPin=true;
    Check(!InstallOnUI()&&!timer.load()&&Health().reason==UnavailableReason::PinFailed,"pin failure is visible without a callback claim");
    fixtureFailPin=false;fixtureFailWindow=true;
    Check(!RetryOnOwner()&&!ownerWindow.load()&&Health().reason==UnavailableReason::WindowFailed,"window creation failure remains visible and owner retryable");
    fixtureFailWindow=false;fixtureTimerFactory=&FaultTimer;failuresRemaining=2;
    Check(!RetryOnOwner()&&ownerWindow.load()&&!timer.load(),"first SetTimer failure creates only a bounded owner wake");
    const uint32_t failedGeneration=timerGeneration.load();
    Check(!InstallOnUI()&&timerGeneration.load()>failedGeneration,"second failed generation coalesces into the same pending wake");
    PumpFor(20);
    Check(timer.load()!=0&&timer.load()>failedGeneration,"old queued wake services current pending generation without losing it");
    fixtureTimerFactory=nullptr;
    const UINT_PTR firstTimer=timer.load();const DWORD owner=ownerThread.load();
    auto& monitor=QqtIntegrity15::Instance();
    monitor.TestSources(nullptr,&Modules,&Points);monitor.ConfigureRuntime(&Native,&QqtMemoryRuntime::Send,&Profile);SetMaterial();
    Sleep(650);
    Check(Health().callbacks==0&&reads==0&&sources==0&&commands.empty(),"successful SetTimer with no message dispatch has zero actual callbacks/samples/sends");
    Sleep(950);
    Check(Health().state==HealthState::Unavailable&&Health().reason==UnavailableReason::CallbackMissing,"missing native pump is reported unavailable");
    WrongThreadResult foreign;const HANDLE thread=CreateThread(nullptr,0,&WrongThread,&foreign,0,nullptr);
    Check(thread!=nullptr,"owned wrong-thread fixture created");
    if(thread){Check(WaitForSingleObject(thread,2000)==WAIT_OBJECT_0,"wrong-thread fixture joined");CloseHandle(thread);}
    Check(foreign.tid!=owner&&!foreign.stopped&&!foreign.retried&&!foreign.installed&&Health().callbacks==0&&monitor.HasSession(),"wrong thread neither samples nor steals owner nor closes key");
    Timer(nullptr,WM_TIMER,firstTimer,0);Timer(ownerWindow.load(),WM_TIMER,firstTimer+100,0);
    Check(Health().callbacks==0&&commands.empty(),"wrong HWND or timer generation rejected");
    Check(PumpUntilReports(1,4500),"actual own Win32 callback reaches real Monitor and signed report");
    const auto sampled=Health();
    Check(sampled.callbacks>0&&sampled.callbackThread==owner&&sampled.registrationThread==owner&&providerThread==owner&&senderThread==owner,"observed callback/provider/sender match immutable owner TID");
    Check(sampled.state==HealthState::Sampled&&sampled.sampledGeneration==sampled.timerGeneration&&sampled.callbackGeneration==sampled.timerGeneration&&sampled.samplingCompleted>0&&sampled.samplingChannels==1,"Sampled comes from actual completed I15 read and current epochs");
    Check(noticeInstallCalls.load()==0,"runtime callback and QSA1 monitor path never patch notice entry");
    const auto oldEpoch=sampled.samplingEpoch;
    Round(false,0,0);
    Check(monitor.HasSession()&&!monitor.TestKeyCleared()&&Health().samplingEpoch>oldEpoch&&Health().state!=HealthState::Sampled,"ordinary round invalidates lease/sample without clearing login");
    Check(PumpUntilReports(reports+1,3000),"new signed scope restores eligible sampling after ordinary round");
    for(const char* reason:{"account_replaced","revoked","logout"}){
        const auto previousEpoch=Health().materialEpoch;
        Check(Deliver(std::string("QQT_I15|1000777|REVOKED|")+reason),"authenticated existing revocation form accepted");
        Check(monitor.TestKeyCleared()&&!monitor.HasSession()&&Health().state!=HealthState::Sampled,"signed revocation actually zeroes key and invalidates sample");
        ++identity[0];++key[0];SetMaterial();
        Check(Health().materialEpoch>previousEpoch&&Health().state!=HealthState::Sampled,"new material cannot inherit prior completed counters");
        Check(PumpUntilReports(reports+1,3000),"new synthetic material reaches new eligible sample");
    }
    const auto beforeStop=Health();const auto oldWindow=ownerWindow.load();const auto oldTimer=timer.load();
    Check(StopOnOwner()&&monitor.TestKeyCleared()&&!timer.load(),"owner stop kills own timer and zeroes material");
    const auto stoppedReads=reads;const auto stoppedCommands=commands.size();
    Timer(oldWindow,WM_TIMER,oldTimer,0);PumpFor(30);
    Check(reads==stoppedReads&&commands.size()==stoppedCommands&&Health().state==HealthState::Stopped,"stopped late callbacks cannot sample or send");
    Check(RetryOnOwner()&&timer.load()>oldTimer,"restart never reuses a timer ID");
    SetMaterial();
    Check(Health().lastTick>=beforeStop.lastTick&&Health().state!=HealthState::Sampled,"restart preserves monotonic last actual callback without carrying Sampled");
    Timer(ownerWindow.load(),WM_TIMER,oldTimer,0);
    Check(reads==stoppedReads&&commands.size()==stoppedCommands,"late previous-generation callback cannot borrow restarted timer");
    Check(StopOnOwner(),"stop before bounded-failure batch");
    fixtureTimerFactory=&FaultTimer;failuresRemaining=-1;
    const auto attempts=Health().registrationAttempts;
    Check(!RetryOnOwner(),"forced SetTimer failure");PumpFor(100);
    Check(!timer.load()&&Health().registrationAttempts-attempts==3&&Health().reason==UnavailableReason::OwnerRetryExhausted,"one explicit plus two automatic attempts is bounded");
    const auto exhaustedAttempts=Health().registrationAttempts;SetMaterial();PumpFor(50);
    Check(Health().registrationAttempts==exhaustedAttempts,"repeated remote material cannot rearm exhausted automatic retry loop");
    fixtureTimerFactory=nullptr;Check(RetryOnOwner(),"explicit owner retry restores own timer after failure");
    Check(StopOnOwner(),"final stop");
    const auto diagnostic=DiagnosticJSON();
    Check(diagnostic.size()<4096&&diagnostic.find("uin")==std::string::npos&&diagnostic.find("key")==std::string::npos&&diagnostic.find("identity")==std::string::npos&&diagnostic.find("nonce")==std::string::npos,"bounded diagnostic has counters/epochs only");
    std::puts(diagnostic.c_str());SecureZeroMemory(key.data(),key.size());
    SetEvent(done);WaitForSingleObject(watchdog,2000);CloseHandle(watchdog);CloseHandle(done);
    std::printf("{\"checks\":%u,\"failures\":%u,\"inert_point_reads\":%u,\"scope_commands\":%u,\"ready_commands\":%u,\"reports\":%u,\"original_game_or_native_sender_proved\":false}\n",checks,failures,reads,scopeSends,readySends,reports);
    return failures?23:0;
}
