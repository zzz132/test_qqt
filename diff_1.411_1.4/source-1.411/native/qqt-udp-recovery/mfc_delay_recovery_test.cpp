#define QQT_UDP_RECOVERY_TEST
#include "hooks.h"
#include <cstdio>
#include <string>

#define CHECK(x) do { if (!(x)) { std::fprintf(stderr, "FAIL line %d: %s (WSA=%d)\n", __LINE__, #x, WSAGetLastError()); return 1; } } while (0)
using namespace QqtUDPRecovery;
using SendTo = int (WSAAPI *)(SOCKET, const char*, int, int, const sockaddr*, int);
using ReceiveFrom = int (WSAAPI *)(SOCKET, char*, int, int, sockaddr*, int*);
using CloseSocket = int (WSAAPI *)(SOCKET);
using Startup = int (WSAAPI *)(WORD, LPWSADATA);

static SOCKET Bound(sockaddr_in& address) {
    SOCKET s = ::socket(AF_INET, SOCK_DGRAM, IPPROTO_UDP);
    address = {}; address.sin_family = AF_INET; address.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    if (::bind(s, reinterpret_cast<sockaddr*>(&address), sizeof(address))) return INVALID_SOCKET;
    int size = sizeof(address); if (::getsockname(s, reinterpret_cast<sockaddr*>(&address), &size)) return INVALID_SOCKET;
    DWORD timeout = 1000;
    ::setsockopt(s, SOL_SOCKET, SO_RCVTIMEO, reinterpret_cast<const char*>(&timeout), sizeof(timeout));
    return s;
}
static std::array<unsigned char,24> Presence(uint32_t uin, uint16_t player) {
    std::array<unsigned char,24> p{}; Put(p.data(), p.size(), 2); Put(p.data()+7, player, 2);
    Put(p.data()+9, uin, 4); Put(p.data()+13, 1, 2); return p;
}
int wmain(int argc, wchar_t** argv) {
    CHECK(argc >= 2);
    const std::wstring directory = argv[1];
    CHECK(LoadLibraryExW((directory+L"\\vqqsdl.dll").c_str(), nullptr, LOAD_WITH_ALTERED_SEARCH_PATH));
    CHECK(LoadLibraryExW((directory+L"\\TenQQt.dll").c_str(), nullptr, LOAD_WITH_ALTERED_SEARCH_PATH));
    HMODULE mfc = LoadLibraryExW((directory+L"\\MFC42.DLL").c_str(), nullptr, LOAD_WITH_ALTERED_SEARCH_PATH);
    CHECK(mfc);
    auto base = reinterpret_cast<unsigned char*>(mfc);
    auto sendSlot = reinterpret_cast<SendTo*>(base+0xde1bc);
    auto recvSlot = reinterpret_cast<ReceiveFrom*>(base+0xde1d0);
    auto closeSlot = reinterpret_cast<CloseSocket*>(base+0xde1c0);
    WSADATA wsa{}; CHECK(::WSAStartup(MAKEWORD(2,2), &wsa)==0);
    if (argc==3 && std::wstring(argv[2])==L"install-boundaries") {
        const auto firstBase=reinterpret_cast<unsigned char*>(GetModuleHandleW(L"vqqsdl.dll"));
        const auto secondBase=reinterpret_cast<unsigned char*>(GetModuleHandleW(L"TenQQt.dll"));
        std::vector<ULONG_PTR*> slots;
        for(unsigned off:{0x8524c,0x85284,0x85250,0x8525c,0x85288,0x8526c}) slots.push_back(reinterpret_cast<ULONG_PTR*>(firstBase+off));
        for(unsigned off:{0xb5460,0xb5464,0xb5438,0xb5444,0xb5434,0xb543c}) slots.push_back(reinterpret_cast<ULONG_PTR*>(secondBase+off));
        for(unsigned off:{0xde1bc,0xde1c0,0xde1d0,0xde1d8,0xde1dc}) slots.push_back(reinterpret_cast<ULONG_PTR*>(base+off));
        std::vector<ULONG_PTR> saved; std::vector<DWORD> protections;
        for(auto cell:slots){ saved.push_back(*cell); MEMORY_BASIC_INFORMATION info{}; CHECK(VirtualQuery(cell,&info,sizeof(info)));protections.push_back(info.Protect); }
        // Unknown pre-existing third-party pointers must prevent every write.
        DWORD old=0,unused=0; CHECK(VirtualProtect(sendSlot,4,PAGE_READWRITE,&old));
        const auto preserved=*sendSlot; *sendSlot=reinterpret_cast<SendTo>(0x12345678);
        CHECK(!Hooks::TestInstallWithMfc(reinterpret_cast<HMODULE>(firstBase),reinterpret_cast<HMODULE>(secondBase),mfc));
        CHECK(*sendSlot==reinterpret_cast<SendTo>(0x12345678));
        *sendSlot=preserved; CHECK(VirtualProtect(sendSlot,4,old,&unused));
        for(size_t i=0;i<slots.size();++i) CHECK(*slots[i]==saved[i]);
        for(int fail=0;fail<17;++fail){
            CHECK(!Hooks::TestInstallWithMfc(reinterpret_cast<HMODULE>(firstBase),reinterpret_cast<HMODULE>(secondBase),mfc,fail));
            for(size_t i=0;i<slots.size();++i){MEMORY_BASIC_INFORMATION info{};CHECK(*slots[i]==saved[i]);CHECK(VirtualQuery(slots[i],&info,sizeof(info)));CHECK(info.Protect==protections[i]);}
        }
        CHECK(!PinnedBundledMfc(mfc,GetModuleHandleW(L"KERNEL32.dll")));
        std::puts("PASS real bundled MFC foreign-pointer refusal, sibling-path refusal, 17 partial-write rollbacks and page protection");
        ::WSACleanup(); return 0;
    }
    if (argc==3 && std::wstring(argv[2])==L"resolved") {
        CHECK((*sendSlot)(INVALID_SOCKET, "", 0, 0, nullptr, 0)==SOCKET_ERROR);
        char dummy{}; CHECK((*recvSlot)(INVALID_SOCKET, &dummy, 1, 0, nullptr, nullptr)==SOCKET_ERROR);
        CHECK((*closeSlot)(INVALID_SOCKET)==SOCKET_ERROR);
    }
    CHECK(Hooks::Instance().Install());
    CHECK(Hooks::Instance().Install());
    // Resolve another real MFC delay entry AFTER installation: the delay loader
    // must not replace the hooks when an unrelated entry is first invoked.
    auto startup = *reinterpret_cast<Startup*>(base+0xde1e0);
    CHECK(startup(MAKEWORD(2,2), &wsa)==0);
    QqtAdventureSecurity::SessionMaterial material{};
    material.magic=0x31415351; material.uin=12345; material.identity[0]=7; material.key[0]=9;
    CHECK(Hooks::Instance().adapter.SetSession(material));
    std::array<unsigned char,32> key{}; key[0]=9;
    sockaddr_in relay{}, original{}, migrated{};
    SOCKET server=Bound(relay), first=Bound(original), second=Bound(migrated);
    CHECK(server!=INVALID_SOCKET && first!=INVALID_SOCKET && second!=INVALID_SOCKET);
    auto presence=Presence(material.uin, 2);
    const bool type3Only=argc==3 && std::wstring(argv[2])==L"type3";
    SOCKET rendezvous=INVALID_SOCKET;
    if(type3Only){
        sockaddr_in address{}; rendezvous=Bound(address); CHECK(rendezvous!=INVALID_SOCKET);
        std::array<unsigned char,30> room{}; Put(room.data(),30,2);Put(room.data()+7,2,2);Put(room.data()+9,material.uin,4);
        Put(room.data()+13,3,2);room[17]=12;Put(room.data()+18,1,2);Put(room.data()+20,54321,4);Put(room.data()+28,19000,2);
        uint32_t sum=0;for(unsigned i=0;i<room.size();i+=2)sum+=uint32_t(room[i])|(uint32_t(room[i+1])<<8);
        sum=(sum&65535)+(sum>>16);sum=(sum&65535)+(sum>>16);Put(room.data()+15,static_cast<uint16_t>(~sum),2);
        CHECK((*sendSlot)(rendezvous,reinterpret_cast<const char*>(room.data()),30,0,reinterpret_cast<sockaddr*>(&relay),sizeof(relay))==30);
        char copy[128]{};CHECK(::recvfrom(server,copy,sizeof(copy),0,nullptr,nullptr)==30);CHECK(!std::memcmp(copy,room.data(),30));
        Put(presence.data()+13,2,2); // No Type-1 is sent: only this Type-2 selects gameplay.
    }
    Packet previousProbe{};
    for (SOCKET source : {first, second}) {
        CHECK((*sendSlot)(source, reinterpret_cast<const char*>(presence.data()), 24, 0,
            reinterpret_cast<const sockaddr*>(&relay), sizeof(relay))==24);
        char buffer[4096]{}; sockaddr_in actual{}; int size=sizeof(actual);
        int n=::recvfrom(server,buffer,sizeof(buffer),0,reinterpret_cast<sockaddr*>(&actual),&size);
        if(n!=83) { std::fprintf(stderr,"MFC sendto bypasses recovery: first relay record was %d instead of 83\n",n); return 1; }
        Packet probe{}; std::memcpy(probe.data(),buffer,83);
        CHECK(Verify(probe,key) && probe[4]==1);
        CHECK(::recvfrom(server,buffer,sizeof(buffer),0,nullptr,nullptr)==24);
        CHECK(std::memcmp(buffer,presence.data(),24)==0);
        if(source==second) CHECK(probe[34]>previousProbe[34] && probe[42]>previousProbe[42]);
        Packet challenge=probe; challenge[4]=2; challenge[35]=66; CHECK(Sign(challenge,key));
        CHECK(::sendto(server,reinterpret_cast<const char*>(challenge.data()),83,0,reinterpret_cast<sockaddr*>(&actual),size)==83);
        const char ordinary[]="ordinary-byte-exact";
        CHECK(::sendto(server,ordinary,sizeof(ordinary),0,reinterpret_cast<sockaddr*>(&actual),size)==sizeof(ordinary));
        CHECK((*recvSlot)(source,buffer,sizeof(buffer),0,nullptr,nullptr)==sizeof(ordinary));
        CHECK(std::memcmp(buffer,ordinary,sizeof(ordinary))==0);
        CHECK(::recvfrom(server,buffer,sizeof(buffer),0,nullptr,nullptr)==83);
        Packet confirm{}; std::memcpy(confirm.data(),buffer,83); CHECK(confirm[4]==3 && Verify(confirm,key));
        Packet ack=challenge; ack[4]=4; CHECK(Sign(ack,key));
        CHECK(::sendto(server,reinterpret_cast<const char*>(ack.data()),83,0,reinterpret_cast<sockaddr*>(&actual),size)==83);
        CHECK(::sendto(server,ordinary,sizeof(ordinary),0,reinterpret_cast<sockaddr*>(&actual),size)==sizeof(ordinary));
        CHECK((*recvSlot)(source,buffer,sizeof(buffer),0,nullptr,nullptr)==sizeof(ordinary));
        CHECK(std::memcmp(buffer,ordinary,sizeof(ordinary))==0);
        previousProbe=probe;
    }
    // A late original socket must still send native bytes but cannot take over
    // the newer authenticated gameplay transport or start a new control flight.
    CHECK((*sendSlot)(first,reinterpret_cast<const char*>(presence.data()),24,0,reinterpret_cast<sockaddr*>(&relay),sizeof(relay))==24);
    char buffer[4096]{}; CHECK(::recvfrom(server,buffer,sizeof(buffer),0,nullptr,nullptr)==24);
    CHECK((*closeSlot)(second)==0);
    Packet idle{}; sockaddr_in to{};
    CHECK(!Hooks::Instance().adapter.Poll(second,GetTickCount64()+4000,idle,to));
    CHECK((*closeSlot)(first)==0); CHECK(::closesocket(server)==0);
    if(rendezvous!=INVALID_SOCKET) CHECK((*closeSlot)(rendezvous)==0);
    ::WSACleanup(); ::WSACleanup();
    std::puts("PASS real MFC delay send/receive, challenge/confirm/ACK, live socket migration, old path and close; native bytes retained");
    return 0;
}
