// Ordinary Winsock wrapper boundaries only. No native Stage setup, DLL load,
// gameplay initializer or protected call-chain invocation.
#include "hooks.h"
#include <cassert>
#include <iostream>
#include <string>
#include <vector>

using QqtUDPRecovery::Hooks;
struct SocketPair {
    SOCKET server = INVALID_SOCKET, client = INVALID_SOCKET;
    sockaddr_in serverAddress{}, clientAddress{};
    static SOCKET Make(sockaddr_in& address) {
        address.sin_family = AF_INET; address.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
        SOCKET value = ::socket(AF_INET, SOCK_DGRAM, IPPROTO_UDP); assert(value != INVALID_SOCKET);
        assert(::bind(value, reinterpret_cast<const sockaddr*>(&address), sizeof(address)) == 0);
        int size = sizeof(address); assert(getsockname(value, reinterpret_cast<sockaddr*>(&address), &size) == 0);
        u_long nonblocking = 1; assert(ioctlsocket(value, FIONBIO, &nonblocking) == 0);
        return value;
    }
    SocketPair() { server = Make(serverAddress); client = Make(clientAddress); }
    void Send(const std::string& value) {
        assert(::sendto(server, value.data(), static_cast<int>(value.size()), 0,
                        reinterpret_cast<const sockaddr*>(&clientAddress), sizeof(clientAddress)) == static_cast<int>(value.size()));
    }
    void Ready() {
        fd_set read{}; FD_ZERO(&read); FD_SET(client,&read); timeval timeout{1,0};
        assert(::select(0,&read,nullptr,nullptr,&timeout)==1);
    }
    ~SocketPair() { assert(Hooks::Close(client)==0); assert(::closesocket(server)==0); }
};
static std::string Hex(const char* data, size_t length) {
    constexpr char digits[]="0123456789abcdef"; std::string out;
    for(size_t i=0;i<length;++i){const auto byte=static_cast<unsigned char>(data[i]);out+=digits[byte>>4];out+=digits[byte&15];}
    return out;
}
static bool Observe(const char* name, bool hook, int capacity, int flags, int fromCapacity, size_t payloadSize=25) {
    SocketPair pair; std::string payload="native-payload-0123456789";payload.resize(payloadSize,'x');
    pair.Send(payload); pair.Ready();
    char buffer[2048]; std::memset(buffer,0xcc,sizeof(buffer));
    sockaddr_in source{}; int sourceSize=fromCapacity;
    WSASetLastError(0);
    const int received=hook?Hooks::Receive(pair.client,buffer,capacity,flags,reinterpret_cast<sockaddr*>(&source),&sourceSize):
        ::recvfrom(pair.client,buffer,capacity,flags,reinterpret_cast<sockaddr*>(&source),&sourceSize);
    const int error=WSAGetLastError();
    char remaining[2048]; const int pending=::recvfrom(pair.client,remaining,sizeof(remaining),0,nullptr,nullptr);
    std::cout<<"{\"case\":\""<<name<<"\",\"hook\":"<<(hook?"true":"false")<<",\"received\":"<<received
             <<",\"error\":"<<error<<",\"buffer\":\""<<Hex(buffer,static_cast<size_t>(capacity))
             <<"\",\"source_length\":"<<sourceSize<<",\"source_matches\":"
             <<(QqtUDPRecovery::SameAddress(source,pair.serverAddress)?"true":"false")<<",\"pending_length\":"<<pending<<"}\n";
    std::cout << std::flush;
    if (fromCapacity < static_cast<int>(sizeof(sockaddr_in))) {
        for (int i=0;i<capacity;++i) if (static_cast<unsigned char>(buffer[i]) != 0xcc) return false;
        return received==SOCKET_ERROR && error==WSAEFAULT && sourceSize==fromCapacity && pending==static_cast<int>(payload.size());
    }
    if (!QqtUDPRecovery::SameAddress(source,pair.serverAddress) || sourceSize!=sizeof(sockaddr_in)) return false;
    const size_t copied=std::min(static_cast<size_t>(capacity),payload.size());
    if (std::memcmp(buffer,payload.data(),copied)!=0) return false;
    if (pending!=((flags&MSG_PEEK)?static_cast<int>(payload.size()):SOCKET_ERROR)) return false;
    return capacity<static_cast<int>(payload.size()) ? received==SOCKET_ERROR&&error==WSAEMSGSIZE : received==static_cast<int>(payload.size());
}
static void ControlsAndErrors() {
    SocketPair pair; char buffer[1024]{};
    assert(Hooks::Receive(INVALID_SOCKET,buffer,sizeof(buffer),0,nullptr,nullptr)==SOCKET_ERROR);
    assert(WSAGetLastError()==WSAENOTSOCK);
    assert(Hooks::Receive(pair.client,buffer,sizeof(buffer),0,nullptr,nullptr)==SOCKET_ERROR);
    assert(WSAGetLastError()==WSAEWOULDBLOCK);
    // One shared bounded loop across the newly recognized control families.
    for(unsigned i=0;i<9;++i)pair.Send(i%2?"QRZ1-invalid":"QRC1-invalid");
    pair.Send("native");pair.Ready();
    assert(Hooks::Receive(pair.client,buffer,sizeof(buffer),0,nullptr,nullptr)==SOCKET_ERROR);
    assert(WSAGetLastError()==WSAEWOULDBLOCK);
    const int tail=Hooks::Receive(pair.client,buffer,sizeof(buffer),0,nullptr,nullptr);
    assert(tail==6&&std::memcmp(buffer,"native",6)==0);
    // A peek at an extension never reports it as successfully delivered native
    // data, and must not spin or consume it. A normal next read drains it.
    pair.Send("QRC1-invalid");pair.Send("native");pair.Ready();
    for(unsigned i=0;i<2;++i){assert(Hooks::Receive(pair.client,buffer,sizeof(buffer),MSG_PEEK,nullptr,nullptr)==SOCKET_ERROR);assert(WSAGetLastError()==WSAEWOULDBLOCK);}
    assert(Hooks::Receive(pair.client,buffer,sizeof(buffer),0,nullptr,nullptr)==6);
    assert(std::memcmp(buffer,"native",6)==0);
    pair.Send("native");pair.Ready();
    for(unsigned i=0;i<2;++i){assert(Hooks::Receive(pair.client,buffer,sizeof(buffer),MSG_PEEK,nullptr,nullptr)==6);assert(std::memcmp(buffer,"native",6)==0);}
    assert(Hooks::Receive(pair.client,buffer,sizeof(buffer),0,nullptr,nullptr)==6);
    std::cerr<<"PASS invalid/empty socket errors, eight-control bound, raw native and control MSG_PEEK\n";
}
static bool NullSourceLength(bool hook) {
    SocketPair pair;pair.Send("native");pair.Ready();
    char buffer[32];std::memset(buffer,0xcc,sizeof(buffer));sockaddr_in source{};
    WSASetLastError(0);
    const int result=hook?Hooks::Receive(pair.client,buffer,sizeof(buffer),0,reinterpret_cast<sockaddr*>(&source),nullptr):
        ::recvfrom(pair.client,buffer,sizeof(buffer),0,reinterpret_cast<sockaddr*>(&source),nullptr);
    const int error=WSAGetLastError();char remaining[32];const int pending=::recvfrom(pair.client,remaining,sizeof(remaining),0,nullptr,nullptr);
    bool unchanged=true;for(auto byte:buffer)if(static_cast<unsigned char>(byte)!=0xcc)unchanged=false;
    std::cout<<"{\"case\":\"null_source_length\",\"hook\":"<<(hook?"true":"false")<<",\"received\":"<<result
             <<",\"error\":"<<error<<",\"buffer_unchanged\":"<<(unchanged?"true":"false")<<",\"pending_length\":"<<pending<<"}\n";
    return result==SOCKET_ERROR&&error==WSAEFAULT&&unchanged&&pending==6;
}
static void HelperDelivery() {
    // This tests delivery of already decoded bytes. It deliberately does not
    // establish a native Stage or claim a valid compressed frame entered Hook.
    std::vector<char> native(448);for(size_t i=0;i<native.size();++i)native[i]=static_cast<char>(i*31);
    sockaddr_in source{};source.sin_family=AF_INET;source.sin_addr.s_addr=htonl(INADDR_LOOPBACK);source.sin_port=htons(17432);
    for(int capacity:{0,1,8,163,447,448,449,1024}){
        char buffer[1025];std::memset(buffer,0xcc,sizeof(buffer));sockaddr_in from{};int fromLength=sizeof(from);
        WSASetLastError(0);
        const int result=Hooks::CopyReceivedDatagram(native.data(),static_cast<int>(native.size()),false,buffer,capacity,
            reinterpret_cast<const sockaddr*>(&source),sizeof(source),reinterpret_cast<sockaddr*>(&from),&fromLength);
        const int error=WSAGetLastError();
        const size_t count=std::min(native.size(),static_cast<size_t>(capacity));
        assert(std::memcmp(buffer,native.data(),count)==0);
        for(size_t i=count;i<sizeof(buffer);++i)assert(static_cast<unsigned char>(buffer[i])==0xcc);
        assert(QqtUDPRecovery::SameAddress(from,source)&&fromLength==sizeof(source));
        assert(capacity<448?(result==SOCKET_ERROR&&error==WSAEMSGSIZE):(result==448));
    }
    char buffer[512];std::memset(buffer,0xcc,sizeof(buffer));sockaddr_in from{};int shortLength=1;
    assert(Hooks::CopyReceivedDatagram(native.data(),448,false,buffer,sizeof(buffer),reinterpret_cast<const sockaddr*>(&source),sizeof(source),reinterpret_cast<sockaddr*>(&from),&shortLength)==SOCKET_ERROR);
    assert(WSAGetLastError()==WSAEFAULT&&shortLength==1);
    for(auto byte:buffer)assert(static_cast<unsigned char>(byte)==0xcc);
    assert(Hooks::CopyReceivedDatagram(native.data(),448,false,buffer,sizeof(buffer),reinterpret_cast<const sockaddr*>(&source),sizeof(source),reinterpret_cast<sockaddr*>(&from),nullptr)==SOCKET_ERROR);
    assert(WSAGetLastError()==WSAEFAULT);
    assert(Hooks::CopyReceivedDatagram(native.data(),128,true,buffer,sizeof(buffer),nullptr,0,nullptr,nullptr)==SOCKET_ERROR);
    assert(WSAGetLastError()==WSAEMSGSIZE&&std::memcmp(buffer,native.data(),128)==0);
    assert(Hooks::CopyReceivedDatagram(native.data(),0,false,buffer,0,nullptr,0,nullptr,nullptr)==0);
    std::copy(native.begin(),native.end(),buffer+1);
    assert(Hooks::CopyReceivedDatagram(buffer+1,448,false,buffer,sizeof(buffer),nullptr,0,nullptr,nullptr)==448);
    assert(std::memcmp(buffer,native.data(),448)==0);
    std::cerr<<"PASS decoded-byte helper prefix, source, guard bytes, truncation, null/short source and overlap\n";
}
int main() {
    WSADATA wsa{};assert(WSAStartup(MAKEWORD(2,2),&wsa)==0);
    bool contract=true;
    for(bool hook:{false,true}){
        contract=Observe("oversize",hook,8,0,sizeof(sockaddr_in))&&contract;
        contract=Observe("oversize_peek",hook,8,MSG_PEEK,sizeof(sockaddr_in))&&contract;
        contract=Observe("short_source",hook,64,0,1)&&contract;
        contract=Observe("short_source_peek",hook,64,MSG_PEEK,1)&&contract;
        contract=Observe("normal",hook,64,0,sizeof(sockaddr_in))&&contract;
        contract=Observe("zero_buffer",hook,0,0,sizeof(sockaddr_in))&&contract;
        contract=Observe("kernel_oversize",hook,8,0,sizeof(sockaddr_in),1400)&&contract;
        contract=Observe("kernel_oversize_peek",hook,8,MSG_PEEK,sizeof(sockaddr_in),1400)&&contract;
        contract=NullSourceLength(hook)&&contract;
    }
    ControlsAndErrors();
    HelperDelivery();
    assert(WSACleanup()==0);
    if(!contract){std::cerr<<"FAIL raw/Hook Winsock buffer/source/consumption contract differs\n";return 1;}
    std::cerr<<"PASS raw/Hook Winsock buffer/source/consumption contract\n";
}
