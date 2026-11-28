// Standalone ordinary UDP companion for the Go server acceptance fixture.
// Never loads a game, protected hooks, production configuration or accounts.
#include "relay_compression.h"
#include <deque>
#include <iostream>
#include <string>
using namespace QqtRelayCompression;

namespace {
struct Fixture {
    SOCKET socket = INVALID_SOCKET;
    bool winsock = false;
    ~Fixture() { if (socket != INVALID_SOCKET) closesocket(socket); if (winsock) WSACleanup(); }
};
Bytes Unhex(const std::string& value) {
    if (value.empty() || value.size()%2 || value.size()>2048) throw "invalid hex length";
    Bytes out;
    for (size_t at=0;at<value.size();at+=2) {
        unsigned byte=0;
        for (size_t n=0;n<2;++n) {
            const char c=value[at+n];unsigned digit=0;
            if(c>='0'&&c<='9')digit=unsigned(c-'0');
            else if(c>='a'&&c<='f')digit=unsigned(c-'a')+10;
            else if(c>='A'&&c<='F')digit=unsigned(c-'A')+10;
            else throw "invalid hex digit";
            byte=byte*16+digit;
        }
        out.push_back(static_cast<unsigned char>(byte));
    }
    return out;
}
std::string Hex(const Bytes& bytes) {
    constexpr char digits[]="0123456789abcdef";std::string out;out.reserve(bytes.size()*2);
    for(auto byte:bytes){out.push_back(digits[byte>>4]);out.push_back(digits[byte&15]);}return out;
}
sockaddr_in Address(unsigned short port) {
    sockaddr_in address{};address.sin_family=AF_INET;address.sin_port=htons(port);address.sin_addr.s_addr=htonl(INADDR_LOOPBACK);return address;
}
bool ReadLines(HANDLE input,std::string& pending,std::deque<std::string>& lines) {
    DWORD available=0;
    if(!PeekNamedPipe(input,nullptr,0,nullptr,&available,nullptr)) {
        if(GetLastError()==ERROR_BROKEN_PIPE)return false;
        throw "stdin must be an ordinary pipe";
    }
    // A bound also applies to pre-START input and to a flooding parent.
    if(available>8192||pending.size()+available>8192)throw "stdin buffer limit";
    if(available) {
        char buffer[2048];DWORD read=0;
        const DWORD requested=available<sizeof(buffer)?available:static_cast<DWORD>(sizeof(buffer));
        if(!ReadFile(input,buffer,requested,&read,nullptr))throw "stdin read failed";
        pending.append(buffer,read);
        for(size_t end;(end=pending.find('\n'))!=std::string::npos;) {
            std::string line=pending.substr(0,end);pending.erase(0,end+1);
            if(!line.empty()&&line.back()=='\r')line.pop_back();
            if(line.size()>4096||lines.size()>=16)throw "stdin line limit";
            lines.push_back(std::move(line));
        }
    }
    return true;
}
Bytes Presence(const Control& context,const sockaddr_in& local) {
    Bytes out(24);QqtUDPRecovery::Put(out.data(),out.size(),2);
    QqtUDPRecovery::Put(out.data()+3,1,4);QqtUDPRecovery::Put(out.data()+7,context.player,2);
    QqtUDPRecovery::Put(out.data()+9,context.uin,4);QqtUDPRecovery::Put(out.data()+13,1,2);out[17]=6;
    std::memcpy(out.data()+18,&local.sin_addr,4);QqtUDPRecovery::Put(out.data()+22,ntohs(local.sin_port),2);
    QqtUDPRecovery::Put(out.data()+15,QqtRelayCodec::Detail::Checksum(out),2);
    if(QqtRelayCodec::Detail::Checksum(out)!=0)throw "presence checksum failed";
    return out;
}
void Send(SOCKET socket,const sockaddr_in& target,const Bytes& bytes) {
    if(sendto(socket,reinterpret_cast<const char*>(bytes.data()),static_cast<int>(bytes.size()),0,
        reinterpret_cast<const sockaddr*>(&target),sizeof(target))!=static_cast<int>(bytes.size()))throw "UDP send failed";
}
}
int main(int argc,char** argv) {
    if(argc!=2||(std::string(argv[1])!="--peer"&&std::string(argv[1])!="--peer-loss-test")) {
        std::cerr<<"usage: relay_compression_peer_test --peer|--peer-loss-test\n";return 2;
    }
    // A lost CONFIRM leaves the real native adapter on its 10-second renewal
    // interval. Only this explicit fault-fixture mode allows two intervals.
    const uint64_t deadline=GetTickCount64()+(std::string(argv[1])=="--peer-loss-test"?25000:10000);
    Fixture fixture;Adapter adapter;Key key{};Control context;
    try {
        const HANDLE input=GetStdHandle(STD_INPUT_HANDLE);
        std::string pending;std::deque<std::string> lines;std::array<std::string,3> setup{};size_t setupCount=0;
        bool configured=false,started=false;sockaddr_in relay{},local{};
        for(;;) {
            const uint64_t now=GetTickCount64();
            if(now>=deadline){SecureZeroMemory(key.data(),key.size());std::cerr<<"peer fixture deadline\n";return 4;}
            const bool open=ReadLines(input,pending,lines);
            while(!lines.empty()) {
                std::string line=std::move(lines.front());lines.pop_front();
                if(setupCount<setup.size()) {
                    setup[setupCount++]=std::move(line);
                    if(setupCount!=setup.size())continue;
                    unsigned port=0;
                    if(setup[0].empty()||setup[0].size()>5)throw "invalid relay port";
                    for(char c:setup[0]){if(c<'0'||c>'9')throw "invalid relay port";port=port*10+unsigned(c-'0');}
                    if(!port||port>65535)throw "invalid relay port";
                    const auto controlWire=Unhex(setup[1]);auto keyWire=Unhex(setup[2]);
                    if(keyWire.size()!=key.size())throw "invalid key length";
                    std::copy(keyWire.begin(),keyWire.end(),key.begin());SecureZeroMemory(keyWire.data(),keyWire.size());
                    if(!OpenControl(controlWire.data(),controlWire.size(),key,context)||context.kind!=Hello)throw "invalid control template";
                    QqtAdventureSecurity::SessionMaterial material{};material.magic=0x31415351;material.uin=context.uin;
                    std::memcpy(material.identity,context.identity.data(),16);std::memcpy(material.key,key.data(),32);
                    const bool accepted=adapter.SetSession(material,true,now);SecureZeroMemory(&material,sizeof(material));
                    if(!accepted)throw "session rejected";
                    for(auto& field:setup){if(!field.empty())SecureZeroMemory(&field[0],field.size());field.clear();}
                    WSADATA wsa{};if(WSAStartup(MAKEWORD(2,2),&wsa))throw "Winsock init failed";fixture.winsock=true;
                    fixture.socket=::socket(AF_INET,SOCK_DGRAM,0);if(fixture.socket==INVALID_SOCKET)throw "socket failed";
                    local=Address(0);relay=Address(static_cast<unsigned short>(port));
                    if(::bind(fixture.socket,reinterpret_cast<const sockaddr*>(&local),sizeof(local)))throw "bind failed";
                    int length=sizeof(local);if(getsockname(fixture.socket,reinterpret_cast<sockaddr*>(&local),&length))throw "getsockname failed";
                    u_long nonblocking=1;if(ioctlsocket(fixture.socket,FIONBIO,&nonblocking))throw "nonblocking failed";
                    configured=true;std::cout<<"READY "<<ntohs(local.sin_port)<<std::endl;
                } else if(line=="STOP") {
                    SecureZeroMemory(key.data(),key.size());return 0;
                } else if(line=="START"&&configured&&!started) {
                    const auto presence=Presence(context,local);
                    Send(fixture.socket,relay,presence);
                    adapter.ObserveNative(fixture.socket,presence.data(),static_cast<int>(presence.size()),reinterpret_cast<const sockaddr*>(&relay),sizeof(relay),context.game);
                    started=true;
                } else throw "unknown or repeated command";
            }
            if(!open){SecureZeroMemory(key.data(),key.size());return configured?0:2;}
            if(started) {
                Actions actions;adapter.Poll(fixture.socket,now,context.game,actions);
                for(const auto& action:actions)Send(fixture.socket,action.address,action.data);
                for(unsigned batch=0;batch<32;++batch) {
                    std::array<unsigned char,1024> bytes{};sockaddr_in from{};int fromLength=sizeof(from);
                    const int length=recvfrom(fixture.socket,reinterpret_cast<char*>(bytes.data()),static_cast<int>(bytes.size()),0,reinterpret_cast<sockaddr*>(&from),&fromLength);
                    if(length==SOCKET_ERROR) {
                        const int error=WSAGetLastError();
                        if(error==WSAEWOULDBLOCK)break;
                        if(error==WSAEMSGSIZE)continue;
                        throw "UDP receive failed";
                    }
                    if(length<=0||fromLength!=sizeof(from)||!QqtUDPRecovery::SameAddress(from,relay))continue;
                    Bytes native;Actions responses;const auto result=adapter.Receive(fixture.socket,bytes.data(),static_cast<size_t>(length),from,now,context.game,native,responses);
                    for(const auto& response:responses)Send(fixture.socket,response.address,response.data);
                    if(result==ReceiveResult::Pass)native.assign(bytes.begin(),bytes.begin()+length);
                    if(result==ReceiveResult::Data||result==ReceiveResult::Pass)std::cout<<"DATA "<<length<<' '<<Hex(native)<<std::endl;
                }
            }
            Sleep(2);
        }
    } catch(const char* error) { SecureZeroMemory(key.data(),key.size());std::cerr<<"peer fixture: "<<error<<'\n';return 3; }
}
