#define QQT_NPC_INTENT_TEST 1
#include "../qqt-adventure-security/adapter.h"
#include "npc_intent_adapter.h"
#include <cstdio>
#include <cstdlib>
#include <string>
using namespace QqtNPCIntent;
static unsigned checks=0;
static void need(bool ok,const char* text){++checks;if(!ok){std::fprintf(stderr,"FAIL %s\n",text);std::exit(1);}}
static QqtAdventureSecurity::SessionMaterial material(){QqtAdventureSecurity::SessionMaterial m{};m.magic=0x31415351;m.uin=1000002;std::memset(m.key,9,32);m.identity[0]=1;return m;}
static Key key(){Key k;k.fill(9);return k;}
static Record record(uint16_t id=20001,uint32_t sequence=1){Record r;r.id=id;r.flags=3;r.incarnation=1;r.sequence=sequence;r.x=r.y=100*1024;r.col=7;r.row=2;r.speed=160*1024;return r;}
static Frame snapshot(uint32_t uin=1000001,uint16_t player=1,uint64_t counter=2){
    Frame f;f.kind=Snapshot;f.identity[0]=1;f.uin=uin;f.player=player;f.room=7;f.game=77;f.generation=123;f.counter=counter;
    f.payload.resize(40);QqtUDPRecovery::Put(f.payload.data(),1000,4);QqtUDPRecovery::Put(f.payload.data()+4,1,4);QqtUDPRecovery::Put(f.payload.data()+8,1,2);
    EncodeRecord(f.payload.data()+12,record());return f;
}
static Bytes seal(const Frame& f){Bytes b;need(QqtNPCIntent::Seal(f,key(),b),"seal");return b;}
static Frame open(const Bytes& b){Frame f;need(QqtNPCIntent::Open(b.data(),b.size(),key(),f),"open");return f;}
static sockaddr_in address(){sockaddr_in a{};a.sin_family=AF_INET;a.sin_addr.s_addr=htonl(0x7f000001);a.sin_port=htons(19001);return a;}
static Frame setup(Adapter& a,bool host=false){
    auto m=material();if(host)m.uin=1000001;need(a.SetSession(m,true),"session");a.SceneConstructed();
    unsigned char native[24]{};QqtUDPRecovery::Put(native,24,2);QqtUDPRecovery::Put(native+7,host?1:2,2);QqtUDPRecovery::Put(native+9,m.uin,4);QqtUDPRecovery::Put(native+13,1,2);
    auto server=address();a.ObserveNative(42,native,24,reinterpret_cast<sockaddr*>(&server),sizeof(server),77);
    Actions actions;a.Poll(42,1000,77,actions);need(actions.size()==1,"first hello only");auto hello=open(actions[0].data);
    Frame bind;bind.kind=Bind;bind.identity[0]=1;bind.uin=m.uin;bind.player=host?1:2;bind.peer=1000001;bind.room=7;bind.game=77;bind.generation=123;bind.counter=10;
    bind.payload.resize(16);std::memcpy(bind.payload.data(),hello.payload.data(),8);QqtUDPRecovery::Put(bind.payload.data()+8,1000001,4);QqtUDPRecovery::Put(bind.payload.data()+12,1,2);QqtUDPRecovery::Put(bind.payload.data()+14,FreshMs,2);
    auto wire=seal(bind);need(a.Receive(42,wire.data(),wire.size(),server,1010,77),"bind");return bind;
}
static void wireCompatibility(){
    auto f=snapshot();auto b=seal(f);std::string hex;for(auto byte:b){char out[3];std::snprintf(out,sizeof(out),"%02x",byte);hex+=out;}
    need(hex=="514e49310103000001000000000000000000000000000000000f424100000000000100070000004d000000000000007b000000000000000200280000000003e800000001000100004e21030000000001000000010001900000019000070200000002800006e6d167c572aad145af42f5ffe5c0879c263c64a9d823ad8543447f46afdaab","Go/C++ MAC and big-endian record differ");
    for(size_t i=0;i<b.size();++i){auto bad=b;bad[i]^=1;Frame out;need(!QqtNPCIntent::Open(bad.data(),bad.size(),key(),out),"tampered byte accepted");}
    Frame other;need(!QqtPeerTransport::Open(b.data(),b.size(),key(),other),"sideband accepted as direct transport");
    auto nativeSpeed=record();nativeSpeed.speed=0;need(Valid(nativeSpeed),"native remote-speed sentinel rejected");
}
static void consumer(){
    Adapter a;auto bind=setup(a);auto f=snapshot(1000002,2,11);f.peer=1000001;auto w=seal(f);auto server=address();
    need(a.Receive(42,w.data(),w.size(),server,1100,77),"snapshot");Observation out;
    need(a.Latest(20001,77,1101,out)==ReadResult::Fresh && out.record.col==7 && out.receivedAt==1100,"latest not original receive time");
    a.TestLock(true);need(a.Latest(20001,77,1200,out)==ReadResult::Busy,"lock contention became missing route");a.TestLock(false);
    need(Fresh(out,1200) && !Fresh(out,1450),"cached observation renewed lifetime under contention");
    need(!a.Receive(42,w.data(),w.size(),server,1200,77),"replayed transport counter");
    f.counter++;w=seal(f);need(a.Receive(42,w.data(),w.size(),server,1300,77),"authenticated duplicate envelope");
    need(a.Latest(20001,77,1450,out)==ReadResult::Missing,"same sequence refreshed lease");
    f.counter++;QqtUDPRecovery::Put(f.payload.data(),1351,4);EncodeRecord(f.payload.data()+12,record(20001,2));w=seal(f);need(a.Receive(42,w.data(),w.size(),server,1451,77),"new sequence");
    need(a.Latest(20001,77,1452,out)==ReadResult::Fresh && out.record.sequence==2,"new sequence not published");
    auto wrong=server;wrong.sin_port++;f.counter++;w=seal(f);need(!a.Receive(42,w.data(),w.size(),wrong,1460,77),"wrong source endpoint");
    f.generation++;w=seal(f);need(!a.Receive(42,w.data(),w.size(),server,1460,77),"wrong generation");f.generation--;
    a.SceneConstructed();need(a.Latest(20001,77,1460,out)==ReadResult::Missing,"same-address construction retained snapshot");
    need(!a.Current(out,1460),"busy reader retained a prior construction's cached record");
    bind.counter=100;w=seal(bind);need(!a.Receive(42,w.data(),w.size(),server,1461,77),"old client nonce rebound new scene");
    a.ForgetSocket(42);Actions actions;a.Poll(42,1462,77,actions);need(actions.empty(),"closed socket emitted sideband");
}
static void networkQueueAgeDoesNotRenewOldGoals(){
    for(uint32_t origin:{1000u,0xfffffff0u}){
        Adapter a;setup(a);auto server=address();auto f=snapshot(1000002,2,11);f.peer=1000001;
        QqtUDPRecovery::Put(f.payload.data(),origin,4);auto wire=seal(f);
        need(a.Receive(42,wire.data(),wire.size(),server,1100,77),"queue baseline");
        f.counter=12;EncodeRecord(f.payload.data()+12,record(20001,2));QqtUDPRecovery::Put(f.payload.data(),uint32_t(origin+32),4);wire=seal(f);
        need(!a.Receive(42,wire.data(),wire.size(),server,1640,77),"old queued goal became fresh on receive");
        Observation out;need(a.Latest(20001,77,1640,out)==ReadResult::Missing,"queued goal prolonged old route");
        f.counter=13;QqtUDPRecovery::Put(f.payload.data(),uint32_t(origin+541),4);wire=seal(f);
        need(a.Receive(42,wire.data(),wire.size(),server,1641,77),"fresh current goal did not recover after network queue");
        need(a.Latest(20001,77,1642,out)==ReadResult::Fresh && out.receivedAt==1641,"source clock baseline did not recover");
        f.counter=14;EncodeRecord(f.payload.data()+12,record(20001,3));QqtUDPRecovery::Put(f.payload.data(),uint32_t(origin+573),4);wire=seal(f);
        need(a.Receive(42,wire.data(),wire.size(),server,1800,77),"partially aged current goal rejected");
        need(a.Latest(20001,77,1801,out)==ReadResult::Fresh && out.receivedAt==1673,"queue delay did not consume record lifetime");
        need(a.Latest(20001,77,2023,out)==ReadResult::Missing,"partially aged goal received a new350ms lease");
        f.counter=15;QqtUDPRecovery::Put(f.payload.data(),uint32_t(origin+572),4);wire=seal(f);
        need(!a.Receive(42,wire.data(),wire.size(),server,2024,77),"new envelope revived an older source timestamp");
    }
}
static void stalledUIRebindsWithoutWaitingForNetworkLock(){
    Adapter a;auto bind=setup(a);auto server=address();auto f=snapshot(1000002,2,11);f.peer=1000001;auto wire=seal(f);
    need(a.Receive(42,wire.data(),wire.size(),server,1100,77),"pre-stall snapshot");
    Observation old;need(a.Latest(20001,77,1101,old)==ReadResult::Fresh && a.Current(old,1101),"pre-stall observation");
    a.TestLock(true);a.RequestFreshBinding();
    need(!a.Current(old,1200),"UI pause left its cache eligible");
    Observation fresh;need(a.Latest(20001,77,1200,fresh)==ReadResult::Missing,"UI pause waited for held network lock");a.TestLock(false);
    f.counter=12;wire=seal(f);need(!a.Receive(42,wire.data(),wire.size(),server,1201,77),"queued goal reauthorized before fresh handshake");
    Actions actions;a.Poll(42,1202,77,actions);need(actions.size()==1,"UI pause did not start fresh handshake");
    const auto hello=open(actions[0].data);need(hello.kind==Hello && Read(hello.payload.data(),8)!=Read(bind.payload.data(),8),"UI pause reused nonce");
    bind.counter=199;wire=seal(bind);need(!a.Receive(42,wire.data(),wire.size(),server,1203,77),"queued old binding restored paused route");
    bind.counter=200;bind.generation=124;std::memcpy(bind.payload.data(),hello.payload.data(),8);wire=seal(bind);
    need(a.Receive(42,wire.data(),wire.size(),server,1204,77),"fresh handshake rejected");
    need(!a.Current(old,1205),"fresh handshake made prior cached sample current again");
    f.counter=201;wire=seal(f);need(!a.Receive(42,wire.data(),wire.size(),server,1205,77),"old generation followed fresh handshake");
    f.counter=202;f.generation=124;EncodeRecord(f.payload.data()+12,record(20001,2));wire=seal(f);
    need(a.Receive(42,wire.data(),wire.size(),server,1206,77),"new goal not accepted after pause");
    need(a.Latest(20001,77,1207,fresh)==ReadResult::Fresh && a.Current(fresh,1207),"new route did not recover without process restart");
}
static void boundedCoalescing(){
    Adapter a;setup(a,true);Record records[256];for(unsigned i=0;i<256;++i)records[i]=record(uint16_t(20000+i));
    need(a.Publish(records,256,1000,1100),"publish");unsigned total=0;bool seen[256]{};
    for(unsigned n=0;n<8;++n){Actions actions;a.Poll(42,1100+16*n,77,actions);need(actions.size()==1,"bounded snapshot output");const auto f=open(actions[0].data);
        need(f.kind==Snapshot && f.payload.size()==12+32*RecordSize && actions[0].data.size()<=1000,"snapshot MTU/count");
        for(unsigned j=0;j<32;++j){Record r;need(DecodeRecord(f.payload.data()+12+j*RecordSize,r),"record");need(!seen[r.id-20000],"round robin starved another NPC");seen[r.id-20000]=true;++total;}
    }
    need(total==256,"bounded snapshot capacity");
    for(auto& r:records)r.sequence=2;need(a.Publish(records,256,1100,1230),"new coalesced publish");
    for(auto& r:records)r.sequence=3;need(a.Publish(records,256,1101,1231),"overwrite pending goal");
    Actions actions;a.Poll(42,1244,77,actions);need(actions.size()==1,"coalesced frame missing");auto f=open(actions[0].data);
    for(unsigned j=0;j<32;++j){Record r;need(DecodeRecord(f.payload.data()+12+j*RecordSize,r) && r.sequence==3,"queued obsolete goal played back");}
    need(a.SetSession(material(),false)==false,"different session label reused same key");
}
int main(){wireCompatibility();consumer();networkQueueAgeDoesNotRenewOldGoals();stalledUIRebindsWithoutWaitingForNetworkLock();boundedCoalescing();std::printf("npc_intent_wire_adapter checks=%u passed\n",checks);}
