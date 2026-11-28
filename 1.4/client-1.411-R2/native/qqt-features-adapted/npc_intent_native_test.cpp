// Actual production sampler against owned x86 game/actor objects. This does
// not install hooks, open another process, or substitute for a real match.
#define QQT_NPC_INTENT_TEST 1
#include "../qqt-udp-recovery/hooks.h"
#define QQT_STRICT_TEST_MAIN ImportedStrictNativeFacts
#include "peer_strict_autonomy_test.cpp"
static bool realAdventureRetryGame(void* p){return p==game;}
#include "npc_intent_native.h"
alignas(4) static unsigned char motion[32];
static QqtPeerTransport::Key intentKey(){QqtPeerTransport::Key k;k.fill(9);return k;}
static sockaddr_in serverAddress(){sockaddr_in a{};a.sin_family=AF_INET;a.sin_addr.s_addr=htonl(0x7f000001);a.sin_port=htons(19001);return a;}
static void bindHost(){
    auto& a=QqtUDPRecovery::Hooks::Instance().npcIntent;
    QqtAdventureSecurity::SessionMaterial m{};m.magic=0x31415351;m.uin=1000001;std::memset(m.key,9,32);m.identity[0]=1;
    need(a.SetSession(m,true),"native facts session");native_npc_intent::constructed(game);
    unsigned char control[24]{};QqtUDPRecovery::Put(control,24,2);QqtUDPRecovery::Put(control+7,1,2);QqtUDPRecovery::Put(control+9,m.uin,4);QqtUDPRecovery::Put(control+13,1,2);
    const auto server=serverAddress();a.ObserveNative(42,control,24,reinterpret_cast<const sockaddr*>(&server),sizeof(server),77);
    QqtPeerTransport::Actions actions;a.Poll(42,GetTickCount64(),77,actions);need(actions.size()==1,"native facts hello");
    QqtPeerTransport::Frame hello;need(QqtNPCIntent::Open(actions[0].data.data(),actions[0].data.size(),intentKey(),hello),"native facts hello MAC");
    static uint64_t counter=10;QqtPeerTransport::Frame bind;bind.kind=QqtNPCIntent::Bind;bind.identity[0]=1;bind.uin=m.uin;bind.peer=m.uin;bind.player=1;bind.room=7;bind.game=77;bind.generation=123;bind.counter=++counter;
    bind.payload.resize(16);std::memcpy(bind.payload.data(),hello.payload.data(),8);QqtUDPRecovery::Put(bind.payload.data()+8,m.uin,4);QqtUDPRecovery::Put(bind.payload.data()+12,1,2);QqtUDPRecovery::Put(bind.payload.data()+14,QqtNPCIntent::FreshMs,2);
    QqtPeerTransport::Bytes wire;need(QqtNPCIntent::Seal(bind,intentKey(),wire),"native facts bind seal");need(a.Receive(42,wire.data(),wire.size(),server,GetTickCount64(),77),"native facts bind");
}
static QqtNPCIntent::Record sampled(int ai,bool walking=true,bool localHost=true){
    real_turn::readRouteIntent=nullptr;begin("native_host_role_and_goal");
    real_turn::testHost=0; // A normal online room host really has this flag0.
    f<float>(npc,0x3b0)=std::numeric_limits<float>::quiet_NaN(); // This field is not initialized as speed on a host.
    f<uintptr_t>(npc,0)=0x7a1f54;
    f<uintptr_t>(game,0x4b40)=localHost?reinterpret_cast<uintptr_t>(player):reinterpret_cast<uintptr_t>(npc);
    f<uintptr_t>(npc,0x36c)=reinterpret_cast<uintptr_t>(motion);f<uintptr_t>(motion,4)=walking?0x860070:0x860090;
    f<unsigned char>(npc,0x3b7)=1;f<unsigned char>(npc,0x3b4)=2;f<int>(npc,0x8a0)=ai;
    f<unsigned char>(npc,0x8ec)=7;f<unsigned char>(npc,0x8ed)=2;bindHost();
    need(native_npc_intent::hostRole(reinterpret_cast<uintptr_t>(game))==localHost,"online host incorrectly inferred from legacy flag");
    const auto beforeSample=GetTickCount();native_npc_intent::tick(game);const auto afterSample=GetTickCount();QqtPeerTransport::Actions actions;
    QqtUDPRecovery::Hooks::Instance().npcIntent.Poll(42,GetTickCount64(),77,actions);
    if(!localHost){need(actions.empty(),"secondary published a host snapshot");return {};}
    need(actions.size()==1,"native sampler did not publish actual actor");if(actions.empty())return {};QqtPeerTransport::Frame f;
    need(QqtNPCIntent::Open(actions[0].data.data(),actions[0].data.size(),intentKey(),f) && f.kind==QqtNPCIntent::Snapshot,"native sampler wire");
    need(uint32_t(QqtNPCIntent::Read(f.payload.data(),4)-beforeSample)<=afterSample-beforeSample,"publisher did not timestamp with native monotonic wall time");
    QqtNPCIntent::Record record;need(QqtNPCIntent::DecodeRecord(f.payload.data()+12,record),"native sampler record");return record;
}
static QqtNPCIntent::Record nextPublished(){
    native_npc_intent::tick(game);QqtPeerTransport::Actions actions;
    QqtUDPRecovery::Hooks::Instance().npcIntent.Poll(42,GetTickCount64(),77,actions);
    need(actions.size()==1,"native stationary progress sample missing");if(actions.size()!=1)return {};
    QqtPeerTransport::Frame frame;
    need(QqtNPCIntent::Open(actions[0].data.data(),actions[0].data.size(),intentKey(),frame),"native stationary progress wire");
    QqtNPCIntent::Record record;need(QqtNPCIntent::DecodeRecord(frame.payload.data()+12,record),"native stationary progress record");return record;
}
static void walkingControllerWithoutProgressIsAHold(){
    sampled(3);Sleep(128);const auto held=nextPublished();
    need(held.flags==2 && held.col==7 && held.row==2,"stationary walking controller renewed fictitious locomotion");
    f<float>(npc,0x338)+=1.5f;Sleep(40);const auto moving=nextPublished();
    need(moving.flags==3 && moving.x==101.5f*1024,"real host progress did not restore locomotion promptly");
}
int main(){
    static_assert(sizeof(native_npc_intent::Status)==96,"read-only native status ABI");
    for(int ai:{1,2,3,5}){const auto r=sampled(ai);need(r.flags==3 && r.col==7 && r.row==2 && r.direction==2 && !r.speed,"native goal depended on a remote-only speed field");}
    walkingControllerWithoutProgressIsAHold();
    real_turn::RouteIntent ownIntent={};need(!native_npc_intent::read(reinterpret_cast<uintptr_t>(game),reinterpret_cast<uintptr_t>(npc),20001,ownIntent),"room host consumed its own optional route");
    for(int ai:{0,4,7}){const auto r=sampled(ai);need(!r.flags,"unsupported AI state invented locomotion");}
    const auto idle=sampled(3,false);need(!idle.flags,"native idle was replaced by AI-goal movement");
    sampled(3,true,false);
    native_npc_intent::sampled=true;native_npc_intent::sampledAt=1000;
    need(!native_npc_intent::refreshAfterGap(1350),"normal UI freshness boundary invalidated route");
    auto& a=QqtUDPRecovery::Hooks::Instance().npcIntent;
    a.TestLock(true);
    need(native_npc_intent::refreshAfterGap(1351),"long UI stall did not revoke queued goals");
    a.TestLock(false);
    need(!native_npc_intent::sampled,"UI stall retained the old sample epoch");
    std::printf("npc_intent_native_sampler checks=%u failures=%u\n",checks,failures);return failures?1:0;
}
