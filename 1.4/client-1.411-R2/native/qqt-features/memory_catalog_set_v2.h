#pragma once
#include <algorithm>
#include <array>
#include <cstdint>
#include <string>
#include <utility>
#include <vector>
#include "memory_profile_v2.h"

// Complete public catalogs, never optional modules or learned baselines. This
// pure parser/selection layer performs no file IO, signature approval or sample.
namespace QqtMemoryWindowV2 {
inline constexpr size_t maxCatalogSetVariants=8,maxCatalogSetBytes=16384;
inline constexpr size_t maxCatalogArtifactBytes=16384,maxCatalogSetRoleBytes=131072;
inline constexpr uint64_t maxCatalogSetPublicBytes=2097152;
struct CatalogSetVariant {
    std::string id,catalogSHA256,signatureSHA256,rolesSHA256;
    uint32_t catalogBytes=0,rolesBytes=0;
};
struct CatalogSet {
    std::string releaseID,compositionSHA256,manifest,profile;
    uint32_t generation=0;
    std::vector<CatalogSetVariant> variants;
};
inline bool CatalogSetID(const std::string& value,size_t maximum){
    if(value.empty()||value.size()>maximum)return false;
    const auto first=[](char c){return (c>='a'&&c<='z')||(c>='0'&&c<='9');};
    if(!first(value[0]))return false;
    for(char c:value)if(!first(c)&&c!='_'&&c!='-')return false;
    return true;
}
inline bool CatalogSetDigest(const std::string& value){return LowerHex(value,64)&&value!=zeroDigest;}
inline std::string CanonicalCatalogSet(const CatalogSet& set){
    if(!CatalogSetID(set.releaseID,48)||!set.generation||!CatalogSetDigest(set.compositionSHA256)||
       set.manifest!=manifestSHA256||set.profile!=profileSHA256||
       set.variants.empty()||set.variants.size()>maxCatalogSetVariants)return {};
    std::string out="QQT-MW2-CATALOG-SET\n1\n"+set.releaseID+'\n'+std::to_string(set.generation)+'\n'+
        set.compositionSHA256+'\n'+set.manifest+'\n'+set.profile+'\n'+std::to_string(set.variants.size())+'\n';
    uint64_t total=64;std::string previous;
    std::vector<std::string> catalogDigests;
    for(const auto& variant:set.variants){
        if(!CatalogSetID(variant.id,32)||(!previous.empty()&&!(previous<variant.id))||
           !CatalogSetDigest(variant.catalogSHA256)||!CatalogSetDigest(variant.signatureSHA256)||!CatalogSetDigest(variant.rolesSHA256)||
           !variant.catalogBytes||variant.catalogBytes>maxCatalogArtifactBytes||
           !variant.rolesBytes||variant.rolesBytes>maxCatalogSetRoleBytes||
           std::find(catalogDigests.begin(),catalogDigests.end(),variant.catalogSHA256)!=catalogDigests.end())return {};
        previous=variant.id;catalogDigests.push_back(variant.catalogSHA256);
        total+=uint64_t(variant.catalogBytes)+64+variant.rolesBytes;
        if(total>maxCatalogSetPublicBytes)return {};
        out+=variant.id+','+variant.catalogSHA256+','+std::to_string(variant.catalogBytes)+','+
            variant.signatureSHA256+','+variant.rolesSHA256+','+std::to_string(variant.rolesBytes)+'\n';
    }
    if(out.size()>maxCatalogSetBytes||total+out.size()>maxCatalogSetPublicBytes)return {};
    return out;
}
inline bool ParseCatalogSet(const std::string& bytes,CatalogSet& out){
    out={};if(bytes.empty()||bytes.size()>maxCatalogSetBytes||bytes.back()!='\n')return false;
    for(unsigned char c:bytes)if(c!='\n'&&(c<32||c>126))return false;
    std::vector<std::string> lines;size_t start=0;
    while(start<bytes.size()){
        const auto end=bytes.find('\n',start);
        if(end==std::string::npos||lines.size()>=8+maxCatalogSetVariants)return false;
        lines.push_back(bytes.substr(start,end-start));start=end+1;
    }
    if(lines.size()<9||lines[0]!="QQT-MW2-CATALOG-SET"||lines[1]!="1")return false;
    CatalogSet parsed;parsed.releaseID=lines[2];parsed.compositionSHA256=lines[4];parsed.manifest=lines[5];parsed.profile=lines[6];
    uint32_t count=0;
    if(!CatalogNumber(lines[3],parsed.generation)||!parsed.generation||!CatalogNumber(lines[7],count)||
       !count||count>maxCatalogSetVariants||lines.size()!=8+count)return false;
    for(size_t i=8;i<lines.size();++i){
        std::array<std::string,6> fields{};size_t at=0;
        for(size_t field=0;field<fields.size();++field){
            const auto end=lines[i].find(',',at);
            if((field+1<fields.size())==(end==std::string::npos))return false;
            fields[field]=lines[i].substr(at,end-at);at=end+1;
        }
        CatalogSetVariant variant;variant.id=fields[0];variant.catalogSHA256=fields[1];variant.signatureSHA256=fields[3];variant.rolesSHA256=fields[4];
        if(!CatalogNumber(fields[2],variant.catalogBytes)||!CatalogNumber(fields[5],variant.rolesBytes))return false;
        parsed.variants.push_back(std::move(variant));
    }
    if(CanonicalCatalogSet(parsed)!=bytes)return false;
    out=std::move(parsed);return true;
}
inline std::string CatalogSetLeaf(const std::string& id,const std::string& suffix){
    if(!CatalogSetID(id,32)||(suffix!=".catalog"&&suffix!=".catalog.sig"&&suffix!=".patch-roles"))return {};
    return "qqt-memory-v2-"+id+suffix;
}
inline bool CatalogPublicLeaf(const std::string& name){
    if(name=="qqt-memory-v2.catalog-set"||name=="qqt-memory-v2.catalog-set.sig"||
       name=="qqt-memory-v2.catalog"||name=="qqt-memory-v2.catalog.sig"||name=="qqt-memory-v2.patch-roles")return true;
    constexpr char prefix[]="qqt-memory-v2-";
    if(name.compare(0,sizeof(prefix)-1,prefix)!=0)return false;
    for(const char* suffix:{".catalog.sig",".patch-roles",".catalog"}){
        const std::string ending=suffix;
        if(name.size()>sizeof(prefix)-1+ending.size()&&name.compare(name.size()-ending.size(),ending.size(),ending)==0)
            return CatalogSetID(name.substr(sizeof(prefix)-1,name.size()-(sizeof(prefix)-1)-ending.size()),32);
    }
    return false;
}
// This state belongs to one source lifetime. Configure may raise the immutable
// floor but never clear a previously accepted generation/index identity.
class CatalogSetRollback {
public:
    void RaiseMinimum(uint32_t floor){if(floor>minimum_)minimum_=floor;}
    uint32_t Minimum()const{return minimum_;}
    uint32_t Highest()const{return highest_;}
    const std::string& AcceptedDigest()const{return acceptedDigest_;}
    bool EverAccepted()const{return highest_!=0;}
    bool LegacyAllowed()const{return minimum_==0&&!EverAccepted();}
    bool CanAccept(uint32_t generation,const std::string& digest)const{
        return generation&&CatalogSetDigest(digest)&&generation>=minimum_&&generation>=highest_&&
            (generation!=highest_||acceptedDigest_==digest);
    }
    bool AcceptVerified(uint32_t generation,const std::string& digest){
        if(!CanAccept(generation,digest))return false;
        // Caller reaches this only after exact index signature and ALL listed
        // catalog/signature/role files pass, even when inventory has no match.
        acceptedDigest_=digest;highest_=generation;return true;
    }
private:
    uint32_t minimum_=0,highest_=0;std::string acceptedDigest_;
};
struct MeasuredCatalogImage {
    uintptr_t handle=0;uint32_t timestamp=0,imageSize=0;std::string fileSHA256;
};
struct FixedCatalogImages {uintptr_t main=0,section=0,sampler=0;};
inline bool CatalogInventoryMapping(const Catalog& catalog,const std::vector<MeasuredCatalogImage>& measured,
    const FixedCatalogImages& fixed,std::vector<uint32_t>& ids){
    ids.clear();
    if(CanonicalCatalog(catalog).empty()||measured.size()!=catalog.components.size()||
       !fixed.main||!fixed.section||!fixed.sampler||fixed.main==fixed.section||fixed.main==fixed.sampler||fixed.section==fixed.sampler)return false;
    std::vector<bool> found(catalog.components.size(),false);std::vector<uintptr_t> handles;
    for(const auto& image:measured){
        if(!image.handle||!image.imageSize||!CatalogSetDigest(image.fileSHA256)||
           std::find(handles.begin(),handles.end(),image.handle)!=handles.end()){ids.clear();return false;}
        handles.push_back(image.handle);
        const uint32_t required=image.handle==fixed.main?1:(image.handle==fixed.section?2:(image.handle==fixed.sampler?3:0));
        size_t match=catalog.components.size(),matches=0;
        for(size_t i=0;i<catalog.components.size();++i){
            const auto& component=catalog.components[i];
            if(found[i]||(required?component.id!=required:component.id<=3))continue;
            if(component.fileSHA256==image.fileSHA256&&component.timestamp==image.timestamp&&component.imageSize==image.imageSize){match=i;++matches;}
        }
        // No greedy first-match assignment: identical extra component facts
        // cannot be attributed to two independently numbered roles safely.
        if(matches!=1){ids.clear();return false;}
        found[match]=true;ids.push_back(catalog.components[match].id);
    }
    if(std::find(found.begin(),found.end(),false)!=found.end()){ids.clear();return false;}
    return true;
}
inline bool SelectUniqueCatalog(const std::vector<Catalog>& variants,const std::vector<MeasuredCatalogImage>& measured,
    const FixedCatalogImages& fixed,size_t& selected,std::vector<uint32_t>& ids){
    selected=variants.size();ids.clear();if(variants.empty()||variants.size()>maxCatalogSetVariants)return false;
    size_t matches=0;
    for(size_t i=0;i<variants.size();++i){std::vector<uint32_t> mapped;
        if(CatalogInventoryMapping(variants[i],measured,fixed,mapped)){++matches;selected=i;ids=std::move(mapped);}
    }
    if(matches!=1){selected=variants.size();ids.clear();return false;}
    return true;
}
} // namespace QqtMemoryWindowV2
