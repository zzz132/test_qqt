#include <cassert>
#include <cstdio>
#include "match_start.h"
#include "adventure_notices.h"
int main() {
    using namespace QqtMatchStart;
    unsigned char game[0x5000]={};int actor=0;
    Field<uint32_t>(game,0x14)=77;Field<uint32_t>(game,0x18)=511;Field<int>(game,8)=1;Field<void*>(game,0x4b34)=&actor;Field<DWORD>(game,0x10)=100;
    const std::string scope=std::string(32,'a')+"|77|511";
    assert(Control("QQT_START1|A|"+scope));
    unsigned char layer[0x800]={},begin[8]={};
    Field<uint32_t>(begin,0)=77;Field<uint32_t>(begin,4)=511;
    assert(AcceptBegin(layer,begin));
    Field<void*>(layer,0x7d4)=game;
    assert(!AcceptBegin(layer,begin)); // Delayed waiting/ACK race, no constructor replay.
    assert(Poll(nullptr,false).find(" waiting ")!=std::string::npos);
    assert(Poll(game,false).empty()); // Constructed already, never replay begin.
    assert(Poll(game,true).find(" loaded ")!=std::string::npos);
    assert(Hold(game,1000)&&Hold(game,1200)&&Field<DWORD>(game,0x10)==300);
    Control("QQT_START1|R|"+std::string(32,'b')+"|77|511");assert(Hold(game,1300));
    Control("QQT_START1|K|"+scope);assert(Poll(game,true).find(" commit ")!=std::string::npos);
    Control("QQT_START1|R|"+scope);assert(!Hold(game,1400)&&Poll(game,true).empty());
    Control("QQT_START1|A|"+scope);assert(!Hold(game,1500)); // Late retry cannot re-arm.
    Reset();Control("QQT_START1|A|"+scope);Control("QQT_START1|C|"+scope);assert(Poll(game,true)=="cancel "+std::string(32,'a')&&!Hold(game,1600));
    Field<void*>(layer,0x7d4)=nullptr;assert(!AcceptBegin(layer,begin)); // Late begin after cancellation.
    // Authenticated native control receiver, never public chat/Python replay.
    Reset();unsigned char raw[1100]={};const auto line="QQT_START1|A|"+scope;const uint16_t size=uint16_t(line.size());
    std::memcpy(raw+4,&size,2);std::memcpy(raw+6,line.data(),line.size());
    assert(!QqtAdventureNotices::Capture(raw)&&Get().nonce.empty());
    const uint32_t identity=0x4000;std::memcpy(raw+0x40a,&identity,4);
    assert(QqtAdventureNotices::Capture(raw)&&Get().nonce.size()==32&&QqtAdventureNotices::Pop().empty());
    std::puts("PASS start scene ACK, construction-safe retry, paused clock, authenticated release/cancel and stale nonce isolation");
}
