#include "hooks.h"
#include <cassert>
#include <cstdio>

using namespace QqtShopAuth;
static std::vector<unsigned char> captured;
static std::array<unsigned char,14> capturedHeader{};
static unsigned calls=0;
static const void* expectedST=reinterpret_cast<void*>(0x1234);
static int __cdecl Capture(const void* st,void* output,uint32_t* outLength,const unsigned char* body,uint32_t length,
        uint32_t command,uint32_t unknown,uint32_t sequence,uint32_t routeHi,uint32_t routeLo,uint32_t marker,uint32_t section){
    assert(st==expectedST&&output==reinterpret_cast<void*>(0x5678));
    captured.assign(body,body+length);capturedHeader=InnerHeader(command,unknown,sequence,routeHi,routeLo,marker,section);
    if(outLength)*outLength=length;++calls;return 91;
}
static uint64_t Number(const unsigned char* b){uint64_t n=0;for(unsigned i=0;i<8;++i)n=n*256+b[i];return n;}
struct SessionBindingFixture {
    static inline uint64_t clock=1000;
    static inline bool ready=true;
    uint64_t Now() const { return clock; }
    bool Prepare() const { return true; }
    bool Finish(bool accepted) const { return accepted && ready; }
};

static void TestTransactions(){
    Adapter adapter;
    SessionTransactions<SessionBindingFixture> tx(adapter);
    SessionMaterial m{};
    m.magic=0x31534851;m.uin=1000001;m.serverUnix=1795590000;m.transaction=1;
    auto setKey=[](SessionMaterial& material,unsigned char value){
        std::memset(material.key,value,sizeof(material.key));
        unsigned char hash[32]{};const char label[]="QQTang adventure session id v1";
        assert(Hmac(material.key,reinterpret_cast<const unsigned char*>(label),sizeof(label),hash));
        std::memcpy(material.identity,hash,16);
    };
    setKey(m,0x31);
    auto finish=[&](const SessionMaterial& material,bool accepted){
        FinishMaterial f{0x31534651,uint32_t(accepted),{},material.transaction};
        std::memcpy(f.identity,material.identity,16);return tx.Finalize(f);
    };
    auto counter=[&](){
        std::array<unsigned char,76> body{};BE(body.data(),m.uin,4);uint32_t length=4;
        auto h=InnerHeader(0x35e,0,0,0,1,1,1);
        assert(adapter.Rewrite(body.data(),&length,h.data(),0x35e));
        return length==4?uint64_t(0):Number(body.data()+4+20);
    };
    assert(!tx.Stage(m));
    auto generation=tx.BeginLogin(m.uin,m.identity);
    assert(!tx.Stage(m));tx.EndLogin(generation,true);
    assert(tx.Stage(m)&&counter()==0);
    auto conflict=m;conflict.transaction=2;
    assert(!tx.Stage(conflict)&&!finish(conflict,true)&&finish(conflict,false));
    auto foreign=m;setKey(foreign,0x32);
    assert(!finish(foreign,true)&&finish(foreign,false));
    assert(finish(m,true)&&finish(m,true)&&counter()==1);
    assert(finish(m,false)&&counter()==2);
    assert(tx.Stage(conflict)&&finish(conflict,false)&&finish(conflict,false));
    assert(!finish(conflict,true)&&!tx.Stage(conflict)&&counter()==3);
    conflict.transaction++;
    assert(tx.Stage(conflict)&&finish(conflict,true)&&counter()==4);
    assert(!finish(m,true)&&finish(m,false)&&counter()==5);
    auto wrongKey=conflict;wrongKey.transaction++;wrongKey.key[0]^=1;
    assert(!tx.Stage(wrongKey)&&!finish(wrongKey,true)&&counter()==6);
    auto expired=m;expired.transaction=5;
    assert(tx.Stage(expired));SessionBindingFixture::clock+=60000;
    assert(!finish(expired,true)&&!tx.Stage(expired)&&counter()==7);
    auto failed=m;failed.transaction=6;SessionBindingFixture::ready=false;
    assert(tx.Stage(failed)&&!finish(failed,true)&&counter()==8);
    SessionBindingFixture::ready=true;
    auto waiting=m;waiting.transaction=7;assert(tx.Stage(waiting));
    generation=tx.BeginLogin(foreign.uin,foreign.identity);tx.EndLogin(generation,true);
    assert(!finish(waiting,true)&&!tx.Stage(waiting)&&counter()==0);
    assert(tx.Stage(foreign));tx.BeginLogin(0,nullptr);
    assert(!finish(foreign,true)&&!tx.Stage(foreign)&&counter()==0);
    auto previous=tx.BeginLogin(m.uin,m.identity);
    generation=tx.BeginLogin(foreign.uin,foreign.identity);
    tx.EndLogin(previous,true);assert(!tx.Stage(foreign));
    tx.EndLogin(generation,true);assert(tx.Stage(foreign)&&finish(foreign,true));
    generation=tx.BeginLogin(foreign.uin,foreign.identity);tx.EndLogin(generation,false);
    assert(!finish(foreign,true)&&counter()==0);
    std::puts("PASS shop login binding, staged publication, stale finish, cancellation, expiry, failed commit, counter continuity and logout");
}

int main(int argc,char** argv){
    TestTransactions();
    if(argc==2 && std::strcmp(argv[1],"--transactions")==0)return 0;
    originalFramer=&Capture;
    SessionMaterial material{};material.magic=0x31534851;material.uin=1000001;material.serverUnix=1795590000;
    std::memset(material.key,0x31,32);material.identity[0]=1;material.identity[1]=2;material.identity[2]=3;
    std::array<unsigned char,20> body{};BE(body.data(),material.uin,4);BE(body.data()+4,123456,4);BE(body.data()+8,1,4);BE(body.data()+12,2,4);BE(body.data()+16,848,4);
    uint32_t length=0;
    // A real x86 rel32 thunk enters the production cdecl wrapper unchanged.
    auto* thunk=static_cast<unsigned char*>(VirtualAlloc(nullptr,4096,MEM_COMMIT|MEM_RESERVE,PAGE_READWRITE));assert(thunk);
    thunk[0]=0xe9;uint32_t rel=uint32_t(reinterpret_cast<uintptr_t>(&Frame)-reinterpret_cast<uintptr_t>(thunk+5));std::memcpy(thunk+1,&rel,4);
    DWORD prior=0;assert(VirtualProtect(thunk,4096,PAGE_EXECUTE_READ,&prior));FlushInstructionCache(GetCurrentProcess(),thunk,5);
    const auto frame=reinterpret_cast<Framer>(thunk);
    auto call=[&](const unsigned char* input,uint32_t size,uint32_t command=0x35e){return frame(expectedST,reinterpret_cast<void*>(0x5678),&length,input,size,command,0x1122,0x33445566,0,1,0xffff,1);};
    assert(call(body.data(),body.size())==91&&captured.size()==body.size());
    assert(Adapter::Instance().SetSession(material));
    assert(call(body.data(),body.size())==91&&length==body.size()+72);
    assert(std::memcmp(captured.data(),body.data(),body.size())==0);
    const auto proof=body.size();assert(std::memcmp(captured.data()+proof,"QSH1",4)==0);assert(Number(captured.data()+proof+20)==1);
    assert(capturedHeader==InnerHeader(0x35e,0x1122,0x33445566,0,1,0xffff,1));
    std::printf("NATIVE_VECTOR ");for(auto c:captured)std::printf("%02x",c);std::puts("");
    assert(Adapter::Instance().SetSession(material));Adapter::Instance().RetainOnly(material.uin,material.identity);
    assert(call(body.data(),body.size())==91&&Number(captured.data()+proof+20)==2);
    auto wrong=material;wrong.key[0]^=1;assert(!Adapter::Instance().SetSession(wrong));
    auto foreign=body;foreign[3]^=1;assert(call(foreign.data(),foreign.size())==91&&captured.size()==foreign.size());
    assert(call(body.data(),body.size(),0x65)==91&&captured.size()==body.size());
    std::vector<unsigned char> huge(0x7f2-72+1);std::memcpy(huge.data(),body.data(),body.size());
    const auto before=calls;assert(call(huge.data(),huge.size())==0&&length==0&&calls==before);
    Adapter::Instance().RetainOnly(material.uin+1,material.identity);assert(call(body.data(),body.size())==91&&captured.size()==body.size());
    assert(Adapter::Instance().SetSession(material));Adapter::Instance().Close();assert(call(body.data(),body.size())==91&&captured.size()==body.size());
    assert(VirtualFree(thunk,0,MEM_RELEASE));
    std::puts("PASS x86 cdecl twelve-argument framer, exact header, payload, owner scope, replay counter, idempotence and capacity");
}
