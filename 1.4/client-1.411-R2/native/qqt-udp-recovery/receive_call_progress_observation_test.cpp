#define QQT_RECEIVE_PROGRESS_TEST 1
#include "receive_call_progress.h"
#include "socket_receive_facts.h"
#include "socket_capacity_snapshot.h"
#include "socket_registration_snapshot.h"
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <iostream>
#include <string>
#include <thread>
namespace p=QqtReceiveProgress;
namespace c=qqt_snapshot_channel;
namespace r=QqtSocketRegistration;
namespace w=QqtSocketRegistrationObservation;
static unsigned assertions=0;
#define REQUIRE(v) do { ++assertions; if (!(v)) { std::fprintf(stderr,"FAIL line%d: %s\n",__LINE__,#v); return 1; } } while(false)
namespace QqtReceiveProgress {
struct TestAccess {
    static void BigIdentity(Core& core) { core.serial_=9007199254740994ull; }
    static bool Hold(Core& core) { return !core.gate_.test_and_set(std::memory_order_acquire); }
    static void Release(Core& core) { core.gate_.clear(std::memory_order_release); }
};
}
static void Ready() {
    c::Identity id{}; c::ProcessIdentity(GetCurrentProcess(),GetCurrentProcessId(),id);
    std::cout<<"{\"pid\":"<<id.pid<<",\"created\":\""<<id.created<<"\",\"ready\":true}"<<std::endl;
}
static int Lifecycle(const char* name) {
    if (!std::strcmp(name,"fail-pin")) p::failLifecycleStep=1;
    if (!std::strcmp(name,"fail-allocation")) p::failLifecycleStep=2;
    if (!std::strcmp(name,"fail-publisher")) p::failLifecycleStep=3;
    if (!std::strcmp(name,"fail-thread")) p::failLifecycleStep=4;
    SetLastError(1234); WSASetLastError(5432); auto incoming=p::SavedErrors::Capture();
    p::ConfigureFromEnvironment(); auto after=p::SavedErrors::Capture();
    REQUIRE(incoming.winsock==after.winsock && incoming.win32==after.win32);
    const bool on=!std::strcmp(name,"on") || !std::strcmp(name,"stop-with-live-trace");
    auto* owner=p::LifecycleTestAccess::Owner(); REQUIRE(bool(owner)==on);
    REQUIRE(p::lifecycleCounters.configurations==1);
    p::ConfigureFromEnvironment(); REQUIRE(p::lifecycleCounters.configurations==1);
    if (on) {
        REQUIRE(p::lifecycleCounters.pinCalls==1 && p::lifecycleCounters.allocations==1);
        REQUIRE(p::lifecycleCounters.mappings==1 && p::lifecycleCounters.threads==1);
        REQUIRE(p::lifecycleCounters.deletedFailedOwners==0);
        if (!std::strcmp(name,"stop-with-live-trace")) {
            p::Core* saved=&owner->core; p::Token old{};
            { p::Trace trace(p::Api::MfcRecvFrom,44,9,0); old=trace.Identity(); REQUIRE(bool(old));
              REQUIRE(p::LifecycleTestAccess::StopWithoutDelete(owner));
              REQUIRE(p::lifecycleCounters.deletedFailedOwners==0 && !p::activeObserver.load());
              trace.Returned(9); }
            p::Snapshot snapshot{}; REQUIRE(saved->TrySnapshot(snapshot,GetTickCount64()));
            REQUIRE(snapshot.header.normalExitBoundaries==0 && snapshot.header.resetInvalidatedActive==1);
            REQUIRE(!saved->Exit(old,{9,0,0,1},GetTickCount64()));
            REQUIRE(p::lifecycleCounters.deletedFailedOwners==0);
        } else {
            for (int result:{-1,0,9}) {
                unsigned calls=0; char out[12]{}; p::SavedErrors nativeErrors{};
                { p::Trace trace(p::Api::MfcRecvFrom,44,12,2);
                  auto native=[&](char* buffer,int size,int flags) { ++calls;
                    if (buffer!=out || size!=12 || flags!=2) std::abort();
                    if (result>0) std::memcpy(buffer,"ordinary!",9);
                    SetLastError(2345); WSASetLastError(10035+result); nativeErrors=p::SavedErrors::Capture(); return result; };
                  REQUIRE(trace.Returned(p::InvokeNative(native,out,12,2))==result); }
                auto end=p::SavedErrors::Capture(); REQUIRE(calls==1 && end.winsock==nativeErrors.winsock && end.win32==nativeErrors.win32);
                if (result>0) REQUIRE(!std::memcmp(out,"ordinary!",9));
            }
            p::Snapshot snapshot{}; REQUIRE(owner->core.TrySnapshot(snapshot,GetTickCount64()));
            REQUIRE(snapshot.header.acceptedBegins==3 && snapshot.header.normalExitBoundaries==3 && snapshot.header.nativeStarted==3 && snapshot.header.nativeReturned==3);
        }
    } else if (!std::strncmp(name,"fail-",5)) {
        REQUIRE(p::lifecycleCounters.pinCalls==1 && p::lifecycleCounters.threads==0);
        if (std::strcmp(name,"fail-pin") && std::strcmp(name,"fail-allocation")) REQUIRE(p::lifecycleCounters.deletedFailedOwners==1);
    } else {
        REQUIRE(p::lifecycleCounters.pinCalls==0 && p::lifecycleCounters.allocations==0 && p::lifecycleCounters.threads==0 && p::lifecycleCounters.mappings==0);
        SetEnvironmentVariableW(L"QQT_RECEIVE_CALL_PROGRESS_OBSERVE",L"1"); p::ConfigureFromEnvironment(); REQUIRE(!p::activeObserver.load());
    }
    std::printf("{\"status\":\"PASS\",\"case\":\"%s\",\"assertions\":%u,\"skip\":0,\"deletedFailedOwners\":%u,\"threads\":%u}\n",name,assertions,p::lifecycleCounters.deletedFailedOwners,p::lifecycleCounters.threads);
    return 0;
}
int main(int argc,char** argv) {
    if (argc<2) return 2;
    const std::string mode=argv[1];
    if (mode=="sample-completion") {
        p::Core core; const auto before=GetTickCount64(); REQUIRE(core.SetEnabled(true,before));
        const auto token=core.Begin({1,1,GetCurrentThreadId(),20,0},before); REQUIRE(bool(token));
        std::thread concurrent([&] { while(GetTickCount64()<=before) Sleep(1); core.Step(token,p::Phase::BeforeNative,GetTickCount64()); });
        concurrent.join(); p::Snapshot captured{};
        REQUIRE(p::CaptureForPublication(core,captured,before));
        REQUIRE(captured.rows[token.slot].phaseTick>before && captured.rows[token.slot].phaseTick<=captured.header.sampledTick);
        REQUIRE(captured.header.lossBits&p::TickOrderUnknown);
        const auto completed=captured.header.sampledTick;
        REQUIRE(core.TrySnapshot(captured,GetTickCount64())); REQUIRE(!(captured.header.lossBits&p::TickOrderUnknown));
        std::printf("{\"status\":\"PASS\",\"case\":\"real_clock_capture_completion\",\"before\":\"%llu\",\"step\":\"%llu\",\"completed\":\"%llu\",\"assertions\":%u,\"skip\":0}\n",
            static_cast<unsigned long long>(before),static_cast<unsigned long long>(captured.rows[token.slot].phaseTick),static_cast<unsigned long long>(completed),assertions);
        return 0;
    }
    if (mode=="lifecycle") return argc>2 ? Lifecycle(argv[2]) : 2;
    if (mode=="live") {
        p::ConfigureFromEnvironment(); auto* owner=p::LifecycleTestAccess::Owner(); REQUIRE(owner);
        { p::Trace trace(p::Api::MfcRecvFrom,18446744073709551000ull,64,2); trace.Returned(9); }
        Sleep(1100); Ready(); std::string command; std::getline(std::cin,command);
        if (command=="exit") ExitProcess(0); return 0;
    }
    c::Publisher publisher; c::Channel selected=c::Channel::ReceiveProgress; uint32_t schema=p::kSchema;
    if (mode=="receive1") { selected=c::Channel::Receive; schema=QqtSocketObservation::kSchema; }
    if (mode=="receive2") { selected=c::Channel::Receive; schema=QqtSocketObservation::kCapacitySchema; }
    if (mode=="registration1") { selected=c::Channel::Registration; schema=w::Legacy::kSchema; }
    if (mode=="registration2") { selected=c::Channel::Registration; schema=w::kSchema; }
    if (mode=="wrong-schema") schema=QqtSocketObservation::kSchema;
    REQUIRE(publisher.Open(true,schema,selected).ok());
    const uint64_t now=GetTickCount64(); uint64_t tick=mode=="stale" ? now-20000 : now;
    if (mode=="receive1" || mode=="receive2") {
        QqtSocketObservation::CapacitySnapshot s{}; s.receive.schema=schema; s.receive.version=mode=="receive1" ? 1u : 2u;
        s.receive.bytes=mode=="receive1" ? sizeof(s.receive) : sizeof(s); s.receive.capacity=16; s.receive.enabled=1; s.receive.scope=1; s.receive.sampledAt=tick;
        REQUIRE(publisher.Publish(&s,s.receive.bytes,tick).ok());
    } else if (mode=="registration1") {
        w::Legacy::Snapshot s{}; s.schema=w::Legacy::kSchema; s.version=1; s.bytes=sizeof(s);
        s.registration.schema=r::Legacy::kSchema; s.registration.version=1; s.registration.bytes=sizeof(s.registration);
        s.registration.capacity=16; s.registration.enabled=1; s.registration.scope=1; s.registration.sampledAt=tick;
        REQUIRE(publisher.Publish(&s,sizeof(s),tick).ok());
    } else if (mode=="registration2") {
        w::Snapshot s{}; s.schema=w::kSchema; s.version=2; s.bytes=sizeof(s);
        s.registration.schema=r::kSchema; s.registration.version=2; s.registration.bytes=sizeof(s.registration);
        s.registration.capacity=16; s.registration.enabled=1; s.registration.scope=1; s.registration.sampledAt=tick;
        REQUIRE(publisher.Publish(&s,sizeof(s),tick).ok());
    } else {
        p::Core core; REQUIRE(core.SetEnabled(true,tick)); p::TestAccess::BigIdentity(core);
        const auto token=core.Begin({18446744073709551000ull,3,GetCurrentThreadId(),64,2},tick); REQUIRE(bool(token));
        REQUIRE(core.Step(token,p::Phase::BeforeNative,tick));
        if (mode=="lost-end") { REQUIRE(p::TestAccess::Hold(core)); REQUIRE(!core.Exit(token,{9,0,0,1},tick)); p::TestAccess::Release(core); }
        p::Snapshot s{}; REQUIRE(core.TrySnapshot(s,tick));
        if (mode=="bad-shape") ++s.header.version;
        if (mode=="bad-time") s.rows[token.slot].phaseTick=now+60000;
        if (mode=="bad-source") --s.header.sampledTick;
        if (mode=="empty-row") s.rows[20].parameters.threadId=1;
        if (mode=="duplicate-id") { s.rows[1]=s.rows[token.slot]; ++s.header.rowCount; ++s.header.activeObserved; }
        if (mode=="lower-bounds") { s.header.lossBits|=p::Contention; s.header.droppedContentionLowerBound=1; s.header.nativeReturned=2; s.header.phaseUpdates=3; s.rows[token.slot].nativeReturned=2; s.rows[token.slot].phase=7; s.rows[token.slot].lastNative={9,0,0,1}; }
        const uint32_t size=sizeof(s)-(mode=="bad-length" ? 1u : 0u);
        REQUIRE(publisher.Publish(&s,size,tick).ok());
    }
    Ready(); std::string command; std::getline(std::cin,command);
    if (command=="exit") ExitProcess(0);
    if (command=="stop") { publisher.Close(); std::cout<<"stopped"<<std::endl; std::getline(std::cin,command); }
    return 0;
}
