#include "adapter.h"
#include <cstdio>
#include <vector>
using namespace QqtUDPRecovery;
#define CHECK(c) do { if (!(c)) { std::fprintf(stderr, "FAIL loopback line %d: %s (WSA=%d)\n", __LINE__, #c, WSAGetLastError()); return 1; } } while (0)
static sockaddr_in Address() {
    sockaddr_in a{}; a.sin_family=AF_INET; a.sin_addr.s_addr=htonl(INADDR_LOOPBACK); return a;
}
static SOCKET Socket(sockaddr_in& a) {
    const auto s=::socket(AF_INET,SOCK_DGRAM,IPPROTO_UDP);
    if(s==INVALID_SOCKET) return s;
    if(::bind(s,reinterpret_cast<const sockaddr*>(&a),sizeof(a))) { ::closesocket(s);return INVALID_SOCKET; }
    int n=sizeof(a);::getsockname(s,reinterpret_cast<sockaddr*>(&a),&n);
    DWORD timeout=500;::setsockopt(s,SOL_SOCKET,SO_RCVTIMEO,reinterpret_cast<const char*>(&timeout),sizeof(timeout));
    return s;
}
static std::vector<unsigned char> Native(unsigned type) {
    std::vector<unsigned char> p(type==3?30:24);
    Put(p.data(),p.size(),2);Put(p.data()+7,2,2);Put(p.data()+9,1000001,4);Put(p.data()+13,type,2);p[17]=static_cast<unsigned char>(p.size()-18);
    if(type==3) { Put(p.data()+18,1,2);Put(p.data()+20,1000002,4);p[24]=127;p[27]=1;Put(p.data()+28,19000,2); }
    uint32_t sum=0;for(size_t i=0;i<p.size();i+=2) sum+=uint32_t(p[i])|(uint32_t(p[i+1])<<8);
    sum=(sum&65535)+(sum>>16);sum=(sum&65535)+(sum>>16);Put(p.data()+15,static_cast<uint16_t>(~sum),2);return p;
}
int main() {
    WSADATA wsa{};CHECK(WSAStartup(MAKEWORD(2,2),&wsa)==0);
    auto relay=Address(), rendezvousAddress=Address(), gameplayAddress=Address();
    const auto server=Socket(relay), rendezvous=Socket(rendezvousAddress), gameplay=Socket(gameplayAddress);
    CHECK(server!=INVALID_SOCKET && rendezvous!=INVALID_SOCKET && gameplay!=INVALID_SOCKET);
    CHECK(rendezvousAddress.sin_port!=gameplayAddress.sin_port);
    QqtAdventureSecurity::SessionMaterial m{};m.magic=0x31415351;m.uin=1000001;m.identity[0]=9;
    std::array<unsigned char,32> key{};for(unsigned i=0;i<32;++i)key[i]=m.key[i]=static_cast<unsigned char>(i+1);
    Adapter a;CHECK(a.SetSession(m));auto room=Native(3), game=Native(2);Packet probe{},reply{};sockaddr_in target{},from{};
    const auto observe=[&](SOCKET s,const std::vector<unsigned char>& body,ULONGLONG now) {
        return a.Probe(s,body.data(),static_cast<int>(body.size()),reinterpret_cast<const sockaddr*>(&relay),sizeof(relay),now,probe,77);
    };
    // Drive the ordinary adapter with the captured Type3 -> Type2 order.
    // This executable does not load game modules, install hooks or call native game state.
    CHECK(!observe(rendezvous,room,100));
    CHECK(::sendto(rendezvous,reinterpret_cast<const char*>(room.data()),static_cast<int>(room.size()),0,reinterpret_cast<const sockaddr*>(&relay),sizeof(relay))==static_cast<int>(room.size()));
    char bytes[512]{};int fromSize=sizeof(from);
    CHECK(::recvfrom(server,bytes,sizeof(bytes),0,reinterpret_cast<sockaddr*>(&from),&fromSize)==static_cast<int>(room.size()));
    CHECK(from.sin_port==rendezvousAddress.sin_port && !std::memcmp(bytes,room.data(),room.size()));
    CHECK(!a.Poll(rendezvous,3100,reply,target,77));
    CHECK(observe(gameplay,game,3101)); // business regression: original adapter remains uninitialized
    CHECK(::sendto(gameplay,reinterpret_cast<const char*>(probe.data()),Size,0,reinterpret_cast<const sockaddr*>(&relay),sizeof(relay))==static_cast<int>(Size));
    CHECK(::sendto(gameplay,reinterpret_cast<const char*>(game.data()),static_cast<int>(game.size()),0,reinterpret_cast<const sockaddr*>(&relay),sizeof(relay))==static_cast<int>(game.size()));
    fromSize=sizeof(from);
    CHECK(::recvfrom(server,bytes,sizeof(bytes),0,reinterpret_cast<sockaddr*>(&from),&fromSize)==static_cast<int>(Size));
    CHECK(from.sin_port==gameplayAddress.sin_port && !std::memcmp(bytes,probe.data(),Size) && Verify(probe,key));
    CHECK(::recvfrom(server,bytes,sizeof(bytes),0,nullptr,nullptr)==static_cast<int>(game.size()) && !std::memcmp(bytes,game.data(),game.size()));
    Packet challenge=probe;challenge[4]=2;challenge[35]=42;CHECK(Sign(challenge,key));
    CHECK(::sendto(server,reinterpret_cast<const char*>(challenge.data()),Size,0,reinterpret_cast<const sockaddr*>(&gameplayAddress),sizeof(gameplayAddress))==static_cast<int>(Size));
    fromSize=sizeof(from);
    CHECK(::recvfrom(gameplay,bytes,sizeof(bytes),0,reinterpret_cast<sockaddr*>(&from),&fromSize)==static_cast<int>(Size));
    CHECK(SameAddress(from,relay));
    Packet received{};std::memcpy(received.data(),bytes,Size);
    CHECK(!a.Confirm(rendezvous,received,from,3200,reply));
    CHECK(a.Confirm(gameplay,received,from,3201,reply));
    CHECK(::sendto(gameplay,reinterpret_cast<const char*>(reply.data()),Size,0,reinterpret_cast<const sockaddr*>(&relay),sizeof(relay))==static_cast<int>(Size));
    fromSize=sizeof(from);
    CHECK(::recvfrom(server,bytes,sizeof(bytes),0,reinterpret_cast<sockaddr*>(&from),&fromSize)==static_cast<int>(Size));
    CHECK(from.sin_port==gameplayAddress.sin_port && !std::memcmp(bytes,reply.data(),Size) && Verify(reply,key));
    reply[4]=4;CHECK(Sign(reply,key));
    CHECK(::sendto(server,reinterpret_cast<const char*>(reply.data()),Size,0,reinterpret_cast<const sockaddr*>(&gameplayAddress),sizeof(gameplayAddress))==static_cast<int>(Size));
    fromSize=sizeof(from);CHECK(::recvfrom(gameplay,bytes,sizeof(bytes),0,reinterpret_cast<sockaddr*>(&from),&fromSize)==static_cast<int>(Size));
    std::memcpy(received.data(),bytes,Size);CHECK(a.Acknowledge(gameplay,received,from,3202));
    CHECK(!a.Poll(rendezvous,3300,probe,target,78));
    CHECK(a.Poll(gameplay,3301,probe,target,78) && SameAddress(target,relay));
    ::closesocket(gameplay);::closesocket(rendezvous);::closesocket(server);WSACleanup();
    std::puts("PASS: real loopback, Type3 address bootstrap, separate sockets, authenticated four-way exchange, unchanged native bytes and stage refresh; adapter-only, no full game or hooks");
    return 0;
}
