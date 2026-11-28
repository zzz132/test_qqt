// Portable inert contract fixture. Never reads/writes/executes a game image.
// Signature/hash callbacks below are explicit fixture doubles; they do not
// validate BCrypt or real runtime qualification. Root runs those separately.
#include "../candidate/native/qqt-features/memory_window_v2.h"
#include <cassert>
#include <iostream>
using namespace QqtMemoryWindowV2;
struct Fixture {
    Input input;Catalog catalog;std::array<uint8_t,sampleBytes> bytes=expected;
    unsigned providers=0,reads=0;int shortWindow=-1,unstableWindow=-1;
    bool signatureAccepted=true,changeGeneration=false,expireAfterRead=false;
    bool renewAfterRead=false,replaceLifetimeAfterRead=false,renewedTokenWasValid=false;
    bool revokePatchAfterRead=false,replacePatchLifetimeAfterRead=false;
    std::shared_ptr<std::atomic<bool>> lifetime=std::make_shared<std::atomic<bool>>(true);
    // Independent synthetic patch witness: never alias the module witness.
    std::shared_ptr<std::atomic<bool>> patchLifetime=std::make_shared<std::atomic<bool>>(true);
    static std::string Hash(const std::string&,void*){return std::string(64,'c');}
    static bool Verify(const std::string&,const std::array<unsigned char,64>&,void* a){return static_cast<Fixture*>(a)->signatureAccepted;}
    Fixture(){
        input.context={7,1,2,3,1,true,false,true};
        auto& m=input.measurement;m.modules={ModuleState{0x00400000,1,true},ModuleState{0x10000000,1,true}};
        m.components={{1,1423136074u,14041088u,"dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68"},{2,1380785114u,528384u,"bf63b0c613b7da85bbbebddcf80fd7b34f3eb8d72aa74b3f57f028af3d970272"},{3,1,4096,std::string(64,'2')}};
        m.patchCatalogSHA256=std::string(64,'3');m.patchGeneration=1;m.monotonicNow=100;m.componentInventoryComplete=m.moduleLifetimesProved=m.patchRegistryStable=true;m.moduleLifetimeAlive=lifetime;m.patchLifetimeAlive=patchLifetime;
        catalog={manifestSHA256,profileSHA256,sourceCommit,legalWriteMatrixSHA256,m.patchCatalogSHA256,m.components};Qualify();
    }
    void Qualify(){input.qualification=QualificationToken::Verify(catalog,{},input.measurement,Hash,Verify,this);}
    static Input Provide(void* a){
        auto& f=*static_cast<Fixture*>(a);auto out=f.input;
        if(++f.providers%2==0){
            if(f.changeGeneration)out.measurement.modules[1].generation++;
            if(f.expireAfterRead)out.measurement.monotonicNow=30101;
            if(f.replaceLifetimeAfterRead){
                f.lifetime->store(false);f.lifetime=std::make_shared<std::atomic<bool>>(true);
                out.measurement.moduleLifetimeAlive=f.lifetime;
            }
            if(f.revokePatchAfterRead)f.patchLifetime->store(false,std::memory_order_release);
            if(f.replacePatchLifetimeAfterRead){
                f.patchLifetime->store(false,std::memory_order_release);
                f.patchLifetime=std::make_shared<std::atomic<bool>>(true);
                out.measurement.patchLifetimeAlive=f.patchLifetime;
            }
            if(f.renewAfterRead||f.replaceLifetimeAfterRead||f.replacePatchLifetimeAfterRead){
                out.qualification=QualificationToken::Verify(f.catalog,{},out.measurement,Hash,Verify,&f);
                f.renewedTokenWasValid=out.qualification.ValidFor(out.measurement);
            }
        }
        return out;
    }
    static bool Read(uintptr_t address,void* dst,size_t n,size_t& count,void* a){
        auto& f=*static_cast<Fixture*>(a);unsigned call=f.reads++;
        for(size_t i=0;i<windows.size();++i){const auto& w=windows[i];if(address!=f.input.measurement.modules[w.module-1].base+w.rva||n!=w.width)continue;
            count=n;if(int(i)==f.shortWindow)count--;std::memcpy(dst,f.bytes.data()+w.offset,count);
            if(int(i)==f.unstableWindow&&call>=windowCount)static_cast<uint8_t*>(dst)[0]^=1;
            return true;
        }
        assert(false&&"arbitrary address/width requested");count=0;return false;
    }
    Snapshot Take(){return Sample(Provide,Read,this);}
};
int main(){unsigned checks=0;
    {Fixture f;auto s=f.Take();assert(Canonical(s)&&s.status==Status::Ok&&s.values==expected&&f.reads==34);++checks;}
    for(size_t i=0;i<14;++i){Fixture f;auto w=windows[i];const size_t legacy=w.id==11?1:0;const auto old=f.bytes[w.offset+legacy];f.bytes[w.offset+(legacy+1)%w.width]^=1;auto s=f.Take();assert(Canonical(s)&&s.values!=expected&&s.values[w.offset+legacy]==old);++checks;
        if(w.id==11){Fixture opcode;opcode.bytes[w.offset]^=1;auto x=opcode.Take();assert(x.values[w.offset+1]==expected[w.offset+1]&&x.values!=expected);++checks;}}
    unsigned blind=0;for(size_t i=0;i<14;++i){auto w=windows[i];if(w.id==2||w.id==3||w.id==4)continue;for(unsigned j=0;j<w.width;++j){if(j==(w.id==11?1u:0u))continue;Fixture f;f.bytes[w.offset+j]^=1;auto s=f.Take();assert(Canonical(s)&&s.values!=expected);++checks;++blind;}}assert(blind==30);
    {Fixture f;f.input.qualification={};auto s=f.Take();assert(Canonical(s)&&s.status==Status::ProfileUnverified&&f.reads==0&&(s.values==std::array<uint8_t,sampleBytes>{}));++checks;}
    {Fixture f;f.input.measurement.modules[1].verified=false;auto s=f.Take();assert(Canonical(s)&&s.status==Status::ModuleUnknown&&f.reads==0);++checks;}
    {Fixture f;f.signatureAccepted=false;f.Qualify();auto s=f.Take();assert(Canonical(s)&&s.status==Status::ProfileUnverified&&f.reads==0);++checks;}
    {Fixture f;f.input.measurement.components[2].fileSHA256=std::string(64,'4');auto s=f.Take();assert(s.status==Status::ProfileUnverified&&f.reads==0);++checks;}
    {Fixture f;f.catalog.components.pop_back();f.Qualify();auto s=f.Take();assert(s.status==Status::ProfileUnverified&&f.reads==0);++checks;}
    {Fixture f;f.input.measurement.patchRegistryStable=false;auto s=f.Take();assert(s.status==Status::ProfileUnverified&&f.reads==0);++checks;}
    {Fixture f;f.input.measurement.monotonicNow=30101;auto s=f.Take();assert(s.status==Status::ProfileUnverified&&f.reads==0);++checks;}
    {Fixture f;f.lifetime->store(false);auto s=f.Take();assert(s.status==Status::ProfileUnverified&&f.reads==0);++checks;}
    // A07 patch witness revocation is independent of a retained loader lease.
    {Fixture f;f.patchLifetime->store(false);auto s=f.Take();assert(Canonical(s)&&s.status==Status::ProfileUnverified&&f.reads==0&&(s.values==std::array<uint8_t,sampleBytes>{}));++checks;}
    {Fixture f;f.patchLifetime.reset();auto s=f.Take();assert(Canonical(s)&&s.status==Status::ProfileUnverified&&f.reads==0);++checks;}
    {Fixture f;const auto oldToken=f.input.qualification;const auto oldWitness=f.patchLifetime;
        f.patchLifetime=std::make_shared<std::atomic<bool>>(true);f.input.measurement.patchLifetimeAlive=f.patchLifetime;
        assert(oldWitness->load()&&!oldToken.ValidFor(f.input.measurement));f.Qualify();assert(f.input.qualification.ValidFor(f.input.measurement));++checks;}
    {Fixture f;f.revokePatchAfterRead=true;auto s=f.Take();assert(f.reads==34&&!s.sealed&&!Canonical(s)&&s.mask==0&&s.readable==0&&s.qualificationSHA256==zeroDigest&&(s.values==std::array<uint8_t,sampleBytes>{}));++checks;}
    {Fixture f;f.replacePatchLifetimeAfterRead=true;auto s=f.Take();assert(f.renewedTokenWasValid&&f.reads==34&&!s.sealed&&!Canonical(s)&&s.mask==0&&s.readable==0&&s.qualificationSHA256==zeroDigest&&(s.values==std::array<uint8_t,sampleBytes>{}));++checks;}
    {Fixture f;f.changeGeneration=true;auto s=f.Take();assert(!s.sealed&&!Canonical(s)&&s.mask==0);++checks;}
    {Fixture f;f.expireAfterRead=true;auto s=f.Take();assert(!s.sealed&&!Canonical(s)&&s.mask==0);++checks;}
    // A valid replacement token must not hide expiry of the token that
    // authorized the first read. The original expiry assertion stays above.
    {Fixture f;f.expireAfterRead=f.renewAfterRead=true;auto s=f.Take();assert(f.renewedTokenWasValid&&f.reads==34&&!s.sealed&&!Canonical(s)&&s.mask==0&&s.readable==0&&s.qualificationSHA256==zeroDigest&&(s.values==std::array<uint8_t,sampleBytes>{}));++checks;}
    // Likewise a fresh weak witness with unchanged base/generation/digest
    // cannot replace the revoked lease under the first token.
    {Fixture f;f.replaceLifetimeAfterRead=true;auto s=f.Take();assert(f.renewedTokenWasValid&&f.reads==34&&!s.sealed&&!Canonical(s)&&s.mask==0&&s.readable==0&&s.qualificationSHA256==zeroDigest&&(s.values==std::array<uint8_t,sampleBytes>{}));++checks;}
    {Fixture f;f.shortWindow=0;f.bytes[windows[1].offset]^=1;auto s=f.Take();assert(Canonical(s)&&s.status==Status::WindowUnreadable&&!(s.mask&1)&&s.values[0]==0&&s.values[1]==0);++checks;}
    {Fixture f;f.unstableWindow=9;auto s=f.Take();assert(Canonical(s)&&s.status==Status::WindowUnreadable&&!(s.mask&(1u<<9)));++checks;}
    {Fixture f;f.input.context.offlineReplay=true;auto s=f.Take();assert(!s.sealed&&f.reads==0);++checks;}
    {Fixture f;auto s=f.Take();Core c;std::array<unsigned char,16> identity{};identity[0]=1;assert(c.SetLogin(7,identity));auto ready=c.Next(s,100,std::string(32,'a'));assert(ready.find("/qqt memorywindow v2 ready ")==0&&FitsSignedCommand(ready));++checks;
        const auto challenge=std::string(32,'b');const auto control="QQT_MW2|7|READY|"+challenge+"|2|3|"+manifestSHA256+"|"+profileSHA256+"|"+std::string(64,'c')+"|"+std::string(32,'a')+"|1";
        assert(!c.Control(1,0x4000,control)&&c.Control(0,0x4000,control));++checks;
        auto report=c.Next(s,101,{});assert(report.find(" report ")!=std::string::npos&&report.find(" ok 1ffff ")!=std::string::npos&&FitsSignedCommand(report));++checks;
        assert(!c.Control(0,0x4000,"QQT_MW2|7|ACK|"+challenge+"|1|monitor_recorded|"+std::string(64,'e')));++checks;
        assert(c.Control(0,0x4000,"QQT_MW2|7|ACK|"+challenge+"|1|no_change|"));assert(c.Next(s,102,{}).empty());++checks;
        f.input.qualification={};auto health=f.Take();assert(c.NeedsNonce(health));assert(c.Next(health,103,std::string(32,'d')).find(" ready ")!=std::string::npos);++checks;
        c.Close();assert(c.Next(s,200,std::string(32,'a')).empty());++checks;
    }
    std::cout<<"inert checks="<<checks<<"; no game/native/signature runtime proof\n";
}
