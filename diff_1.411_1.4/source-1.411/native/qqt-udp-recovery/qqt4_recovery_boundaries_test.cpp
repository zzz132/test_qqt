#include "adapter.h"
#include <cstdio>
using namespace QqtUDPRecovery;
#define CHECK(c) do { if(!(c)){std::fprintf(stderr,"recovery boundary line %d: %s\n",__LINE__,#c);return 1;} }while(0)
static sockaddr_in Address(){sockaddr_in a{};a.sin_family=AF_INET;a.sin_addr.s_addr=htonl(INADDR_LOOPBACK);a.sin_port=htons(18000);return a;}
static uint64_t Counter(const Packet&p){uint64_t v=0;for(unsigned n=27;n<35;++n)v=(v<<8)|p[n];return v;}
int main(){
    QqtAdventureSecurity::SessionMaterial s{};s.magic=0x31415351;s.uin=1000001;s.identity[0]=1;
    std::array<unsigned char,32> key{};for(unsigned i=0;i<32;++i)key[i]=s.key[i]=static_cast<unsigned char>(i+1);
    Adapter a;CHECK(a.SetSession(s));auto server=Address();
    std::array<unsigned char,24> presence{};presence[1]=24;presence[8]=1;Put(presence.data()+9,s.uin,4);presence[14]=1;
    Packet first{},retry{},confirm{};sockaddr_in to{};
    CHECK(a.Probe(7,presence.data(),24,reinterpret_cast<const sockaddr*>(&server),sizeof(server),100,first,11));
    CHECK(a.Poll(7,3100,retry,to,11)&&retry==first);
    Packet challenge=first;challenge[4]=2;challenge[35]=42;CHECK(Sign(challenge,key));
    CHECK(a.Confirm(7,challenge,server,4100,confirm));
    Packet ack=confirm;ack[4]=4;CHECK(Sign(ack,key));
    CHECK(a.Poll(7,6100,retry,to,12)&&retry==first);
    CHECK(a.Acknowledge(7,ack,server,6101));
    // An idle receiver keeps its trusted endpoint without a movement packet.
    CHECK(a.Poll(7,9100,retry,to,12)&&Counter(retry)==2&&SameAddress(to,server));
    CHECK(!a.Confirm(7,challenge,server,9101,confirm));
    CHECK(a.Poll(7,12100,first,to,12)&&first==retry);
    CHECK(a.Poll(7,18100,first,to,12)&&Counter(first)==3); // bounded flight expires, not every frame
    a.ForgetSocket(7);CHECK(!a.Poll(7,21100,retry,to,13));
    auto gameplay=presence;gameplay[14]=2;
    CHECK(a.Probe(9,gameplay.data(),24,reinterpret_cast<const sockaddr*>(&server),sizeof(server),21101,retry,13)&&Counter(retry)==4);
    CHECK(!a.Acknowledge(7,ack,server,21102));
    // A reconnect needs fresh identity/key; prior-session challenges stay stale.
    s.identity[0]=2;for(auto &b:s.key)++b;CHECK(a.SetSession(s));
    CHECK(!a.Poll(9,21103,first,to,14));
    CHECK(a.Probe(10,presence.data(),24,reinterpret_cast<const sockaddr*>(&server),sizeof(server),21104,first,14)&&Counter(first)==1);
    CHECK(!a.Confirm(10,challenge,server,21105,confirm));
    for(unsigned i=0;i<32;++i)key[i]=s.key[i];
    challenge=first;challenge[4]=2;challenge[35]=44;CHECK(Sign(challenge,key));
    CHECK(a.Confirm(10,challenge,server,21106,confirm));ack=confirm;ack[4]=4;CHECK(Sign(ack,key));
    CHECK(a.Acknowledge(10,ack,server,21107));
    std::puts("PASS: silent receive refresh, dropped/delayed ACK, bounded retry, stage change, socket closure/migration and stale-session authentication guards");
}
