#include "adapter.h"
#include <cassert>
#include <cstdio>
using namespace QqtUDPRecovery;
static uint64_t Counter(const Packet& p){uint64_t v=0;for(unsigned n=27;n<35;++n)v=(v<<8)|p[n];return v;}
static sockaddr_in Address(unsigned short port){sockaddr_in a{};a.sin_family=AF_INET;a.sin_addr.s_addr=htonl(INADDR_LOOPBACK);a.sin_port=htons(port);return a;}
int main(){
    QqtAdventureSecurity::SessionMaterial m{};m.magic=0x31415351;m.uin=1000001;m.identity[0]=1;
    std::array<unsigned char,32> key{};for(unsigned i=0;i<32;++i)key[i]=m.key[i]=static_cast<unsigned char>(i+1);
    std::array<unsigned char,24> presence{};presence[1]=24;presence[8]=1;Put(presence.data()+9,m.uin,4);presence[14]=1;
    Adapter a;auto server=Address(18000);Packet probe{},response{};sockaddr_in to{};
    assert(a.SetSession(m));
    assert(!a.Poll(7,100,probe,to,77)); // A stage cannot invent a trusted server/socket.
    assert(a.Probe(7,presence.data(),24,reinterpret_cast<const sockaddr*>(&server),sizeof(server),100,probe));
    auto complete=[&](const Packet& p,ULONGLONG now){
        Packet challenge=p;challenge[4]=2;challenge[35]=42;assert(Sign(challenge,key));
        assert(a.Confirm(7,challenge,server,now,response));response[4]=4;assert(Sign(response,key));
        assert(a.Acknowledge(7,response,server,now+1));
    };
    assert(Counter(probe)==1);complete(probe,110);
    assert(a.Poll(7,120,probe,to,77) && Counter(probe)==2 && SameAddress(to,server));
    assert(!a.Poll(7,121,response,to,77)); // Repeated frames do not add requests.
    const auto flight=probe;
    assert(a.Poll(7,122,probe,to,78) && Counter(probe)==2 && probe==flight);
    assert(!a.Poll(8,123,response,to,79)); // Unrelated sockets cannot move the cut.
    complete(probe,130);
    assert(!a.Poll(7,140,response,to,78));
    assert(a.Poll(7,141,probe,to,79) && Counter(probe)==3);
    assert(!a.Poll(7,142,response,to,79));
    complete(probe,150);
    assert(!a.Poll(7,151,response,to,0)); // Finishing/unknown state does not invent a new generation.
    auto gameplay=presence;gameplay[14]=2;
    assert(a.Probe(9,gameplay.data(),24,reinterpret_cast<const sockaddr*>(&server),sizeof(server),160,probe,79));
    assert(Counter(probe)==4);
    assert(!a.Probe(7,presence.data(),24,reinterpret_cast<const sockaddr*>(&server),sizeof(server),161,response,79));
    assert(!a.Poll(7,3160,response,to,79));
    assert(a.Poll(9,3160,response,to,79) && Counter(response)==4);
    a.ForgetSocket(9);assert(!a.Poll(9,6160,response,to,80));
    assert(a.Probe(10,presence.data(),24,reinterpret_cast<const sockaddr*>(&server),sizeof(server),6161,probe,80));
    auto foreign=Address(18001);
    assert(!a.Probe(10,gameplay.data(),24,reinterpret_cast<const sockaddr*>(&foreign),sizeof(foreign),9162,response,81));
    assert(a.Probe(10,presence.data(),24,reinterpret_cast<const sockaddr*>(&foreign),sizeof(foreign),9163,response,81));
    assert(Verify(response,key));
    std::puts("PASS: start/stage refresh, no per-frame traffic, pending-flight preservation, old rendezvous cannot displace gameplay, closed and foreign paths guarded");
}
