#pragma once
#include <array>
#include <cstddef>
#include <atomic>
#include <memory>
#include <cstdint>
#include <string>
#include <vector>
#include <limits>

// The profile policy hash is not an approval. Root signs a detached exact-build
// catalog AFTER building the sampler, so the sampler's file hash creates no
// self-hash cycle. No key, catalog, sampled byte or first-read baseline is learned.
namespace QqtMemoryWindowV2 {
inline constexpr char manifestSHA256[]="aa22f2c34c673b9c13cd55d33f28d18c532500739528fa375e862749eecdc2d2";
inline constexpr char profileSHA256[]="2650fd7cd0a40099bd89acafc0df6bacd8f9bf70f94232d49d22c806313329a0";
inline constexpr char sourceCommit[]="0ae9e90911dd9d4936a764273d46fee520acd8b8";
inline constexpr char legalWriteMatrixSHA256[]="19ba843d76b2b23edbcf98606165ac9eca5610a3b6c56714b8fa9959420814ac";
inline constexpr char zeroDigest[]="0000000000000000000000000000000000000000000000000000000000000000";
inline bool LowerHex(const std::string& s,size_t n) { if(s.size()!=n)return false;for(char c:s)if(!((c>='0'&&c<='9')||(c>='a'&&c<='f')))return false;return true; }
struct ModuleState {
    uintptr_t base=0;uint64_t generation=0;bool verified=false;
    bool operator==(const ModuleState& x)const{return base==x.base&&generation==x.generation&&verified==x.verified;}
};
struct CatalogComponent {
    uint32_t id=0,timestamp=0,imageSize=0;
    std::string fileSHA256;
    bool operator==(const CatalogComponent& x)const{return id==x.id&&timestamp==x.timestamp&&imageSize==x.imageSize&&fileSHA256==x.fileSHA256;}
};
struct Catalog {
    std::string manifest,profile,source,patchMatrix,patchCatalog;
    // Complete approved code/patch component inventory, including the sampler
    // DLL. IDs 1 and 2 are the sampled modules; ID 3 is the sampler DLL.
    // Additional components use increasing IDs assigned by Root's frozen build.
    std::vector<CatalogComponent> components;
};
struct QualificationMeasurement {
    std::array<ModuleState,2> modules{};
    std::vector<CatalogComponent> components;
    std::string patchCatalogSHA256;
    uint64_t patchGeneration=0,monotonicNow=0;
    // Owned by the short retained-module lease. Its destructor revokes this
    // witness before releasing loader references; copied tokens cannot escape it.
    std::weak_ptr<std::atomic<bool>> moduleLifetimeAlive;
    // Independent, sampler-owned patch witness. Every required DLL observer
    // synchronously revokes it before an actual patch write or protection
    // change. It is never inferred from the loader lease or reactivated.
    std::weak_ptr<std::atomic<bool>> patchLifetimeAlive;
    // Must be obtained from the reviewed owner/installer registry, never inferred
    // from macro equality or from a successful read of the monitored bytes.
    bool componentInventoryComplete=false,moduleLifetimesProved=false,patchRegistryStable=false;
};
inline bool ModuleLifetimeAlive(const QualificationMeasurement& m){auto alive=m.moduleLifetimeAlive.lock();return alive&&alive->load(std::memory_order_acquire);}
inline bool PatchLifetimeAlive(const QualificationMeasurement& m){auto alive=m.patchLifetimeAlive.lock();return alive&&alive->load(std::memory_order_acquire);}
inline std::string CanonicalCatalog(const Catalog& c) {
    if(c.manifest!=manifestSHA256||c.profile!=profileSHA256||c.source!=sourceCommit||
        c.patchMatrix!=legalWriteMatrixSHA256||!LowerHex(c.patchCatalog,64)||c.patchCatalog==zeroDigest||
        c.components.size()<3||c.components.size()>64)return {};
    std::string out="QQT-MW2-CATALOG\n2\n"+c.manifest+'\n'+c.profile+'\n'+c.source+'\n'+c.patchMatrix+'\n'+c.patchCatalog+'\n';
    uint32_t previous=0;
    for(const auto& x:c.components){
        if(x.id<=previous||!x.imageSize||!LowerHex(x.fileSHA256,64)||x.fileSHA256==zeroDigest)return {};
        previous=x.id;out+=std::to_string(x.id)+','+std::to_string(x.timestamp)+','+std::to_string(x.imageSize)+','+x.fileSHA256+'\n';
    }
    if(c.components[0].id!=1||c.components[1].id!=2||c.components[2].id!=3)return {};
    if(c.components[0].fileSHA256!="dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68"||c.components[0].timestamp!=1423136074u||c.components[0].imageSize!=14041088u||
       c.components[1].fileSHA256!="bf63b0c613b7da85bbbebddcf80fd7b34f3eb8d72aa74b3f57f028af3d970272"||c.components[1].timestamp!=1380785114u||c.components[1].imageSize!=528384u)return {};
    return out;
}
inline bool CatalogNumber(const std::string& s,uint32_t& out){
    if(s.empty()||s.size()>10||(s.size()>1&&s[0]=='0'))return false;
    uint64_t n=0;for(char c:s){if(c<'0'||c>'9')return false;n=n*10+unsigned(c-'0');if(n>UINT32_MAX)return false;}out=uint32_t(n);return true;
}
inline bool ParseCatalog(const std::string& bytes,Catalog& out){
    out={};if(bytes.empty()||bytes.size()>16384||bytes.back()!='\n')return false;
    std::vector<std::string> lines;size_t start=0;
    while(start<bytes.size()){const auto end=bytes.find('\n',start);if(end==std::string::npos||lines.size()>=71)return false;lines.push_back(bytes.substr(start,end-start));start=end+1;}
    if(lines.size()<10||lines[0]!="QQT-MW2-CATALOG"||lines[1]!="2")return false;
    Catalog c;c.manifest=lines[2];c.profile=lines[3];c.source=lines[4];c.patchMatrix=lines[5];c.patchCatalog=lines[6];
    for(size_t i=7;i<lines.size();++i){
        std::array<std::string,4> fields{};size_t at=0;
        for(size_t j=0;j<4;++j){auto end=lines[i].find(',',at);if((j<3)==(end==std::string::npos))return false;fields[j]=lines[i].substr(at,end-at);at=end+1;}
        CatalogComponent component;
        if(!CatalogNumber(fields[0],component.id)||!CatalogNumber(fields[1],component.timestamp)||!CatalogNumber(fields[2],component.imageSize))return false;
        component.fileSHA256=fields[3];c.components.push_back(component);
    }
    if(CanonicalCatalog(c)!=bytes)return false;
    out=c;return true;
}
// Digest and signature callbacks are supplied by the BCrypt native adapter.
using CatalogHash=std::string(*)(const std::string&,void*);
using CatalogVerify=bool(*)(const std::string&,const std::array<unsigned char,64>&,void*);
class QualificationToken {
public:
    QualificationToken()=default;
    const std::string& Digest()const{return digest_;}
    bool ValidFor(const QualificationMeasurement& m)const{
        const auto module=m.moduleLifetimeAlive.lock(),patch=m.patchLifetimeAlive.lock();
        const auto issuedModule=lifetime_.lock(),issuedPatch=patchLifetime_.lock();
        return valid_&&module&&patch&&issuedModule&&issuedPatch&&module==issuedModule&&patch==issuedPatch&&
            module->load(std::memory_order_acquire)&&patch->load(std::memory_order_acquire)&&
            m.componentInventoryComplete&&m.moduleLifetimesProved&&m.patchRegistryStable&&m.patchGeneration==patchGeneration_&&
            m.monotonicNow>=issued_&&m.monotonicNow<=expires_&&m.modules==modules_&&m.components==components_&&m.patchCatalogSHA256==patchCatalog_;
    }
    static QualificationToken Verify(const Catalog& c,const std::array<unsigned char,64>& signature,
        const QualificationMeasurement& m,CatalogHash hash,CatalogVerify verify,void* argument) {
        QualificationToken out;const auto bytes=CanonicalCatalog(c);
        const auto module=m.moduleLifetimeAlive.lock(),patch=m.patchLifetimeAlive.lock();
        if(bytes.empty()||!hash||!verify||!module||!patch||!module->load(std::memory_order_acquire)||!patch->load(std::memory_order_acquire)||
            !m.componentInventoryComplete||!m.moduleLifetimesProved||!m.patchRegistryStable||!m.patchGeneration||
            m.components!=c.components||m.patchCatalogSHA256!=c.patchCatalog||m.monotonicNow>UINT64_MAX-30000)return out;
        for(const auto& x:m.modules)if(!x.verified||!x.base||!x.generation)return out;
        if(!verify(bytes,signature,argument))return out;
        auto digest=hash(bytes,argument);if(!LowerHex(digest,64)||digest==zeroDigest)return out;
        if(!module->load(std::memory_order_acquire)||!patch->load(std::memory_order_acquire))return out;
        out.digest_=digest;out.modules_=m.modules;out.components_=m.components;out.patchCatalog_=c.patchCatalog;out.lifetime_=m.moduleLifetimeAlive;out.patchLifetime_=m.patchLifetimeAlive;
        out.patchGeneration_=m.patchGeneration;out.issued_=m.monotonicNow;out.expires_=m.monotonicNow+30000;out.valid_=true;return out;
    }
private:
    bool valid_=false;std::string digest_=zeroDigest,patchCatalog_;
    uint64_t patchGeneration_=0,issued_=0,expires_=0;
    std::array<ModuleState,2> modules_{};std::vector<CatalogComponent> components_;
    std::weak_ptr<std::atomic<bool>> lifetime_,patchLifetime_;
};
} // namespace QqtMemoryWindowV2
