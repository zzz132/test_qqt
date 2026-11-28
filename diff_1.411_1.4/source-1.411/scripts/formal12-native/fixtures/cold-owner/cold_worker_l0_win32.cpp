#define NOMINMAX
#include <windows.h>
#include <bcrypt.h>
#include <atomic>
#include <cstring>
#include <iostream>
#include <memory>
#include <string>
#include <stdexcept>
#include <vector>
static HANDLE enteredEvent=nullptr,releaseEvent=nullptr;
static HWND ownedWindow=nullptr;
static std::atomic<bool> blockRead{false},failRead{false};
static std::atomic<bool> controlledClockOn{false};
static std::atomic<ULONGLONG> controlledClock{0};
static std::atomic<unsigned> actualReads{0},actualEOF{0},readAttempts{0};
static std::atomic<DWORD> ioThread{0};
static ULONGLONG WINAPI OwnedGetTickCount64(){return controlledClockOn.load()?controlledClock.load(): ::GetTickCount64();}
static BOOL WINAPI OwnedReadFile(HANDLE file,LPVOID bytes,DWORD size,LPDWORD read,LPOVERLAPPED overlapped){
    ioThread.store(GetCurrentThreadId());++readAttempts;
    if(blockRead.exchange(false)){SetEvent(enteredEvent);WaitForSingleObject(releaseEvent,INFINITE);}
    if(failRead.exchange(false)){*read=0;SetLastError(ERROR_READ_FAULT);return FALSE;}
    const BOOL ok=::ReadFile(file,bytes,size,read,overlapped);
    if(ok){++actualReads;if(!*read)++actualEOF;}return ok;
}
#define ReadFile OwnedReadFile
#define GetTickCount64 OwnedGetTickCount64
#include "integrity15.h"
#undef GetTickCount64
#undef ReadFile
#include "memory_catalog_cold_pipeline_v2.h"
static std::shared_ptr<QqtMemoryCold::Epoch> retirementEpoch;
static std::atomic<unsigned> retirementResource{1},queuedCompleted{0};
static void SweepOwnedRetirement(){if(retirementEpoch&&!retirementEpoch->Live())retirementResource.store(0);}
static unsigned checks=0;static unsigned sentinel=0;
static void Check(bool value,const char* name){++checks;if(!value)throw std::runtime_error(name);}
static LRESULT CALLBACK Window(HWND h,UINT m,WPARAM w,LPARAM l){
    if(m==WM_APP+1){++sentinel;return 0;}return DefWindowProcW(h,m,w,l);
}
static void Pump(){MSG message{};while(PeekMessageW(&message,nullptr,0,0,PM_REMOVE)){TranslateMessage(&message);DispatchMessageW(&message);}}
static QqtMemoryWindowV2::Context OwnedHealthContext(void*){return {1,2,3,4,5,true,false,true};}
template<class T>static bool Await(const std::shared_ptr<QqtMemoryCold::Result<T>>& result){
    const auto start=GetTickCount64();while(result&&!result->Ready()&&GetTickCount64()-start<10000){Pump();Sleep(1);}return result&&result->Ready();
}
static int Run(int argc,char** argv){
    // Root's runner independently hashes THIS newly compiled owned test EXE.
    // No Client.exe, QQTSection.dll, user program path or production key is read.
    Check(argc==2&&std::strlen(argv[1])==64,"independent-self-exe-sha-required");
    const HMODULE self=GetModuleHandleW(nullptr);HMODULE pinned=nullptr;
    Check(GetModuleHandleExW(GET_MODULE_HANDLE_EX_FLAG_FROM_ADDRESS|GET_MODULE_HANDLE_EX_FLAG_PIN,
        reinterpret_cast<LPCWSTR>(&Window),&pinned)!=FALSE,"pin-owned-fixture");
    std::array<wchar_t,32768> path{};Check(GetModuleFileNameW(self,path.data(),DWORD(path.size()))>0,"own-path");
    IMAGE_DOS_HEADER dos{};IMAGE_NT_HEADERS32 nt{};
    Check(QqtIntegrity15::ReadHeader(reinterpret_cast<uintptr_t>(self),dos),"own-dos");
    Check(QqtIntegrity15::ReadHeader(reinterpret_cast<uintptr_t>(self)+dos.e_lfanew,nt),"own-pe");
    auto expected=QqtIntegrity15::moduleSpecs[0];
    expected.preferredBase=reinterpret_cast<uintptr_t>(self);expected.timestamp=nt.FileHeader.TimeDateStamp;
    expected.imageSize=nt.OptionalHeader.SizeOfImage;expected.sha256=argv[1];
    WNDCLASSW wc{};wc.lpfnWndProc=&Window;wc.hInstance=self;wc.lpszClassName=L"QQT.A14.Owned.Cold.L0";
    Check(RegisterClassW(&wc)!=0,"owned-class");
    HWND window=CreateWindowExW(0,wc.lpszClassName,L"",0,0,0,0,0,HWND_MESSAGE,nullptr,self,nullptr);
    ownedWindow=window;
    Check(window!=nullptr,"owned-window");
    enteredEvent=CreateEventW(nullptr,TRUE,FALSE,nullptr);releaseEvent=CreateEventW(nullptr,TRUE,FALSE,nullptr);
    Check(enteredEvent&&releaseEvent,"owned-events");
    Check(QqtMemoryCold::Worker::Instance().Start(pinned),"fixed-worker-start");
    retirementEpoch=std::make_shared<QqtMemoryCold::Epoch>(&QqtMemoryCold::WakeWorker);
    Check(QqtMemoryCold::Worker::Instance().RegisterRetirement(&SweepOwnedRetirement),"owned-retirement-callback");
    auto cache=std::make_shared<QqtIntegrity15::ModuleCache>();blockRead.store(true);
    auto first=QqtMemoryCold::Submit<QqtIntegrity15::ModuleView>([cache,self,expected]{return cache->Inspect(self,expected);});
    Check(first!=nullptr,"accepted-first");
    const auto waitAt=GetTickCount64();while(WaitForSingleObject(enteredEvent,0)!=WAIT_OBJECT_0&&GetTickCount64()-waitAt<10000){Pump();Sleep(1);}
    Check(WaitForSingleObject(enteredEvent,0)==WAIT_OBJECT_0,"actual-FileHash-read-entered");
    Check(ioThread.load()!=GetCurrentThreadId(),"read-runs-off-owner");
    PostMessageW(window,WM_APP+1,0,0);Pump();PostMessageW(window,WM_APP+1,0,0);Pump();
    Check(sentinel==2,"two-owner-sentinels-while-IO-blocked");Check(!first->Ready(),"blocked-IO-not-falsely-complete");
    for(unsigned i=0;i<66;++i)Check(QqtMemoryCold::Worker::Instance().Submit([]{++queuedCompleted;}),"fill-fixed-queue");
    Check(!QqtMemoryCold::Worker::Instance().Submit([]{}),"queue-cap-is66");
    retirementEpoch->Cancel();Check(!retirementEpoch->Live(),"retire-while-queue-full-no-wait");
    Check(retirementResource.load()==1,"no-owner-heavy-release");
    SetEvent(releaseEvent);Check(Await(first)&&first->succeeded&&first->value.verified,"original-ModuleCache-completes-after-release");
    const auto retireAt=GetTickCount64();while((queuedCompleted.load()!=66||retirementResource.load())&&GetTickCount64()-retireAt<10000){Pump();Sleep(1);}
    Check(retirementResource.load()==0&&queuedCompleted.load()==66,"retirement-does-not-need-queue-space-or-another-tick");
    Check(actualEOF.load()==1,"actual-zero-byte-EOF");
    // A real first read fault must not permanently cache an empty SHA under
    // unchanged file identity. A completed failure is throttled for 5 s;
    // pending is still only the outer result state. Same immutable owned EXE.
    controlledClock.store(10000);controlledClockOn.store(true);
    auto retry=std::make_shared<QqtIntegrity15::ModuleCache>();failRead.store(true);
    auto failed=QqtMemoryCold::Submit<QqtIntegrity15::ModuleView>([retry,self,expected]{return retry->Inspect(self,expected);});
    Check(Await(failed)&&!failed->value.verified,"read-error-is-unknown");const auto before=actualReads.load(),attempts=readAttempts.load();
    controlledClock.store(14999);
    auto deferred=QqtMemoryCold::Submit<QqtIntegrity15::ModuleView>([retry,self,expected]{return retry->Inspect(self,expected);});
    Check(Await(deferred)&&!deferred->value.verified&&readAttempts.load()==attempts,"completed-failure-does-not-reread-before-5s");
    controlledClock.store(15000);
    auto recovered=QqtMemoryCold::Submit<QqtIntegrity15::ModuleView>([retry,self,expected]{return retry->Inspect(self,expected);});
    Check(Await(recovered)&&recovered->value.verified,"same-identity-retries-full-hash-at-5s");Check(actualReads.load()>before&&actualEOF.load()==2,"retry-reaches-real-EOF");
    controlledClockOn.store(false);
    const auto stats=QqtMemoryCold::Worker::Instance().Inspect();Check(stats.started&&stats.peak<=66,"bounded-worker-queue");
    // This is deliberately ONLY the zero-anchor health branch, never a
    // positive catalog/inventory qualification. No window reads occur.
    QqtMemoryWindowV2::ColdCatalogPipeline pipeline;pipeline.Configure(pinned,{});
    const auto healthEpoch=std::make_shared<QqtMemoryCold::Epoch>(&QqtMemoryCold::WakeWorker);
    std::array<QqtMemoryWindowV2::ModuleState,2> measured{{{0x400000,0,true},{0x2000000,0,true}}};
    auto health=pipeline.Poll(&OwnedHealthContext,nullptr,{},healthEpoch,false);
    Check(health.pending,"base-before-not-ready-does-not-freeze-empty-fallback");
    const auto healthAt=GetTickCount64();bool firstReady=true;
    do{
        health=pipeline.Poll(&OwnedHealthContext,nullptr,firstReady?measured:std::array<QqtMemoryWindowV2::ModuleState,2>{},healthEpoch,firstReady);
        firstReady=false;Pump();if(health.pending)Sleep(1);
    }while(health.pending&&GetTickCount64()-healthAt<10000);
    Check(!health.pending&&QqtMemoryWindowV2::Canonical(health)&&health.status==QqtMemoryWindowV2::Status::ProfileUnverified,
        "measured-legacy-fallback-survives-later-pending-cycle");
    healthEpoch->Cancel();pipeline.Retire();
    std::cout<<"{\"level\":\"L0_ModuleCache_and_worker_pump\",\"checks\":"<<checks<<",\"failures\":0,\"actual_reads\":"<<actualReads<<",\"actual_eof\":"<<actualEOF<<",\"L1_actual_A12_timer\":\"NOT_REACHED\",\"raw_v2_11_cases\":\"NOT_RUN\"}\n";
    return 0;
}
int main(int argc,char** argv){
    int code=1;try{code=Run(argc,argv);}catch(const std::exception& error){std::cerr<<"FAIL "<<error.what()<<'\n';}
    // Every blocked negative is released before cleanup, including assertions.
    if(releaseEvent)SetEvent(releaseEvent);
    bool drained=false;const auto start=GetTickCount64();
    do{const auto state=QqtMemoryCold::Worker::Instance().Inspect();drained=!state.active&&!state.queued;
        if(!drained){Pump();Sleep(1);}}while(!drained&&GetTickCount64()-start<10000);
    if(!drained){std::cerr<<"OWNED_WORKER_DRAIN_TIMEOUT\n";code=2;}
    if(ownedWindow)DestroyWindow(ownedWindow);
    if(drained){if(enteredEvent)CloseHandle(enteredEvent);if(releaseEvent)CloseHandle(releaseEvent);}
    return code;
}
