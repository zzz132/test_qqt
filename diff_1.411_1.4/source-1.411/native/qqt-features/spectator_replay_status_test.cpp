#include "spectator_replay_status.h"
#include <array>
#include <cassert>
#include <cstdio>

using Packet = std::array<unsigned char,16>;
static void BE(Packet& p, unsigned at, uint32_t value) {
    for (int i=3;i>=0;--i) {p[at+i]=static_cast<unsigned char>(value);value>>=8;}
}
static Packet Status(unsigned state,unsigned format,uint32_t at,uint32_t total,uint32_t sequence) {
    Packet p{{'T',static_cast<unsigned char>(state),static_cast<unsigned char>(format),0}};
    BE(p,4,at);BE(p,8,total);BE(p,12,sequence);return p;
}
int main() {
    unsigned checks=0;
    for (unsigned format=0;format<3;++format) {
        QqtReplayStatus::State s;
        auto p=Status(0,format,0,65000,0);
        assert(s.Accept(p.data(),p.size(),0));++checks;
        p=Status(1,format,15000,65000,3);
        assert(s.Accept(p.data(),p.size(),3));++checks;
        p=Status(2,format,65000,65000,8);
        assert(!s.Accept(p.data(),p.size(),7) && !s.Terminal());++checks;
        assert(!s.Accept(p.data(),p.size(),9) && !s.Terminal());++checks;
        assert(s.Accept(p.data(),p.size(),8) && s.status==2 && s.Terminal());++checks;
        s.Fail();assert(s.status==2);++checks;
        p=Status(1,format,65000,65000,8);
        assert(!s.Accept(p.data(),p.size(),8) && s.status==2);++checks;
        s={};assert(s.status==-1 && !s.Terminal() && s.sequence==0);++checks;
    }
    const Packet valid=Status(1,2,1000,65000,3);
    QqtReplayStatus::State s;
    for (size_t n=0;n<20;++n) {
        if(n==16)continue;
        assert(!s.Accept(valid.data(),n,3));++checks;
    }
    assert(!s.Accept(nullptr,16,3));++checks;
    for (auto p:{Status(5,2,0,65000,0),Status(0,3,0,65000,0),Status(0,2,0,0,0),
                 Status(0,2,1,0,0),Status(0,2,65001,65000,0),Status(0,2,0,0x80000000u,0),
                 Status(0,2,0,65000,0x80000000u),Status(2,2,65000,65000,0),
                 Status(2,2,64999,65000,3)}) {
        assert(!s.Accept(p.data(),p.size(),3));++checks;
    }
    auto p=valid;p[0]='F';assert(!s.Accept(p.data(),p.size(),3));++checks;
    p=valid;p[3]=1;assert(!s.Accept(p.data(),p.size(),3));++checks;
    assert(s.Accept(valid.data(),valid.size(),3));++checks;
    for(auto bad:{Status(1,1,1000,65000,3),Status(1,2,1000,66000,3),
                  Status(1,2,999,65000,3),Status(1,2,1000,65000,2)}) {
        assert(!s.Accept(bad.data(),bad.size(),3) && s.elapsed==1000 && s.sequence==3);++checks;
    }
    s.Fail();assert(s.status==4 && s.elapsed==1000 && s.total==65000);++checks;
    assert(!s.Accept(valid.data(),valid.size(),3));++checks;
    for(unsigned terminal:{3u,4u}) {
        s={};p=Status(terminal,2,15000,65000,3);
        assert(s.Accept(p.data(),p.size(),3) && s.Terminal() && s.status!=2);++checks;
    }
    std::printf("PASS replay state parser: %u checks, exact final decoded frame ACK, all formats and malformed timelines\n",checks);
}
