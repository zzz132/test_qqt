#include "adapter.h"
#include <cstdio>
using namespace QqtUDPRecovery;
#define CHECK(c) do { if (!(c)) { std::fprintf(stderr,"BUSINESS_FAIL restart line %d: %s\n",__LINE__,#c); return 1; } } while (0)
static sockaddr_in Address() { sockaddr_in a{}; a.sin_family=AF_INET;a.sin_addr.s_addr=htonl(INADDR_LOOPBACK);a.sin_port=htons(18000);return a; }
static uint64_t Counter(const Packet &p) { uint64_t v=0;for (unsigned i=27;i<35;++i)v=(v<<8)|p[i];return v; }
static bool Complete(Adapter &a,SOCKET socket,const Packet &p,const sockaddr_in &server,const std::array<unsigned char,32> &key,ULONGLONG now) {
 Packet challenge=p,confirm{};challenge[4]=2;challenge[35]=static_cast<unsigned char>(now);if(!Sign(challenge,key)||!a.Confirm(socket,challenge,server,now,confirm))return false;
 confirm[4]=4;return Sign(confirm,key)&&a.Acknowledge(socket,confirm,server,now+1);
}
int main() {
 QqtAdventureSecurity::SessionMaterial m{};m.magic=0x31415351;m.uin=1000001;m.identity[0]=1;
 std::array<unsigned char,32> key{};for(unsigned i=0;i<32;++i)key[i]=m.key[i]=static_cast<unsigned char>(i+1);
 auto server=Address();std::array<unsigned char,24> presence{};presence[1]=24;presence[8]=1;Put(presence.data()+9,m.uin,4);presence[14]=1;
 auto gameplay=presence;gameplay[14]=2;
 for(const bool newStage: {false,true}) {
  Adapter a;CHECK(a.SetSession(m));Packet p{},other{};sockaddr_in to{};
  CHECK(a.Probe(7,presence.data(),24,reinterpret_cast<const sockaddr*>(&server),sizeof(server),100,p,77));
  CHECK(Complete(a,7,p,server,key,110));
  CHECK(a.Probe(9,gameplay.data(),24,reinterpret_cast<const sockaddr*>(&server),sizeof(server),200,p,77));
  CHECK(Complete(a,9,p,server,key,210));
  const uint32_t next=newStage?78:77;
  // The old rendezvous can poll after the local stage changed; it must not
  // steal the established gameplay binding even at that boundary.
  CHECK(!a.Probe(7,presence.data(),24,reinterpret_cast<const sockaddr*>(&server),sizeof(server),300,other,next));
  // A genuinely NEW native registration needs its Type1 acknowledgement before
  // it can generate any Type2. The prior gameplay socket is still alive.
  CHECK(a.Probe(10,presence.data(),24,reinterpret_cast<const sockaddr*>(&server),sizeof(server),301,p,next));
  // Old gameplay may keep transmitting/retrying while the new Type1 is waiting.
  // It must not steal QUR's pending challenge (its native payload is unaffected).
  CHECK(!a.Probe(9,gameplay.data(),24,reinterpret_cast<const sockaddr*>(&server),sizeof(server),302,other,next));
  CHECK(!a.Probe(9,presence.data(),24,reinterpret_cast<const sockaddr*>(&server),sizeof(server),303,other,next));
  CHECK(Counter(p)==3 && Complete(a,10,p,server,key,310));
  CHECK(!a.Probe(7,presence.data(),24,reinterpret_cast<const sockaddr*>(&server),sizeof(server),320,other,next));
  CHECK(!a.Poll(9,330,other,to,next));
  CHECK(!a.Probe(10,gameplay.data(),24,reinterpret_cast<const sockaddr*>(&server),sizeof(server),340,other,next));
  // Two further rounds must not reintroduce the first-round socket deadlock.
  CHECK(a.Probe(11,presence.data(),24,reinterpret_cast<const sockaddr*>(&server),sizeof(server),350,p,next+1));
  CHECK(Counter(p)==4 && Complete(a,11,p,server,key,360));
  CHECK(!a.Probe(10,presence.data(),24,reinterpret_cast<const sockaddr*>(&server),sizeof(server),370,other,next+1));
  CHECK(a.Probe(12,presence.data(),24,reinterpret_cast<const sockaddr*>(&server),sizeof(server),380,p,next+2));
  CHECK(Counter(p)==5 && Complete(a,12,p,server,key,390));
  // A closed handle may be reused by Winsock, and may register as a new socket.
  a.ForgetSocket(7);
  CHECK(a.Probe(7,presence.data(),24,reinterpret_cast<const sockaddr*>(&server),sizeof(server),400,p,next+3));
  CHECK(Counter(p)==6 && Complete(a,7,p,server,key,410));
  Packet stale=p;stale[4]=2;CHECK(Sign(stale,key));CHECK(!a.Confirm(12,stale,server,420,other));
 }
 // Live-socket history is bounded; forgotten handles free capacity. A full
 // history must leave the existing flight usable rather than half-switch it.
 Adapter bounded;CHECK(bounded.SetSession(m));Packet p{},retry{};
 for(unsigned i=0;i<FD_SETSIZE;++i)
  CHECK(bounded.Probe(100+i,presence.data(),24,reinterpret_cast<const sockaddr*>(&server),sizeof(server),100+i,p,77));
 CHECK(!bounded.Probe(100+FD_SETSIZE,presence.data(),24,reinterpret_cast<const sockaddr*>(&server),sizeof(server),200,retry,77));
 CHECK(Complete(bounded,99+FD_SETSIZE,p,server,key,210));
 bounded.ForgetSocket(100);
 CHECK(bounded.Probe(100+FD_SETSIZE,presence.data(),24,reinterpret_cast<const sockaddr*>(&server),sizeof(server),220,p,77));
 CHECK(Complete(bounded,100+FD_SETSIZE,p,server,key,230));
 // A new password login clears history, even if OS socket numbers are reused.
 m.identity[0]=2;for(auto &b:m.key)++b;CHECK(bounded.SetSession(m));
 CHECK(bounded.Probe(101,presence.data(),24,reinterpret_cast<const sockaddr*>(&server),sizeof(server),240,p,77));
 CHECK(Counter(p)==1);
 std::puts("PASS: new Type1 before Type2 recovers; old Type1/Type2 cannot steal pending flight; repeated rounds, handle reuse, bounded history and new login preserved");
}
