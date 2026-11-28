// Own-process WS2_32/WSOCK32 loopback only. No hook installation, game DLL,
// native stage/provider setup, game objects, samples or protected receive chain.
#include "hooks.h"
#include <algorithm>
#include <array>
#include <cstdio>
#include <cstdlib>
#include <stdexcept>
#include <string>

using QqtUDPRecovery::Hooks;
namespace O = QqtSocketObservation;
static unsigned passed=0,failed=0;
static void Require(bool ok,const char* text) { if(!ok) throw std::runtime_error(text); }
static void Check(bool ok,const char* text) {
    std::printf("%s %s\n",ok?"PASS":"BUSINESS_FAIL",text);
    if(ok)++passed;else ++failed;
}
static O::Snapshot Facts() {
    O::Snapshot result{};
    auto* observer=O::Active();
    Require(observer&&observer->core.Snapshot(result,GetTickCount64()),"fixture snapshot available");
    return result;
}
static const O::SocketFacts& Row(const O::Snapshot& facts,SOCKET socket) {
    for(const auto& row:facts.sockets)if(row.generation&&row.socket==static_cast<uint64_t>(socket))return row;
    throw std::runtime_error("fixture socket facts missing");
}
static sockaddr_in Bind(SOCKET socket) {
    sockaddr_in result{};result.sin_family=AF_INET;result.sin_addr.s_addr=htonl(INADDR_LOOPBACK);
    Require(::bind(socket,reinterpret_cast<sockaddr*>(&result),sizeof(result))==0,"fixture bind");
    int size=sizeof(result);
    Require(::getsockname(socket,reinterpret_cast<sockaddr*>(&result),&size)==0,"fixture bound metadata");
    return result;
}
struct Udp {
    SOCKET sender=INVALID_SOCKET,receiver=INVALID_SOCKET;
    sockaddr_in source{},destination{};
    explicit Udp(bool connected) {
        sender=::socket(AF_INET,SOCK_DGRAM,IPPROTO_UDP);
        receiver=::socket(AF_INET,SOCK_DGRAM,IPPROTO_UDP);
        Require(sender!=INVALID_SOCKET&&receiver!=INVALID_SOCKET,"fixture UDP sockets");
        source=Bind(sender);destination=Bind(receiver);
        if(connected)Require(::connect(receiver,reinterpret_cast<sockaddr*>(&source),sizeof(source))==0,"fixture UDP connect");
        u_long nonblocking=1;
        Require(::ioctlsocket(receiver,FIONBIO,&nonblocking)==0,"fixture nonblocking");
    }
    ~Udp(){if(receiver!=INVALID_SOCKET)Hooks::Close(receiver);if(sender!=INVALID_SOCKET)::closesocket(sender);}
    void Send(const char* data,int size) {
        Require(::sendto(sender,data,size,0,reinterpret_cast<sockaddr*>(&destination),sizeof(destination))==size,"fixture datagram send");
        fd_set ready{};FD_ZERO(&ready);FD_SET(receiver,&ready);timeval timeout{1,0};
        Require(::select(0,&ready,nullptr,nullptr,&timeout)==1,"fixture readable UDP");
    }
};
static std::array<char,24> Native() {
    std::array<char,24> result{};result[1]=24;result[13]=0;result[14]=2;
    for(size_t n=18;n<result.size();++n)result[n]=static_cast<char>(n+7);
    return result;
}
static int Receive(unsigned api,SOCKET socket,char* buffer,int size,int flags) {
    switch(api) {
        case 0:return Hooks::Receive(socket,buffer,size,flags,nullptr,nullptr);
        case 1:return Hooks::ReceiveConnected(socket,buffer,size,flags);
        case 2:return Hooks::MfcReceive(socket,buffer,size,flags,nullptr,nullptr);
        case 3:return Hooks::MfcReceiveConnected(socket,buffer,size,flags);
    }
    throw std::runtime_error("fixture API");
}
static int NativeReceive(unsigned api,SOCKET socket,char* buffer,int size,int flags) {
    const auto& legacy=QqtUDPRecovery::MfcSocketAPI::Get();
    switch(api) {
        case 0:return ::recvfrom(socket,buffer,size,flags,nullptr,nullptr);
        case 1:return ::recv(socket,buffer,size,flags);
        case 2:return legacy.receiveFrom(socket,buffer,size,flags,nullptr,nullptr);
        case 3:return legacy.receive(socket,buffer,size,flags);
    }
    throw std::runtime_error("fixture native API");
}
struct Tcp {
    SOCKET listener=INVALID_SOCKET,sender=INVALID_SOCKET,receiver=INVALID_SOCKET;
    std::array<char,64> payload{};
    Tcp() {
        listener=::socket(AF_INET,SOCK_STREAM,IPPROTO_TCP);sender=::socket(AF_INET,SOCK_STREAM,IPPROTO_TCP);
        Require(listener!=INVALID_SOCKET&&sender!=INVALID_SOCKET,"fixture TCP sockets");
        const auto address=Bind(listener);
        Require(::listen(listener,1)==0&&::connect(sender,reinterpret_cast<const sockaddr*>(&address),sizeof(address))==0,
                "fixture TCP listen/connect");
        receiver=::accept(listener,nullptr,nullptr);Require(receiver!=INVALID_SOCKET,"fixture TCP accept");
        u_long nonblocking=1;Require(::ioctlsocket(receiver,FIONBIO,&nonblocking)==0,"fixture TCP nonblocking");
        std::copy_n("QUR1",4,payload.begin());for(size_t n=4;n<payload.size();++n)payload[n]=static_cast<char>(n+5);
        Require(::send(sender,payload.data(),payload.size(),0)==static_cast<int>(payload.size()),"fixture TCP send");
        const auto deadline=GetTickCount64()+2000;
        do {
            u_long queued=0;Require(::ioctlsocket(receiver,FIONREAD,&queued)==0,"fixture TCP readiness metadata");
            if(queued==payload.size())return;
            ::Sleep(1);
        }while(GetTickCount64()<deadline);
        throw std::runtime_error("fixture TCP prefix not all queued");
    }
    ~Tcp(){if(receiver!=INVALID_SOCKET)Hooks::Close(receiver);for(auto socket:{sender,listener})if(socket!=INVALID_SOCKET)::closesocket(socket);}
};
static void TcpCases(unsigned api,bool enabled) {
    if(enabled)O::Active()->ResetScope();
    Tcp tcp;std::array<char,64> baseline{},observed{};
    WSASetLastError(19071);const int expected=NativeReceive(api,tcp.receiver,baseline.data(),8,MSG_PEEK);
    const int expectedError=WSAGetLastError();
    WSASetLastError(19071);int received=Receive(api,tcp.receiver,observed.data(),8,MSG_PEEK);
    const int observedError=WSAGetLastError();
    Check(expected==8&&received==expected&&observedError==expectedError&&baseline==observed,
          "TCP peek delegates the original API buffer and preserves native error");
    u_long queued=0;Require(::ioctlsocket(tcp.receiver,FIONREAD,&queued)==0,"fixture TCP queued");
    Check(queued==64,"TCP peek does not consume any private-prefix stream bytes");
    observed.fill(0);received=Receive(api,tcp.receiver,observed.data(),8,0);
    Check(received==8&&std::equal(tcp.payload.begin(),tcp.payload.begin()+8,observed.begin()),
          "TCP short receive leaves stream tail for caller");
    std::array<char,64> tail{};const int remaining=NativeReceive(api,tcp.receiver,tail.data(),tail.size(),0);
    Check(remaining==56&&std::equal(tcp.payload.begin()+8,tcp.payload.end(),tail.begin()),
          "remaining TCP bytes match native stream exactly");
    received=Receive(api,tcp.receiver,observed.data(),observed.size(),0);const int error=WSAGetLastError();
    Check(received==SOCKET_ERROR&&error==WSAEWOULDBLOCK,"TCP empty stream retains original nonblocking failure");
    if(enabled) {
        const auto facts=Facts();const auto& row=Row(facts,tcp.receiver);const auto& call=row.api[api];
        Check(call.entered==3&&call.succeeded==2&&call.failed==1&&row.rawSucceeded==2&&row.rawFailed==1&&
              !row.type2Returned&&!row.controlConsumed&&!row.controlSeen[0]&&
              call.completedLength==64&&call.completedFlags==0&&call.completedError==WSAEWOULDBLOCK,
              "TCP private prefix is neither a UDP control nor Type2 delivery");
        Check(row.metadata.knownMask==7&&row.metadata.socketType==SOCK_STREAM&&row.metadataAgeMs!=UINT32_MAX&&
              !facts.incomplete&&!facts.overflow,"TCP observation metadata remains complete and distinct from UDP");
    }
    Require(::shutdown(tcp.sender,SD_SEND)==0,"fixture TCP orderly shutdown");
    fd_set ready{};FD_ZERO(&ready);FD_SET(tcp.receiver,&ready);timeval timeout{1,0};
    Require(::select(0,&ready,nullptr,nullptr,&timeout)==1,"fixture TCP FIN readable");
    received=Receive(api,tcp.receiver,observed.data(),observed.size(),0);
    Check(received==0,"TCP orderly EOF remains a zero-byte API return");
    if(enabled) {
        const auto facts=Facts();const auto& row=Row(facts,tcp.receiver);
        Check(row.api[api].succeeded==3&&row.api[api].completedResult==0&&!row.type2Returned,
              "zero-byte stream success never becomes Type2 data");
    }
}
static void ReceiveCases(unsigned api,bool enabled) {
    if(enabled)O::Active()->ResetScope();
    Udp udp(api==1||api==3);
    const auto payload=Native();
    udp.Send(payload.data(),payload.size());
    std::array<char,64> data{};WSASetLastError(19001);
    int n=Receive(api,udp.receiver,data.data(),data.size(),MSG_PEEK);
    Check(n==static_cast<int>(payload.size())&&std::equal(payload.begin(),payload.end(),data.begin()),"UDP peek retains exact native datagram");
    u_long queued=0;Require(::ioctlsocket(udp.receiver,FIONREAD,&queued)==0,"fixture queued metadata");
    Check(queued==payload.size(),"peek leaves real datagram queued");
    if(enabled) {
        const auto facts=Facts();const auto& row=Row(facts,udp.receiver);const auto& call=row.api[api];
        Check(call.entered==1&&call.succeeded==1&&call.completedFlags==MSG_PEEK&&
              call.completedLength==64&&call.completedResult==24&&row.rawSucceeded==1&&!row.type2Returned,
              "peek facts pair same completed call and never claim Type2 delivery");
        Check(row.metadata.knownMask==(O::KnownLocalPort|O::KnownType|((api==1||api==3)?O::KnownPeerPort:0))&&
              row.metadata.localPort==ntohs(udp.destination.sin_port)&&row.metadata.socketType==SOCK_DGRAM&&row.metadataAgeMs!=UINT32_MAX,
              "own socket port/type metadata has known mask and sample age");
    }
    data.fill(0);n=Receive(api,udp.receiver,data.data(),data.size(),0);
    Check(n==24&&std::equal(payload.begin(),payload.end(),data.begin()),"native receive after peek remains intact");
    const int receiveError=WSAGetLastError();
    n=Receive(api,udp.receiver,data.data(),data.size(),0);const int error=WSAGetLastError();
    Check(n==SOCKET_ERROR&&error==WSAEWOULDBLOCK,"empty nonblocking socket retains original Winsock error");
    if(enabled) {
        const auto facts=Facts();const auto& row=Row(facts,udp.receiver);const auto& call=row.api[api];
        Check(call.entered==3&&call.succeeded==2&&call.failed==1&&call.completedFlags==0&&
              call.completedLength==64&&call.completedResult==SOCKET_ERROR&&call.completedError==WSAEWOULDBLOCK&&
              row.rawSucceeded==2&&row.rawFailed==1&&row.type2Returned==1&&row.rawLastError==WSAEWOULDBLOCK,
              "same-call outer/raw result facts distinguish native return and receive failure");
        Check(!facts.incomplete&&!facts.overflow&&!facts.droppedContention&&!facts.droppedFull,
              "sequential own-socket observation stays complete");
    }
    // This invalid private control follows the existing ordinary control path;
    // it is not an authenticated QUR, a native restore proof or game progress.
    udp.Send("QUR1",4);udp.Send(payload.data(),payload.size());
    data.fill(0);n=Receive(api,udp.receiver,data.data(),data.size(),0);
    Check(n==24&&std::equal(payload.begin(),payload.end(),data.begin()),"existing invalid-control consumption still returns next native datagram");
    if(enabled) {
        const auto facts=Facts();const auto& row=Row(facts,udp.receiver);
        Check(row.controlSeen[0]==1&&row.controlConsumed==1&&row.type2Returned==2&&row.rawSucceeded==4&&
              row.api[api].succeeded==3&&!row.decompressed&&!row.rejected,
              "control/raw/Type2 facts count different boundaries without changing them");
    }
    (void)receiveError;
    const SOCKET observed=udp.receiver;const uint32_t generation=enabled?Row(Facts(),observed).generation:0;
    WSASetLastError(0);
    const int closed=Hooks::Close(observed);const int closeError=WSAGetLastError();udp.receiver=INVALID_SOCKET;
    Check(closed==0&&closeError==0,"close result and error are preserved");
    if(enabled) {
        const auto facts=Facts();const auto& row=Row(facts,observed);
        Check(!row.active&&row.generation==generation&&row.type2Returned==2,"successful recorded close retires same observed generation");
    }
}
static void InvalidCase(unsigned api,bool enabled) {
    if(enabled)O::Active()->ResetScope();
    char byte{};WSASetLastError(0);
    const int result=Receive(api,INVALID_SOCKET,&byte,1,MSG_PEEK);const int error=WSAGetLastError();
    Check(result==SOCKET_ERROR&&error==WSAENOTSOCK,"invalid socket error preserved in all four API entries");
    if(enabled) {
        const auto facts=Facts();const auto& row=Row(facts,INVALID_SOCKET);const auto& call=row.api[api];
        Check(call.entered==1&&call.failed==1&&call.completedFlags==MSG_PEEK&&
              call.completedResult==SOCKET_ERROR&&call.completedError==WSAENOTSOCK&&
              row.rawFailed==1&&row.metadata.knownMask==0&&row.metadataAgeMs==UINT32_MAX,
              "failed socket metadata stays Unknown without replacing native error");
    }
}
int main(int argc,char** argv) {
    try {
        Require(argc==2,"usage: fixture.exe disabled|0|1|11|true");
        const std::string option=argv[1];
        if(option=="disabled")Require(SetEnvironmentVariableW(L"QQT_SOCKET_OBSERVE",nullptr)!=FALSE,"clear own env");
        else {
            const auto wide=std::wstring(option.begin(),option.end());
            Require(SetEnvironmentVariableW(L"QQT_SOCKET_OBSERVE",wide.c_str())!=FALSE,"set own env");
        }
        O::ConfigureFromEnvironment();const bool enabled=option=="1";
        Check((O::Active()!=nullptr)==enabled,"observer activates only for explicit exact option 1");
        qqt_snapshot_channel::Identity self{};
        Require(qqt_snapshot_channel::ProcessIdentity(GetCurrentProcess(),GetCurrentProcessId(),self),"fixture own identity");
        HANDLE map=OpenFileMappingW(FILE_MAP_READ,FALSE,qqt_snapshot_channel::ObjectNames(self).map.c_str());
        Check((map!=nullptr)==enabled,"default/off/invalid option creates no named snapshot mapping");
        if(map)CloseHandle(map);
        WSADATA startup{};Require(::WSAStartup(MAKEWORD(2,2),&startup)==0,"fixture WSA startup");
        Require(SetEnvironmentVariableW(L"QQT_RECEIVE_PREFLIGHT",L"0")!=FALSE,"own-process preflight disabled");
        Hooks::Instance().ConfigureReceivePreflightFromEnvironment();
        Require(QqtUDPRecovery::MfcSocketAPI::Get().Valid(),"system legacy Winsock exports");
        for(unsigned api=0;api<4;++api){ReceiveCases(api,enabled);InvalidCase(api,enabled);TcpCases(api,enabled);}
        for(const auto* name:{L"QQTPPP.dll",L"QQTSection.dll",L"TenQQt.dll",L"qqtfeatures.pyd"})
            Require(!GetModuleHandleW(name),"fixture must not load game modules");
        Check(true,"no game feature or protected transport module loaded");
        ::WSACleanup();
    }catch(const std::exception& error){std::fprintf(stderr,"FIXTURE_ERROR: %s\n",error.what());return 2;}
    std::printf("RESULT passed=%u failed=%u skip=0\n",passed,failed);
    return failed?1:0;
}
