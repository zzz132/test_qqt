// Ordinary loopback bytes only. No game, native addresses or hook installation.
#ifdef QQT_PREFLIGHT_BASELINE_INCLUDE
#include "anticheat-ab-hooks.before.h"
#else
#include "hooks.h"
#endif
#include "qqt4_crashguard_b_fixtures.h"
#include <array>
#include <functional>
#include <iostream>
#include <stdexcept>
#include <string>

using QqtUDPRecovery::Hooks;
using Bytes=std::vector<unsigned char>;
static void Check(bool okay,const char* why){if(!okay)throw std::runtime_error(why);}
static Bytes Hex(const char* value){
    std::string s(value);Bytes out;
    for(size_t i=0;i<s.size();i+=2)out.push_back(static_cast<unsigned char>(std::stoul(s.substr(i,2),nullptr,16)));
    return out;
}
struct Pair{
    SOCKET from=INVALID_SOCKET,to=INVALID_SOCKET;sockaddr_in source{},destination{};
    Pair(){
        source.sin_family=destination.sin_family=AF_INET;
        source.sin_addr.s_addr=destination.sin_addr.s_addr=htonl(INADDR_LOOPBACK);
        from=socket(AF_INET,SOCK_DGRAM,IPPROTO_UDP);to=socket(AF_INET,SOCK_DGRAM,IPPROTO_UDP);
        Check(from!=INVALID_SOCKET && to!=INVALID_SOCKET,"socket");
        Check(bind(from,reinterpret_cast<const sockaddr*>(&source),sizeof(source))==0,"bind source");
        Check(bind(to,reinterpret_cast<const sockaddr*>(&destination),sizeof(destination))==0,"bind destination");
        int size=sizeof(source);Check(getsockname(from,reinterpret_cast<sockaddr*>(&source),&size)==0,"source address");
        size=sizeof(destination);Check(getsockname(to,reinterpret_cast<sockaddr*>(&destination),&size)==0,"destination address");
        u_long nonblocking=1;Check(ioctlsocket(to,FIONBIO,&nonblocking)==0,"nonblocking");
    }
    ~Pair(){if(to!=INVALID_SOCKET)Hooks::Close(to);if(from!=INVALID_SOCKET)closesocket(from);}
    void Send(const Bytes& b){Check(sendto(from,reinterpret_cast<const char*>(b.data()),static_cast<int>(b.size()),0,reinterpret_cast<const sockaddr*>(&destination),sizeof(destination))==static_cast<int>(b.size()),"send bytes");}
    void Ready(){fd_set set{};FD_ZERO(&set);FD_SET(to,&set);timeval limit{1,0};Check(select(0,&set,nullptr,nullptr,&limit)==1,"ready");}
    Bytes Receive(int flags=0,bool connected=false){
        std::array<char,512> buffer{};
        int size=connected?Hooks::ReceiveConnected(to,buffer.data(),buffer.size(),flags):Hooks::Receive(to,buffer.data(),buffer.size(),flags,nullptr,nullptr);
        Check(size>=0,"receive ordinary bytes");return Bytes(buffer.begin(),buffer.begin()+size);
    }
};
static void Mode(const wchar_t* value){
    Check(SetEnvironmentVariableW(L"QQT_RECEIVE_PREFLIGHT",value)!=FALSE,"set local test environment");
    QqtAdventureSecurity::SessionMaterial material{};material.magic=0x31415351;material.uin=42;
    for(unsigned i=0;i<32;++i)material.key[i]=static_cast<unsigned char>(i+1);
    for(unsigned i=0;i<16;++i)material.identity[i]=static_cast<unsigned char>(i+65);
    Check(Hooks::Instance().SetSession(material),"set ordinary transport session");
}
int main(){
    WSADATA startup{};if(WSAStartup(MAKEWORD(2,2),&startup))return 2;
    const auto bad=Hex(Qqt4CrashguardBFixtures::Cases[0].hex);
    const auto good=Hex(Qqt4CrashguardBFixtures::Cases[4].hex);
    const auto ack=Hex(Qqt4CrashguardBFixtures::Cases[6].hex);
    unsigned passed=0,failed=0;
    auto run=[&](const char* name,const std::function<void()>& f){try{f();++passed;std::cout<<"PASS "<<name<<"\n";}catch(const std::exception& e){++failed;std::cout<<"FAIL "<<name<<": "<<e.what()<<"\n";}};
    run("default-keeps-preflight",[&]{Mode(nullptr);Pair p;p.Send(bad);p.Send(good);p.Ready();Check(p.Receive()==good,"default accepted rejected shape");});
    run("zero-delivers-original-shape-byte-for-byte",[&]{Mode(L"0");Pair p;p.Send(bad);p.Send(good);p.Ready();Check(p.Receive()==bad,"AB_DISABLED_FRAME_NOT_PASSED");Check(p.Receive()==good,"following legal frame changed");});
    run("one-restores-preflight",[&]{Mode(L"1");Pair p;p.Send(bad);p.Send(good);p.Ready();Check(p.Receive()==good,"reenabling failed");});
    run("unknown-values-do-not-disable",[&]{for(auto v:{L"00",L"false",L"",L"disabled"}){Mode(v);Pair p;p.Send(bad);p.Send(good);p.Ready();Check(p.Receive()==good,"unknown option disabled filtering");}});
    run("disabled-preserves-peek-and-retransmission",[&]{Mode(L"0");Pair p;p.Send(ack);p.Send(ack);p.Ready();Check(p.Receive(MSG_PEEK)==ack,"ACK peek changed");Check(p.Receive()==ack && p.Receive()==ack,"identical ACK retransmission changed");});
    run("disabled-keeps-extension-controls-private",[&]{Mode(L"0");Pair p;p.Send(Bytes{'Q','U','R','1'});p.Send(good);p.Ready();Check(p.Receive()==good,"control leaked to native receiver");});
    run("disabled-connected-udp-original-bytes",[&]{Mode(L"0");Pair p;Check(connect(p.to,reinterpret_cast<const sockaddr*>(&p.source),sizeof(p.source))==0,"connect");p.Send(bad);p.Send(good);p.Ready();Check(p.Receive(0,true)==bad && p.Receive(0,true)==good,"connected receive bypass not exact");});
    Mode(nullptr);Check(WSACleanup()==0,"cleanup");
    std::cout<<"SUMMARY passed="<<passed<<" failed="<<failed<<" skip=0\n";
    return failed?1:0;
}
