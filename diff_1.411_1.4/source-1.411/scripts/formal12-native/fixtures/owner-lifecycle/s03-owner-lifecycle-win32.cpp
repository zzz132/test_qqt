// Root-only own-process Win32 fixture. Author execution: NOT_RUN.
// Actual A12 runtime / Monitor, private HWND, Timer, thread and child-process
// isolation. Native notice installation/Pop and view/send are explicit inert
// facades. No original game PE, game hook, game pump or password-logout event.
#define QQT_INTEGRITY15_FIXTURE 1
#define QQT_MEMORY_RUNTIME_FIXTURE 1
#ifndef NOMINMAX
#define NOMINMAX
#endif
#include <windows.h>
#include <atomic>
#include <cstdint>
#include <cstdio>
#include <cstring>
#include <limits>
#include <stdexcept>
#include <string>
namespace S12Owned {
inline std::atomic<unsigned> noticeInstalls{0},noticePops{0};
inline std::atomic<uint64_t> noticeGeneration{0};
inline std::atomic<bool> noticeAvailable{false};
inline bool noticeThrows=false;
inline std::atomic<bool> identifyAccepted{true},adventureInstallAccepted{true},adventureSessionAccepted{true};
inline std::atomic<bool> udpInstallAccepted{true},udpSessionAccepted{true};
inline std::atomic<unsigned> identifyCalls{0},adventureInstalls{0},adventureSessions{0};
inline std::atomic<unsigned> udpInstalls{0},udpSessions{0},retransmitInstalls{0};
inline std::string queuedNotice;
inline constexpr DWORD NoticeLastError=0x31520017;
bool InstallNotice();
std::string PopNotice();
bool NativeSend(int,const char*);
}
namespace QqtScreen {
struct State {std::atomic<int> mode{0};};
inline State& Get(){static State state;return state;}
}
#include "memory_monitor_runtime.h"
static_assert(sizeof(void*)==4,"The production runtime remains Windows x86");
// This include is the exact raw production export body, extracted from the
// pinned features.cpp. Only its prerequisite/mandatory-hook callees below are
// inert. No remoteCallOne, original game image or native patch runs here.
static bool identifyClient(){++S12Owned::identifyCalls;return S12Owned::identifyAccepted.load();}
namespace QqtUDPRecovery {
class Hooks {
public:
    static Hooks& Instance(){static Hooks value;return value;}
    bool Install(){++S12Owned::udpInstalls;return S12Owned::udpInstallAccepted.load();}
    bool SetSession(const QqtAdventureSecurity::SessionMaterial&){++S12Owned::udpSessions;return S12Owned::udpSessionAccepted.load();}
};
class Retransmit {
public:
    static Retransmit& Instance(){static Retransmit value;return value;}
    void Install(){++S12Owned::retransmitInstalls;}
};
}
#include "qsa1-export-original-body.inc"
namespace S12Owned {
unsigned checks=0,failures=0,sources=0,moduleCalls=0,pointReads=0,sends=0;
std::atomic<unsigned> materialCalls{0},postCalls{0};
int timerFailures=0;
bool throwTimer=false;
HANDLE postEntered=nullptr,postRelease=nullptr;
std::atomic<bool> blockPost{false};
void Check(bool value,const char* label){++checks;if(!value){++failures;std::printf("FAIL %s\n",label);}}
bool Require(bool value,const char* label){Check(value,label);return value;}
bool InstallNotice(){
    ++noticeInstalls;SetLastError(NoticeLastError);
    if(noticeThrows)throw std::runtime_error("owned notice installer exception");
    if(!noticeAvailable.load())return false;
    noticeGeneration.store(1);return true;
}
std::string PopNotice(){++noticePops;auto result=queuedNotice;queuedNotice.clear();return result;}
bool NativeSend(int,const char*){++sends;Check(false,"unknown inert view must never emit native commands");return false;}
QqtIntegrity15::NativeView NativeUnknown(){++sources;return {};}
std::array<QqtIntegrity15::ModuleView,2> Modules(){++moduleCalls;return {};}
bool Points(uintptr_t,unsigned char&,void*){++pointReads;return false;}
bool Profile(){return false;}
void UseInertRuntimeSources(){
    auto& monitor=QqtIntegrity15::Instance();
    monitor.TestSources(nullptr,&Modules,&Points);
    monitor.ConfigureRuntime(&NativeUnknown,&QqtMemoryRuntime::Send,&Profile);
}
void PumpFor(DWORD milliseconds){
    const uint64_t begin=GetTickCount64();MSG message{};
    while(GetTickCount64()-begin<milliseconds){
        while(PeekMessageW(&message,nullptr,0,0,PM_REMOVE)){TranslateMessage(&message);DispatchMessageW(&message);}
        Sleep(2);
    }
}
UINT_PTR WINAPI OwnedTimer(HWND window,UINT_PTR id,UINT duration,TIMERPROC callback){
    if(throwTimer)throw std::runtime_error("owned timer factory exception");
    if(timerFailures<0)return 0;
    if(timerFailures){--timerFailures;return 0;}
    return SetTimer(window,id,duration,callback);
}
BOOL WINAPI FailedPost(HWND,UINT,WPARAM,LPARAM){
    ++postCalls;
    if(blockPost.load()){
        SetEvent(postEntered);
        if(WaitForSingleObject(postRelease,3000)!=WAIT_OBJECT_0){SetLastError(ERROR_TIMEOUT);return FALSE;}
    }
    SetLastError(ERROR_NOT_ENOUGH_QUOTA);return FALSE;
}
void InstallOwnedMaterial(unsigned char seed){
    QqtAdventureSecurity::SessionMaterial material{};material.magic=0x31415351;material.uin=1000777;
    std::memset(material.identity,seed,sizeof(material.identity));
    std::memset(material.key,static_cast<unsigned char>(seed^0x5a),sizeof(material.key));
    QqtMemoryRuntime::InstallSession(material,true);++materialCalls;
    SecureZeroMemory(&material,sizeof(material));
}
struct RemoteResult {unsigned char seed=0x11;bool callEntry=false,entry=false;DWORD tid=0;};
DWORD WINAPI RemoteMaterial(void* argument){
    auto& result=*static_cast<RemoteResult*>(argument);result.tid=GetCurrentThreadId();
    InstallOwnedMaterial(result.seed);
    if(result.callEntry)result.entry=QqtMemoryRuntime::ServiceExistingOwnerEntry();
    return 0;
}
bool RunRemote(RemoteResult& result){
    const HANDLE thread=CreateThread(nullptr,0,&RemoteMaterial,&result,0,nullptr);
    if(!Require(thread!=nullptr,"create own material thread"))return false;
    const bool joined=WaitForSingleObject(thread,4000)==WAIT_OBJECT_0;
    Check(joined,"join own material thread");
    if(!joined){std::fflush(stdout);ExitProcess(93);}
    CloseHandle(thread);return true;
}
void StopAndDestroy(){
    using namespace QqtMemoryRuntime;
    if(ownerThread.load()==GetCurrentThreadId()){
        Check(StopOnOwner(),"stop own timer");
        const HWND window=ownerWindow.load();
        if(window)Check(DestroyWindow(window)!=FALSE,"destroy own private window");
    }
}
void CheckNoNativeBytes(){
    Check(moduleCalls==0&&pointReads==0&&sends==0,"unknown inert view never inspects modules, point bytes or sends");
}
void EarlyMaterial(){
    using namespace QqtMemoryRuntime;auto& monitor=QqtIntegrity15::Instance();
    Check(ownerThread.load()==0&&!ownerWindow.load()&&!timer.load()&&!runtimeConfigured,"fresh process has no owner/window/timer/runtime setup");
    RemoteResult early;early.callEntry=true;
    if(!RunRemote(early))return;
    const auto material=monitor.SamplingHealth();
    Check(early.tid!=GetCurrentThreadId()&&!early.entry&&monitor.HasSession()&&!monitor.TestKeyCleared(),"early foreign material is accepted without owning the scheduler");
    Check(ownerThread.load()==0&&!ownerWindow.load()&&!timer.load()&&!runtimeConfigured,"remote material and no-owner recovery cannot establish ownership");
    Check(ownerWorkPending.load()&&!retryMessagePosted.load(),"early material retains only a pending intent without a HWND");
    Check(Health().registrationAttempts==0&&noticeInstalls.load()==0&&sources==0,"early material performs no registration, notice install or view work");
    Check(ExistingOwnerHealth().noOwner==1&&ExistingOwnerHealth().recoveryBatches==0,"no-owner entry does not consume recovery budget");
    if(!Require(InstallOnUI(),"existing supported initializer creates the own scheduler"))return;
    UseInertRuntimeSources();
    Check(monitor.HasSession()&&monitor.SamplingHealth().materialGeneration==material.materialGeneration,"late owner initialization retains early login material");
    Check(ownerThread.load()==GetCurrentThreadId()&&ExistingOwnerHealth().privateWindowThread==GetCurrentThreadId(),"recorded owner and actual private-window TID match in this owned process");
    Sleep(320);
    Check(Health().callbacks==0&&sources==0,"registration without dispatch does not claim a callback");
    PumpFor(280);
    Check(Health().callbacks>0&&Health().reason==UnavailableReason::NoticeUnavailable&&sources==0,"actual own timer with missing notice is unavailable before view work");
    Check(noticeInstalls.load()==0,"timer and material path do not install notices");
    const auto entryCalls=ExistingOwnerHealth().calls;
    Check(!ExistingNoticeReady(false)&&noticeInstalls.load()==0&&ExistingOwnerHealth().calls==entryCalls,"unsupported ready preserves original short circuit");
    noticeAvailable.store(true);
    Check(ExistingNoticeReady(true)&&noticeInstalls.load()==1&&noticeGeneration.load()==1,"existing owner-ready caller performs the late notice installation exactly once");
    PumpFor(300);
    Check(sources>0&&Health().samplingCompleted==0,"after late notice, real timer reaches the inert unknown view without inventing a sample");
    Check(noticeInstalls.load()==1,"later timer callbacks still do not repair/install notices");
    noticeGeneration.store(0);const auto before=sources;
    PumpFor(280);
    Check(sources==before&&Health().reason==UnavailableReason::NoticeUnavailable&&noticeInstalls.load()==1,"revoked notice generation stays health-only until an existing caller installs it");
    CheckNoNativeBytes();StopAndDestroy();
}
void ReadyDrainContract(){
    using namespace QqtMemoryRuntime;
    fixtureFailPin=true;Check(!InstallOnUI(),"bind owner but fail the original pin prerequisite");
    queuedNotice="first-owned-notice";
    const auto calls=ExistingOwnerHealth().calls;
    Check(ExistingNotice(false)=="first-owned-notice"&&noticePops.load()==1&&noticeInstalls.load()==0&&ExistingOwnerHealth().calls==calls,"unsupported drain still performs exactly its original Pop without installing");
    noticeAvailable.store(true);const auto attempts=Health().registrationAttempts;
    for(unsigned i=0;i<16;++i){
        queuedNotice="owned-notice";const auto pops=noticePops.load(),installs=noticeInstalls.load();
        SetLastError(1);const auto result=ExistingNotice(true);const DWORD noticeError=GetLastError();
        Check(result=="owned-notice"&&noticePops.load()==pops+1&&noticeInstalls.load()==installs+1,"supported drain preserves one Install, one Pop and its content");
        Check(noticeError==NoticeLastError,"additional recovery preserves LastError from the original notice operation");
    }
    Check(Health().registrationAttempts-attempts==2&&ExistingOwnerHealth().recoveryBatches==2,"sixteen original drain calls consume only two recovery batches");
    Check(ExistingNoticeReady(true)&&noticePops.load()==17,"ready preserves true result and never calls Pop even when monitoring is unavailable");
    noticeAvailable.store(false);Check(!ExistingNoticeReady(true),"ready preserves false installer result independently of recovery");
    const auto before=ExistingOwnerHealth().calls;noticeThrows=true;bool threw=false;
    try{(void)ExistingNoticeReady(true);}catch(const std::runtime_error&){threw=true;}
    noticeThrows=false;
    Check(threw&&ExistingOwnerHealth().calls==before,"original installer exception is not replaced or converted by monitoring");
    fixtureFailPin=false;CheckNoNativeBytes();StopAndDestroy();
}
void RecoveryBudget(){
    using namespace QqtMemoryRuntime;auto& monitor=QqtIntegrity15::Instance();
    fixtureFailPin=true;Check(!InstallOnUI(),"initial pin failure binds the existing owner only");
    const auto attempts=Health().registrationAttempts;
    for(unsigned i=0;i<16;++i)(void)ExistingNoticeReady(true);
    Check(Health().registrationAttempts-attempts==2&&ExistingOwnerHealth().recoveryBatches==2&&ExistingOwnerHealth().windowLossEpoch==1,"pin failure and repeated ready do not create unlimited fresh batches");
    RemoteResult remote;remote.callEntry=true;
    if(!RunRemote(remote))return;
    Check(!remote.entry&&ExistingOwnerHealth().wrongThread==1&&ownerThread.load()==GetCurrentThreadId(),"foreign caller cannot steal owner or consume a recovery batch");
    const auto exhausted=Health().registrationAttempts;const auto epoch=ExistingOwnerHealth().windowLossEpoch;
    for(unsigned i=0;i<8;++i){InstallOwnedMaterial(static_cast<unsigned char>(0x20+i));(void)ExistingNoticeReady(true);}
    Check(Health().registrationAttempts==exhausted&&ExistingOwnerHealth().windowLossEpoch==epoch&&ExistingOwnerHealth().recoveryBatches==2,"fresh material does not reset exhausted automatic owner recovery");
    fixtureFailPin=false;if(!Require(RetryOnOwner(),"explicit owner diagnostic retry retains its separate existing semantics"))return;
    UseInertRuntimeSources();
    Check(ExistingOwnerHealth().recoveryBatches==2,"successful registration does not replenish automatic recovery");
    const HWND oldWindow=ownerWindow.load();const UINT_PTR oldTimer=timer.load();const auto callbacks=Health().callbacks;
    if(!Require(DestroyWindow(oldWindow)!=FALSE,"destroy the actual current private HWND while running"))return;
    Check(!ownerWindow.load()&&!timer.load()&&monitor.HasSession()&&ExistingOwnerHealth().windowLossEpoch==epoch+1&&ExistingOwnerHealth().recoveryBatches==0,"observed running-window loss starts exactly one new bounded epoch and retains login");
    Timer(oldWindow,WM_TIMER,oldTimer,0);
    Check(Health().callbacks==callbacks&&sends==0,"late destroyed-window timer callback is rejected");
    fixtureTimerFactory=&OwnedTimer;timerFailures=-1;
    const auto newAttempts=Health().registrationAttempts;
    (void)ExistingNoticeReady(true);
    Check(ownerWindow.load()&&!timer.load()&&retryMessagePosted.load()&&ExistingOwnerHealth().recoveryBatches==1,"existing caller starts one recovery batch with a real queued wake");
    for(unsigned i=0;i<16;++i)(void)ExistingNoticeReady(true);
    Check(Health().registrationAttempts-newAttempts==1&&ExistingOwnerHealth().recoveryBatches==1,"frequent caller does not reset a posted batch");
    PumpFor(40);
    Check(Health().registrationAttempts-newAttempts==3&&retryExhausted.load(),"each batch keeps its original one plus two posted attempts");
    (void)ExistingNoticeReady(true);PumpFor(40);
    Check(Health().registrationAttempts-newAttempts==6&&ExistingOwnerHealth().recoveryBatches==2,"one further existing-caller batch is allowed in this loss epoch");
    for(unsigned i=0;i<16;++i)(void)ExistingNoticeReady(true);
    InstallOwnedMaterial(0x45);PumpFor(30);
    Check(Health().registrationAttempts-newAttempts==6&&ExistingOwnerHealth().recoveryBatches==2,"budget remains exhausted after more drains and new material");
    timerFailures=0;fixtureTimerFactory=nullptr;
    if(!Require(RetryOnOwner(),"manual owner retry can recover after automatic exhaustion"))return;
    Check(timer.load()>oldTimer&&ExistingOwnerHealth().recoveryBatches==2,"timer ID is newer and manual retry does not replenish automatic batches");
    CheckNoNativeBytes();StopAndDestroy();
}
void PostFailureRecovery(){
    using namespace QqtMemoryRuntime;
    fixtureTimerFactory=&OwnedTimer;timerFailures=-1;fixtureOwnerPostFactory=&FailedPost;
    Check(!InstallOnUI()&&ownerWindow.load()&&!timer.load(),"own HWND exists after a timer and PostMessage failure");
    Check(ownerWorkPending.load()&&!retryMessagePosted.load()&&Health().reason==UnavailableReason::RetryPostFailed,"failed PostMessage leaves intent but no actual posted wake");
    postEntered=CreateEventW(nullptr,TRUE,FALSE,nullptr);postRelease=CreateEventW(nullptr,TRUE,FALSE,nullptr);
    if(!Require(postEntered&&postRelease,"create own publisher synchronization events"))return;
    blockPost.store(true);RemoteResult remote;
    const HANDLE thread=CreateThread(nullptr,0,&RemoteMaterial,&remote,0,nullptr);
    if(!Require(thread!=nullptr,"start own remote material publisher"))return;
    const bool entered=WaitForSingleObject(postEntered,3000)==WAIT_OBJECT_0;
    Check(entered&&retryMessagePosted.load(),"publisher marks the in-flight post before attempting it");
    const auto attempts=Health().registrationAttempts;noticeAvailable.store(true);
    if(entered){
        Check(ExistingNoticeReady(true)&&Health().registrationAttempts==attempts&&ExistingOwnerHealth().recoveryBatches==0,"owner entry defers an in-flight publisher without spending a batch");
    }
    SetEvent(postRelease);
    const bool joined=WaitForSingleObject(thread,4000)==WAIT_OBJECT_0;Check(joined,"join failed remote publisher");
    if(!joined){std::fflush(stdout);ExitProcess(93);}
    CloseHandle(thread);
    blockPost.store(false);CloseHandle(postEntered);CloseHandle(postRelease);postEntered=postRelease=nullptr;
    if(!joined)return;
    Check(ownerWorkPending.load()&&!retryMessagePosted.load(),"failed remote post clears only its posted marker");
    timerFailures=0;fixtureTimerFactory=nullptr;
    Check(ExistingNoticeReady(true)&&timer.load()!=0&&Health().registrationAttempts==attempts+1,"existing owner caller recovers a failed-post pending intent");
    Check(ExistingOwnerHealth().recoveryBatches==1&&!ownerWorkPending.load(),"failed-post recovery consumes exactly one finite batch");
    Check(QqtIntegrity15::Instance().HasSession()&&Health().callbacks==0,"recovery retains material but does not claim a callback or ready ACK");
    fixtureOwnerPostFactory=nullptr;UseInertRuntimeSources();CheckNoNativeBytes();StopAndDestroy();
}
void QueuedStopAndWindowLoss(){
    using namespace QqtMemoryRuntime;auto& monitor=QqtIntegrity15::Instance();
    fixtureTimerFactory=&OwnedTimer;timerFailures=-1;InstallOwnedMaterial(0x51);
    Check(!InstallOnUI()&&retryMessagePosted.load()&&ownerWindow.load(),"initial failure has an actual current pending wake");
    const HWND stoppedWindow=ownerWindow.load();const UINT_PTR failedID=timerGeneration.load();const auto epoch=ExistingOwnerHealth().windowLossEpoch;
    const auto attempts=Health().registrationAttempts;
    Check(StopOnOwner()&&monitor.TestKeyCleared(),"explicit owner Stop closes current material before queued work");
    for(unsigned i=0;i<16;++i)(void)ExistingNoticeReady(true);
    PumpFor(40);
    Check(Health().registrationAttempts==attempts&&!timer.load()&&Health().state==HealthState::Stopped,"queued retry and frequent callers cannot reopen explicit Stop");
    InstallOwnedMaterial(0x52);
    Check(monitor.HasSession()&&!timer.load()&&explicitlyStopped.load(),"later remote material remains material-only while explicitly stopped");
    if(!Require(DestroyWindow(stoppedWindow)!=FALSE,"destroy stopped own window"))return;
    Check(ExistingOwnerHealth().windowLossEpoch==epoch&&ExistingOwnerHealth().recoveryBatches==0&&Health().state==HealthState::Stopped,"Stop cleanup neither replenishes epoch nor degrades Stopped to live health");
    const auto stoppedAttempts=Health().registrationAttempts;
    (void)OwnerWindowProcedure(stoppedWindow,OwnerWorkMessage,0,0);Timer(stoppedWindow,WM_TIMER,failedID,0);
    Check(Health().registrationAttempts==stoppedAttempts&&Health().callbacks==0,"late work and timer from lost stopped HWND are inert");
    timerFailures=0;fixtureTimerFactory=nullptr;
    if(!Require(RetryOnOwner(),"explicit owner resume creates a new own window"))return;
    UseInertRuntimeSources();const UINT_PTR resumed=timer.load();
    Check(resumed>failedID&&monitor.HasSession()&&Health().state!=HealthState::Sampled,"resume spends a newer timer ID and never inherits a completed sample");
    const HWND runningWindow=ownerWindow.load();
    if(!Require(DestroyWindow(runningWindow)!=FALSE,"lose running own window"))return;
    Check(ExistingOwnerHealth().windowLossEpoch==epoch+1,"running current-window loss advances the finite recovery epoch once");
    fixtureTimerFactory=&OwnedTimer;timerFailures=-1;(void)ExistingNoticeReady(true);
    const HWND retryWindow=ownerWindow.load();const auto retryID=timerGeneration.load();
    Check(retryWindow&&retryMessagePosted.load(),"new epoch has a queued retry before window loss");
    if(!Require(DestroyWindow(retryWindow)!=FALSE,"destroy current retry window before dispatch"))return;
    const auto destroyedAttempts=Health().registrationAttempts;
    (void)OwnerWindowProcedure(retryWindow,OwnerWorkMessage,0,0);Timer(retryWindow,WM_TIMER,retryID,0);PumpFor(30);
    Check(Health().registrationAttempts==destroyedAttempts&&!ownerWindow.load()&&!timer.load(),"destroyed pending window cannot execute registration or late timer work");
    timerFailures=0;fixtureTimerFactory=nullptr;
    Check(ExistingNoticeReady(true)==noticeAvailable.load()&&timer.load()>retryID,"existing caller alone can recover the new running-window loss epoch");
    UseInertRuntimeSources();
    const auto materialEpoch=monitor.SamplingHealth().materialGeneration;CloseMaterial();
    Check(monitor.TestKeyCleared()&&!monitor.HasSession()&&monitor.SamplingHealth().materialGeneration>materialEpoch,"real CloseMaterial clears the key and advances its generation without stopping owner window");
    const auto before=sources;PumpFor(280);
    Check(sources==before&&Health().reason==UnavailableReason::NoSession,"closed material cannot borrow a later timer callback");
    CheckNoNativeBytes();StopAndDestroy();
}
void RecoveryException(){
    using namespace QqtMemoryRuntime;
    fixtureFailPin=true;Check(!InstallOnUI(),"bind owner for exception boundary");fixtureFailPin=false;
    fixtureTimerFactory=&OwnedTimer;throwTimer=true;noticeAvailable.store(true);
    const bool noticeReady=ExistingNoticeReady(true);const DWORD noticeError=GetLastError();
    Check(noticeReady&&Health().reason==UnavailableReason::Exception&&!timer.load(),"monitor recovery exception preserves original true notice result");
    Check(noticeError==NoticeLastError&&ExistingOwnerHealth().recoveryBatches==1,"failed recovery still spends one batch and preserves notice LastError");
    throwTimer=false;fixtureTimerFactory=nullptr;
    Check(ExistingNoticeReady(true)&&timer.load()!=0&&ExistingOwnerHealth().recoveryBatches==2,"second finite batch can recover after a monitoring exception");
    UseInertRuntimeSources();CheckNoNativeBytes();StopAndDestroy();
}
void EpochExhaustion(){
    using namespace QqtMemoryRuntime;
    if(!Require(InstallOnUI(),"create own window for exact exhaustion seam"))return;
    UseInertRuntimeSources();const auto id=timer.load();
    // Deliberate fixture boundary: only the monotonic counter is set near its
    // limit. The actual Win32 WM_NCDESTROY and production decision still run.
    {QqtIntegrity15::Exclusive held(healthLock);ownerEntryHealth.windowLossEpoch=std::numeric_limits<uint64_t>::max();}
    if(!Require(DestroyWindow(ownerWindow.load())!=FALSE,"actual current-window loss at saturated epoch"))return;
    const auto attempts=Health().registrationAttempts;
    (void)ExistingNoticeReady(true);
    Check(ExistingOwnerHealth().epochExhausted&&ExistingOwnerHealth().windowLossEpoch==std::numeric_limits<uint64_t>::max()&&!ownerWindow.load()&&Health().registrationAttempts==attempts,"saturated automatic epoch never wraps or reuses a recovery budget");
    Check(RetryOnOwner()&&timer.load()>id&&ExistingOwnerHealth().epochExhausted,"explicit diagnostic retry keeps its separate semantics without reviving exhausted automatic epoch");
    CheckNoNativeBytes();StopAndDestroy();
}
void ProcessLifetime(bool leaveMaterial){
    using namespace QqtMemoryRuntime;auto& monitor=QqtIntegrity15::Instance();
    Check(!monitor.HasSession()&&monitor.TestKeyCleared()&&monitor.SamplingHealth().materialGeneration==0,"new executable process has no prior material generation or key");
    Check(ownerThread.load()==0&&!ownerWindow.load()&&!timer.load()&&ExistingOwnerHealth().windowLossEpoch==1,"new executable process has fresh owner/window/timer/budget state");
    RemoteResult remote;remote.seed=leaveMaterial?0x61:0x62;
    if(!RunRemote(remote))return;
    Check(monitor.HasSession()&&!monitor.TestKeyCleared()&&ownerThread.load()==0&&!ownerWindow.load()&&!timer.load(),"each process installs only its own synthetic material and no scheduler");
    CheckNoNativeBytes();
    if(!leaveMaterial){CloseMaterial();Check(monitor.TestKeyCleared(),"second owned process explicitly clears its independent material");}
    // First mode intentionally exits with synthetic material still resident.
    // The Root runner then launches a separate fresh executable process; this
    // proves process isolation, never a local password-logout event in a game.
}
struct ExportCall {
    QqtAdventureSecurity::SessionMaterial material{};
    DWORD result=99,tid=0;
    bool nullMaterial=false,inputZeroed=false;
};
void FillExport(ExportCall& call,unsigned char seed){
    call.material.magic=0x31415351;call.material.uin=1000777;
    std::memset(call.material.identity,seed,sizeof(call.material.identity));
    std::memset(call.material.key,static_cast<unsigned char>(seed^0x5a),sizeof(call.material.key));
}
DWORD WINAPI ExportThread(void* argument){
    auto& call=*static_cast<ExportCall*>(argument);call.tid=GetCurrentThreadId();
    call.result=QqtInstallAdventureSession(call.nullMaterial?nullptr:&call.material);
    call.inputZeroed=true;
    const auto* bytes=reinterpret_cast<const unsigned char*>(&call.material);
    for(size_t i=0;i<sizeof(call.material);++i)if(bytes[i])call.inputZeroed=false;
    return 0;
}
bool RunExport(ExportCall& call){
    const HANDLE thread=CreateThread(nullptr,0,&ExportThread,&call,0,nullptr);
    if(!Require(thread!=nullptr,"create own thread for exact QSA1 export body"))return false;
    const bool joined=WaitForSingleObject(thread,3000)==WAIT_OBJECT_0;Check(joined,"join own QSA1 export thread");
    if(!joined){std::fflush(stdout);ExitProcess(93);}
    CloseHandle(thread);return true;
}
void QSA1OriginalBody(){
    using namespace QqtMemoryRuntime;auto& monitor=QqtIntegrity15::Instance();
    ExportCall first;FillExport(first,0x71);
    if(!RunExport(first))return;
    Check(first.tid!=GetCurrentThreadId()&&first.result==1&&first.inputZeroed,"exact stdcall export returns mandatory success and zeroes the complete own 56-byte input");
    Check(identifyCalls.load()==1&&adventureInstalls.load()==1&&adventureSessions.load()==1&&udpInstalls.load()==1&&udpSessions.load()==1&&retransmitInstalls.load()==1,"unmodified export calls each inert mandatory adventure/UDP operation once");
    Check(monitor.HasSession()&&!monitor.TestKeyCleared()&&ownerThread.load()==0&&!ownerWindow.load()&&!timer.load()&&!runtimeConfigured,"export monitor tail retains material without assigning owner or installing scheduler");
    Check(noticeInstalls.load()==0&&Health().callbacks==0&&Health().samplingCompleted==0&&sources==0,"status1 is not notice readiness, callback, signed scope or completed sampling");
    // Fault seam only: the real frozen Adapter rejects this key reuse. Its
    // inert replacement is deliberately configured to accept, proving the
    // export does not translate a monitor refusal into transport readiness.
    ExportCall conflict;FillExport(conflict,0x72);
    std::memset(conflict.material.key,static_cast<unsigned char>(0x71^0x5a),sizeof(conflict.material.key));
    if(!RunExport(conflict))return;
    Check(conflict.result==1&&conflict.inputZeroed&&monitor.TestKeyCleared()&&!monitor.HasSession(),"controlled mandatory success still returns status1 when monitor independently rejects reused-key identity conflict");
    const auto closedGeneration=monitor.SamplingHealth().materialGeneration;
    ExportCall fresh;FillExport(fresh,0x73);
    if(!RunExport(fresh))return;
    Check(fresh.result==1&&fresh.inputZeroed&&monitor.HasSession()&&monitor.SamplingHealth().materialGeneration>closedGeneration,"fresh own material starts a clean monitor generation after conflict");
    identifyAccepted.store(false);const auto mandatory=adventureInstalls.load();
    ExportCall unidentified;FillExport(unidentified,0x74);
    if(!RunExport(unidentified))return;
    Check(unidentified.result==0&&unidentified.inputZeroed&&monitor.TestKeyCleared()&&adventureInstalls.load()==mandatory,"failed exact identify prerequisite wipes material and skips original mandatory calls");
    identifyAccepted.store(true);adventureSessionAccepted.store(false);
    const auto oldUDP=udpInstalls.load(),oldRetransmit=retransmitInstalls.load();
    ExportCall failed;FillExport(failed,0x75);
    if(!RunExport(failed))return;
    Check(failed.result==0&&failed.inputZeroed&&monitor.TestKeyCleared()&&udpInstalls.load()==oldUDP&&retransmitInstalls.load()==oldRetransmit,"original mandatory short circuit and failed-material clearing remain unchanged");
    adventureSessionAccepted.store(true);
    ExportCall installed;FillExport(installed,0x76);
    if(!RunExport(installed))return;
    Check(installed.result==1&&monitor.HasSession(),"restore fresh synthetic material before null export");
    const auto oldIdentify=identifyCalls.load();ExportCall nullCall;nullCall.nullMaterial=true;
    if(!RunExport(nullCall))return;
    Check(nullCall.result==0&&identifyCalls.load()==oldIdentify&&monitor.TestKeyCleared(),"exact null export clears material without identify or native hook calls");
    Check(ownerThread.load()==0&&!ownerWindow.load()&&!timer.load()&&noticeInstalls.load()==0&&Health().registrationAttempts==0,"all export outcomes preserve the monitor material-only thread boundary");
    // Build the boundary bytes by the frozen Go encoder's exact offsets,
    // rather than by C++ field assignment; the packed type is raw-extracted
    // from fixed B adapter.h and separately asserts offsetof 8 and 40.
    std::array<unsigned char,56> wire{};wire[0]='Q';wire[1]='S';wire[2]='A';wire[3]='1';
    constexpr uint32_t ownUIN=1000777;
    for(size_t i=0;i<4;++i)wire[4+i]=static_cast<unsigned char>(ownUIN>>(8*i));
    std::array<unsigned char,32> rawKey{};rawKey.fill(0x22);
    std::array<unsigned char,16> rawIdentity{};rawIdentity.fill(0x78);
    std::memcpy(wire.data()+8,rawKey.data(),rawKey.size());
    std::memcpy(wire.data()+40,rawIdentity.data(),rawIdentity.size());
    ExportCall rawCall;std::memcpy(&rawCall.material,wire.data(),wire.size());SecureZeroMemory(wire.data(),wire.size());
    if(!RunExport(rawCall))return;
    Check(rawCall.result==1&&rawCall.inputZeroed&&monitor.HasSession(),"raw 56-byte QSA1 vector reaches the exact packed native export and is wiped");
    const std::string revoke="QQT_I15|1000777|REVOKED|account_replaced";
    const auto tag=QqtIntegrity15::NoticeMAC(rawKey,rawIdentity,revoke);
    const bool consumed=monitor.Control(0,0x4000,revoke+'|'+tag);
    Check(consumed&&monitor.TestKeyCleared(),"actual Monitor MAC confirms key at bytes8..39 and identity at40..55 from the raw vector");
    SecureZeroMemory(rawKey.data(),rawKey.size());SecureZeroMemory(rawIdentity.data(),rawIdentity.size());
    CheckNoNativeBytes();
}
DWORD WINAPI Watchdog(void* event){
    if(WaitForSingleObject(static_cast<HANDLE>(event),15000)==WAIT_TIMEOUT){
        std::fputs("FAIL owned fixture watchdog\n",stderr);std::fflush(stderr);ExitProcess(90);
    }
    return 0;
}
}
int main(int argc,char** argv){
    using namespace S12Owned;
    if(argc!=2){std::fputs("one exact owned fixture mode is required\n",stderr);return 64;}
    const std::string mode=argv[1];
    const HANDLE done=CreateEventW(nullptr,TRUE,FALSE,nullptr);if(!done)return 91;
    const HANDLE watchdog=CreateThread(nullptr,0,&Watchdog,done,0,nullptr);if(!watchdog){CloseHandle(done);return 92;}
    MSG message{};(void)PeekMessageW(&message,nullptr,0,0,PM_NOREMOVE);
    if(mode=="early-material")EarlyMaterial();
    else if(mode=="ready-drain")ReadyDrainContract();
    else if(mode=="recovery-budget")RecoveryBudget();
    else if(mode=="post-failure")PostFailureRecovery();
    else if(mode=="queued-stop-window")QueuedStopAndWindowLoss();
    else if(mode=="recovery-exception")RecoveryException();
    else if(mode=="epoch-exhaustion")EpochExhaustion();
    else if(mode=="process-material-before-exit")ProcessLifetime(true);
    else if(mode=="new-process-after-exit")ProcessLifetime(false);
    else if(mode=="qsa1-body")QSA1OriginalBody();
    else {Check(false,"unknown mode");}
    const auto diagnostic=QqtMemoryRuntime::DiagnosticJSON();
    Check(diagnostic.size()<4096&&diagnostic.find("uin")==std::string::npos&&diagnostic.find("key")==std::string::npos&&diagnostic.find("identity")==std::string::npos&&diagnostic.find("nonce")==std::string::npos,"bounded diagnostics omit all account and secret material");
    std::puts(diagnostic.c_str());
    SetEvent(done);const DWORD watchdogJoin=WaitForSingleObject(watchdog,2000);
    Check(watchdogJoin==WAIT_OBJECT_0,"join own watchdog before releasing its wait handle");
    if(watchdogJoin!=WAIT_OBJECT_0){std::fflush(stdout);ExitProcess(94);}
    CloseHandle(watchdog);CloseHandle(done);
    std::printf("{\"mode\":\"%s\",\"checks\":%u,\"failures\":%u,\"own_process_id\":%lu,\"notice_installs\":%u,\"notice_pops\":%u,\"view_calls\":%u,\"module_calls\":%u,\"point_reads\":%u,\"native_sends\":%u,\"process_exit_with_synthetic_material\":%s,\"original_game_pump_or_local_password_logout_proved\":false}\n",mode.c_str(),checks,failures,static_cast<unsigned long>(GetCurrentProcessId()),noticeInstalls.load(),noticePops.load(),sources,moduleCalls,pointReads,sends,QqtIntegrity15::Instance().HasSession()?"true":"false");
    return failures?23:0;
}
