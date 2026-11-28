#pragma once
#include <algorithm>
#include <array>
#include <string>
#include <tuple>
#include <vector>
#include "memory_profile_v2.h"
#include "memory_patch_registry_v2.h"

// Exact byte schema for the additional artifact bound by Catalog.patchCatalog.
// A missing export is NEVER silently treated as a passive/no-writer component.
// Root must explicitly review every passive role and every observer closure.
namespace QqtMemoryWindowV2 {
namespace PatchRegistry=QqtMemoryPatchRegistryV2;
inline constexpr size_t maxPatchRoleBytes=131072;
struct PatchComponentRole {
    uint32_t id=0,observerABI=0;
    // observerABI==2: exact compiled writer-closure declaration digest.
    // observerABI==0: Root's explicit passive-component review digest.
    std::string reviewSHA256;
};
struct PatchRoles {
    std::vector<PatchComponentRole> components;
    std::vector<PatchRegistry::WriterPolicy> writers;
};
inline auto PatchPolicyKey(const PatchRegistry::WriterPolicy& p){
    return std::make_tuple(p.component,p.writer,static_cast<uint32_t>(p.kind),p.module,p.rva,p.width);
}
inline std::string CanonicalPatchRoles(const PatchRoles& roles,const Catalog& catalog){
    if(CanonicalCatalog(catalog).empty()||roles.components.size()!=catalog.components.size()||
       roles.writers.empty()||roles.writers.size()>PatchRegistry::maxWriters)return {};
    std::string out="QQT-MW2-PATCH-ROLES\n1\n"+catalog.manifest+'\n'+catalog.profile+'\n'+catalog.source+'\n'+catalog.patchMatrix+'\n';
    size_t observers=0;
    for(size_t i=0;i<roles.components.size();++i){const auto& role=roles.components[i];
        if(role.id!=catalog.components[i].id||(role.observerABI!=0&&role.observerABI!=2)||
           !LowerHex(role.reviewSHA256,64)||role.reviewSHA256==zeroDigest)return {};
        observers+=role.observerABI==2;
        out+="component,"+std::to_string(role.id)+','+(role.observerABI==2?"observer":"passive")+','+std::to_string(role.observerABI)+','+role.reviewSHA256+'\n';
    }
    if(!observers)return {};
    for(size_t i=0;i<roles.writers.size();++i){const auto& policy=roles.writers[i];
        if(!policy.component||!policy.writer||(i&&!(PatchPolicyKey(roles.writers[i-1])<PatchPolicyKey(policy))))return {};
        const auto owner=std::find_if(roles.components.begin(),roles.components.end(),[&](const PatchComponentRole& x){return x.id==policy.component;});
        if(owner==roles.components.end()||owner->observerABI!=2)return {};
        const auto module=std::find_if(catalog.components.begin(),catalog.components.end(),[&](const CatalogComponent& x){return x.id==policy.module;});
        switch(policy.kind){
        case PatchRegistry::TargetKind::ImageRange:
            if(module==catalog.components.end()||!PatchRegistry::RangeInside(policy.rva,policy.width,0,module->imageSize)||
               PatchRegistry::IntersectsProtected(policy.module,policy.rva,policy.width))return {};
            break;
        case PatchRegistry::TargetKind::NonExecutableImage:
            if(module==catalog.components.end()||policy.rva||policy.width)return {};
            break;
        case PatchRegistry::TargetKind::OwnedPrivateAllocation:
            if(policy.module||policy.rva||policy.width)return {};
            break;
        default:return {};
        }
        out+="writer,"+std::to_string(policy.component)+','+std::to_string(policy.writer)+','+
            std::to_string(static_cast<uint32_t>(policy.kind))+','+std::to_string(policy.module)+','+
            std::to_string(policy.rva)+','+std::to_string(policy.width)+'\n';
    }
    for(const auto& role:roles.components)if(role.observerABI==2){
        size_t count=0;uint32_t previousWriter=0;
        for(const auto& policy:roles.writers)if(policy.component==role.id&&policy.writer!=previousWriter){
            previousWriter=policy.writer;++count;
        }
        if(!count||count>64)return {};
    }
    return out.size()<=maxPatchRoleBytes?out:std::string{};
}
inline bool ParsePatchRoles(const std::string& bytes,const Catalog& catalog,PatchRoles& out){
    out={};if(bytes.empty()||bytes.size()>maxPatchRoleBytes||bytes.back()!='\n')return false;
    std::vector<std::string> lines;size_t start=0;
    while(start<bytes.size()){
        const auto end=bytes.find('\n',start);if(end==std::string::npos||lines.size()>=6+64+PatchRegistry::maxWriters)return false;
        lines.push_back(bytes.substr(start,end-start));start=end+1;
    }
    if(lines.size()<10||lines[0]!="QQT-MW2-PATCH-ROLES"||lines[1]!="1"||lines[2]!=catalog.manifest||
       lines[3]!=catalog.profile||lines[4]!=catalog.source||lines[5]!=catalog.patchMatrix)return false;
    PatchRoles parsed;bool policies=false;
    for(size_t i=6;i<lines.size();++i){std::vector<std::string> fields;size_t at=0;
        for(;;){const auto end=lines[i].find(',',at);fields.push_back(lines[i].substr(at,end-at));if(end==std::string::npos)break;at=end+1;if(fields.size()>7)return false;}
        if(fields.size()==5&&fields[0]=="component"&&!policies){
            PatchComponentRole role;if(!CatalogNumber(fields[1],role.id)||!CatalogNumber(fields[3],role.observerABI)||
               !((fields[2]=="observer"&&role.observerABI==2)||(fields[2]=="passive"&&role.observerABI==0)))return false;
            role.reviewSHA256=fields[4];parsed.components.push_back(role);
        }else if(fields.size()==7&&fields[0]=="writer"){
            policies=true;PatchRegistry::WriterPolicy policy;uint32_t kind=0;
            if(!CatalogNumber(fields[1],policy.component)||!CatalogNumber(fields[2],policy.writer)||!CatalogNumber(fields[3],kind)||
               !CatalogNumber(fields[4],policy.module)||!CatalogNumber(fields[5],policy.rva)||!CatalogNumber(fields[6],policy.width))return false;
            policy.kind=static_cast<PatchRegistry::TargetKind>(kind);parsed.writers.push_back(policy);
        }else return false;
    }
    if(CanonicalPatchRoles(parsed,catalog)!=bytes)return false;
    out=std::move(parsed);return true;
}
inline std::vector<uint32_t> PatchRoleWriters(const PatchRoles& roles,uint32_t component){
    std::vector<uint32_t> result;
    for(const auto& policy:roles.writers)if(policy.component==component&&(result.empty()||result.back()!=policy.writer))result.push_back(policy.writer);
    return result;
}
inline bool RegistryDefinition(const PatchRoles& roles,const Catalog& catalog,uint64_t generation,PatchRegistry::CatalogDefinition& out){
    out={};if(!generation||CanonicalPatchRoles(roles,catalog).empty()||!PatchRegistry::ReadDigest(catalog.patchCatalog.c_str(),out.catalogSHA256))return false;
    out.ownerGeneration=generation;
    for(size_t i=0;i<roles.components.size();++i)if(roles.components[i].observerABI==2){
        auto& c=out.components[out.componentCount++];c.id=roles.components[i].id;
        if(!PatchRegistry::ReadDigest(catalog.components[i].fileSHA256.c_str(),c.imageSHA256)||
           !PatchRegistry::ReadDigest(roles.components[i].reviewSHA256.c_str(),c.writerCoverageSHA256))return false;
    }
    out.writerCount=roles.writers.size();for(size_t i=0;i<out.writerCount;++i)out.writers[i]=roles.writers[i];return true;
}
} // namespace QqtMemoryWindowV2
