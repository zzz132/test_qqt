#define QQT_UDP_RECOVERY_TEST
#include "hooks.h"
#include <cstdio>

// Ordinary synthetic Winsock traffic only. No game image, player data, or
// protected native callback is loaded or executed by this test.
#define CHECK(c) do { if (!(c)) { std::fprintf(stderr,"QRV hooks line %d: %s WSA=%d\n",__LINE__,#c,WSAGetLastError()); return 1; } } while(0)
using QqtUDPRecovery::Hooks;
using QqtUDPRendezvous::Packet;
using QqtUDPRendezvous::Put;

static sockaddr_in Address() {
    sockaddr_in a{}; a.sin_family=AF_INET; a.sin_addr.s_addr=htonl(INADDR_LOOPBACK); return a;
}
static SOCKET Socket(sockaddr_in& a) {
    const auto s=::socket(AF_INET,SOCK_DGRAM,IPPROTO_UDP);
    if(s==INVALID_SOCKET) return s;
    if(::bind(s,reinterpret_cast<const sockaddr*>(&a),sizeof(a))) { ::closesocket(s); return INVALID_SOCKET; }
    int n=sizeof(a); ::getsockname(s,reinterpret_cast<sockaddr*>(&a),&n);
    DWORD timeout=200; ::setsockopt(s,SOL_SOCKET,SO_RCVTIMEO,reinterpret_cast<const char*>(&timeout),sizeof(timeout));
    return s;
}
static bool Ready(SOCKET s) {
    fd_set read; FD_ZERO(&read); FD_SET(s,&read); timeval timeout{};
    return ::select(0,&read,nullptr,nullptr,&timeout)>0;
}
static int Send(SOCKET s,const unsigned char* p,size_t n,const sockaddr_in& to) {
    return ::sendto(s,reinterpret_cast<const char*>(p),static_cast<int>(n),0,reinterpret_cast<const sockaddr*>(&to),sizeof(to));
}
static std::array<unsigned char,30> Native(uint32_t target,uint16_t role) {
    std::array<unsigned char,30> p{}; Put(p.data(),p.size(),2); Put(p.data()+7,1,2);
    Put(p.data()+9,1000001,4); Put(p.data()+13,3,2); p[17]=12;
    Put(p.data()+18,role,2); Put(p.data()+20,target,4); p[24]=127; p[27]=1; Put(p.data()+28,19000,2);
    uint32_t sum=0; for(size_t i=0;i<p.size();i+=2) sum+=uint32_t(p[i])|(uint32_t(p[i+1])<<8);
    sum=(sum&65535)+(sum>>16); sum=(sum&65535)+(sum>>16); Put(p.data()+15,static_cast<uint16_t>(~sum),2);
    return p;
}
static int Start(SOCKET client,SOCKET server,const sockaddr_in& serverAddress,const sockaddr_in& clientAddress,
                 uint32_t target,uint16_t role,const std::array<unsigned char,32>& key,Packet& probe,bool connected) {
    const auto native=Native(target,role);
    if(connected) {
        CHECK(::connect(client,reinterpret_cast<const sockaddr*>(&serverAddress),sizeof(serverAddress))==0);
        CHECK(Hooks::SendConnected(client,reinterpret_cast<const char*>(native.data()),native.size(),0)==int(native.size()));
    } else {
        CHECK(Hooks::Send(client,reinterpret_cast<const char*>(native.data()),native.size(),0,
            reinterpret_cast<const sockaddr*>(&serverAddress),sizeof(serverAddress))==int(native.size()));
    }
    unsigned nativeCount=0,probeCount=0;
    for(unsigned frame=0;frame<2;++frame) {
        char bytes[1024]{}; sockaddr_in from{}; int len=sizeof(from);
        const int received=::recvfrom(server,bytes,sizeof(bytes),0,reinterpret_cast<sockaddr*>(&from),&len);
        CHECK(received>=0 && len==sizeof(from) && QqtUDPRendezvous::SameAddress(from,clientAddress));
        if(received==int(native.size()) && !std::memcmp(bytes,native.data(),native.size())) ++nativeCount;
        else {
            CHECK(received==int(probe.size()) && !std::memcmp(bytes,"QRV1",4));
            std::memcpy(probe.data(),bytes,probe.size());++probeCount;
        }
    }
    CHECK(nativeCount==1 && probeCount==1);
    auto signedAgain=probe; CHECK(probe[14]==1 && QqtUDPRendezvous::Sign(signedAgain,key) && signedAgain==probe);
    CHECK(QqtUDPRendezvous::Read32(probe.data()+4)==target && ((uint16_t(probe[8])<<8)|probe[9])==role);
    CHECK(!Ready(server));
    return 0;
}
static int Complete(SOCKET client,SOCKET server,SOCKET wrongServer,const sockaddr_in& clientAddress,
                    const std::array<unsigned char,32>& key,const Packet& probe,bool connected) {
    Packet challenge=probe; challenge[14]=2; challenge[45]=42; CHECK(QqtUDPRendezvous::Sign(challenge,key));
    // Bad MAC and unrelated listener cannot elicit a confirm, but cannot hide
    // the ordinary packet that follows either.
    auto bad=challenge; bad.back()^=1; CHECK(Send(server,bad.data(),bad.size(),clientAddress)==int(bad.size()));
    CHECK(Send(wrongServer,challenge.data(),challenge.size(),clientAddress)==int(challenge.size()));
    const unsigned char ordinary[]{0x14,0x25,0x36,0x47,0x58};
    CHECK(Send(server,ordinary,sizeof(ordinary),clientAddress)==sizeof(ordinary));
    char bytes[1024]{};
    CHECK(Hooks::Receive(client,bytes,sizeof(bytes),0,nullptr,nullptr)==sizeof(ordinary));
    CHECK(!std::memcmp(bytes,ordinary,sizeof(ordinary)) && !Ready(server) && !Ready(wrongServer));
    CHECK(Send(server,challenge.data(),challenge.size(),clientAddress)==int(challenge.size()));
    CHECK(Send(server,ordinary,sizeof(ordinary),clientAddress)==sizeof(ordinary));
    const int count=connected?Hooks::ReceiveConnected(client,bytes,sizeof(bytes),0):Hooks::Receive(client,bytes,sizeof(bytes),0,nullptr,nullptr);
    CHECK(count==sizeof(ordinary) && !std::memcmp(bytes,ordinary,sizeof(ordinary)));
    CHECK(::recvfrom(server,bytes,sizeof(bytes),0,nullptr,nullptr)==int(probe.size()));
    Packet confirm{}; std::memcpy(confirm.data(),bytes,confirm.size()); auto signedAgain=confirm;
    CHECK(confirm[14]==3 && QqtUDPRendezvous::Sign(signedAgain,key) && signedAgain==confirm);
    auto expected=challenge; expected[14]=3; CHECK(QqtUDPRendezvous::Sign(expected,key)); CHECK(confirm==expected);
    auto ack=confirm; ack[14]=4; CHECK(QqtUDPRendezvous::Sign(ack,key));
    CHECK(Send(server,ack.data(),ack.size(),clientAddress)==int(ack.size()));
    CHECK(Send(server,ordinary,sizeof(ordinary),clientAddress)==sizeof(ordinary));
    CHECK(Hooks::Receive(client,bytes,sizeof(bytes),0,nullptr,nullptr)==sizeof(ordinary));
    CHECK(!std::memcmp(bytes,ordinary,sizeof(ordinary)) && !Ready(server));
    return 0;
}
int main() {
    WSADATA wsa{}; CHECK(WSAStartup(MAKEWORD(2,2),&wsa)==0);
    SetEnvironmentVariableW(L"QQT_RELAY_COMPRESSION",L"0"); SetEnvironmentVariableW(L"QQT_PEER_DIRECT_PROBE",L"0");
    QqtAdventureSecurity::SessionMaterial material{}; material.magic=0x31415351; material.uin=1000001; material.identity[0]=1;
    std::array<unsigned char,32> key{}; for(unsigned i=0;i<32;++i) key[i]=material.key[i]=static_cast<unsigned char>(i+1);
    CHECK(Hooks::Instance().SetSession(material)); CHECK(!Hooks::Instance().directProbe.Enabled());
    auto serverAddress=Address(),wrongAddress=Address(),aAddress=Address(),bAddress=Address(),legacyAddress=Address(),mode1Address=Address();
    const auto server=Socket(serverAddress),wrong=Socket(wrongAddress),a=Socket(aAddress),b=Socket(bAddress),legacy=Socket(legacyAddress),mode1=Socket(mode1Address);
    CHECK(server!=INVALID_SOCKET && wrong!=INVALID_SOCKET && a!=INVALID_SOCKET && b!=INVALID_SOCKET && legacy!=INVALID_SOCKET && mode1!=INVALID_SOCKET);
    Packet pa{},pb{},pl{};
    CHECK(Start(a,server,serverAddress,aAddress,1000002,2,key,pa,false)==0);
    CHECK(Start(b,server,serverAddress,bAddress,1000003,3,key,pb,true)==0);
    CHECK(Complete(a,server,wrong,aAddress,key,pa,false)==0);
    CHECK(Complete(b,server,wrong,bAddress,key,pb,true)==0);
    // No-response legacy relay still receives the unchanged Type3 and later
    // compact data. The new control does not gate delivery of old packets.
    CHECK(Start(legacy,server,serverAddress,legacyAddress,1000004,4,key,pl,false)==0);
    const unsigned char compact[]{0,15,0,0,0,0,0,0,1,0,15,66,65,0,20};
    CHECK(Hooks::Send(legacy,reinterpret_cast<const char*>(compact),sizeof(compact),0,
        reinterpret_cast<const sockaddr*>(&serverAddress),sizeof(serverAddress))==sizeof(compact));
    char bytes[1024]{}; CHECK(::recvfrom(server,bytes,sizeof(bytes),0,nullptr,nullptr)==sizeof(compact)); CHECK(!std::memcmp(bytes,compact,sizeof(compact)));
    CHECK(Send(server,compact,sizeof(compact),legacyAddress)==sizeof(compact));
    CHECK(Hooks::Receive(legacy,bytes,sizeof(bytes),0,nullptr,nullptr)==sizeof(compact) && !std::memcmp(bytes,compact,sizeof(compact)));
    // Existing mode1 recovery has its own namespace and starts at counter 1.
    std::array<unsigned char,24> presence{}; presence[1]=24; presence[8]=1; Put(presence.data()+9,material.uin,4); presence[14]=1;
    CHECK(Hooks::Send(mode1,reinterpret_cast<const char*>(presence.data()),presence.size(),0,
        reinterpret_cast<const sockaddr*>(&serverAddress),sizeof(serverAddress))==int(presence.size()));
    QqtUDPRecovery::Packet qp{}; unsigned nativeCount=0,probeCount=0;
    for(unsigned frame=0;frame<2;++frame) {
        sockaddr_in from{}; int len=sizeof(from);
        const int received=::recvfrom(server,bytes,sizeof(bytes),0,reinterpret_cast<sockaddr*>(&from),&len);
        CHECK(received>=0 && len==sizeof(from) && QqtUDPRendezvous::SameAddress(from,mode1Address));
        if(received==int(presence.size()) && !std::memcmp(bytes,presence.data(),presence.size())) ++nativeCount;
        else {
            CHECK(received==int(qp.size()) && !std::memcmp(bytes,"QUR1",4));
            std::memcpy(qp.data(),bytes,qp.size());++probeCount;
        }
    }
    CHECK(nativeCount==1 && probeCount==1);
    CHECK(qp[4]==1 && qp[34]==1 && QqtUDPRecovery::Verify(qp,key));
    CHECK(!Ready(server));
    auto stale=pa; stale[14]=2; stale[45]=42; CHECK(QqtUDPRendezvous::Sign(stale,key));
    CHECK(Hooks::Close(a)==0); Packet unused{};
    CHECK(!Hooks::Instance().rendezvous.Confirm(a,stale,serverAddress,GetTickCount64(),unused));
    Hooks::Close(b); Hooks::Close(legacy); Hooks::Close(mode1); ::closesocket(server); ::closesocket(wrong); WSACleanup();
    std::puts("PASS: real Winsock send/sendto/recv controls, pair/socket/listener isolation, unchanged Type3 and compact packets, no-response fallback, independent mode1 and close invalidation; no game modules loaded");
    return 0;
}
