// Self-owned ordinary Winsock only; no hook installation or protected module.
// The barriers are AFTER real native completion, not fabricated API failures.
#define QQT_UDP_RECOVERY_TEST
#define QQT_SOCKET_GENERATION_TEST
#define QQT_GENERATION_CANDIDATE
#include "hooks.h"
#include "socket_generation.h"
#include <atomic>
#include <cstdio>
#include <stdexcept>
#include <string>
#include <thread>
#include <vector>
using QqtUDPRecovery::Hooks;
using Bytes = std::vector<unsigned char>;
static unsigned passed=0, failed=0, fixtureFailed=0, notReproduced=0, epoch=0, creator=0;
static QqtAdventureSecurity::SessionMaterial material{};
static void Require(bool ok,const char* message) { if (!ok) throw std::runtime_error(message); }
static void Assert(bool ok,const std::string& message) {
    std::printf("%s %s\n",ok?"PASS":"BUSINESS_FAIL",message.c_str());
    if(ok) ++passed; else ++failed;
}
static void Session() {
    Require(SetEnvironmentVariableW(L"QQT_MFC_SEND_OBSERVE",L"1")!=FALSE,"MFC observation");
    Require(SetEnvironmentVariableW(L"QQT_PEER_DIRECT_PROBE",L"0")!=FALSE,"DIRECT off");
    Require(SetEnvironmentVariableW(L"QQT_RELAY_COMPRESSION",L"0")!=FALSE,"compression off");
    Require(SetEnvironmentVariableW(L"QQT_SOCKET_OBSERVE",L"0")!=FALSE,"optional observer off");
    Hooks::Instance().TestConfigureMfcSendObservation();
    material={}; material.magic=0x31415351; material.uin=12345;
    material.identity[0]=static_cast<unsigned char>(++epoch); material.key[0]=static_cast<unsigned char>(epoch+32);
    Require(Hooks::Instance().SetSession(material),"synthetic ordinary session");
    Require(!Hooks::Instance().directProbe.Enabled()&&!Hooks::Instance().compression.Enabled(),"disabled extensions");
}
static SOCKET Create(bool wrapped=true,int af=AF_INET) {
    switch(creator) {
    case 0: return wrapped?Hooks::Create(af,SOCK_DGRAM,IPPROTO_UDP) : ::socket(af,SOCK_DGRAM,IPPROTO_UDP);
    case 1: return wrapped?Hooks::WSACreateA(af,SOCK_DGRAM,IPPROTO_UDP,nullptr,0,WSA_FLAG_OVERLAPPED) : ::WSASocketA(af,SOCK_DGRAM,IPPROTO_UDP,nullptr,0,WSA_FLAG_OVERLAPPED);
    case 2: return wrapped?Hooks::WSACreateW(af,SOCK_DGRAM,IPPROTO_UDP,nullptr,0,WSA_FLAG_OVERLAPPED) : ::WSASocketW(af,SOCK_DGRAM,IPPROTO_UDP,nullptr,0,WSA_FLAG_OVERLAPPED);
    default: return wrapped?Hooks::MfcCreate(af,SOCK_DGRAM,IPPROTO_UDP) : QqtUDPRecovery::MfcSocketAPI::Get().create(af,SOCK_DGRAM,IPPROTO_UDP);
    }
}
static SOCKET New() { SOCKET socket=Create(); Require(socket!=INVALID_SOCKET,"real own creation"); return socket; }
static sockaddr_in Local(SOCKET socket) {
    sockaddr_in address{}; int size=sizeof(address);
    Require(::getsockname(socket,reinterpret_cast<sockaddr*>(&address),&size)==0,"own getsockname"); return address;
}
static sockaddr_in Bind(SOCKET socket,bool nonblocking=true) {
    sockaddr_in address{}; address.sin_family=AF_INET; address.sin_addr.s_addr=htonl(INADDR_LOOPBACK);
    Require(::bind(socket,reinterpret_cast<sockaddr*>(&address),sizeof(address))==0,"loopback bind");
    u_long value=nonblocking?1:0;
    Require(::ioctlsocket(socket,FIONBIO,&value)==0,"nonblocking setting"); return Local(socket);
}
static Bytes Packet(unsigned type=1,unsigned player=1,size_t size=24) {
    Bytes result(size); QqtUDPRecovery::Put(result.data(),size,2); QqtUDPRecovery::Put(result.data()+7,player,2);
    QqtUDPRecovery::Put(result.data()+9,12345,4); QqtUDPRecovery::Put(result.data()+13,type,2); result[17]=6; return result;
}
static int Send(bool legacy,bool connected,SOCKET socket,const Bytes& bytes,const sockaddr_in& to,int flags=0) {
    if(connected) return (legacy?&Hooks::MfcSendConnected:&Hooks::SendConnected)(socket,reinterpret_cast<const char*>(bytes.data()),static_cast<int>(bytes.size()),flags);
    return (legacy?&Hooks::MfcSend:&Hooks::Send)(socket,reinterpret_cast<const char*>(bytes.data()),static_cast<int>(bytes.size()),flags,reinterpret_cast<const sockaddr*>(&to),sizeof(to));
}
static uint64_t Word(const Bytes& data,unsigned offset) {
    uint64_t value=0; for(unsigned i=0;i<8;++i) value=(value<<8)|data[offset+i]; return value;
}
struct Datagram { Bytes bytes; uint16_t port; };
struct Fixture {
    SOCKET relay=INVALID_SOCKET,a=INVALID_SOCKET,b=INVALID_SOCKET,c=INVALID_SOCKET;
    sockaddr_in to{},aa{},ba{},ca{}; std::vector<SOCKET> spare;
    uint64_t tick=GetTickCount64()+3101;
    Fixture() { spare.reserve(256); relay=New(); to=Bind(relay); a=New(); aa=Bind(a); b=New(); ba=Bind(b); }
    ~Fixture() {
        for(SOCKET s:{a,b,c,relay}) if(s!=INVALID_SOCKET) Hooks::Close(s);
        for(SOCKET s:spare) Hooks::Close(s);
    }
    void Connect(SOCKET s) { Require(::connect(s,reinterpret_cast<const sockaddr*>(&to),sizeof(to))==0,"own UDP connect"); }
    std::vector<Datagram> Drain() {
        std::vector<Datagram> result;
        for(unsigned i=0;i<16;++i) {
            fd_set read; FD_ZERO(&read); FD_SET(relay,&read); timeval wait{0,20000};
            int ready=::select(0,&read,nullptr,nullptr,&wait); Require(ready>=0,"relay select"); if(!ready) return result;
            char bytes[2048]; sockaddr_in from{}; int size=sizeof(from);
            int n=::recvfrom(relay,bytes,sizeof(bytes),0,reinterpret_cast<sockaddr*>(&from),&size);
            Require(n>=0&&from.sin_addr.s_addr==htonl(INADDR_LOOPBACK),"own relay receive");
            result.push_back({Bytes(bytes,bytes+n),from.sin_port});
        }
        throw std::runtime_error("relay drain bound");
    }
    bool Poll(SOCKET socket,Bytes* copy=nullptr) {
        QqtUDPRecovery::Packet probe{}; sockaddr_in destination{};
        bool result=Hooks::Instance().adapter.Poll(socket,tick,probe,destination);
        if(copy&&result) copy->assign(probe.begin(),probe.end()); return result;
    }
    bool Reuse(SOCKET old) {
        for(unsigned attempt=1;attempt<=256;++attempt) {
            SOCKET made=New();
            std::printf("ALLOCATION creator=%u attempt=%u expected=%llu actual=%llu\n",creator,attempt,static_cast<unsigned long long>(old),static_cast<unsigned long long>(made));
            if(made==old) { c=made; ca=Bind(c); std::printf("REUSE handle=%llu port_C=%u\n",static_cast<unsigned long long>(c),ntohs(ca.sin_port)); return true; }
            spare.push_back(made);
        }
        ++notReproduced; std::printf("NOT_REPRODUCED no own numeric reuse within 256 allocations\n"); return false;
    }
};
static unsigned NativeCount(const std::vector<Datagram>& data,uint16_t port,const Bytes& bytes) {
    unsigned n=0; for(const auto& p:data) if(p.port==port&&p.bytes==bytes) ++n; return n;
}
static std::vector<Bytes> Controls(const std::vector<Datagram>& data,uint16_t port) {
    std::vector<Bytes> out; for(const auto& p:data) if(p.port==port&&p.bytes.size()==83&&!std::memcmp(p.bytes.data(),"QUR1",4)) out.push_back(p.bytes); return out;
}
static Bytes PrimeOne(Fixture& f,SOCKET socket,bool legacy=false,bool connected=false,unsigned player=1) {
    if(connected) f.Connect(socket);
    auto bytes=Packet(1,player);
    Require(Send(legacy,connected,socket,bytes,f.to)==24,"real native prime"); auto data=f.Drain();
    auto controls=Controls(data,Local(socket).sin_port);
    Require(NativeCount(data,Local(socket).sin_port,bytes)==1&&controls.size()==1,"native plus one actual QUR prime");
    // The bounded OS handle search can take > 101 ms. Anchor a retry only
    // after this actual probe, not Fixture construction before that search.
    f.tick=GetTickCount64()+3101;
    return controls[0];
}
static Bytes Prime(Fixture& f,bool legacy=false) {
    PrimeOne(f,f.a,legacy); return PrimeOne(f,f.b,legacy);
}
static void Reused(bool legacy,bool observed) {
    Session(); Fixture f; auto floor=Prime(f,legacy); SOCKET old=f.a; auto oldPort=f.aa.sin_port;
    Require((observed?Hooks::Close(f.a): ::closesocket(f.a))==0,"actual successful old close"); f.a=INVALID_SOCKET;
    if(!f.Reuse(old)) return;
    std::printf("LIFETIME creator=%u legacy=%u observed_close=%u old=%llu old_port=%u new_port=%u B=%llu\n",creator,unsigned(legacy),unsigned(observed),static_cast<unsigned long long>(old),ntohs(oldPort),ntohs(f.ca.sin_port),static_cast<unsigned long long>(f.b));
    for(unsigned type:{1u,2u}) {
        auto bytes=Packet(type); WSASetLastError(19999); int rc=Send(legacy,false,f.c,bytes,f.to); int error=WSAGetLastError();
        auto data=f.Drain(); auto controls=Controls(data,f.ca.sin_port); bool c=f.Poll(f.c),b=f.Poll(f.b); f.tick+=3101;
        std::string label="creation "+std::to_string(creator)+(observed?" observed":" raw")+" Type"+std::to_string(type);
        std::printf("OBS %s rc=%d error=%d C=%u B=%u QUR=%zu\n",label.c_str(),rc,error,unsigned(c),unsigned(b),controls.size());
        Assert(rc==24&&NativeCount(data,f.ca.sin_port,bytes)==1,label+" exact native datagram");
        Assert(c&&!b,label+" genuinely new C gets recovery ownership");
        if(type==1) {
            Assert(controls.size()==1,label+" starts one QUR");
            Assert(controls.size()==1&&Word(controls[0],27)>Word(floor,27)&&Word(controls[0],35)>Word(floor,35),label+" counter and transport high water advance without session reset");
        }
    }
}
static void OldAndFresh(bool legacy) {
    Session(); Fixture f; Prime(f,legacy);
    for(unsigned type:{1u,2u}) {
        auto bytes=Packet(type); Require(Send(legacy,false,f.a,bytes,f.to)==24,"still-live native send"); auto data=f.Drain();
        bool a=f.Poll(f.a),b=f.Poll(f.b); f.tick+=3101;
        Assert(NativeCount(data,f.aa.sin_port,bytes)==1&&Controls(data,f.aa.sin_port).empty()&&!a&&b,"still-live old A cannot retake Type"+std::to_string(type));
    }
    f.c=New(); f.ca=Bind(f.c); auto data=PrimeOne(f,f.c,legacy);
    Assert(!data.empty()&&f.Poll(f.c)&&!f.Poll(f.b),"different actual numeric handle legitimately hands off");
}
struct Barrier {
    HANDLE entered=CreateEventW(nullptr,TRUE,FALSE,nullptr),released=CreateEventW(nullptr,TRUE,FALSE,nullptr);
    std::atomic<bool> timedOut{false};
    Barrier() { Require(entered&&released,"own barrier events"); }
    ~Barrier() { CloseHandle(entered); CloseHandle(released); }
    void Pause() { SetEvent(entered); if(WaitForSingleObject(released,5000)!=WAIT_OBJECT_0) timedOut.store(true); }
    bool Entered() { return WaitForSingleObject(entered,3000)==WAIT_OBJECT_0; }
    void Release() { SetEvent(released); }
};
static thread_local Barrier* activeBarrier=nullptr;
static void Pause(SOCKET) { if(activeBarrier) activeBarrier->Pause(); }
struct Worker {
    Barrier barrier; std::thread thread;
    template<class F> explicit Worker(F body) : thread([&,body] { activeBarrier=&barrier; body(); activeBarrier=nullptr; }) {}
    ~Worker() { barrier.Release(); if(thread.joinable()) thread.join(); }
    void Finish() { barrier.Release(); thread.join(); Require(!barrier.timedOut.load(),"bounded barrier completed"); }
};
static void LateSend(bool legacy,bool connected) {
    Session(); Fixture f; Prime(f,legacy); if(connected) f.Connect(f.a);
    Bytes oldBytes=Packet(1,2); int oldResult=999,oldError=999;
    Worker work([&] {
        Hooks::afterNativeSendForTest=&Pause;
        oldResult=Send(legacy,connected,f.a,oldBytes,f.to); oldError=WSAGetLastError(); Hooks::afterNativeSendForTest=nullptr;
    });
    Require(work.barrier.Entered(),"old real native send completed before barrier");
    auto first=f.Drain(); Require(NativeCount(first,f.aa.sin_port,oldBytes)==1,"old native datagram actually arrived before close");
    SOCKET old=f.a; Require(Hooks::Close(f.a)==0,"sequential observed close after native completion"); f.a=INVALID_SOCKET;
    if(!f.Reuse(old)) { work.Finish(); return; }
    auto expected=PrimeOne(f,f.c,legacy); work.Finish(); auto late=f.Drain();
    Bytes retained; bool owns=f.Poll(f.c,&retained);
    Assert(oldResult==24&&oldError==0,"late send preserves real native success/error");
    Assert(Controls(late,f.ca.sin_port).empty(),"late old send cannot emit old-role QUR through new C");
    Assert(owns&&retained==expected,"late old send cannot mutate C role/counter/challenge flight");
}
static void LateClose(bool legacy) {
    Session(); Fixture f; PrimeOne(f,f.a,legacy); SOCKET old=f.a; int result=999,error=999;
    Worker work([&] {
        Hooks::afterNativeCloseForTest=&Pause;
        result=legacy?Hooks::MfcClose(old):Hooks::Close(old); error=WSAGetLastError(); Hooks::afterNativeCloseForTest=nullptr;
    });
    Require(work.barrier.Entered(),"old native close returned before cleanup barrier"); f.a=INVALID_SOCKET;
    if(!f.Reuse(old)) { work.Finish(); return; }
    auto expected=PrimeOne(f,f.c,legacy,false,2); work.Finish();
    Bytes retained; bool owns=f.Poll(f.c,&retained);
    Assert(result==0&&error==0,"late close preserves actual native success/error");
    Assert(owns&&retained==expected,"late old close cleanup cannot forget new C");
}
static void LateAction(bool legacy) {
    Session(); Fixture f; PrimeOne(f,f.a,legacy); SOCKET old=f.b; int result=999,error=999;
    Worker work([&] {
        Hooks::beforeControlForTest=&Pause;
        result=Send(legacy,false,old,Packet(),f.to); error=WSAGetLastError(); Hooks::beforeControlForTest=nullptr;
    });
    Require(work.barrier.Entered(),"control generated after native send but before emission");
    auto first=f.Drain(); Require(NativeCount(first,f.ba.sin_port,Packet())==1,"old B native really sent before close");
    Require(Hooks::Close(old)==0,"successful sequential close before action resumes"); f.b=INVALID_SOCKET;
    if(!f.Reuse(old)) { work.Finish(); return; }
    auto expected=PrimeOne(f,f.c,legacy); work.Finish(); auto late=f.Drain();
    Bytes retained; bool owns=f.Poll(f.c,&retained);
    Assert(result==24&&error==0,"late control leaves original send result/error");
    Assert(Controls(late,f.ca.sin_port).empty(),"old generated action retains old token and cannot emit through C");
    Assert(owns&&retained==expected,"discarding late action does not reset new C flight");
}
static void FailedCreate() {
    Session(); Fixture f; auto expected=Prime(f);
    WSASetLastError(19999); SOCKET raw=Create(false,0x7fff); int rawError=WSAGetLastError();
    Require(raw==INVALID_SOCKET&&rawError!=0,"real invalid-family creation must fail");
    WSASetLastError(19999); SOCKET actual=Create(true,0x7fff); int actualError=WSAGetLastError();
    std::printf("FAILED_CREATE creator=%u raw=%llu/%d wrapper=%llu/%d\n",creator,static_cast<unsigned long long>(raw),rawError,static_cast<unsigned long long>(actual),actualError);
    Bytes retained; bool b=f.Poll(f.b,&retained);
    Assert(actual==raw&&actualError==rawError,"failed creation preserves actual native return/error");
    Assert(b&&retained==expected,"failed creation does not clear active adapter or its counter");
}
static void FailedClose(bool legacy) {
    Session(); Fixture f; auto expected=Prime(f,legacy);
    auto native=legacy?QqtUDPRecovery::MfcSocketAPI::Get().close:&::closesocket;
    WSASetLastError(19999); int raw=native(INVALID_SOCKET); int rawError=WSAGetLastError();
    Require(raw==SOCKET_ERROR&&rawError==WSAENOTSOCK,"raw close really fails for INVALID_SOCKET");
    WSASetLastError(19999); int actual=legacy?Hooks::MfcClose(INVALID_SOCKET):Hooks::Close(INVALID_SOCKET); int actualError=WSAGetLastError();
    Bytes retained; bool b=f.Poll(f.b,&retained);
    Assert(raw==actual&&rawError==actualError,"failed close preserves actual native return/error");
    Assert(b&&retained==expected,"failed close does not clear active B or counters");
}
static void Type3Bootstrap(bool legacy) {
    Session(); Fixture f; auto room=Packet(3,1,30); room[17]=12;
    QqtUDPRecovery::Put(room.data()+18,2,2); QqtUDPRecovery::Put(room.data()+20,54321,4);
    QqtUDPRecovery::Put(room.data()+24,0x7f000001,4); QqtUDPRecovery::Put(room.data()+28,19000,2);
    uint32_t sum=0; for(size_t n=0;n<room.size();n+=2) sum+=uint32_t(room[n])|(uint32_t(room[n+1])<<8);
    sum=(sum&65535)+(sum>>16); sum=(sum&65535)+(sum>>16);
    QqtUDPRecovery::Put(room.data()+15,static_cast<uint16_t>(~sum),2);
    Require(Send(legacy,false,f.a,room,f.to)==30,"real Type3 datagram"); auto first=f.Drain();
    Assert(NativeCount(first,f.aa.sin_port,room)==1&&Controls(first,f.aa.sin_port).empty()&&!f.Poll(f.a),"Type3 learns relay without acquiring gameplay recovery ownership");
    auto bytes=Packet(2); Require(Send(legacy,false,f.b,bytes,f.to)==24,"real Type2 after Type3"); auto second=f.Drain();
    Assert(NativeCount(second,f.ba.sin_port,bytes)==1&&Controls(second,f.ba.sin_port).size()==1&&f.Poll(f.b)&&!f.Poll(f.a),"successful Type2 after Type3 legitimately selects fresh B");
    f.tick+=3101; Require(Send(legacy,false,f.a,Packet(),f.to)==24,"old Type3 handle still sends original Type1");
    auto old=f.Drain(); Assert(Controls(old,f.aa.sin_port).empty()&&!f.Poll(f.a)&&f.Poll(f.b),"live bootstrap handle remains retired without new creation event");
}
static void ReceiveHandshake(bool legacy) {
    Session(); Fixture f; auto initial=PrimeOne(f,f.a,legacy); QqtUDPRecovery::Packet challenge{};
    std::memcpy(challenge.data(),initial.data(),challenge.size()); challenge[4]=2;
    for(unsigned n=35;n<51;++n) challenge[n]=static_cast<unsigned char>(n+19);
    std::array<unsigned char,32> key{}; std::memcpy(key.data(),material.key,key.size());
    Require(QqtUDPRecovery::Sign(challenge,key),"synthetic own challenge HMAC");
    Require(::sendto(f.relay,reinterpret_cast<const char*>(challenge.data()),83,0,reinterpret_cast<const sockaddr*>(&f.aa),sizeof(f.aa))==83,"real own challenge sent");
    char received[128]{}; sockaddr_in from{}; int fromSize=sizeof(from);
    auto receive=legacy?&Hooks::MfcReceive:&Hooks::Receive;
    int control=receive(f.a,received,sizeof(received),0,reinterpret_cast<sockaddr*>(&from),&fromSize); int controlError=WSAGetLastError();
    auto replies=Controls(f.Drain(),f.aa.sin_port);
    Assert(control==SOCKET_ERROR&&controlError==WSAEWOULDBLOCK&&replies.size()==1&&replies[0][4]==3,"same-generation receive consumes challenge and sends real QUR confirmation");
    Require(replies.size()==1,"confirmation required for ACK control");
    QqtUDPRecovery::Packet ack{}; std::memcpy(ack.data(),replies[0].data(),ack.size()); ack[4]=4;
    Require(QqtUDPRecovery::Sign(ack,key),"synthetic own ACK HMAC");
    Require(::sendto(f.relay,reinterpret_cast<const char*>(ack.data()),83,0,reinterpret_cast<const sockaddr*>(&f.aa),sizeof(f.aa))==83,"real own ACK sent");
    int acknowledged=receive(f.a,received,sizeof(received),0,nullptr,nullptr); int ackError=WSAGetLastError();
    Assert(acknowledged==SOCKET_ERROR&&ackError==WSAEWOULDBLOCK&&f.Drain().empty(),"same-generation ACK consumed without duplicate confirmation");
    auto bytes=Packet(); Require(::sendto(f.relay,reinterpret_cast<const char*>(bytes.data()),24,0,reinterpret_cast<const sockaddr*>(&f.aa),sizeof(f.aa))==24,"native queued after handshake");
    fromSize=sizeof(from); int ordinary=receive(f.a,received,sizeof(received),0,reinterpret_cast<sockaddr*>(&from),&fromSize);
    Bytes next; f.tick=GetTickCount64()+3101; bool polled=f.Poll(f.a,&next);
    Assert(ordinary==24&&!std::memcmp(received,bytes.data(),24)&&from.sin_port==f.to.sin_port&&polled&&Word(next,27)==Word(initial,27)+1,"native datagram delivery and ACK counter advance remain intact");
}
static void RetryClockControl() {
    Session(); Fixture f; uint64_t premature=GetTickCount64()+3101;
    // Deliberately reproduce the first fixture's old pre-search time anchor.
    Sleep(180); auto expected=PrimeOne(f,f.a);
    QqtUDPRecovery::Packet output{}; sockaddr_in destination{};
    bool early=Hooks::Instance().adapter.Poll(f.a,premature,output,destination);
    Bytes retained; bool due=f.Poll(f.a,&retained);
    Assert(!early&&due&&retained==expected,"retry fixture must anchor after actual probe; pre-search clock can legitimately be too early");
}
static void LiveFailedSend(bool legacy,bool connected) {
    Session(); Fixture f; auto expected=PrimeOne(f,f.a,legacy); if(connected) f.Connect(f.b);
    auto nativeSend=legacy?QqtUDPRecovery::MfcSocketAPI::Get().send:&::send;
    auto nativeSendTo=legacy?QqtUDPRecovery::MfcSocketAPI::Get().sendTo:&::sendto;
    auto bytes=Packet(); WSASetLastError(19999);
    int raw=connected?nativeSend(f.b,reinterpret_cast<const char*>(bytes.data()),24,MSG_OOB):nativeSendTo(f.b,reinterpret_cast<const char*>(bytes.data()),24,MSG_OOB,reinterpret_cast<const sockaddr*>(&f.to),sizeof(f.to));
    int rawError=WSAGetLastError(); Require(raw==SOCKET_ERROR&&rawError!=0,"real live UDP OOB must fail");
    WSASetLastError(19999); int actual=Send(legacy,connected,f.b,bytes,f.to,MSG_OOB); int error=WSAGetLastError();
    Bytes retained; bool a=f.Poll(f.a,&retained);
    Assert(actual==raw&&error==rawError&&a&&retained==expected&&!f.Poll(f.b)&&f.Drain().empty(),"real live UDP failed send remains inert with entry token");
}
static thread_local Fixture* reentrantFixture=nullptr;
static thread_local bool reentrantOK=false;
static int WSAAPI ReentrantNative(SOCKET socket,const char* data,int length,int flags,const sockaddr* to,int tolen) {
    int result=::sendto(socket,data,length,flags,to,tolen); int error=WSAGetLastError();
    auto& f=*reentrantFixture; f.c=New(); f.ca=Bind(f.c);
    reentrantOK=Send(false,false,f.c,Packet(),f.to)==24; WSASetLastError(error); return result;
}
static void Reentrant() {
    Session(); Fixture f; PrimeOne(f,f.a); reentrantFixture=&f; reentrantOK=false; auto bytes=Packet();
    int result=Hooks::SendUsing(f.a,reinterpret_cast<const char*>(bytes.data()),24,0,reinterpret_cast<const sockaddr*>(&f.to),sizeof(f.to),&ReentrantNative);
    int error=WSAGetLastError(); auto data=f.Drain();
    Assert(result==24&&error==0&&reentrantOK&&NativeCount(data,f.aa.sin_port,bytes)==1&&NativeCount(data,f.ca.sin_port,bytes)==1,"different-socket nested real creation/send completes without native-call lock");
    Assert(f.Poll(f.c)&&!f.Poll(f.a),"outer retired socket cannot steal nested new socket"); reentrantFixture=nullptr;
}
static thread_local HANDLE receiveEntered=nullptr;
static int WSAAPI BlockingReceive(SOCKET socket,char* data,int length,int flags,sockaddr* from,int* fromlen) {
    SetEvent(receiveEntered); return ::recvfrom(socket,data,length,flags,from,fromlen);
}
static void Blocking() {
    Session(); Fixture f; u_long zero=0; Require(::ioctlsocket(f.a,FIONBIO,&zero)==0,"own blocking UDP");
    HANDLE entered=CreateEventW(nullptr,TRUE,FALSE,nullptr),created=CreateEventW(nullptr,TRUE,FALSE,nullptr);
    Require(entered&&created,"blocking test events");
    std::atomic<bool> returned{false}; int result=999,error=999; char received[128]{};
    std::thread receiving([&] { receiveEntered=entered; result=Hooks::ReceiveUsing(f.a,received,sizeof(received),0,nullptr,nullptr,&BlockingReceive); error=WSAGetLastError(); returned=true; });
    bool enteredOK=WaitForSingleObject(entered,3000)==WAIT_OBJECT_0;
    std::thread creating([&] { f.c=Create(); if(f.c!=INVALID_SOCKET) SetEvent(created); });
    bool creationIndependent=WaitForSingleObject(created,1000)==WAIT_OBJECT_0;
    bool stillBlocked=!returned.load(); auto bytes=Packet();
    int sent=::sendto(f.relay,reinterpret_cast<const char*>(bytes.data()),24,0,reinterpret_cast<const sockaddr*>(&f.aa),sizeof(f.aa));
    receiving.join(); creating.join(); CloseHandle(entered); CloseHandle(created);
    Require(enteredOK&&sent==24,"real blocking receive setup");
    Assert(creationIndependent&&stillBlocked,"blocking recv does not hold generation lock against creation");
    Assert(result==24&&error==0&&!std::memcmp(received,bytes.data(),24),"blocking ordinary receive preserves native datagram/error");
}
static void UnknownCreation() {
    Session(); Fixture f; Prime(f); SOCKET old=f.a; Require(::closesocket(old)==0,"raw close unknown path"); f.a=INVALID_SOCKET;
    for(unsigned n=0;n<256;++n) {
        SOCKET s=::socket(AF_INET,SOCK_DGRAM,IPPROTO_UDP); Require(s!=INVALID_SOCKET,"unobserved own creation");
        if(s==old) { f.c=s; f.ca=Bind(s); break; } f.spare.push_back(s);
    }
    if(f.c==INVALID_SOCKET) { ++notReproduced; return; }
    auto bytes=Packet(); Require(Send(false,false,f.c,bytes,f.to)==24,"unobserved instance native send"); auto data=f.Drain();
    Assert(NativeCount(data,f.ca.sin_port,bytes)==1&&Controls(data,f.ca.sin_port).empty()&&!f.Poll(f.c)&&f.Poll(f.b),"unobserved creation remains Unknown; no port/time guess retires old history");
}
static void RegistryBounds() {
    QqtUDPRecovery::SocketGeneration table; std::vector<SOCKET> sockets; unsigned cleanups=0;
    auto cleanup=[&](SOCKET){++cleanups;};
    for(size_t n=0;n<QqtUDPRecovery::SocketGeneration::Capacity+1;++n) { SOCKET s=::socket(AF_INET,SOCK_DGRAM,IPPROTO_UDP); Require(s!=INVALID_SOCKET,"own capacity sockets"); sockets.push_back(s); }
    for(size_t n=0;n<QqtUDPRecovery::SocketGeneration::Capacity;++n) Require(table.Created(sockets[n],cleanup).generation!=0,"bounded registry slot");
    auto full=table.Enter(sockets.back());
    Assert(full.socket==sockets.back()&&!full.generation&&!table.Current(full),"full registry keeps original native argument and never invents identity");
    auto old=table.Enter(sockets.front()); auto fresh=table.Created(sockets.front(),cleanup); bool touched=false;
    Assert(fresh.generation>old.generation&&!table.Commit(old,[&]{touched=true;})&&!touched,"published new identity rejects old token atomically");
    unsigned before=cleanups; table.Created(INVALID_SOCKET,cleanup);
    Assert(cleanups==before&&!table.Closed(fresh,SOCKET_ERROR,cleanup)&&table.Current(fresh),"failed creation and failed close leave same generation valid");
    for(SOCKET s:sockets) ::closesocket(s);
}
static void FullNative() {
    // Last case: fill the actual Hooks table with real handles, not a fake
    // Core/table fixture. All owned sockets are subsequently closed.
    std::vector<SOCKET> sockets; sockets.reserve(258);
    SOCKET relay=New(); auto to=Bind(relay); sockets.push_back(relay);
    for(size_t n=0;n<QqtUDPRecovery::SocketGeneration::Capacity+1;++n) sockets.push_back(New());
    SOCKET socket=sockets.back(); auto local=Bind(socket);
    bool full=true;
#ifdef QQT_GENERATION_CANDIDATE
    const auto token=Hooks::Instance().generations.Enter(socket);
    full=token.socket==socket&&!token.generation;
#endif
    char bytes[]="full-table-native",received[128]{}; sockaddr_in from{}; int fromSize=sizeof(from);
    WSASetLastError(19999);
    int raw=::sendto(socket,bytes,sizeof(bytes),MSG_OOB,reinterpret_cast<const sockaddr*>(&to),sizeof(to)); int rawError=WSAGetLastError();
    Require(raw==SOCKET_ERROR&&rawError!=0,"full test actual raw UDP failure");
    WSASetLastError(19999);
    int failure=Hooks::Send(socket,bytes,sizeof(bytes),MSG_OOB,reinterpret_cast<const sockaddr*>(&to),sizeof(to)); int failureError=WSAGetLastError();
    Assert(full&&failure==raw&&failureError==rawError,"actual full Hooks table preserves native failing UDP return/error");
    int sent=Hooks::Send(socket,bytes,sizeof(bytes),0,reinterpret_cast<const sockaddr*>(&to),sizeof(to)); int sendError=WSAGetLastError();
    int got=::recvfrom(relay,received,sizeof(received),0,reinterpret_cast<sockaddr*>(&from),&fromSize);
    Assert(sent==sizeof(bytes)&&sendError==0&&got==sizeof(bytes)&&!std::memcmp(bytes,received,sizeof(bytes))&&from.sin_port==local.sin_port,"full table successful native datagram still reaches relay intact");
    Require(::sendto(relay,bytes,sizeof(bytes),0,reinterpret_cast<const sockaddr*>(&local),sizeof(local))==sizeof(bytes),"queue own full-table input");
    fromSize=sizeof(from);
    int read=Hooks::Receive(socket,received,sizeof(received),0,reinterpret_cast<sockaddr*>(&from),&fromSize); int readError=WSAGetLastError();
    Assert(read==sizeof(bytes)&&readError==0&&!std::memcmp(bytes,received,sizeof(bytes))&&from.sin_port==to.sin_port,"full table recv preserves socket argument and queued data/source");
    WSASetLastError(19999); int emptyRaw=::recvfrom(socket,received,sizeof(received),0,nullptr,nullptr); int emptyRawError=WSAGetLastError();
    WSASetLastError(19999); int empty=Hooks::Receive(socket,received,sizeof(received),0,nullptr,nullptr); int emptyError=WSAGetLastError();
    Assert(empty==emptyRaw&&emptyError==emptyRawError&&empty==SOCKET_ERROR&&emptyError==WSAEWOULDBLOCK,"full table empty recv preserves actual WSAEWOULDBLOCK");
    for(SOCKET s:sockets) Hooks::Close(s);
}
template<class F> static void Run(const char* label,F body) {
    try { body(); } catch(const std::exception& e) { ++fixtureFailed; std::printf("FIXTURE_FAIL %s %s\n",label,e.what()); }
}
int main() {
    WSADATA data{}; Require(WSAStartup(MAKEWORD(2,2),&data)==0,"WSAStartup");
    for(creator=0;creator<4;++creator) {
        bool legacy=creator==3;
        Run("raw reuse",[&]{Reused(legacy,false);});
        Run("observed reuse",[&]{Reused(legacy,true);});
        Run("failed create",[&]{FailedCreate();});
        Run("live old / fresh",[&]{OldAndFresh(legacy);});
    }
    creator=0;
    for(bool legacy:{false,true}) {
        for(bool connected:{false,true}) {
            Run("late send",[&]{LateSend(legacy,connected);});
            Run("live failed send",[&]{LiveFailedSend(legacy,connected);});
        }
        Run("late close",[&]{LateClose(legacy);});
        Run("late control",[&]{LateAction(legacy);});
        Run("failed close",[&]{FailedClose(legacy);});
        Run("Type3 bootstrap",[&]{Type3Bootstrap(legacy);});
        Run("actual receive handshake",[&]{ReceiveHandshake(legacy);});
    }
    Run("reentrant",[]{Reentrant();}); Run("blocking recv",[]{Blocking();});
    Run("unknown creation",[]{UnknownCreation();}); Run("registry bounds",[]{RegistryBounds();});
    Run("retry time anchor",[]{RetryClockControl();});
    Run("full table real native",[]{FullNative();});
    WSACleanup();
    std::printf("RESULT: pass=%u business_fail=%u fixture_fail=%u not_reproduced=%u\n",passed,failed,fixtureFailed,notReproduced);
    return fixtureFailed?2:failed?1:0;
}
