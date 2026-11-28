// Execute the exact shared adapters called by both production variants.
// Synthetic memory and an ABI-correct scene lookup double; no native reward
// chain, renderer, game process or new hooks are executed.
#include "team_steps_native.h"
#include "adventure_notices.h"
#include <cassert>
#include <iostream>
static unsigned char layer[0x57000],scene[0x5000],human[0x500],host[0x500],sprite[0x400],bossActor[0x500];
static bool haveBoss=true;
template<class T> static void put(void* p,unsigned offset,T value) {std::memcpy(static_cast<unsigned char*>(p)+offset,&value,sizeof(value));}
static void* __thiscall lookup(void* world,uint16_t id) {
    assert(world==scene+0x1310);assert(id==30104);return haveBoss?bossActor:nullptr;
}
int main() {
    put<void*>(layer,0x7d4,scene);put<uint32_t>(layer,0x12,9999); // lobby selection is NOT the active map
    put<void*>(scene,0x4b38,human);put<void*>(scene,0x4b34,host);
    put<uint32_t>(scene,0x10,987654); // a wall clock, deliberately not the wire game
    put<uint32_t>(scene,0x14,333);put<uint32_t>(scene,0x18,1627);
    put<uint16_t>(human,0x328,1);put<uint16_t>(host,0x328,2);
    put<float>(human,0x338,60);put<float>(human,0x33c,60);put<void*>(human,0x31c,sprite);put<int>(sprite,0x260,9999);
    put<uint16_t>(bossActor,0x328,30104);
    const std::string arm="QQT_TEAM_STEPS|ARM|"+std::string(32,'a')+"|77|333|1627|30104";
    unsigned char notice[0x500]{};put<uint16_t>(notice,4,uint16_t(arm.size()));put<uint32_t>(notice,0x40a,0x4000);
    std::memcpy(notice+6,arm.data(),arm.size());
    assert(QqtAdventureNotices::Capture(notice));assert(QqtTeamSteps::counter.nonce==std::string(32,'a'));
    QqtTeamStepsNative::Sample(layer,scene,true);assert(QqtTeamSteps::counter.started);
    put<float>(human,0x338,100);put<uint32_t>(scene,0x4b48,50);QqtTeamStepsNative::Sample(layer,scene,true);
    put<float>(human,0x338,60);put<uint32_t>(scene,0x4b48,100);
    unsigned char body[32]{};put<uint16_t>(body,0,30104);put<uint32_t>(body,2,12345);
    const QqtTeamStepsNative::Lookup find=&lookup;
    QqtTeamStepsNative::Death(layer,scene,true,0x0fa7,body,find);
    auto report=QqtTeamSteps::Report(std::string(32,'a'),30104,12345);
    assert(report.find(" 1 1 81920 ")!=std::string::npos); // own real floats, not host or sprite
    put<float>(human,0x338,260);put<uint32_t>(scene,0x4b48,150);QqtTeamStepsNative::Sample(layer,scene,true);
    QqtTeamStepsNative::Death(layer,scene,true,0x0fa7,body,find);assert(QqtTeamSteps::Report(std::string(32,'a'),30104,12345)==report);
    put<uint32_t>(body,2,12346);put<uint32_t>(scene,0x14,334);
    QqtTeamStepsNative::Death(layer,scene,true,0x0fa7,body,find);assert(QqtTeamSteps::Report(std::string(32,'a'),30104,12346).empty());
    put<uint32_t>(scene,0x14,333);haveBoss=false;
    QqtTeamStepsNative::Death(layer,scene,true,0x0fa7,body,find);assert(QqtTeamSteps::Report(std::string(32,'a'),30104,12346).empty());
    QqtTeamStepsNative::Sample(reinterpret_cast<void*>(1),reinterpret_cast<void*>(1),false); // unsupported returns before memory reads
    put<uint32_t>(notice,0x406,1000001);assert(!QqtAdventureNotices::Capture(notice));
    QqtTeamSteps::Reset();assert(!QqtTeamSteps::Armed());
    std::cout<<"PASS: authenticated native arm -> own actual position adapter -> exact death key -> immutable report; absent object/old stage/unsupported rejected\n";
}
