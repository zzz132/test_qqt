// Real system Winsock TCP/UDP loopback only. No game DLL, import installation,
// native stage/provider, process memory or protected gameplay call chain.
#include "hooks.h"
#include <algorithm>
#include <array>
#include <cstdio>
#include <stdexcept>
#include <string>

using QqtUDPRecovery::Hooks;
static void Check(bool ok,const char* message) { if(!ok) throw std::runtime_error(message); }
struct SocketRuntime {
    SocketRuntime(){WSADATA w{};Check(::WSAStartup(MAKEWORD(2,2),&w)==0,"fixture WSAStartup");}
    ~SocketRuntime(){::WSACleanup();}
};
struct TcpPair {
    SOCKET listener=INVALID_SOCKET,sender=INVALID_SOCKET,receiver=INVALID_SOCKET;
    std::string payload=std::string(64,'N');
    explicit TcpPair(bool controlPrefix=false) {
        listener=::socket(AF_INET,SOCK_STREAM,IPPROTO_TCP);
        sender=::socket(AF_INET,SOCK_STREAM,IPPROTO_TCP);
        Check(listener!=INVALID_SOCKET&&sender!=INVALID_SOCKET,"fixture TCP sockets");
        sockaddr_in address{};address.sin_family=AF_INET;address.sin_addr.s_addr=htonl(INADDR_LOOPBACK);
        Check(::bind(listener,reinterpret_cast<sockaddr*>(&address),sizeof(address))==0,"fixture TCP bind");
        int size=sizeof(address);Check(::getsockname(listener,reinterpret_cast<sockaddr*>(&address),&size)==0,"fixture TCP address");
        Check(::listen(listener,1)==0,"fixture TCP listen");
        Check(::connect(sender,reinterpret_cast<sockaddr*>(&address),sizeof(address))==0,"fixture TCP connect");
        receiver=::accept(listener,nullptr,nullptr);Check(receiver!=INVALID_SOCKET,"fixture TCP accept");
        u_long value=1;Check(::ioctlsocket(receiver,FIONBIO,&value)==0,"fixture TCP nonblocking");
        for(size_t i=0;i<payload.size();++i)payload[i]=static_cast<char>('A'+i%26);
        if(controlPrefix)payload.replace(0,4,"QUR1");
        Check(::send(sender,payload.data(),static_cast<int>(payload.size()),0)==static_cast<int>(payload.size()),"fixture TCP send");
        const auto end=GetTickCount64()+1000;
        do {
            value=0;Check(::ioctlsocket(receiver,FIONREAD,&value)==0,"fixture TCP queued");
            if(value==payload.size())return;
            ::Sleep(1);
        }while(GetTickCount64()<end);
        throw std::runtime_error("fixture TCP queue incomplete");
    }
    ~TcpPair(){for(auto s:{receiver,sender,listener})if(s!=INVALID_SOCKET)::closesocket(s);}
};
enum class Source { None,Full,Short,NullLength };
struct Outcome {
    int result=0,error=0,sourceLength=0;
    u_long queued=0;
    std::array<char,128> data{};
    std::array<char,sizeof(sockaddr_storage)> source{};
    bool operator==(const Outcome& other)const{
        return result==other.result&&error==other.error&&sourceLength==other.sourceLength&&
               queued==other.queued&&data==other.data&&source==other.source;
    }
};
static Outcome Read(bool mfc,bool wrapped,int capacity,int flags,bool controlPrefix,Source sourceMode=Source::None,bool connected=false) {
    TcpPair pair(controlPrefix);Outcome out;out.data.fill(0x55);out.source.fill(0x33);
    out.sourceLength=sourceMode==Source::Short?1:sizeof(sockaddr_in);
    auto from=sourceMode==Source::None?nullptr:reinterpret_cast<sockaddr*>(out.source.data());
    int* length=sourceMode==Source::NullLength?nullptr:&out.sourceLength;
    WSASetLastError(0);
    const auto& api=QqtUDPRecovery::MfcSocketAPI::Get();
    if(connected) {
        if(wrapped) out.result=mfc?Hooks::MfcReceiveConnected(pair.receiver,out.data.data(),capacity,flags):
                                  Hooks::ReceiveConnected(pair.receiver,out.data.data(),capacity,flags);
        else out.result=mfc?api.receive(pair.receiver,out.data.data(),capacity,flags):
                            ::recv(pair.receiver,out.data.data(),capacity,flags);
    } else {
        if(wrapped)out.result=mfc?Hooks::MfcReceive(pair.receiver,out.data.data(),capacity,flags,from,length):
                                 Hooks::Receive(pair.receiver,out.data.data(),capacity,flags,from,length);
        else out.result=mfc?api.receiveFrom(pair.receiver,out.data.data(),capacity,flags,from,length):
                            ::recvfrom(pair.receiver,out.data.data(),capacity,flags,from,length);
    }
    out.error=WSAGetLastError();
    Check(::ioctlsocket(pair.receiver,FIONREAD,&out.queued)==0,"fixture TCP remaining");
    return out;
}
static void ConnectedUdp(bool mfc) {
    SOCKET sender=::socket(AF_INET,SOCK_DGRAM,IPPROTO_UDP),receiver=::socket(AF_INET,SOCK_DGRAM,IPPROTO_UDP);
    Check(sender!=INVALID_SOCKET&&receiver!=INVALID_SOCKET,"fixture UDP sockets");
    const auto bound=[](SOCKET socket){sockaddr_in a{};a.sin_family=AF_INET;a.sin_addr.s_addr=htonl(INADDR_LOOPBACK);
        Check(::bind(socket,reinterpret_cast<sockaddr*>(&a),sizeof(a))==0,"fixture UDP bind");
        int length=sizeof(a);Check(::getsockname(socket,reinterpret_cast<sockaddr*>(&a),&length)==0,"fixture UDP name");return a;};
    const auto relay=bound(sender),local=bound(receiver);
    Check(::connect(receiver,reinterpret_cast<const sockaddr*>(&relay),sizeof(relay))==0,"fixture UDP connect");
    u_long nonblocking=1;Check(::ioctlsocket(receiver,FIONBIO,&nonblocking)==0,"fixture UDP nonblocking");
    for(const auto& value:{std::string("QUR1"),std::string("native")})
        Check(::sendto(sender,value.data(),static_cast<int>(value.size()),0,reinterpret_cast<const sockaddr*>(&local),sizeof(local))==static_cast<int>(value.size()),"fixture UDP send");
    fd_set read{};FD_ZERO(&read);FD_SET(receiver,&read);timeval timeout{1,0};
    Check(::select(0,&read,nullptr,nullptr,&timeout)==1,"fixture UDP ready");
    char data[32]{};const int n=mfc?Hooks::MfcReceiveConnected(receiver,data,sizeof(data),0):Hooks::ReceiveConnected(receiver,data,sizeof(data),0);
    Check(n==6&&!std::memcmp(data,"native",6),"BUSINESS_FAIL connected UDP control consumption changed");
    Check(Hooks::MfcClose(receiver)==0&&::closesocket(sender)==0,"fixture UDP close");
}
int main(){
    try{
        SocketRuntime runtime;
        Check(SetEnvironmentVariableW(L"QQT_RECEIVE_PREFLIGHT",L"0")!=FALSE,"own-process preflight option");
        Hooks::Instance().ConfigureReceivePreflightFromEnvironment();
        Check(QqtUDPRecovery::MfcSocketAPI::Get().Valid(),"system WSOCK32 exports");
        unsigned passed=0,failed=0;
        const auto report=[&](bool ok,const char* name,bool mfc,int capacity,int flags){
            if(ok)++passed;else ++failed;
            std::printf("%s %s api=%s capacity=%d peek=%s\n",ok?"PASS":"BUSINESS_FAIL",name,mfc?"MFC-WSOCK32":"WS2_32",capacity,flags?"true":"false");};
        for(bool mfc:{false,true}){
            for(bool control:{false,true})for(int capacity:{0,8,64,128})for(int flags:{0,MSG_PEEK}){
                const auto raw=Read(mfc,false,capacity,flags,control),wrapped=Read(mfc,true,capacity,flags,control);
                const int count=std::min(capacity,64),remaining=(flags&MSG_PEEK)?64:64-count;
                Check(raw.result==count&&raw.queued==static_cast<u_long>(remaining),"fixture raw TCP contract differs");
                report(raw==wrapped,control?"tcp-private-prefix-unchanged":"tcp-buffer-and-remaining",mfc,capacity,flags);
            }
            for(auto source:{Source::Full,Source::Short,Source::NullLength})
                report(Read(mfc,false,8,0,false,source)==Read(mfc,true,8,0,false,source),"tcp-source-arguments-native",mfc,8,0);
            for(bool control:{false,true})
                report(Read(mfc,false,8,0,control,Source::None,true)==Read(mfc,true,8,0,control,Source::None,true),"connected-tcp-native",mfc,8,0);
            char byte{};const auto& api=QqtUDPRecovery::MfcSocketAPI::Get();
            WSASetLastError(0);
            const int n=mfc?api.receiveFrom(INVALID_SOCKET,&byte,1,0,nullptr,nullptr) : ::recvfrom(INVALID_SOCKET,&byte,1,0,nullptr,nullptr);
            const int error=WSAGetLastError();WSASetLastError(0);
            const int wrapped=mfc?Hooks::MfcReceive(INVALID_SOCKET,&byte,1,0,nullptr,nullptr):Hooks::Receive(INVALID_SOCKET,&byte,1,0,nullptr,nullptr);
            report(n==wrapped&&WSAGetLastError()==error&&error==WSAENOTSOCK,"invalid-socket-original-error",mfc,1,0);
            ConnectedUdp(mfc);report(true,"connected-udp-private-control-and-native",mfc,32,0);
        }
        std::printf("SUMMARY passed=%u failed=%u skip=0\n",passed,failed);
        return failed?1:0;
    }catch(const std::exception& error){std::fprintf(stderr,"FIXTURE_ERROR: %s\n",error.what());return 2;}
}
