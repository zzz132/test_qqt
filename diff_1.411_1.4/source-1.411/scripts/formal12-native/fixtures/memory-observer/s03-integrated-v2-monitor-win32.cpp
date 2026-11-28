// Root-only proposed Windows x86 integration fixture. AUTHOR: NOT_RUN.
// Actual final Monitor / v2 Core / Sample / BCrypt. Manual synthetic clock.
// Native view, module facts, patch witness and the fixed 58-byte reader are
// explicit self-owned doubles. No game image is read, changed or executed.
#define QQT_INTEGRITY15_FIXTURE 1
#define QQT_MEMORY_RUNTIME_FIXTURE 1
#ifndef NOMINMAX
#define NOMINMAX
#endif
#include <windows.h>
#include <atomic>
#include <cstdint>
#include <cstdio>
#include <iomanip>
#include <memory>
#include <sstream>
#include <string>
#include <vector>
namespace S03Synthetic {
inline std::atomic<unsigned> noticeInstallCalls{0};
inline std::atomic<uint64_t> noticeGeneration{1};
inline bool NativeSend(int,const char*){return false;} // Never used here.
}
namespace QqtScreen {
struct State {std::atomic<int> mode{0};};
inline State& Get(){static State state;return state;}
}
#include "memory_monitor_runtime.h"
#include "memory_command_contract.h"
static_assert(sizeof(void*)==4,"Run actual Windows x86 ABI");

namespace S03V2 {
using namespace QqtMemoryWindowV2;
unsigned checks=0,failures=0,legacyReads=0,inertReads=0,fullCalls=0,defaultCalls=0;
unsigned sourceCalls=0,moduleCalls=0,scopeCommands=0,readyCommands=0,reports=0;
uint64_t now=1000;bool autoScope=true,holdACK=false,slowModules=false;
bool shortFirstWindow=false,expireBeforeRead=false,invalidateBeforeRead=false;
std::array<unsigned char,32> key{};
std::array<unsigned char,16> identity{};
std::array<uint8_t,sampleBytes> bytes=expected;
QqtIntegrity15::NativeView view;
std::vector<std::string> lastReport;
std::string lastACK,lastREADY,lastACKStatus;
Catalog catalog;
CatalogTrustAnchor fixtureAnchor;
std::shared_ptr<std::atomic<bool>> fixtureLifetime=std::make_shared<std::atomic<bool>>(true);
// Explicit synthetic patch witness, separate from the module-lifetime double.
std::shared_ptr<std::atomic<bool>> fixturePatchLifetime=std::make_shared<std::atomic<bool>>(true);
const std::string catalogBytes=R"CAT(QQT-MW2-CATALOG
2
aa22f2c34c673b9c13cd55d33f28d18c532500739528fa375e862749eecdc2d2
2650fd7cd0a40099bd89acafc0df6bacd8f9bf70f94232d49d22c806313329a0
0ae9e90911dd9d4936a764273d46fee520acd8b8
19ba843d76b2b23edbcf98606165ac9eca5610a3b6c56714b8fa9959420814ac
3333333333333333333333333333333333333333333333333333333333333333
1,1423136074,14041088,dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68
2,1380785114,528384,bf63b0c613b7da85bbbebddcf80fd7b34f3eb8d72aa74b3f57f028af3d970272
3,1,4096,2222222222222222222222222222222222222222222222222222222222222222
)CAT";
const std::array<unsigned char,64> fixtureSignature{{0x91,0xae,0x51,0xf6,0x2a,0xd9,0xbe,0x15,0xc1,0x65,0xe7,0x74,0xc4,0x84,0x4a,0x8c,0x2d,0xb4,0xc9,0xaf,0xe3,0x90,0x54,0x65,0x5e,0xfa,0x2e,0x3f,0xc8,0x38,0x16,0x21,0x86,0xbc,0xf1,0x0f,0xf5,0x88,0x12,0xf5,0xca,0x68,0x51,0x33,0xd9,0x15,0xbd,0x33,0x95,0x0c,0x5e,0x3f,0x33,0x04,0x61,0x57,0xef,0x15,0xa5,0x81,0xdd,0xbb,0x39,0x44}};
void Check(bool ok,const char* message){++checks;if(!ok){++failures;std::printf("FAIL %s\n",message);}}
uint64_t Clock(){return now;}
QqtIntegrity15::NativeView Native(){++sourceCalls;return view;}
std::array<QqtIntegrity15::ModuleView,2> Modules(){
    ++moduleCalls;if(slowModules){slowModules=false;now+=1600;}
    return {{{0x00400000,true},{0x10000000,true}}};
}
bool LegacyPoint(uintptr_t,unsigned char&,void*){++legacyReads;Check(false,"caps8-only must not sample legacy points");return false;}
bool OldProfile(){return false;}
std::vector<std::string> Words(const std::string& text){std::istringstream input(text);std::string word;std::vector<std::string> out;while(input>>word)out.push_back(word);return out;}
std::string HexBytes(const std::array<uint8_t,sampleBytes>& data){constexpr char h[]="0123456789abcdef";std::string out;for(auto b:data){out+=h[b>>4];out+=h[b&15];}return out;}
std::string SerialHex(uint64_t serial,unsigned width){std::ostringstream out;out<<std::hex<<std::setw(width)<<std::setfill('0')<<serial;return out.str();}
std::string Field(size_t index){return index<lastReport.size()?lastReport[index]:std::string();}
std::string Sign(const std::string& content,bool v2){return content+'|'+(v2?NoticeMAC(key,identity,content):QqtIntegrity15::NoticeMAC(key,identity,content));}
bool Deliver(const std::string& content,bool v2){return QqtIntegrity15::Instance().Control(0,0x4000,Sign(content,v2));}
bool Send(int room,const char* input){
    const std::string text=input?input:"";const auto fields=Words(text);const auto split=text.rfind(' ');
    Check(text.size()<=500&&QqtMemoryCommand::Allowed(input),"actual signed-command allowlist and 500-byte bound");
    if(fields.size()<3||split==std::string::npos){Check(false,"outbound command shape");return false;}
    const bool v2=fields[1]=="memorywindow"&&fields[2]=="v2";
    const auto body=text.substr(5,split-5);
    const auto tag=v2?CommandMAC(key,identity,body):QqtIntegrity15::CommandMAC(key,identity,body);
    Check(QqtIntegrity15::EqualMAC(tag,fields.back()),"actual BCrypt command MAC");
    if(!v2){
        if(fields.size()!=6||fields[1]!="integrity15"||fields[2]!="scope"){Check(false,"caps8 emits only legacy SCOPE, never legacy READY/report");return false;}
        ++scopeCommands;
        if(!autoScope)return true;
        const bool accepted=Deliver("QQT_I15|1000777|SCOPE|"+fields[4]+"|17|11|9|1500|playing|8",false);
        Check(accepted,"actual Monitor accepts current signed caps8 SCOPE");return accepted;
    }
    Check(tag!=QqtIntegrity15::CommandMAC(key,identity,body),"v2 command MAC has an independent domain");
    Check(room==1,"v2 READY and report use current room route");
    if(fields.size()==12&&fields[3]=="ready"){
        ++readyCommands;
        Check(fields[4]==manifestSHA256&&fields[5]==profileSHA256,"v2 READY identifies exact manifest and profile");
        const auto content="QQT_MW2|1000777|READY|"+SerialHex(readyCommands,32)+"|11|9|"+fields[4]+"|"+fields[5]+"|"+fields[6]+"|"+fields[7]+"|17";
        lastREADY=Sign(content,true);const bool accepted=QqtIntegrity15::Instance().Control(0,0x4000,lastREADY);
        Check(accepted,"actual Monitor accepts current signed v2 READY");return accepted;
    }
    if(fields.size()==13&&fields[3]=="report"){
        ++reports;lastReport=fields;
        Check(fields[5]=="1000777"&&fields[6]=="11"&&fields[7]=="9","v2 report current identity and scope fixture values");
        Check(fields[11].size()==2*sampleBytes,"report carries exact 58-byte wire image");
        lastACKStatus=fields[9]=="ok"?(fields[11]==HexBytes(expected)?"no_change":"monitor_recorded"):"monitor_health";
        const auto event=lastACKStatus=="no_change"?std::string():SerialHex(reports,64);
        const auto content="QQT_MW2|1000777|ACK|"+fields[4]+"|"+fields[8]+"|"+lastACKStatus+'|'+event;
        lastACK=Sign(content,true);if(holdACK)return true;
        const bool accepted=QqtIntegrity15::Instance().Control(0,0x4000,lastACK);
        Check(accepted,"actual Monitor accepts exact signed v2 ACK status");return accepted;
    }
    Check(false,"unexpected v2 command shape");return false;
}
struct ReadState {
    Context(*current)(void*)=nullptr;void* owner=nullptr;
    std::array<QqtIntegrity15::ModuleView,2> modules{};
};
Input Provide(void* argument){
    const auto& state=*static_cast<ReadState*>(argument);Input out;
    auto& m=out.measurement;
    for(size_t i=0;i<2;++i)m.modules[i]={state.modules[i].base,1,state.modules[i].verified};
    m.components=catalog.components;m.patchCatalogSHA256=catalog.patchCatalog;m.patchGeneration=1;
    m.monotonicNow=now;m.componentInventoryComplete=m.moduleLifetimesProved=m.patchRegistryStable=true;
    m.moduleLifetimeAlive=fixtureLifetime;
    m.patchLifetimeAlive=fixturePatchLifetime;
    out.qualification=QualificationToken::Verify(catalog,fixtureSignature,m,CatalogSHA256,VerifyCatalogSignature,&fixtureAnchor);
    out.context=state.current(state.owner);return out;
}
bool FixedRead(uintptr_t address,void* destination,size_t size,size_t& count,void* argument){
    const auto& state=*static_cast<ReadState*>(argument);++inertReads;count=0;
    for(size_t i=0;i<windows.size();++i){const auto& w=windows[i];
        if(address!=state.modules[w.module-1].base+w.rva||size!=w.width)continue;
        count=shortFirstWindow&&i==0?size-1:size;std::memcpy(destination,bytes.data()+w.offset,count);return true;
    }
    Check(false,"reader escaped the exact own inert 17 windows");return false;
}
Snapshot FullWindow(Context(*current)(void*),void* owner,const std::array<QqtIntegrity15::ModuleView,2>& modules){
    ++fullCalls;
    if(expireBeforeRead){expireBeforeRead=false;now+=1600;}
    if(invalidateBeforeRead){invalidateBeforeRead=false;++view.transportOwner;}
    ReadState state{current,owner,modules};return Sample(&Provide,&FixedRead,&state);
}
Snapshot DefaultWindow(Context(*current)(void*),void* owner,const std::array<QqtIntegrity15::ModuleView,2>& modules){
    ++defaultCalls;return QqtMemoryRuntime::ReadFullWindow(current,owner,modules);
}
void Tick(uint64_t delta=250){now+=delta;QqtIntegrity15::Instance().RuntimeTick();}
bool UntilReport(unsigned count){for(unsigned i=0;i<10&&reports<count;++i)Tick();return reports>=count;}
void Material(){Check(QqtIntegrity15::Instance().SetSession(1000777,identity.data(),identity.size(),key.data(),key.size()),"synthetic material accepted by real Monitor");}
}
int main(){
    using namespace S03V2;
    fixtureAnchor.publicXY={0x6b,0x17,0xd1,0xf2,0xe1,0x2c,0x42,0x47,0xf8,0xbc,0xe6,0xe5,0x63,0xa4,0x40,0xf2,0x77,0x03,0x7d,0x81,0x2d,0xeb,0x33,0xa0,0xf4,0xa1,0x39,0x45,0xd8,0x98,0xc2,0x96,0x4f,0xe3,0x42,0xe2,0xfe,0x1a,0x7f,0x9b,0x8e,0xe7,0xeb,0x4a,0x7c,0x0f,0x9e,0x16,0x2b,0xce,0x33,0x57,0x6b,0x31,0x5e,0xce,0xcb,0xb6,0x40,0x68,0x37,0xbf,0x51,0xf5};
    Check(ParseCatalog(catalogBytes,catalog)&&CatalogSHA256(catalogBytes,nullptr)=="874cfe05d0bb3572f8da09757b306d805c91a0ca7f71ebb8e6952dd52240bbc5"&&VerifyCatalogSignature(catalogBytes,fixtureSignature,&fixtureAnchor),"real BCrypt validates the existing self-owned signed catalog test vector");
    key.fill(0x71);identity[0]=0x19;
    view.known=true;view.nativeUIN=1000777;view.sectionId=1;view.transportOwner=0x1000;
    view.gamePtr=0x2000;view.mode=1;view.nativeStage=9;view.noticeGeneration=1;
    auto& monitor=QqtIntegrity15::Instance();monitor.TestSources(&Clock,&Modules,&LegacyPoint);
    QqtMemoryRuntime::qualificationSource.Configure(GetModuleHandleW(nullptr),ReviewedCatalogAnchor());
    bool productionAnchorPresent=false;for(auto b:ReviewedCatalogAnchor().publicXY)productionAnchorPresent|=b!=0;
    Check(!productionAnchorPresent,"reviewed production anchor remains unavailable in this candidate");
    monitor.ConfigureRuntime(&Native,&Send,&OldProfile,&DefaultWindow);Material();
    Check(UntilReport(1),"caps8-only default adapter reaches signed health report");
    Check(Field(9)=="profile_unverified"&&Field(10)=="00000"&&Field(11)==std::string(116,'0')&&lastACKStatus=="monitor_health","default runtime source cannot qualify itself and sends only canonical health");
    Check(defaultCalls>0&&fullCalls==0&&inertReads==0&&legacyReads==0&&monitor.SamplingHealth().completed==0,"default health does not invoke fixture point readers or claim completed sampling");

    monitor.ConfigureRuntime(&Native,&Send,&OldProfile,&FullWindow);
    const auto initialReport=reports;const auto initialCompleted=monitor.SamplingHealth().completed;
    Check(UntilReport(initialReport+1),"real Monitor v2 READY/report/ACK after explicit qualified fixture provider");
    Check(Field(9)=="ok"&&Field(10)=="1ffff"&&Field(11)==HexBytes(expected)&&lastACKStatus=="no_change","known unchanged synthetic sample uses no_change with complete 58 bytes");
    Check(monitor.SamplingHealth().completed>initialCompleted&&monitor.SamplingHealth().channels==4&&legacyReads==0,"actual completed v2 sample sets channel4 without legacy reads");
    const auto unchangedReports=reports;Tick();Check(reports==unchangedReports,"accepted unchanged fingerprint is not sent again");
    // A07: the loader witness stays live while a distinct patch witness is revoked.
    // The real Monitor must produce canonical health without invoking the 58-byte reader.
    fixturePatchLifetime->store(false,std::memory_order_release);
    const auto revokedPatchReads=inertReads;
    const auto revokedPatchCompleted=monitor.SamplingHealth().completed;
    Check(UntilReport(reports+1),"revoked patch witness reaches an authenticated health report");
    Check(Field(9)=="profile_unverified"&&Field(10)=="00000"&&Field(11)==std::string(116,'0')&&lastACKStatus=="monitor_health"&&inertReads==revokedPatchReads&&monitor.SamplingHealth().completed==revokedPatchCompleted&&monitor.SamplingHealth().channels==0,"patch revocation cannot become changed or complete sampling with a live module witness");
    fixturePatchLifetime=std::make_shared<std::atomic<bool>>(true);
    Check(UntilReport(reports+1),"a distinct fresh synthetic patch witness restores the qualified fixture precondition");
    Check(Field(9)=="ok"&&lastACKStatus=="no_change"&&monitor.SamplingHealth().channels==4,"new patch witness restores only the explicit owned-array fixture");
    // Exercise every byte as DATA, including the 30 old blind bytes and TAB
    // gates. This does not execute patched instructions or make a game build.
    for(size_t byte=0;byte<sampleBytes;++byte){
        bytes=expected;bytes[byte]^=1;const auto before=reports;Tick();
        Check(reports==before+1&&Field(9)=="ok"&&Field(10)=="1ffff"&&Field(11)==HexBytes(bytes)&&lastACKStatus=="monitor_recorded","each of 58 changed inert bytes survives full Monitor report and exact ACK status");
    }
    Check(legacyReads==0,"caps8-only 58-byte cases never run old 15-point reader");
    shortFirstWindow=true;const auto beforeHealth=reports;const auto completedBeforeHealth=monitor.SamplingHealth().completed;Tick();
    Check(reports==beforeHealth+1&&Field(9)=="window_unreadable"&&lastACKStatus=="monitor_health"&&monitor.SamplingHealth().completed==completedBeforeHealth&&monitor.SamplingHealth().channels==0,"partial own read remains health and cannot become Sampled");
    shortFirstWindow=false;bytes=expected;bytes[31]^=1;holdACK=true;const auto beforeHeld=reports;Tick();
    Check(reports==beforeHeld+1&&!lastACK.empty(),"unacknowledged v2 report prepared for late-control cases");
    const auto oldACK=lastACK,oldREADY=lastREADY;
    const auto content=oldACK.substr(0,oldACK.rfind('|'));
    Check(!monitor.Control(0,0x4000,content+'|'+QqtIntegrity15::NoticeMAC(key,identity,content)),"legacy notice MAC cannot authenticate v2 ACK");
    Check(!monitor.Control(1,0x4000,oldACK),"non-system source cannot ACK v2");
    std::string corrupt=oldACK;if(!corrupt.empty())corrupt.back()=corrupt.back()=='0'?'1':'0';
    Check(!monitor.Control(0,0x4000,corrupt),"corrupt actual BCrypt ACK rejected");
    monitor.Close();const auto closedReads=inertReads,closedSources=sourceCalls;Tick();
    Check(monitor.TestKeyCleared()&&!monitor.HasSession()&&!monitor.Control(0,0x4000,oldACK)&&!monitor.Control(0,0x4000,oldREADY)&&inertReads==closedReads&&sourceCalls==closedSources,"Close clears key and old v2 controls cannot restart or sample");
    ++identity[0];++key[0];Material();
    Check(monitor.SamplingHealth().channels==0&&!monitor.Control(0,0x4000,oldACK),"new material cannot inherit old sample or old authenticated ACK");
    holdACK=false;Check(UntilReport(reports+1),"new material establishes fresh caps8 binding");

    autoScope=false;const auto expiredReads=inertReads,expiredFull=fullCalls;Tick(1600);
    Check(inertReads==expiredReads&&fullCalls==expiredFull&&monitor.SamplingHealth().channels==0&&monitor.SamplingHealth().state==QqtIntegrity15::SamplingState::LeaseUnavailable,"already expired scope blocks all full-window reads");
    autoScope=true;monitor.InvalidateRound();Check(UntilReport(reports+1),"recover via fresh authenticated scope");
    slowModules=true;const auto slowReads=inertReads,slowFull=fullCalls;Tick();
    Check(inertReads==slowReads&&fullCalls==slowFull&&monitor.SamplingHealth().channels==0,"module work crossing lease expiry cannot enter sampler");
    monitor.InvalidateRound();Check(UntilReport(reports+1),"recover after slow-module expiry");
    expireBeforeRead=true;const auto deadlineReads=inertReads,deadlineReports=reports;Tick();
    Check(inertReads==deadlineReads&&reports==deadlineReports&&monitor.SamplingHealth().channels==0,"sampler preparation crossing expiry cannot read or report");
    monitor.InvalidateRound();Check(UntilReport(reports+1),"recover after sampler preparation expiry");
    invalidateBeforeRead=true;const auto invalidReads=inertReads,invalidReports=reports;Tick();
    Check(inertReads==invalidReads&&reports==invalidReports&&monitor.SamplingHealth().channels==0,"native owner change during sampler preparation invalidates lease before reads");
    view.known=false;const auto unknownReads=inertReads,unknownFull=fullCalls;Tick();
    Check(inertReads==unknownReads&&fullCalls==unknownFull&&legacyReads==0,"unknown native view does not reach fixed point reader");
    monitor.Close();fixtureLifetime->store(false);fixturePatchLifetime->store(false);SecureZeroMemory(key.data(),key.size());
    Check(monitor.TestKeyCleared()&&S03Synthetic::noticeInstallCalls.load()==0,"fixture ends cleared and never installs native notice hooks");
    std::printf("{\"checks\":%u,\"failures\":%u,\"caps\":8,\"scope_commands\":%u,\"ready_commands\":%u,\"reports\":%u,\"inert_reads\":%u,\"legacy_reads\":%u,\"real_Monitor_BCrypt_if_executed\":true,\"original_game_qualification_or_pump_proved\":false}\n",checks,failures,scopeCommands,readyCommands,reports,inertReads,legacyReads);
    return failures?23:0;
}
