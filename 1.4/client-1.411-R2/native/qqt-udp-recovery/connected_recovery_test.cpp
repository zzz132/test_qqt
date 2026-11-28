#define QQT_UDP_RECOVERY_TEST
#include "hooks.h"
#include <cstdio>
#include <cassert>
using namespace QqtUDPRecovery;
#define CHECK(c) do { if (!(c)) { std::fprintf(stderr,"connected UDP regression line %d: %s (WSA=%d)\n",__LINE__,#c,WSAGetLastError());return 1;} } while(0)

// Only a synthetic PE import table is patched. No game image or native scene.
struct Imports {
    unsigned char* image=static_cast<unsigned char*>(VirtualAlloc(nullptr,0x4000,MEM_RESERVE|MEM_COMMIT,PAGE_READWRITE));
    ULONG_PTR* slots=reinterpret_cast<ULONG_PTR*>(image+0x2000);
    Imports() {
        assert(image);
        auto dos=reinterpret_cast<IMAGE_DOS_HEADER*>(image);dos->e_magic=IMAGE_DOS_SIGNATURE;dos->e_lfanew=0x100;
        auto nt=reinterpret_cast<IMAGE_NT_HEADERS32*>(image+0x100);nt->Signature=IMAGE_NT_SIGNATURE;
        nt->OptionalHeader.Magic=IMAGE_NT_OPTIONAL_HDR32_MAGIC;nt->OptionalHeader.SizeOfImage=0x4000;
        nt->OptionalHeader.DataDirectory[IMAGE_DIRECTORY_ENTRY_IMPORT]={0x1000,40};
        auto desc=reinterpret_cast<IMAGE_IMPORT_DESCRIPTOR*>(image+0x1000);desc->Name=0x1100;desc->OriginalFirstThunk=0x1200;desc->FirstThunk=0x2000;
        std::memcpy(image+0x1100,"WS2_32.dll",11);
        auto names=reinterpret_cast<ULONG_PTR*>(image+0x1200);
        const unsigned ordinals[]{20,17,3,18,19,16};
        for(unsigned n=0;n<6;++n)names[n]=IMAGE_ORDINAL_FLAG32|ordinals[n];
        slots[0]=reinterpret_cast<ULONG_PTR>(&::sendto);slots[1]=reinterpret_cast<ULONG_PTR>(&::recvfrom);
        slots[2]=reinterpret_cast<ULONG_PTR>(&::closesocket);slots[3]=reinterpret_cast<ULONG_PTR>(&::select);
        slots[4]=reinterpret_cast<ULONG_PTR>(&::send);slots[5]=reinterpret_cast<ULONG_PTR>(&::recv);
    }
    HMODULE Module() const{return reinterpret_cast<HMODULE>(image);}
    ~Imports(){VirtualFree(image,0,MEM_RELEASE);}
};
static sockaddr_in Address(unsigned short port=0){sockaddr_in a{};a.sin_family=AF_INET;a.sin_addr.s_addr=htonl(INADDR_LOOPBACK);a.sin_port=htons(port);return a;}
static SOCKET Socket(sockaddr_in& address,int type=SOCK_DGRAM){
    auto s=::socket(AF_INET,type,type==SOCK_DGRAM?IPPROTO_UDP:IPPROTO_TCP);
    if(s==INVALID_SOCKET)return s;
    if(::bind(s,reinterpret_cast<sockaddr*>(&address),sizeof(address))){::closesocket(s);return INVALID_SOCKET;}
    int n=sizeof(address);::getsockname(s,reinterpret_cast<sockaddr*>(&address),&n);
    DWORD timeout=1000;::setsockopt(s,SOL_SOCKET,SO_RCVTIMEO,reinterpret_cast<const char*>(&timeout),sizeof(timeout));return s;
}
static int ReadPrime(SOCKET server,const sockaddr_in& clientAddress,const std::array<unsigned char,24>& native,
                     const std::array<unsigned char,32>& key,Packet& probe){
    unsigned nativeCount=0,probeCount=0;
    // The successful native datagram and authenticated recovery control are
    // distinct frames; their relative UDP arrival order is not a contract.
    for(unsigned frame=0;frame<2;++frame){
        char bytes[2048]{};sockaddr_in from{};int fromLength=sizeof(from);
        const int length=::recvfrom(server,bytes,sizeof(bytes),0,reinterpret_cast<sockaddr*>(&from),&fromLength);
        CHECK(length>=0 && fromLength==sizeof(from) && QqtUDPRendezvous::SameAddress(from,clientAddress));
        if(length==int(native.size()) && !std::memcmp(bytes,native.data(),native.size())) ++nativeCount;
        else{
            CHECK(length==int(probe.size()) && !std::memcmp(bytes,"QUR1",4));
            std::memcpy(probe.data(),bytes,probe.size());
            CHECK(probe[4]==1 && Verify(probe,key));++probeCount;
        }
    }
    CHECK(nativeCount==1 && probeCount==1);
    fd_set pending{};FD_ZERO(&pending);FD_SET(server,&pending);timeval timeout{};
    CHECK(::select(0,&pending,nullptr,nullptr,&timeout)==0);
    return 0;
}
int main(){
    WSADATA wsa{};CHECK(WSAStartup(MAKEWORD(2,2),&wsa)==0);
    Imports a,b;
    std::array<ULONG_PTR,6> originals{};std::memcpy(originals.data(),a.slots,sizeof(originals));
    b.slots[4]=0x12345678;
    CHECK(!Hooks::TestInstall(a.Module(),b.Module()) && !std::memcmp(a.slots,originals.data(),sizeof(originals)));
    b.slots[4]=originals[4];
    for(int fail=0;fail<12;++fail){
        CHECK(!Hooks::TestInstall(a.Module(),b.Module(),fail));
        CHECK(!std::memcmp(a.slots,originals.data(),sizeof(originals)) && !std::memcmp(b.slots,originals.data(),sizeof(originals)));
    }
    CHECK(Hooks::TestInstall(a.Module(),b.Module()));
    using Send=int(WSAAPI*)(SOCKET,const char*,int,int);
    using Receive=int(WSAAPI*)(SOCKET,char*,int,int);
    const auto send=reinterpret_cast<Send>(a.slots[4]);const auto receive=reinterpret_cast<Receive>(a.slots[5]);
    QqtAdventureSecurity::SessionMaterial material{};material.magic=0x31415351;material.uin=1000001;material.identity[0]=1;
    std::array<unsigned char,32> key{};for(unsigned i=0;i<32;++i)key[i]=material.key[i]=static_cast<unsigned char>(i+1);
    CHECK(Hooks::Instance().adapter.SetSession(material));
    auto serverAddress=Address(),clientAddress=Address();const auto server=Socket(serverAddress),client=Socket(clientAddress);
    CHECK(server!=INVALID_SOCKET && client!=INVALID_SOCKET);
    CHECK(::connect(client,reinterpret_cast<const sockaddr*>(&serverAddress),sizeof(serverAddress))==0);
    std::array<unsigned char,24> presence{};presence[1]=24;presence[8]=1;Put(presence.data()+9,material.uin,4);presence[14]=1;
    CHECK(send(client,reinterpret_cast<const char*>(presence.data()),24,0)==24);
    char buffer[2048]{};
    Packet probe{};CHECK(ReadPrime(server,clientAddress,presence,key,probe)==0);
    Packet challenge=probe;challenge[4]=2;challenge[35]=42;CHECK(Sign(challenge,key));
    CHECK(::sendto(server,reinterpret_cast<const char*>(challenge.data()),83,0,reinterpret_cast<const sockaddr*>(&clientAddress),sizeof(clientAddress))==83);
    const char native[]="ordinary native UDP";
    CHECK(::sendto(server,native,sizeof(native),0,reinterpret_cast<const sockaddr*>(&clientAddress),sizeof(clientAddress))==sizeof(native));
    CHECK(receive(client,buffer,sizeof(buffer),0)==sizeof(native) && !std::memcmp(buffer,native,sizeof(native)));
    CHECK(::recvfrom(server,buffer,sizeof(buffer),0,nullptr,nullptr)==83);
    Packet confirm{};std::memcpy(confirm.data(),buffer,83);CHECK(confirm[4]==3 && Verify(confirm,key));
    Packet ack=confirm;ack[4]=4;CHECK(Sign(ack,key));
    CHECK(::sendto(server,reinterpret_cast<const char*>(ack.data()),83,0,reinterpret_cast<const sockaddr*>(&clientAddress),sizeof(clientAddress))==83);
    u_long nonblocking=1;CHECK(ioctlsocket(client,FIONBIO,&nonblocking)==0);
    CHECK(receive(client,buffer,sizeof(buffer),0)==SOCKET_ERROR && WSAGetLastError()==WSAEWOULDBLOCK);
    auto gameplay=presence;gameplay[14]=2;
    CHECK(send(client,reinterpret_cast<const char*>(gameplay.data()),24,0)==24);
    CHECK(::recvfrom(server,buffer,sizeof(buffer),0,nullptr,nullptr)==24 && !std::memcmp(buffer,gameplay.data(),24));
    // A new connected gameplay socket uses a different real ephemeral port.
    // Reauthenticate before its unchanged Type-2; do not reset native payloads.
    auto migratedAddress=Address();const auto migrated=Socket(migratedAddress);
    CHECK(migrated!=INVALID_SOCKET && migratedAddress.sin_port!=clientAddress.sin_port);
    CHECK(::connect(migrated,reinterpret_cast<const sockaddr*>(&serverAddress),sizeof(serverAddress))==0);
    CHECK(send(migrated,reinterpret_cast<const char*>(gameplay.data()),24,0)==24);
    Packet migratedProbe{};CHECK(ReadPrime(server,migratedAddress,gameplay,key,migratedProbe)==0);
    CHECK(migratedProbe[34]==2 && migratedProbe[42]==2);
    Packet migratedChallenge=migratedProbe;migratedChallenge[4]=2;migratedChallenge[35]=43;CHECK(Sign(migratedChallenge,key));
    CHECK(::sendto(server,reinterpret_cast<const char*>(migratedChallenge.data()),83,0,reinterpret_cast<const sockaddr*>(&migratedAddress),sizeof(migratedAddress))==83);
    CHECK(::sendto(server,native,sizeof(native),0,reinterpret_cast<const sockaddr*>(&migratedAddress),sizeof(migratedAddress))==sizeof(native));
    CHECK(receive(migrated,buffer,sizeof(buffer),0)==sizeof(native) && !std::memcmp(buffer,native,sizeof(native)));
    CHECK(::recvfrom(server,buffer,sizeof(buffer),0,nullptr,nullptr)==83);
    Packet migratedAck{};std::memcpy(migratedAck.data(),buffer,83);migratedAck[4]=4;CHECK(Sign(migratedAck,key));
    CHECK(::sendto(server,reinterpret_cast<const char*>(migratedAck.data()),83,0,reinterpret_cast<const sockaddr*>(&migratedAddress),sizeof(migratedAddress))==83);
    CHECK(ioctlsocket(migrated,FIONBIO,&nonblocking)==0);
    CHECK(receive(migrated,buffer,sizeof(buffer),0)==SOCKET_ERROR && WSAGetLastError()==WSAEWOULDBLOCK);
    Hooks::Close(migrated);
    // Same native socket APIs on TCP must preserve arbitrary bytes, including control-looking text.
    auto listenAddress=Address();const auto listener=Socket(listenAddress,SOCK_STREAM);CHECK(listener!=INVALID_SOCKET && ::listen(listener,1)==0);
    auto tcpAddress=Address();const auto tcp=Socket(tcpAddress,SOCK_STREAM);CHECK(tcp!=INVALID_SOCKET);
    CHECK(::connect(tcp,reinterpret_cast<const sockaddr*>(&listenAddress),sizeof(listenAddress))==0);
    const auto accepted=::accept(listener,nullptr,nullptr);CHECK(accepted!=INVALID_SOCKET);
    CHECK(send(tcp,reinterpret_cast<const char*>(presence.data()),24,0)==24);
    CHECK(::recv(accepted,buffer,sizeof(buffer),0)==24 && !std::memcmp(buffer,presence.data(),24));
    const char tcpBytes[]="QUR1 ordinary TCP remains native";
    CHECK(::send(accepted,tcpBytes,sizeof(tcpBytes),0)==sizeof(tcpBytes));
    CHECK(receive(tcp,buffer,sizeof(buffer),0)==sizeof(tcpBytes) && !std::memcmp(buffer,tcpBytes,sizeof(tcpBytes)));
    Hooks::Close(client);::closesocket(server);Hooks::Close(tcp);::closesocket(accepted);::closesocket(listener);WSACleanup();
    std::puts("PASS: connected UDP authentication and actual source-port migration, private controls consumed, Type-2/native UDP/TCP bytes preserved");
}
