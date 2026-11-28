// Ordinary system Winsock loopback and synthetic adapter credentials only.
// No game DLLs, native stage/provider, process memory, IAT install or Internet.
#define QQT_UDP_RECOVERY_TEST
#include "hooks.h"
#include <cstdio>
#include <functional>
#include <stdexcept>
#include <string>
#include <vector>
using QqtUDPRecovery::Hooks;
using Bytes=std::vector<unsigned char>;
static void Check(bool ok,const char* text){if(!ok)throw std::runtime_error(text);}
static unsigned epoch=0;
static void Session(const wchar_t* mode=L"1"){
    ++epoch;
    Check(SetEnvironmentVariableW(L"QQT_MFC_SEND_OBSERVE",mode)!=FALSE,"fixture MFC mode");
    Check(SetEnvironmentVariableW(L"QQT_RELAY_COMPRESSION",L"0")!=FALSE,"fixture compression disabled without native stage");
    Check(SetEnvironmentVariableW(L"QQT_PEER_DIRECT_PROBE",L"0")!=FALSE,"fixture DIRECT off");
    Hooks::Instance().TestConfigureMfcSendObservation();
    QqtAdventureSecurity::SessionMaterial m{};m.magic=0x31415351;m.uin=12345;
    m.identity[0]=static_cast<unsigned char>(epoch);m.key[0]=static_cast<unsigned char>(epoch+32);
    Check(Hooks::Instance().SetSession(m),"fixture ordinary transport session");
}
static Bytes Presence(){Bytes p(24);QqtUDPRecovery::Put(p.data(),p.size(),2);QqtUDPRecovery::Put(p.data()+7,1,2);
    QqtUDPRecovery::Put(p.data()+9,12345,4);QqtUDPRecovery::Put(p.data()+13,1,2);return p;}
static int Send(bool mfc,bool wrapped,SOCKET socket,const Bytes& data,const sockaddr_in& to){
    auto raw=mfc?QqtUDPRecovery::MfcSocketAPI::Get().sendTo:&::sendto;
    auto hook=mfc?&Hooks::MfcSend:&Hooks::Send;
    return (wrapped?hook:raw)(socket,reinterpret_cast<const char*>(data.data()),static_cast<int>(data.size()),0,
        reinterpret_cast<const sockaddr*>(&to),sizeof(to));
}
struct Pair {
    SOCKET relay=INVALID_SOCKET,client=INVALID_SOCKET;sockaddr_in relayAddress{},clientAddress{};
    static SOCKET Bound(sockaddr_in& a){a.sin_family=AF_INET;a.sin_addr.s_addr=htonl(INADDR_LOOPBACK);
        SOCKET s=::socket(AF_INET,SOCK_DGRAM,IPPROTO_UDP);Check(s!=INVALID_SOCKET,"fixture UDP socket");
        Check(::bind(s,reinterpret_cast<sockaddr*>(&a),sizeof(a))==0,"fixture UDP bind");
        int size=sizeof(a);Check(::getsockname(s,reinterpret_cast<sockaddr*>(&a),&size)==0,"fixture UDP name");
        u_long on=1;Check(::ioctlsocket(s,FIONBIO,&on)==0,"fixture nonblocking");return s;}
    Pair(){relay=Bound(relayAddress);client=Bound(clientAddress);}
    ~Pair(){if(client!=INVALID_SOCKET)Hooks::MfcClose(client);if(relay!=INVALID_SOCKET)::closesocket(relay);}
    Bytes Read(){fd_set set{};FD_ZERO(&set);FD_SET(relay,&set);timeval timeout{1,0};
        Check(::select(0,&set,nullptr,nullptr,&timeout)==1,"fixture UDP readable");
        char data[256]{};int n=::recvfrom(relay,data,sizeof(data),0,nullptr,nullptr);Check(n>=0,"fixture UDP read");return Bytes(data,data+n);}
    void Empty(){char data[256];Check(::recvfrom(relay,data,sizeof(data),0,nullptr,nullptr)==SOCKET_ERROR&&WSAGetLastError()==WSAEWOULDBLOCK,"unexpected UDP side effect");}
    void VerifyPrime(){const auto first=Read(),second=Read();const auto native=Presence();
        const auto isProbe=[](const Bytes& bytes){return bytes.size()==QqtUDPRecovery::Size&&!std::memcmp(bytes.data(),"QUR1",4);};
        // UDP authentication does not require QUR to precede the native frame.
        Check((isProbe(first)&&second==native)||(first==native&&isProbe(second)),"native UDP/probe bytes changed");Empty();}
    void Prime(bool mfc){Check(Send(mfc,true,client,Presence(),relayAddress)==24,"fixture UDP send");VerifyPrime();}
};
static bool Poll(SOCKET socket){QqtUDPRecovery::Packet probe{};sockaddr_in to{};
    return Hooks::Instance().adapter.Poll(socket,GetTickCount64()+3101,probe,to);}
struct TcpResult {Bytes bytes;bool oldUdp=false,tcp=false;int result=0,error=0;};
static TcpResult Tcp(bool mfc,bool wrapped,Pair* prior=nullptr){
    SOCKET listener=::socket(AF_INET,SOCK_STREAM,IPPROTO_TCP),sender=::socket(AF_INET,SOCK_STREAM,IPPROTO_TCP);
    Check(listener!=INVALID_SOCKET&&sender!=INVALID_SOCKET,"fixture TCP sockets");
    sockaddr_in a{};a.sin_family=AF_INET;a.sin_addr.s_addr=htonl(INADDR_LOOPBACK);
    Check(::bind(listener,reinterpret_cast<sockaddr*>(&a),sizeof(a))==0,"fixture TCP bind");
    int length=sizeof(a);Check(::getsockname(listener,reinterpret_cast<sockaddr*>(&a),&length)==0,"fixture TCP name");
    Check(::listen(listener,1)==0&&::connect(sender,reinterpret_cast<sockaddr*>(&a),sizeof(a))==0,"fixture TCP connect");
    SOCKET receiver=::accept(listener,nullptr,nullptr);Check(receiver!=INVALID_SOCKET,"fixture TCP accept");
    DWORD timeout=1000;Check(::setsockopt(receiver,SOL_SOCKET,SO_RCVTIMEO,reinterpret_cast<const char*>(&timeout),sizeof(timeout))==0,"fixture TCP timeout");
    WSASetLastError(0);TcpResult out;out.result=Send(mfc,wrapped,sender,Presence(),a);out.error=WSAGetLastError();
    if(prior){out.oldUdp=Poll(prior->client);out.tcp=Poll(sender);}
    Check(::shutdown(sender,SD_SEND)==0,"fixture TCP shutdown");
    for(;;){char b[256];int n=::recv(receiver,b,sizeof(b),0);if(!n)break;Check(n>0,"fixture TCP read");out.bytes.insert(out.bytes.end(),b,b+n);}
    Check(Hooks::MfcClose(sender)==0&&::closesocket(receiver)==0&&::closesocket(listener)==0,"fixture TCP close");
    return out;
}
int main(){
    WSADATA wsa{};Check(::WSAStartup(MAKEWORD(2,2),&wsa)==0,"WSAStartup");
    unsigned pass=0,fail=0;
    const auto run=[&](const char* name,bool mfc,const std::function<void()>& action){
        try{action();++pass;std::printf("PASS %s api=%s\n",name,mfc?"MFC":"WS2_32");}
        catch(const std::exception& e){++fail;std::printf("BUSINESS_FAIL %s api=%s: %s\n",name,mfc?"MFC":"WS2_32",e.what());}};
    for(bool mfc:{false,true}){
        run("valid-UDP-keeps-probe-and-native-bytes",mfc,[&]{Session();Pair pair;pair.Prime(mfc);Check(Poll(pair.client),"valid UDP context not selected");});
        run("closed-failed-send-cannot-retire-active-UDP",mfc,[&]{Session();Pair pair;pair.Prime(mfc);
            SOCKET closed=::socket(AF_INET,SOCK_DGRAM,IPPROTO_UDP);Check(closed!=INVALID_SOCKET&&closed!=pair.client,"fixture closed handle");
            Check(::closesocket(closed)==0,"fixture independent OS close");
            WSASetLastError(0);int expected=Send(mfc,false,closed,Presence(),pair.relayAddress),error=WSAGetLastError();
            WSASetLastError(0);int result=Send(mfc,true,closed,Presence(),pair.relayAddress),observed=WSAGetLastError();
            const bool good=Poll(pair.client),bad=Poll(closed);pair.Empty();
            std::printf("OBS closed-send result=%d expected=%d error=%d expected_error=%d active_udp_poll=%s closed_poll=%s\n",result,expected,observed,error,good?"true":"false",bad?"true":"false");
            Check(result==expected&&observed==error&&error==WSAENOTSOCK,"closed send result/error changed");
            Check(good&&!bad,"failed closed socket replaced the active UDP recovery transport");});
        run("TCP-sendto-preserves-bytes-and-active-UDP",mfc,[&]{Session();auto raw=Tcp(mfc,false);Check(raw.bytes==Presence()&&raw.result==24,"fixture raw TCP contract");
            Pair pair;pair.Prime(mfc);auto wrapped=Tcp(mfc,true,&pair);
            std::printf("OBS TCP-sendto raw_bytes=%zu wrapped_bytes=%zu active_udp_poll=%s tcp_poll=%s\n",raw.bytes.size(),wrapped.bytes.size(),wrapped.oldUdp?"true":"false",wrapped.tcp?"true":"false");
            Check(wrapped.result==raw.result&&wrapped.error==raw.error,"TCP send result/error changed");
            Check(wrapped.bytes==raw.bytes&&wrapped.oldUdp&&!wrapped.tcp,"non-UDP send injected control bytes or retired active UDP");});
        run("INVALID_SOCKET-keeps-error-and-active-UDP",mfc,[&]{Session();Pair pair;pair.Prime(mfc);
            Check(Send(mfc,true,INVALID_SOCKET,Presence(),pair.relayAddress)==SOCKET_ERROR&&WSAGetLastError()==WSAENOTSOCK,"INVALID_SOCKET error changed");
            Check(Poll(pair.client),"INVALID_SOCKET displaced UDP");pair.Empty();});
        run("connected-UDP-keeps-existing-observation",mfc,[&]{Session();Pair pair;
            Check(::connect(pair.client,reinterpret_cast<const sockaddr*>(&pair.relayAddress),sizeof(pair.relayAddress))==0,"fixture UDP connect");
            auto data=Presence();int n=mfc?Hooks::MfcSendConnected(pair.client,reinterpret_cast<const char*>(data.data()),24,0):Hooks::SendConnected(pair.client,reinterpret_cast<const char*>(data.data()),24,0);
            Check(n==24,"connected UDP result");pair.VerifyPrime();Check(Poll(pair.client),"connected UDP context not selected");});
    }
    run("C-MFC-bypass-remains-native",true,[&]{Session(L"0");Pair pair;
        Check(Send(true,false,pair.client,Presence(),pair.relayAddress)==24,"fixture raw prime send");Check(pair.Read()==Presence(),"fixture raw UDP data");
        auto value=Tcp(true,true);Check(value.result==24&&value.bytes==Presence(),"C TCP bypass changed");});
    Check(::WSACleanup()==0,"WSACleanup");
    std::printf("SUMMARY passed=%u failed=%u skip=0\n",pass,fail);return fail?1:0;
}
