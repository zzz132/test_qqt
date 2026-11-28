#include "adapter.h"
#include <cstdio>
#include <vector>
using namespace QqtUDPRecovery;
static int failed=0;
static void Check(bool ok,const char* label){std::printf("%s: %s\n",ok?"PASS":"FAIL",label);if(!ok)++failed;}
static uint16_t Checksum(const std::vector<unsigned char>& b){uint32_t s=0;for(size_t i=0;i+1<b.size();i+=2)s+=unsigned(b[i])|(unsigned(b[i+1])<<8);if(b.size()%2)s+=b.back();s=(s&65535)+(s>>16);s=(s&65535)+(s>>16);return static_cast<uint16_t>(~s);}
static void Seal(std::vector<unsigned char>& b){b[15]=b[16]=0;Put(b.data()+15,Checksum(b),2);}
static std::vector<unsigned char> Native(unsigned type){
    std::vector<unsigned char> b(type==3?30:24);Put(b.data(),b.size(),2);Put(b.data()+7,2,2);Put(b.data()+9,1000001,4);Put(b.data()+13,type,2);b[17]=static_cast<unsigned char>(b.size()-18);
    if(type==3){Put(b.data()+18,1,2);Put(b.data()+20,1000002,4);b[24]=127;b[27]=1;Put(b.data()+28,19000,2);}
    else {b[18]=127;b[21]=1;Put(b.data()+22,19001,2);}
    Seal(b);return b;
}
static sockaddr_in Address(unsigned port){sockaddr_in a{};a.sin_family=AF_INET;a.sin_addr.s_addr=htonl(INADDR_LOOPBACK);a.sin_port=htons(static_cast<u_short>(port));return a;}
static QqtAdventureSecurity::SessionMaterial Material(){QqtAdventureSecurity::SessionMaterial m{};m.magic=0x31415351;m.uin=1000001;for(unsigned i=0;i<32;++i)m.key[i]=static_cast<unsigned char>(i+1);m.identity[0]=9;return m;}
static bool Observe(Adapter& a,SOCKET s,const std::vector<unsigned char>& b,const sockaddr_in& to,ULONGLONG now,Packet& p){return a.Probe(s,b.data(),static_cast<int>(b.size()),reinterpret_cast<const sockaddr*>(&to),sizeof(to),now,p,77);}
int main(){
    auto material=Material();auto relay=Address(18000),foreign=Address(18001);auto presence=Native(1),room=Native(3),game=Native(2);Packet out{},scratch{};sockaddr_in target{};
    Check(Checksum(room)==0,"fixture uses valid native room-peer checksum");
    {Adapter a;Check(a.SetSession(material),"session initialization");Check(Observe(a,20,presence,relay,100,out),"existing Type1 bootstrap remains available");}
    {Adapter a;a.SetSession(material);Check(!Observe(a,20,game,relay,100,out),"Type2 alone cannot invent a relay");}
    {
        Adapter a;a.SetSession(material);
        Check(!Observe(a,10,room,relay,100,out),"Type3 sends no authentication from rendezvous socket");
        Check(!a.Poll(10,4000,out,target,77),"Type3 socket does not become gameplay socket");
        const bool emitted=Observe(a,20,game,relay,4100,out);
        Check(emitted,"BUSINESS: missed Type1 then Type3 then Type2 starts recovery");
        if(emitted){
            std::array<unsigned char,32> key{};std::memcpy(key.data(),material.key,32);
            Check(Verify(out,key) && Read32(out.data()+21)==material.uin && out[26]==2,"recovery keeps current identity and authenticates actual gameplay seat");
            Packet response=out;response[4]=2;response[35]=123;Sign(response,key);
            Check(a.Confirm(20,response,relay,4200,scratch),"server challenge accepted on gameplay socket");
            Check(!a.Confirm(10,response,relay,4201,scratch),"challenge refused on rendezvous socket");
            a.Confirm(20,response,relay,4202,scratch);scratch[4]=4;Sign(scratch,key);
            Check(a.Acknowledge(20,scratch,relay,4203),"authenticated ACK completes unchanged exchange");
            Check(!Observe(a,10,room,foreign,4300,scratch) && !Observe(a,21,game,foreign,4301,scratch),"later Type3 cannot redirect established relay");
            Check(!Observe(a,10,room,relay,4400,scratch) && !a.Poll(10,8000,scratch,target,78),"rendezvous retries cannot take over gameplay socket");
            Check(a.Poll(20,8001,scratch,target,78) && SameAddress(target,relay),"stage refresh still uses gameplay socket and same relay");
        }
    }
    {
        Adapter a;a.SetSession(material);
        Observe(a,10,room,relay,100,out);
        Check(Observe(a,20,game,relay,200,out),"separate gameplay socket starts the pending flight");
        const auto pending=out;
        Check(!Observe(a,10,presence,relay,201,scratch),"BUSINESS: known Type3 rendezvous Type1 cannot steal pending gameplay flight");
        Check(!Observe(a,10,game,relay,202,scratch),"known rendezvous Type2 cannot steal pending gameplay flight");
        std::array<unsigned char,32> key{};std::memcpy(key.data(),material.key,32);
        auto challenge=pending;challenge[4]=2;challenge[35]=42;Sign(challenge,key);
        Check(a.Confirm(20,challenge,relay,203,scratch),"BUSINESS: rendezvous retry preserves gameplay challenge");
        Check(Observe(a,30,presence,relay,204,out),"genuinely fresh Type1 socket can still register");
    }
    {
        Adapter a;a.SetSession(material);
        Observe(a,10,room,relay,100,out);
        Check(Observe(a,10,game,relay,200,out),"Type3 and first Type2 may share a socket before gameplay is selected");
    }
    for(unsigned kind=0;kind<8;++kind){
        Adapter a;a.SetSession(material);auto bad=room;
        switch(kind){case 0:bad[15]^=1;break;case 1:Put(bad.data()+9,1000099,4);Seal(bad);break;case 2:bad[17]=6;Seal(bad);break;case 3:Put(bad.data()+18,0,2);Seal(bad);break;case 4:Put(bad.data()+20,0,4);Seal(bad);break;case 5:Put(bad.data()+28,0,2);Seal(bad);break;case 6:Put(bad.data()+18,2,2);Seal(bad);break;case 7:Put(bad.data()+20,1000001,4);Seal(bad);break;}
        Observe(a,10,bad,relay,100,out);
        char label[100]{};std::snprintf(label,sizeof(label),"invalid Type3 case %u cannot authorize later Type2 recovery",kind);
        Check(!Observe(a,20,game,relay,200,out),label);
    }
    Check(failed==0,"overall");return failed?1:0;
}
