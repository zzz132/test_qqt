#include "memory_catalog_set_v2.h"
#include "public_index_fixtures.h"
#include <cstdlib>
#include <iostream>
#include <sstream>

// Portable inert contract fixture. These are public text/fact labels only;
// there is no file hash, signature, PE, loader, process, patch or qualification.
using namespace QqtMemoryWindowV2;
namespace {
unsigned checks=0,failures=0;
void Check(bool ok,const std::string& name){
    ++checks;
    if(!ok){++failures;std::cerr<<"FAIL "<<name<<'\n';}
}
std::string Digest(unsigned value){
    static constexpr char hex[]="0123456789abcdef";
    std::string result(64,'0');
    for(size_t i=0;i<8;++i){result[63-i]=hex[value&15];value>>=4;}
    return result;
}
CatalogSet Set(size_t count=2){
    CatalogSet result;result.releaseID="qqt-1_2-s03";result.generation=7;
    result.compositionSHA256=Digest(100);result.manifest=manifestSHA256;result.profile=profileSHA256;
    for(size_t i=0;i<count;++i){
        CatalogSetVariant v;v.id="phase-"+std::string(1,char('a'+i));
        v.catalogSHA256=Digest(unsigned(i+1));v.signatureSHA256=Digest(unsigned(i+20));
        v.rolesSHA256=Digest(50);v.catalogBytes=641;v.rolesBytes=626;
        result.variants.push_back(std::move(v));
    }
    return result;
}
std::vector<std::string> Lines(const std::string& input){
    std::vector<std::string> result;std::istringstream stream(input);std::string line;
    while(std::getline(stream,line))result.push_back(line);
    return result;
}
std::string Join(const std::vector<std::string>& lines){
    std::string result;
    for(const auto& line:lines)result+=line+'\n';
    return result;
}
std::string WithLine(const std::string& input,size_t line,const std::string& replacement){
    auto lines=Lines(input);lines.at(line)=replacement;return Join(lines);
}
std::string WithField(const std::string& input,size_t row,size_t field,const std::string& replacement){
    auto lines=Lines(input);std::vector<std::string> fields;
    std::istringstream stream(lines.at(8+row));std::string value;
    while(std::getline(stream,value,','))fields.push_back(value);
    fields.at(field)=replacement;lines[8+row].clear();
    for(size_t i=0;i<fields.size();++i){if(i)lines[8+row]+=',';lines[8+row]+=fields[i];}
    return Join(lines);
}
void Reject(const std::string& bytes,const std::string& name){
    CatalogSet out=Set();
    Check(!ParseCatalogSet(bytes,out),name);
    Check(!out.generation&&out.variants.empty()&&out.releaseID.empty(),name+" clears output");
}
void TextContract(){
    const auto base=CanonicalCatalogSet(Set());CatalogSet parsed;
    Check(!base.empty(),"author canonical positive");
    Check(ParseCatalogSet(base,parsed),"author parse positive");
    Check(CanonicalCatalogSet(parsed)==base,"author exact roundtrip");
    for(size_t count=1;count<=8;++count){
        const auto bytes=CanonicalCatalogSet(Set(count));
        Check(ParseCatalogSet(bytes,parsed)&&parsed.variants.size()==count,"bounded count "+std::to_string(count));
    }
    Check(CanonicalCatalogSet(Set(0)).empty(),"zero variants rejected");
    Check(CanonicalCatalogSet(Set(9)).empty(),"nine variants rejected");
    auto edge=Set(8);edge.generation=UINT32_MAX;edge.releaseID=std::string(48,'r');
    for(size_t i=0;i<edge.variants.size();++i){
        edge.variants[i].id=std::string(31,'v')+char('a'+i);
        edge.variants[i].catalogBytes=16384;edge.variants[i].rolesBytes=131072;
    }
    const auto edgeBytes=CanonicalCatalogSet(edge);
    Check(ParseCatalogSet(edgeBytes,parsed)&&parsed.generation==UINT32_MAX,"all individual upper bounds");
    uint64_t total=edgeBytes.size()+64;
    for(const auto& v:edge.variants)total+=uint64_t(v.catalogBytes)+64+v.rolesBytes;
    Check(total<=maxCatalogSetPublicBytes,"eight maximum leaves retain explicit total budget");
    edge.releaseID.push_back('r');Check(CanonicalCatalogSet(edge).empty(),"release over 48");
    edge=Set();edge.variants[0].id=std::string(33,'a');Check(CanonicalCatalogSet(edge).empty(),"variant over 32");
    edge=Set();edge.generation=0;Check(CanonicalCatalogSet(edge).empty(),"canonical zero generation");
    edge=Set();edge.variants[0].catalogBytes=16385;Check(CanonicalCatalogSet(edge).empty(),"catalog over 16384");
    edge=Set();edge.variants[0].rolesBytes=131073;Check(CanonicalCatalogSet(edge).empty(),"roles over 131072");

    Reject({},"empty");Reject(base.substr(0,base.size()-1),"missing final LF");
    Reject(base+'\n',"extra blank line");Reject("\xef\xbb\xbf"+base,"BOM");
    std::string crlf;
    for(char c:base){if(c=='\n')crlf+='\r';crlf+=c;}
    Reject(crlf,"CRLF");Reject(base+"trailing","trailing bytes");
    Reject(std::string(16385,'a'),"index byte limit");
    auto nul=base;nul[3]='\0';Reject(nul,"NUL");
    auto high=base;high[4]=char(0x80);Reject(high,"non ASCII");
    Reject(WithLine(base,0,"QQT-MW2-CATALOG"),"wrong magic");
    Reject(WithLine(base,1,"2"),"wrong index schema");
    Reject(WithLine(base,2,"Phase-a"),"release uppercase");
    Reject(WithLine(base,2,"_phase-a"),"release first punctuation");
    Reject(WithLine(base,2,"phase/a"),"release path");
    Reject(WithLine(base,2,"phase a"),"release whitespace");
    for(const auto* value:{"0","07","+7","-7"," 7","7 ","4294967296","99999999999"})
        Reject(WithLine(base,3,value),std::string("generation ")+value);
    Reject(WithLine(base,4,zeroDigest),"zero composition");
    Reject(WithLine(base,4,std::string(64,'A')),"uppercase composition");
    Reject(WithLine(base,5,Digest(89)),"wrong manifest");
    Reject(WithLine(base,6,Digest(90)),"wrong profile");
    for(const auto* value:{"0","1","3","9","02","+2"})
        Reject(WithLine(base,7,value),std::string("count ")+value);
    Reject(WithField(base,0,0,"../phase-a"),"variant traversal");
    Reject(WithField(base,0,0,"phase.a"),"variant dot");
    Reject(WithField(base,0,0,"phase\\a"),"variant backslash");
    Reject(WithField(base,0,0,"phase:a"),"variant stream");
    Reject(WithField(base,0,0,"phase a"),"variant space");
    Reject(WithField(base,0,0,"Phase-a"),"variant uppercase");
    Reject(WithField(base,0,0,"_phase"),"variant leading underscore");
    Reject(WithField(base,0,0,"phase-b"),"duplicate id");
    auto lines=Lines(base);std::swap(lines[8],lines[9]);Reject(Join(lines),"unsorted ids");
    Reject(WithField(base,1,1,Set().variants[0].catalogSHA256),"duplicate catalog digest");
    for(size_t field:{size_t(1),size_t(3),size_t(4)}){
        Reject(WithField(base,0,field,zeroDigest),"zero row digest "+std::to_string(field));
        Reject(WithField(base,0,field,std::string(64,'A')),"uppercase row digest "+std::to_string(field));
        Reject(WithField(base,0,field,std::string(63,'a')),"short row digest "+std::to_string(field));
    }
    for(size_t field:{size_t(2),size_t(5)}){
        for(const auto* value:{"0","01","+1"," 1","4294967296"})
            Reject(WithField(base,0,field,value),"row decimal "+std::to_string(field)+':'+value);
    }
    Reject(WithField(base,0,2,"16385"),"oversize catalog row");
    Reject(WithField(base,0,5,"131073"),"oversize roles row");
    lines=Lines(base);lines[8]+=",extra";Reject(Join(lines),"extra CSV field");
    lines=Lines(base);lines[8]=lines[8].substr(0,lines[8].find_last_of(','));Reject(Join(lines),"missing CSV field");
    lines=Lines(base);lines[8]+=',';Reject(Join(lines),"empty trailing CSV field");

    Check(ParseCatalogSet(publicIndexValid,parsed)&&parsed.variants.size()==publicIndexExpectedVariants,"independent Python text positive");
    Check(CanonicalCatalogSet(parsed)==publicIndexValid,"independent Python exact canonical roundtrip");
    for(const auto& fixture:publicIndexNegatives)Reject(fixture.bytes,std::string("independent Python ")+fixture.name);
}
void Paths(){
    for(const auto* name:{"qqt-memory-v2.catalog-set","qqt-memory-v2.catalog-set.sig","qqt-memory-v2.catalog",
        "qqt-memory-v2.catalog.sig","qqt-memory-v2.patch-roles","qqt-memory-v2-phase-a.catalog",
        "qqt-memory-v2-phase-a.catalog.sig","qqt-memory-v2-phase-a.patch-roles"})Check(CatalogPublicLeaf(name),std::string("fixed leaf ")+name);
    for(const auto* name:{"../qqt-memory-v2.catalog-set","C:\\qqt-memory-v2.catalog-set","qqt-memory-v2.catalog-set/extra",
        "qqt-memory-v2-../phase.catalog","qqt-memory-v2-.catalog","qqt-memory-v2-phase.catalog:stream",
        "qqt-memory-v2-phase.catalog ","qqt-memory-v2-phase.catalog.","qqt-memory-v2-phase.CATALOG",
        "qqt-memory-v2-phase.catalog.sig.bak","qqt-memory-v2-phase/index.catalog"})Check(!CatalogPublicLeaf(name),std::string("reject leaf ")+name);
    Check(CatalogSetLeaf("phase-a",".catalog.sig")=="qqt-memory-v2-phase-a.catalog.sig","derived fixed signature leaf");
    Check(CatalogSetLeaf("../phase-a",".catalog").empty(),"derive rejects path id");
    Check(CatalogSetLeaf("phase-a",".other").empty(),"derive rejects suffix");
}
void Rollback(){
    const auto a=Digest(71),b=Digest(72);CatalogSetRollback state;
    Check(state.LegacyAllowed()&&!state.EverAccepted(),"fresh explicit legacy");
    Check(state.CanAccept(7,a)&&!state.EverAccepted(),"checking unaccepted set does not latch");
    Check(!state.AcceptVerified(0,a)&&state.LegacyAllowed(),"zero generation does not latch");
    Check(!state.AcceptVerified(7,zeroDigest)&&state.LegacyAllowed(),"invalid digest does not latch");
    Check(state.AcceptVerified(7,a),"complete verified set latch");
    Check(state.Highest()==7&&state.AcceptedDigest()==a&&!state.LegacyAllowed(),"accepted set prevents later legacy");
    Check(state.AcceptVerified(7,a),"exact same generation identity allowed");
    Check(!state.CanAccept(7,b)&&!state.AcceptVerified(7,b),"same generation other digest rejected");
    Check(!state.AcceptVerified(6,a),"lower signed generation rejected");
    state.RaiseMinimum(0);Check(state.Highest()==7&&!state.LegacyAllowed(),"zero Configure floor cannot clear latch");
    state.RaiseMinimum(9);Check(!state.CanAccept(8,b)&&state.Minimum()==9,"positive floor higher than latch");
    state.RaiseMinimum(3);Check(state.Minimum()==9,"lower Configure floor cannot lower minimum");
    Check(state.AcceptVerified(9,b)&&state.Highest()==9,"newer complete identity accepted");
    CatalogSetRollback emptyWithFloor;emptyWithFloor.RaiseMinimum(1);
    Check(!emptyWithFloor.LegacyAllowed()&&!emptyWithFloor.CanAccept(0,a),"positive immutable floor requires new format");
    CatalogSetRollback max;Check(max.AcceptVerified(UINT32_MAX,a),"last generation accepted");
    Check(!max.AcceptVerified(1,a)&&!max.AcceptVerified(UINT32_MAX,b),"no uint32 generation wrap");
}
Catalog CatalogData(size_t count=5){
    Catalog result;result.manifest=manifestSHA256;result.profile=profileSHA256;result.source=sourceCommit;
    result.patchMatrix=legalWriteMatrixSHA256;result.patchCatalog=Digest(80);
    result.components.push_back({1,1423136074u,14041088u,"dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68"});
    result.components.push_back({2,1380785114u,528384u,"bf63b0c613b7da85bbbebddcf80fd7b34f3eb8d72aa74b3f57f028af3d970272"});
    for(size_t i=3;i<=count;++i)result.components.push_back({uint32_t(i),uint32_t(1000+i),uint32_t(4096*i),Digest(unsigned(100+i))});
    return result;
}
std::vector<MeasuredCatalogImage> Labels(const Catalog& catalog){
    std::vector<MeasuredCatalogImage> result;
    for(const auto& c:catalog.components)result.push_back({uintptr_t(c.id)*0x1000,c.timestamp,c.imageSize,c.fileSHA256});
    return result;
}
void Inventory(){
    const auto catalog=CatalogData();const auto measured=Labels(catalog);const FixedCatalogImages fixed{0x1000,0x2000,0x3000};
    std::vector<uint32_t> ids;
    Check(!CanonicalCatalog(catalog).empty(),"declared public baseline facts are canonical text");
    Check(CatalogInventoryMapping(catalog,measured,fixed,ids)&&ids==std::vector<uint32_t>({1,2,3,4,5}),"complete labelled inventory");
    auto permuted=measured;std::reverse(permuted.begin(),permuted.end());
    Check(CatalogInventoryMapping(catalog,permuted,fixed,ids)&&ids==std::vector<uint32_t>({5,4,3,2,1}),"enumeration order not component identity");
    auto changed=measured;changed.pop_back();Check(!CatalogInventoryMapping(catalog,changed,fixed,ids)&&ids.empty(),"missing module");
    changed=measured;changed.push_back({0x6000,1,4096,Digest(900)});Check(!CatalogInventoryMapping(catalog,changed,fixed,ids),"extra module");
    changed=measured;changed[4].fileSHA256=Digest(999);Check(!CatalogInventoryMapping(catalog,changed,fixed,ids),"another normal OS version is unqualified");
    changed=measured;changed[4].timestamp++;Check(!CatalogInventoryMapping(catalog,changed,fixed,ids),"timestamp mismatch");
    changed=measured;changed[4].imageSize++;Check(!CatalogInventoryMapping(catalog,changed,fixed,ids),"size mismatch");
    changed=measured;changed[4].handle=changed[3].handle;Check(!CatalogInventoryMapping(catalog,changed,fixed,ids),"duplicate module handle");
    changed=measured;changed[4].handle=0;Check(!CatalogInventoryMapping(catalog,changed,fixed,ids),"null handle");
    changed=measured;changed[4].fileSHA256=zeroDigest;Check(!CatalogInventoryMapping(catalog,changed,fixed,ids),"uncompleted measurement");
    Check(!CatalogInventoryMapping(catalog,measured,{0x2000,0x1000,0x3000},ids),"main and section cannot swap");
    Check(!CatalogInventoryMapping(catalog,measured,{0x1000,0x2000,0x4000},ids),"sampler cannot bind different image");
    Check(!CatalogInventoryMapping(catalog,measured,{0x1000,0x2000,0x2000},ids),"fixed roles cannot alias");
    Check(!CatalogInventoryMapping(catalog,measured,{0x1000,0x2000,0},ids),"sampler unknown");
    auto ambiguous=catalog;ambiguous.components[4].timestamp=ambiguous.components[3].timestamp;
    ambiguous.components[4].imageSize=ambiguous.components[3].imageSize;ambiguous.components[4].fileSHA256=ambiguous.components[3].fileSHA256;
    Check(!CatalogInventoryMapping(ambiguous,Labels(ambiguous),fixed,ids),"duplicate extra facts have no greedy role assignment");
    auto large=CatalogData(64);Check(CatalogInventoryMapping(large,Labels(large),fixed,ids)&&ids.size()==64,"maximum complete 64 component set");
    large=CatalogData(65);Check(!CatalogInventoryMapping(large,Labels(large),fixed,ids),"65 components reject without truncation");
    auto foreign=catalog;foreign.components[4].fileSHA256=Digest(990);size_t selected=99;
    Check(SelectUniqueCatalog({foreign,catalog},measured,fixed,selected,ids)&&selected==1,"second complete variant selected");
    Check(!SelectUniqueCatalog({foreign},measured,fixed,selected,ids)&&selected==1&&ids.empty(),"zero exact variants health");
    auto sameComponents=catalog;sameComponents.patchCatalog=Digest(81);
    Check(!SelectUniqueCatalog({catalog,sameComponents},measured,fixed,selected,ids)&&selected==2&&ids.empty(),"two complete matches reject even different policy digest");
    Check(!SelectUniqueCatalog({},measured,fixed,selected,ids),"no variants");
    std::vector<Catalog> variants(9,foreign);variants[8]=catalog;
    Check(!SelectUniqueCatalog(variants,measured,fixed,selected,ids),"selection cannot exceed eight");
    variants.resize(8);variants[7]=catalog;
    Check(SelectUniqueCatalog(variants,measured,fixed,selected,ids)&&selected==7,"eighth full variant selected");
    // Inputs are reused by const reference; no additional file hashing or first
    // read learning can occur in this pure selection routine.
    Check(measured[4].fileSHA256==catalog.components[4].fileSHA256&&measured.size()==5,"one measured input preserved");
}
}
int main(int argc,char**){
    if(argc!=1)return 2;
    TextContract();Paths();Rollback();Inventory();
    std::cout<<"A13 portable catalog-set text, selection and rollback: "<<checks<<" checks / "<<failures<<" failures\n";
    std::cout<<"PUBLIC_METADATA_LABELS_ONLY; NO_SIGNATURE_NO_PE_NO_WIN32_NO_QUALIFICATION\n";
    return failures?23:0;
}
