// Portable text/metadata contract only: no Win32 API, live addresses, game,
// signatures, or observed production qualification. The runtime calls the same
// CanonicalJournalEntry function tested here before its Retired read exemption.
#include "memory_patch_journal_contract_v2.h"
#include <cstdio>
#include <string>

#if defined(QQT_A07_RETIRED_PRE_FIX_PROJECTION)
#include "pre_fix_projection.h"
#endif

namespace {
namespace V2=QqtMemoryWindowV2;
namespace Journal=QqtMemoryPatchObserverV2;
namespace Registry=QqtMemoryPatchRegistryV2;
unsigned checks=0,failures=0;
void Check(bool value,const char* label){
    ++checks;
    if(!value){++failures;std::fprintf(stderr,"FAIL %s\n",label);}
}
V2::Catalog Catalog(){
    V2::Catalog c;
    c.manifest=V2::manifestSHA256;c.profile=V2::profileSHA256;
    c.source=V2::sourceCommit;c.patchMatrix=V2::legalWriteMatrixSHA256;
    c.patchCatalog=std::string(64,'a');
    c.components={{1,1423136074,14041088,"dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68"},
        {2,1380785114,528384,"bf63b0c613b7da85bbbebddcf80fd7b34f3eb8d72aa74b3f57f028af3d970272"},
        {3,17,65536,std::string(64,'3')}};
    return c;
}
Registry::WriterPolicy Policy(uint32_t writer,Registry::TargetKind kind,uint32_t module=0,uint32_t rva=0,uint32_t width=0){
    Registry::WriterPolicy p;p.component=3;p.writer=writer;p.kind=kind;p.module=module;p.rva=rva;p.width=width;return p;
}
V2::PatchRoles Roles(){
    V2::PatchRoles r;
    r.components={{1,0,std::string(64,'1')},{2,0,std::string(64,'2')},{3,2,std::string(64,'3')}};
    r.writers={Policy(7,Registry::TargetKind::ImageRange,1,0x100,16),
        Policy(7,Registry::TargetKind::NonExecutableImage,1),
        Policy(7,Registry::TargetKind::OwnedPrivateAllocation),
        Policy(8,Registry::TargetKind::OwnedPrivateAllocation)};
    return r;
}
bool Entry(const Journal::Entry& entry,const Journal::Snapshot& state,const Journal::Api& api,
    const V2::PatchRoles& roles,uint32_t component=3){
#if defined(QQT_A07_RETIRED_PRE_FIX_PROJECTION)
    return V2::PreFixRetiredSemanticProjection(entry,state,api,roles,component);
#else
    return V2::CanonicalJournalEntry(entry,state,api,roles,component);
#endif
}
void RoleChecks(){
    const auto catalog=Catalog();const auto roles=Roles();
    const auto canonical=V2::CanonicalPatchRoles(roles,catalog);
    V2::PatchRoles parsed;
    Check(!canonical.empty()&&V2::ParsePatchRoles(canonical,catalog,parsed),"canonical roles parse");
    Check(V2::CanonicalPatchRoles(parsed,catalog)==canonical,"canonical roles byte round trip");
    Check(V2::PatchRoleWriters(parsed,3)==std::vector<uint32_t>({7,8}),"writer clauses yield exact distinct inventory");
    Registry::CatalogDefinition definition;
    Check(V2::RegistryDefinition(parsed,catalog,17,definition)&&definition.componentCount==1&&
        definition.components[0].id==3&&definition.writerCount==4&&definition.ownerGeneration==17,
        "broker definition keeps explicit observer role and policy union");
    Check(!V2::RegistryDefinition(parsed,catalog,0,definition),"zero lease generation rejected");
    auto bad=roles;bad.components.erase(bad.components.begin());
    Check(V2::CanonicalPatchRoles(bad,catalog).empty(),"missing component role rejected");
    bad=roles;bad.components[1]=bad.components[0];
    Check(V2::CanonicalPatchRoles(bad,catalog).empty(),"duplicate component role rejected");
    bad=roles;bad.components[0].reviewSHA256=V2::zeroDigest;
    Check(V2::CanonicalPatchRoles(bad,catalog).empty(),"unreviewed passive role rejected");
    bad=roles;bad.components[2].observerABI=1;
    Check(V2::CanonicalPatchRoles(bad,catalog).empty(),"unknown observer ABI rejected");
    bad=roles;bad.components[2].observerABI=0;
    Check(V2::CanonicalPatchRoles(bad,catalog).empty(),"no observer cannot certify writer closure");
    bad=roles;bad.writers[0].component=1;
    Check(V2::CanonicalPatchRoles(bad,catalog).empty(),"passive component cannot declare writer");
    bad=roles;bad.writers.push_back(bad.writers.back());
    Check(V2::CanonicalPatchRoles(bad,catalog).empty(),"duplicate policy clause rejected");
    bad=roles;std::swap(bad.writers[0],bad.writers[1]);
    Check(V2::CanonicalPatchRoles(bad,catalog).empty(),"noncanonical policy order rejected");
    bad=roles;bad.writers[1].module=91;
    Check(V2::CanonicalPatchRoles(bad,catalog).empty(),"undeclared dynamic target module rejected");
    bad=roles;bad.writers[2].module=1;
    Check(V2::CanonicalPatchRoles(bad,catalog).empty(),"private clause may not carry image target");
    bad=roles;bad.writers[1].width=1;
    Check(V2::CanonicalPatchRoles(bad,catalog).empty(),"dynamic non-executable clause has canonical zero range");
    bad=roles;bad.writers.clear();
    for(uint32_t id=1;id<=65;++id)bad.writers.push_back(Policy(id,Registry::TargetKind::OwnedPrivateAllocation));
    Check(V2::CanonicalPatchRoles(bad,catalog).empty(),"observer distinct writer inventory cannot exceed its fixed ABI capacity");
    for(const auto& window:Registry::protectedWindows){
        bad=roles;bad.writers={Policy(7,Registry::TargetKind::ImageRange,window.module,window.rva,1)};
        Check(V2::CanonicalPatchRoles(bad,catalog).empty(),"signed policy cannot cover first protected instruction byte");
        bad.writers[0].rva=window.rva+window.width-1;
        Check(V2::CanonicalPatchRoles(bad,catalog).empty(),"signed policy cannot cover final protected instruction byte");
    }
    auto reject=[&](const std::string& bytes,const char* label){
        V2::PatchRoles result;result.components.push_back({99,2,std::string(64,'f')});
        Check(!V2::ParsePatchRoles(bytes,catalog,result)&&result.components.empty()&&result.writers.empty(),label);
    };
    reject(canonical.substr(0,canonical.size()-1),"missing final LF rejected and output cleared");
    reject(canonical+'\n',"extra trailing line rejected");
    std::string crlf;
    for(char c:canonical){if(c=='\n')crlf+='\r';crlf+=c;}
    reject(crlf,"CRLF is not canonical role bytes");
    auto replace=[&](const std::string& from,const std::string& to,const char* label){
        auto bytes=canonical;const auto at=bytes.find(from);
        Check(at!=std::string::npos,"negative fixture finds exact source field");
        if(at!=std::string::npos){bytes.replace(at,from.size(),to);reject(bytes,label);}
    };
    replace("component,1,passive,0,","component,01,passive,0,","leading zero component rejected");
    replace("writer,3,7,1,1,256,16","writer,3,+7,1,1,256,16","signed decimal rejected");
    replace("writer,3,7,1,1,256,16","writer,3,4294967296,1,1,256,16","overflow writer rejected");
    replace("writer,3,7,1,1,256,16","writer,3,7,1,1,256,16,extra","extra policy field rejected");
    replace(V2::sourceCommit,std::string(40,'f'),"foreign source provenance rejected");
    reject(canonical+"component,4,passive,0,"+std::string(64,'4')+'\n',"component after policies rejected");
    reject(std::string(V2::maxPatchRoleBytes+1,'x'),"role byte bound enforced");
}
void JournalChecks(){
    const auto roles=Roles();Journal::Api api;api.writerCount=2;api.writerIDs[0]=7;api.writerIDs[1]=8;
    Journal::Snapshot state;state.epoch=10;state.started=state.finished=1;state.ownerCookie=1;
    Journal::Entry e;e.writer=7;e.state=Journal::Retired;e.revision=5;e.observedWrites=1;e.desiredSize=1;e.desired[0]=0x42;
    e.target={0x500004,1,0x500000,64,2,0,0,Journal::Measured|Journal::OwnedPrivate|Journal::NonExecutable,0};
    Check(Entry(e,state,api,roles),"canonical known retired writer accepted without reading target");
    auto changed=e;changed.state=Journal::Applied;
    Check(Entry(changed,state,api,roles),"canonical known applied private writer accepted as recorded facts");
    changed=e;changed.writer=9;
    Check(!Entry(changed,state,api,roles),"retired undeclared API writer rejected");
    auto noPrivate=roles;noPrivate.writers.erase(noPrivate.writers.begin()+2);
    Check(!Entry(e,state,api,noPrivate),"retired known writer without signed private policy rejected");
    changed=e;changed.desired.back()=1;
    Check(!Entry(changed,state,api,roles),"retired noncanonical desired tail rejected");
    changed=e;changed.target.allocationGeneration=0;
    Check(!Entry(changed,state,api,roles),"retired zero allocation generation rejected");
    changed=e;changed.target.allocationGeneration=changed.revision+1;
    Check(!Entry(changed,state,api,roles),"allocation generation cannot occur after recorded write");
    changed=e;changed.target.imageTimestamp=1;
    Check(!Entry(changed,state,api,roles),"retired private target cannot carry image metadata");
    changed=e;changed.target.flags|=Journal::Image;
    Check(!Entry(changed,state,api,roles),"image and private ownership cannot both be true");
    changed=e;changed.target.address=0x100000000ull;
    Check(!Entry(changed,state,api,roles),"x86 target range overflow rejected");
    changed=e;changed.target.width=2;
    Check(!Entry(changed,state,api,roles),"intent width mismatch rejected");
    changed=e;changed.observedWrites=state.started+1;
    Check(!Entry(changed,state,api,roles),"entry count cannot exceed full snapshot starts");
    changed=e;changed.revision=state.epoch+1;
    Check(!Entry(changed,state,api,roles),"entry cannot be newer than snapshot");
    changed=e;changed.reserved=1;
    Check(!Entry(changed,state,api,roles),"entry reserved field rejected");
    changed=e;changed.target.reserved=1;
    Check(!Entry(changed,state,api,roles),"target reserved field rejected");
    changed=e;changed.state=Journal::Uncertain;
    Check(!Entry(changed,state,api,roles),"uncertain recorded write rejected");
    changed=e;changed.state=91;
    Check(!Entry(changed,state,api,roles),"unknown record state rejected");
    auto badApi=api;badApi.writerCount=65;
    Check(!Entry(e,state,badApi,roles),"API range checked before writer lookup");
    changed=e;changed.state=Journal::Applied;changed.target={0x400100,1,0x400000,14041088,0,1423136074,14041088,Journal::Measured|Journal::Image,0};
    Check(Entry(changed,state,api,roles),"canonical applied image facts accepted before actual memory validation");
    changed.state=Journal::Retired;
    Check(!Entry(changed,state,api,roles),"image entry cannot use private retirement exception");
}
}
int main(){
    RoleChecks();JournalChecks();
    std::printf("{\"checks\":%u,\"failures\":%u,\"portable_metadata_only\":true,\"real_Win32_or_game\":false}\n",checks,failures);
    return failures?23:0;
}
