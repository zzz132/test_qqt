#include "rendezvous_adapter.h"
#include <cstdio>
#include <string>
#include <vector>
using namespace QqtUDPRendezvous;
#define CHECK(c) do {if(!(c)){std::fprintf(stderr,"FAIL rendezvous line %d: %s (WSA=%d)\n",__LINE__,#c,WSAGetLastError());return 1;}}while(0)

static QqtAdventureSecurity::SessionMaterial Material() {
    QqtAdventureSecurity::SessionMaterial m{};m.magic=0x31415351;m.uin=1000001;
    m.identity[0]=1;m.identity[1]=2;m.identity[2]=3;
    for(unsigned i=0;i<32;++i)m.key[i]=static_cast<unsigned char>(i+1);return m;
}
static std::array<unsigned char,32> Key(const QqtAdventureSecurity::SessionMaterial& m) {
    std::array<unsigned char,32> k{};std::memcpy(k.data(),m.key,32);return k;
}
static sockaddr_in Address() {sockaddr_in a{};a.sin_family=AF_INET;a.sin_addr.s_addr=htonl(INADDR_LOOPBACK);return a;}
static SOCKET Socket(sockaddr_in& a) {
    const auto s=::socket(AF_INET,SOCK_DGRAM,IPPROTO_UDP);if(s==INVALID_SOCKET)return s;
    if(::bind(s,reinterpret_cast<const sockaddr*>(&a),sizeof(a))){::closesocket(s);return INVALID_SOCKET;}
    int n=sizeof(a);::getsockname(s,reinterpret_cast<sockaddr*>(&a),&n);
    DWORD timeout=300;::setsockopt(s,SOL_SOCKET,SO_RCVTIMEO,reinterpret_cast<const char*>(&timeout),sizeof(timeout));return s;
}
static std::array<unsigned char,30> Native(uint32_t target=1000002,uint16_t targetPlayer=2) {
    std::array<unsigned char,30> p{};Put(p.data(),p.size(),2);Put(p.data()+7,1,2);Put(p.data()+9,1000001,4);
    Put(p.data()+13,3,2);p[17]=12;Put(p.data()+18,targetPlayer,2);Put(p.data()+20,target,4);
    p[24]=127;p[27]=1;Put(p.data()+28,19000,2);
    uint32_t sum=0;for(size_t i=0;i<p.size();i+=2)sum+=uint32_t(p[i])|(uint32_t(p[i+1])<<8);
    sum=(sum&65535)+(sum>>16);sum=(sum&65535)+(sum>>16);Put(p.data()+15,static_cast<uint16_t>(~sum),2);return p;
}
static bool Observe(Adapter& a,SOCKET s,const std::array<unsigned char,30>& p,const sockaddr_in& server,ULONGLONG now,Packet& out) {
    return a.Probe(s,p.data(),static_cast<int>(p.size()),reinterpret_cast<const sockaddr*>(&server),sizeof(server),now,out);
}
static std::string Hex(const Packet& p) {std::string out;char b[3]{};for(auto byte:p){std::snprintf(b,sizeof(b),"%02x",byte);out+=b;}return out;}

static int Boundaries() {
    const auto m=Material();const auto key=Key(m);auto server=Address();server.sin_port=htons(19000);
    Adapter a;CHECK(a.SetSession(m));Packet probe{},confirm{},retry{};auto native=Native();const auto original=native;
    CHECK(Observe(a,SOCKET(11),native,server,100,probe));CHECK(native==original);
    CHECK(Hex(probe)=="51525631000f42420002515552310101020300000000000000000000000000000f42410001000000000000000100000000000000010000000000000000cf6e10a94e9505bcbfa894fcf7f46af28b279d1a4795da694010cc29a02693b7");
    const char* vectors[]={
        "51525631000f42420002515552310101020300000000000000000000000000000f42410001000000000000000100000000000000010000000000000000cf6e10a94e9505bcbfa894fcf7f46af28b279d1a4795da694010cc29a02693b7",
        "51525631000f42420002515552310201020300000000000000000000000000000f424100010000000000000001a500000000000000000000000000005a1618342b0458dbf2c48f4db299a5022724d333e36e5d1fb371a74fe8b737236c",
        "51525631000f42420002515552310301020300000000000000000000000000000f424100010000000000000001a500000000000000000000000000005ae8ed55f63c0ca340d80f237fe192c1c46fa058fd8c2e37e37144a1e25f839981",
        "51525631000f42420002515552310401020300000000000000000000000000000f424100010000000000000001a500000000000000000000000000005aa1dca7e7110bfdb6e7f3011c30a48d6ec048dc9a5f326872143736422721d29e"
    };
    for(unsigned kind=1;kind<=4;++kind) {
        Packet vector=probe;vector[14]=static_cast<unsigned char>(kind);
        if(kind>1){std::memset(vector.data()+45,0,16);vector[45]=0xa5;vector[60]=0x5a;}
        CHECK(Sign(vector,key));CHECK(Hex(vector)==vectors[kind-1]);
        std::printf("QRV_VECTOR kind=%u hex=%s\n",kind,Hex(vector).c_str());
    }
    Packet challenge=probe;challenge[14]=2;challenge[45]=55;CHECK(Sign(challenge,key));
    // Match the existing QUR1 bridge: a rejected update retains the last valid
    // login intact; a successfully rotated login below wipes all old flights.
    auto rejected=m;rejected.magic=0;CHECK(!a.SetSession(rejected));
    rejected=m;rejected.uin=0;CHECK(!a.SetSession(rejected));
    rejected=m;std::memset(rejected.identity,0,16);CHECK(!a.SetSession(rejected));
    rejected=m;rejected.key[0]^=1;CHECK(!a.SetSession(rejected));
    rejected=m;rejected.identity[0]^=1;CHECK(!a.SetSession(rejected));
    rejected=m;rejected.uin++;CHECK(!a.SetSession(rejected));
    CHECK(a.SetSession(m));
    auto other=server;other.sin_port=htons(19001);
    CHECK(!a.Confirm(SOCKET(12),challenge,server,200,confirm));CHECK(!a.Confirm(SOCKET(11),challenge,other,200,confirm));
    auto bad=challenge;bad[4]^=1;CHECK(!a.Confirm(SOCKET(11),bad,server,200,confirm));
    bad=challenge;bad.back()^=1;CHECK(!a.Confirm(SOCKET(11),bad,server,200,confirm));
    CHECK(a.Confirm(SOCKET(11),challenge,server,201,confirm));CHECK(confirm[14]==3);
    sockaddr_in to{};
    CHECK(a.Poll(SOCKET(11),3100,retry,to) && retry==probe && SameAddress(to,server));
    CHECK(a.Confirm(SOCKET(11),challenge,server,3101,confirm));
    Packet ack=confirm;ack[14]=4;CHECK(Sign(ack,key));CHECK(a.Acknowledge(SOCKET(11),ack,server,3102));
    CHECK(!a.Acknowledge(SOCKET(11),ack,server,3103));
    for(ULONGLONG tick=4000;tick<100000;tick+=1000)CHECK(!a.Poll(SOCKET(11),tick,retry,to));
    CHECK(!Observe(a,SOCKET(11),native,server,6000,retry));
    CHECK(Observe(a,SOCKET(11),native,server,12102,retry));CHECK(retry!=probe);
    CHECK(!a.Confirm(SOCKET(11),challenge,server,12103,confirm));
    a.ForgetSocket(SOCKET(11));CHECK(!a.Confirm(SOCKET(11),challenge,server,12104,confirm));
    CHECK(Observe(a,SOCKET(12),native,server,12105,retry));CHECK(retry[52]==2); // inner socket epoch
    // A second peer retains its own socket/key; a global floor also makes later
    // bounded-slot reuse safe if this same peer returns before server expiry.
    const auto second=Native(1000003,3);Packet secondProbe{};
    CHECK(Observe(a,SOCKET(13),second,server,12200,secondProbe));CHECK(Read64(secondProbe.data()+37)>Read64(retry.data()+37));
    auto secondChallenge=secondProbe;secondChallenge[14]=2;secondChallenge[45]=7;CHECK(Sign(secondChallenge,key));
    CHECK(!a.Confirm(SOCKET(12),secondChallenge,server,12201,confirm));
    CHECK(a.Confirm(SOCKET(13),secondChallenge,server,12201,confirm));
    auto next=m;next.identity[0]=8;next.key[0]=99;CHECK(a.SetSession(next));
    CHECK(!a.Confirm(SOCKET(13),secondChallenge,server,12202,confirm));
    CHECK(Observe(a,SOCKET(14),native,server,12203,probe));CHECK(Read64(probe.data()+37)==1 && Read64(probe.data()+45)==1);

    Adapter oldServer;CHECK(oldServer.SetSession(m));CHECK(Observe(oldServer,SOCKET(21),native,server,100,probe));
    CHECK(oldServer.Poll(SOCKET(21),3100,retry,to));CHECK(oldServer.Poll(SOCKET(21),6100,retry,to));
    for(ULONGLONG tick=8100;tick<100000;tick+=1000)CHECK(!oldServer.Poll(SOCKET(21),tick,retry,to));
    CHECK(!oldServer.Confirm(SOCKET(21),challenge,server,8100,confirm));
    // A fresh native observation may retry, but silent recv polling may not.
    CHECK(Observe(oldServer,SOCKET(21),native,server,100001,probe));

    Adapter bounded;CHECK(bounded.SetSession(m));
    for(unsigned i=0;i<PeerLimit;++i) CHECK(Observe(bounded,SOCKET(30+i),Native(2000000+i,uint16_t(10+i)),server,100,probe));
    CHECK(Observe(bounded,SOCKET(99),Native(3000000,30),server,101,probe));CHECK(Read64(probe.data()+37)>PeerLimit);
    CHECK(Observe(bounded,SOCKET(99),Native(3000000,30),server,16001,probe));
    QqtUDPRecovery::Adapter seedGuard;
    CHECK(!seedGuard.SeedRecoveryCounters(1,1));CHECK(seedGuard.SetSession(m));
    CHECK(!seedGuard.SeedRecoveryCounters(0,0));CHECK(!seedGuard.SeedRecoveryCounters(UINT64_MAX,1));
    CHECK(!seedGuard.SeedRecoveryCounters(1,UINT64_MAX));CHECK(seedGuard.SeedRecoveryCounters(5,5));
    CHECK(!seedGuard.SeedRecoveryCounters(6,6));
    std::puts("PASS: shared Go vector, pair/socket/listener/key isolation, MAC rejection, lost ACK retry, deadline, idle silence, session/handle invalidation, fixed eight-peer bound");
    return 0;
}

static int ActualSockets() {
    auto serverAddress=Address(),mode0Address=Address(),mode1Address=Address();
    const auto server=Socket(serverAddress),mode0=Socket(mode0Address),mode1=Socket(mode1Address);
    CHECK(server!=INVALID_SOCKET && mode0!=INVALID_SOCKET && mode1!=INVALID_SOCKET);
    Adapter a;const auto material=Material();const auto key=Key(material);CHECK(a.SetSession(material));
    const auto native=Native();Packet probe{},incoming{},confirm{};
    CHECK(Observe(a,mode0,native,serverAddress,100,probe));
    CHECK(::sendto(mode0,reinterpret_cast<const char*>(probe.data()),Size,0,reinterpret_cast<const sockaddr*>(&serverAddress),sizeof(serverAddress))==int(Size));
    CHECK(::sendto(mode0,reinterpret_cast<const char*>(native.data()),int(native.size()),0,reinterpret_cast<const sockaddr*>(&serverAddress),sizeof(serverAddress))==int(native.size()));
    char bytes[256]{};sockaddr_in from{};int n=sizeof(from);
    CHECK(::recvfrom(server,bytes,sizeof(bytes),0,reinterpret_cast<sockaddr*>(&from),&n)==int(Size));
    CHECK(SameAddress(from,mode0Address) && !std::memcmp(bytes,probe.data(),Size));
    CHECK(::recvfrom(server,bytes,sizeof(bytes),0,nullptr,nullptr)==int(native.size()));CHECK(!std::memcmp(bytes,native.data(),native.size()));
    auto challenge=probe;challenge[14]=2;challenge[45]=42;CHECK(Sign(challenge,key));
    CHECK(::sendto(server,reinterpret_cast<const char*>(challenge.data()),Size,0,reinterpret_cast<const sockaddr*>(&mode0Address),sizeof(mode0Address))==int(Size));
    n=sizeof(from);CHECK(::recvfrom(mode0,bytes,sizeof(bytes),0,reinterpret_cast<sockaddr*>(&from),&n)==int(Size));
    std::memcpy(incoming.data(),bytes,Size);CHECK(!a.Confirm(mode1,incoming,from,200,confirm));CHECK(a.Confirm(mode0,incoming,from,200,confirm));
    CHECK(::sendto(mode0,reinterpret_cast<const char*>(confirm.data()),Size,0,reinterpret_cast<const sockaddr*>(&serverAddress),sizeof(serverAddress))==int(Size));
    n=sizeof(from);CHECK(::recvfrom(server,bytes,sizeof(bytes),0,reinterpret_cast<sockaddr*>(&from),&n)==int(Size));
    CHECK(SameAddress(from,mode0Address) && !std::memcmp(bytes,confirm.data(),Size));
    auto ack=confirm;ack[14]=4;CHECK(Sign(ack,key));
    CHECK(::sendto(server,reinterpret_cast<const char*>(ack.data()),Size,0,reinterpret_cast<const sockaddr*>(&mode0Address),sizeof(mode0Address))==int(Size));
    n=sizeof(from);CHECK(::recvfrom(mode0,bytes,sizeof(bytes),0,reinterpret_cast<sockaddr*>(&from),&n)==int(Size));
    std::memcpy(incoming.data(),bytes,Size);CHECK(a.Acknowledge(mode0,incoming,from,201));
    sockaddr_in to{};CHECK(!a.Poll(mode0,5000,probe,to));CHECK(!a.Poll(mode1,5000,probe,to));
    CHECK(::recvfrom(mode1,bytes,sizeof(bytes),0,nullptr,nullptr)==SOCKET_ERROR && WSAGetLastError()==WSAETIMEDOUT);
    ::closesocket(mode0);::closesocket(mode1);::closesocket(server);
    std::puts("PASS: real Windows UDP sockets, unchanged native Type3, exact mode0 four-way return path, zero gameplay-socket control traffic; no game modules or hooks executed");return 0;
}

static uint64_t Counter(const Packet& p,size_t offset) {
    uint64_t value=0;for(size_t i=0;i<8;++i)value=(value<<8)|p[offset+i];return value;
}
static int FullRoomChurnTrace() {
    Adapter adapter;const auto material=Material();const auto key=Key(material);CHECK(adapter.SetSession(material));
    auto server=Address();server.sin_port=htons(19000);const auto native=Native();Packet probe{},reply{};
    const auto complete=[&](SOCKET socket,ULONGLONG now,const Packet& pending) {
        Packet challenge=pending;challenge[14]=2;challenge[45]=42;
        if(!Sign(challenge,key)||!adapter.Confirm(socket,challenge,server,now,reply))return false;
        reply[14]=4;return Sign(reply,key)&&adapter.Acknowledge(socket,reply,server,now+1);
    };
    for(unsigned i=0;i<32;++i){const ULONGLONG now=100+10000*i;CHECK(Observe(adapter,SOCKET(11),native,server,now,probe));CHECK(complete(SOCKET(11),now+1,probe));}
    adapter.ForgetSocket(SOCKET(11));
    CHECK(Observe(adapter,SOCKET(12),native,server,320100,probe));CHECK(Counter(probe,37)==33 && Counter(probe,45)==2);
    const Packet before=probe;CHECK(complete(SOCKET(12),320101,before));
    CHECK(adapter.SetSession(material)); // Idempotent handoff must preserve the login high-water marks.
    std::printf("QRV_CHURN index=0 hex=%s\n",Hex(before).c_str());
    // Fill every slot before the native game replaces its room-peer set.
    for(unsigned i=0;i<7;++i)CHECK(Observe(adapter,SOCKET(20+i),Native(2000000+i,uint16_t(10+i)),server,320110+i,probe));
    CHECK(Observe(adapter,SOCKET(40),Native(3000000,30),server,320120,probe));
    CHECK(Observe(adapter,SOCKET(13),native,server,320121,probe));
    std::printf("QRV_CHURN index=1 hex=%s\n",Hex(probe).c_str());
    CHECK(Counter(probe,37)>Counter(before,37) && Counter(probe,45)>Counter(before,45));
    CHECK(complete(SOCKET(13),320122,probe));
    std::puts("PASS: full eight-slot churn and return to the same peer preserve counter and socket-epoch high-water marks");return 0;
}

static int VerifyGoVectors() {
    const auto key=Key(Material());
    for(unsigned expectedKind=1;expectedKind<=4;++expectedKind) {
        unsigned kind=0;char encoded[187]{};
        CHECK(std::scanf("%u %186s",&kind,encoded)==2 && kind==expectedKind && std::strlen(encoded)==186);
        Packet input{};
        for(size_t i=0;i<input.size();++i) {unsigned byte=0;CHECK(std::sscanf(encoded+2*i,"%2x",&byte)==1);input[i]=static_cast<unsigned char>(byte);}
        Packet signedAgain=input;CHECK(input[14]==kind && Sign(signedAgain,key) && signedAgain==input);
    }
    std::puts("PASS: Windows CNG independently authenticated all four actual Go-produced 93-byte QRV1 vectors");return 0;
}
int main(int argc,char** argv) {
    if(argc==2 && !std::strcmp(argv[1],"--churn-only"))return FullRoomChurnTrace();
    WSADATA wsa{};CHECK(WSAStartup(MAKEWORD(2,2),&wsa)==0);CHECK(Boundaries()==0);CHECK(FullRoomChurnTrace()==0);CHECK(ActualSockets()==0);
    if(argc==2 && !std::strcmp(argv[1],"--go-vectors-stdin"))CHECK(VerifyGoVectors()==0);
    WSACleanup();return 0;
}
