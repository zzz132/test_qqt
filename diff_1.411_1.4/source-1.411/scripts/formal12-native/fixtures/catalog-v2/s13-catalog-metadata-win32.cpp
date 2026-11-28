// Root-only own-process Windows x86 fixture. AUTHOR: NOT_COMPILED / NOT_RUN.
// Real CNG metadata acceptance and strict owned public-artifact reads only.
// No game PE, original module, production key, sample, scope or sanction.
#if !defined(_WIN32) || (!defined(_M_IX86) && !defined(__i386__))
#error This fixture requires the separately approved Windows x86 environment.
#endif
#ifndef WIN32_LEAN_AND_MEAN
#define WIN32_LEAN_AND_MEAN
#endif
#ifndef NOMINMAX
#define NOMINMAX
#endif
#include <windows.h>
#include <bcrypt.h>
#include <cstdio>
#include <stdexcept>
#include "memory_catalog_runtime_v2.h"

static_assert(sizeof(void*)==4,"Use the approved x86 compiler.");
namespace {
namespace V2=QqtMemoryWindowV2;
unsigned checks=0,failures=0;
void Check(bool value,const char* label){
    ++checks;
    if(!value){++failures;std::fprintf(stderr,"FAIL %s\n",label);}
}
void Require(bool value,const char* label){Check(value,label);if(!value)throw std::runtime_error(label);}
std::string Digest(char c){return std::string(64,c);}
bool SameOwnedObject(const BY_HANDLE_FILE_INFORMATION& a,const BY_HANDLE_FILE_INFORMATION& b){
    return a.dwVolumeSerialNumber==b.dwVolumeSerialNumber&&a.nFileIndexHigh==b.nFileIndexHigh&&
        a.nFileIndexLow==b.nFileIndexLow&&CompareFileTime(&a.ftCreationTime,&b.ftCreationTime)==0&&
        !(b.dwFileAttributes&(FILE_ATTRIBUTE_REPARSE_POINT|FILE_ATTRIBUTE_DIRECTORY));
}
// Only successful CREATE_NEW/owned hardlink creations enter this table. Every
// later mutation or deletion verifies the opened object's original identity;
// delete-by-handle cannot accidentally delete a new path replacement.
class OwnedArtifacts {
public:
    explicit OwnedArtifacts(HMODULE self){
        Require(V2::CatalogArtifactDirectory(self,directory),"own fresh local nonreparse directory prerequisite");
        owned_.reserve(32);
    }
    ~OwnedArtifacts(){for(auto& file:owned_)if(file.live)(void)Remove(file.leaf);}
    std::wstring directory;
    std::wstring Path(const std::string& leaf)const{
        std::wstring path;Require(V2::CatalogArtifactPath(directory,leaf,path),"fixed owned artifact path");return path;
    }
    bool Put(const std::string& leaf,const std::string& bytes){
        auto* old=Find(leaf);const bool replace=old&&old->live;
        const auto path=Path(leaf);
        V2::CatalogArtifactHandle file(CreateFileW(path.c_str(),GENERIC_WRITE|FILE_READ_ATTRIBUTES,FILE_SHARE_READ,
            nullptr,replace?OPEN_EXISTING:CREATE_NEW,FILE_FLAG_OPEN_REPARSE_POINT,nullptr));
        if(file.value==INVALID_HANDLE_VALUE)return false;
        BY_HANDLE_FILE_INFORMATION identity{};
        if(GetFileType(file.value)!=FILE_TYPE_DISK||!GetFileInformationByHandle(file.value,&identity)||
           (identity.dwFileAttributes&(FILE_ATTRIBUTE_REPARSE_POINT|FILE_ATTRIBUTE_DIRECTORY))||identity.nNumberOfLinks!=1)return false;
        if(replace&&!SameOwnedObject(old->identity,identity))return false;
        if(!replace){
            if(old){old->identity=identity;old->live=true;}
            else {owned_.push_back({leaf,identity,true});old=&owned_.back();}
        }
        LARGE_INTEGER beginning{};DWORD written=0;
        return SetFilePointerEx(file.value,beginning,nullptr,FILE_BEGIN)&&SetEndOfFile(file.value)&&
            WriteFile(file.value,bytes.data(),DWORD(bytes.size()),&written,nullptr)&&written==bytes.size()&&FlushFileBuffers(file.value);
    }
    bool Remove(const std::string& leaf)noexcept{
        try{
            auto* old=Find(leaf);if(!old||!old->live)return true;
            const auto path=Path(leaf);
            V2::CatalogArtifactHandle file(CreateFileW(path.c_str(),DELETE|FILE_READ_ATTRIBUTES,
                FILE_SHARE_READ|FILE_SHARE_WRITE|FILE_SHARE_DELETE,nullptr,OPEN_EXISTING,FILE_FLAG_OPEN_REPARSE_POINT,nullptr));
            if(file.value==INVALID_HANDLE_VALUE)return false;
            BY_HANDLE_FILE_INFORMATION identity{};
            if(!GetFileInformationByHandle(file.value,&identity)||!SameOwnedObject(old->identity,identity))return false;
            FILE_DISPOSITION_INFO disposition{};disposition.DeleteFile=TRUE;
            if(!SetFileInformationByHandle(file.value,FileDispositionInfo,&disposition,sizeof(disposition)))return false;
            old->live=false;return true;
        }catch(...){return false;}
    }
    bool Link(const std::string& newLeaf,const std::string& sourceLeaf){
        const auto* original=Find(sourceLeaf);if(!original||!original->live||Find(newLeaf))return false;
        const auto source=Path(sourceLeaf),destination=Path(newLeaf);
        V2::CatalogArtifactHandle retained(CreateFileW(source.c_str(),FILE_READ_ATTRIBUTES,
            FILE_SHARE_READ|FILE_SHARE_WRITE|FILE_SHARE_DELETE,nullptr,OPEN_EXISTING,FILE_FLAG_OPEN_REPARSE_POINT,nullptr));
        BY_HANDLE_FILE_INFORMATION identity{};
        if(retained.value==INVALID_HANDLE_VALUE||!GetFileInformationByHandle(retained.value,&identity)||
           !SameOwnedObject(original->identity,identity))return false;
        if(!CreateHardLinkW(destination.c_str(),source.c_str(),nullptr))return false;
        owned_.push_back({newLeaf,identity,true});
        const auto observed=V2::ObserveCatalogArtifact(directory,newLeaf);
        return observed.presence==V2::CatalogArtifactPresence::Rejected&&observed.identity.file.nNumberOfLinks==2&&
            SameOwnedObject(identity,observed.identity.file);
    }
    bool Empty(){
        bool good=true;
        for(auto& entry:owned_)if(entry.live)good=Remove(entry.leaf)&&good;
        return good;
    }
private:
    struct File {std::string leaf;BY_HANDLE_FILE_INFORMATION identity;bool live=false;};
    File* Find(const std::string& leaf){for(auto& item:owned_)if(item.leaf==leaf)return &item;return nullptr;}
    std::vector<File> owned_;
};
// The test generates one temporary process-local P-256 private key handle.
// Only its public blob and signatures are exported. The private key is never
// exported, persisted, supplied by the user or installed as a production anchor.
class TemporarySigningKey {
public:
    V2::CatalogTrustAnchor anchor;
    bool Create(){
        if(BCryptOpenAlgorithmProvider(&algorithm_,BCRYPT_ECDSA_P256_ALGORITHM,nullptr,0)<0||
           BCryptGenerateKeyPair(algorithm_,&key_,256,0)<0||BCryptFinalizeKeyPair(key_,0)<0)return false;
        struct PublicBlob {BCRYPT_ECCKEY_BLOB header;std::array<unsigned char,64> xy;} blob{};
        ULONG size=0;
        if(BCryptExportKey(key_,nullptr,BCRYPT_ECCPUBLIC_BLOB,reinterpret_cast<PUCHAR>(&blob),sizeof(blob),&size,0)<0||
           size!=sizeof(blob)||blob.header.dwMagic!=BCRYPT_ECDSA_PUBLIC_P256_MAGIC||blob.header.cbKey!=32)return false;
        anchor.publicXY=blob.xy;return true;
    }
    std::string Sign(const std::string& bytes){
        std::array<unsigned char,32> digest{};std::array<unsigned char,64> signature{};ULONG size=0;
        Require(V2::CatalogSHA256Raw(bytes,digest),"actual metadata SHA256 for signature");
        Require(BCryptSignHash(key_,nullptr,digest.data(),ULONG(digest.size()),signature.data(),ULONG(signature.size()),&size,0)>=0&&
            size==signature.size(),"actual temporary CNG raw64 signature");
        return std::string(reinterpret_cast<const char*>(signature.data()),signature.size());
    }
    ~TemporarySigningKey(){if(key_)BCryptDestroyKey(key_);if(algorithm_)BCryptCloseAlgorithmProvider(algorithm_,0);}
private:
    BCRYPT_ALG_HANDLE algorithm_=nullptr;BCRYPT_KEY_HANDLE key_=nullptr;
};
struct VariantText {V2::CatalogSetVariant row;std::string catalog,signature,roles;};
VariantText MakeVariant(TemporarySigningKey& signer,const char* id,char samplerLabel){
    V2::Catalog catalog;catalog.manifest=V2::manifestSHA256;catalog.profile=V2::profileSHA256;
    catalog.source=V2::sourceCommit;catalog.patchMatrix=V2::legalWriteMatrixSHA256;catalog.patchCatalog=Digest('a');
    // Declared public metadata labels, NOT observed or loaded original images.
    catalog.components={{1,1423136074u,14041088u,"dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68"},
        {2,1380785114u,528384u,"bf63b0c613b7da85bbbebddcf80fd7b34f3eb8d72aa74b3f57f028af3d970272"},
        {3,123,65536,Digest(samplerLabel)}};
    V2::PatchRoles roles;roles.components={{1,0,Digest('b')},{2,0,Digest('c')},{3,2,Digest('d')}};
    V2::PatchRegistry::WriterPolicy policy;policy.component=3;policy.writer=1;
    policy.kind=V2::PatchRegistry::TargetKind::OwnedPrivateAllocation;roles.writers.push_back(policy);
    VariantText result;result.row.id=id;result.roles=V2::CanonicalPatchRoles(roles,catalog);
    Require(!result.roles.empty(),"canonical public declared role text");
    result.row.rolesSHA256=V2::PatchRoleSHA256(result.roles);catalog.patchCatalog=result.row.rolesSHA256;
    result.catalog=V2::CanonicalCatalog(catalog);Require(!result.catalog.empty(),"canonical public declared catalog text");
    result.signature=signer.Sign(result.catalog);result.row.catalogSHA256=V2::CatalogSHA256(result.catalog,nullptr);
    result.row.signatureSHA256=V2::CatalogSHA256(result.signature,nullptr);
    result.row.catalogBytes=uint32_t(result.catalog.size());result.row.rolesBytes=uint32_t(result.roles.size());return result;
}
void PutVariant(OwnedArtifacts& files,const VariantText& variant){
    Require(files.Put(V2::CatalogSetLeaf(variant.row.id,".catalog"),variant.catalog),"create/update owned variant catalog");
    Require(files.Put(V2::CatalogSetLeaf(variant.row.id,".catalog.sig"),variant.signature),"create/update owned variant signature");
    Require(files.Put(V2::CatalogSetLeaf(variant.row.id,".patch-roles"),variant.roles),"create/update owned variant roles");
}
V2::CatalogSet SetData(const std::vector<VariantText>& variants,uint32_t generation=7){
    V2::CatalogSet set;set.releaseID="own-metadata-only";set.generation=generation;
    set.compositionSHA256=Digest('e');set.manifest=V2::manifestSHA256;set.profile=V2::profileSHA256;
    for(const auto& item:variants)set.variants.push_back(item.row);
    return set;
}
void PutIndex(OwnedArtifacts& files,TemporarySigningKey& key,const V2::CatalogSet& set){
    const auto canonical=V2::CanonicalCatalogSet(set);Require(!canonical.empty(),"canonical own index text");
    Require(files.Put("qqt-memory-v2.catalog-set",canonical),"create/update owned index");
    Require(files.Put("qqt-memory-v2.catalog-set.sig",key.Sign(canonical)),"create/update owned index signature");
}
void RemoveIndex(OwnedArtifacts& files){
    Require(files.Remove("qqt-memory-v2.catalog-set"),"remove only owned index");
    Require(files.Remove("qqt-memory-v2.catalog-set.sig"),"remove only owned index signature");
}
void PutLegacy(OwnedArtifacts& files,const VariantText& variant){
    Require(files.Put("qqt-memory-v2.catalog",variant.catalog),"owned legacy catalog");
    Require(files.Put("qqt-memory-v2.catalog.sig",variant.signature),"owned legacy signature");
    Require(files.Put("qqt-memory-v2.patch-roles",variant.roles),"owned legacy roles");
}
void RemoveLegacy(OwnedArtifacts& files){
    for(const auto* name:{"qqt-memory-v2.catalog","qqt-memory-v2.catalog.sig","qqt-memory-v2.patch-roles"})
        Require(files.Remove(name),"remove only owned legacy leaf");
}
bool Load(HMODULE self,const V2::CatalogTrustAnchor& anchor,V2::CatalogSetRollback& state,
    V2::CatalogArtifactSnapshot& observed,std::shared_ptr<const V2::ApprovedCatalogMetadata>& metadata){
    return V2::LoadApprovedCatalogMetadata(self,anchor,state,observed,metadata);
}
void ReaderChecks(OwnedArtifacts& files){
    const std::string leaf="qqt-memory-v2-reader.catalog";
    Require(files.Put(leaf,"own strict public text\n"),"create own public text");
    std::string read;V2::CatalogArtifactObservation observation;
    Check(V2::ReadCatalogArtifact(files.directory,leaf,16384,0,read,observation)&&read=="own strict public text\n",
        "real strict single-link regular file read");
    Check(observation.presence==V2::CatalogArtifactPresence::Regular&&observation.identity.file.nNumberOfLinks==1,
        "reader returns actual regular identity");
    Check(!V2::ReadCatalogArtifact(files.directory,leaf,64,64,read,observation)&&read.empty(),"exact signature size rejects short file");
    Check(!V2::ReadCatalogArtifact(files.directory,"../qqt-memory-v2-reader.catalog",16384,0,read,observation),"no caller path traversal");
    const auto path=files.Path(leaf);
    {
        V2::CatalogArtifactHandle writer(CreateFileW(path.c_str(),GENERIC_WRITE,
            FILE_SHARE_READ|FILE_SHARE_WRITE|FILE_SHARE_DELETE,nullptr,OPEN_EXISTING,FILE_FLAG_OPEN_REPARSE_POINT,nullptr));
        Require(writer.value!=INVALID_HANDLE_VALUE,"own competing writer handle prerequisite");
        Check(!V2::ReadCatalogArtifact(files.directory,leaf,16384,0,read,observation),"reader refuses existing write sharing");
    }
    Require(files.Link("qqt-memory-v2-reader-alias.catalog",leaf),"actual own two-link prerequisite");
    Check(!V2::ReadCatalogArtifact(files.directory,leaf,16384,0,read,observation)&&observation.presence==V2::CatalogArtifactPresence::Rejected,
        "hardlinked public file is rejected");
    Require(files.Remove("qqt-memory-v2-reader-alias.catalog"),"delete only owned hardlink handle");
    Require(files.Put(leaf,""),"own zero length fixture");
    Check(!V2::ReadCatalogArtifact(files.directory,leaf,16384,0,read,observation),"empty public file rejected");
    Require(files.Put(leaf,std::string(16385,'x')),"own oversized fixture");
    Check(!V2::ReadCatalogArtifact(files.directory,leaf,16384,0,read,observation),"oversized public catalog rejected");
    Require(files.Remove(leaf),"delete only owned reader file");
}
void MetadataChecks(HMODULE self,OwnedArtifacts& files,TemporarySigningKey& signer){
    const std::vector<VariantText> variants{MakeVariant(signer,"phase-a",'1'),MakeVariant(signer,"phase-b",'2')};
    for(const auto& variant:variants)PutVariant(files,variant);
    auto set=SetData(variants);PutIndex(files,signer,set);
    V2::CatalogSetRollback state;V2::CatalogArtifactSnapshot observed;std::shared_ptr<const V2::ApprovedCatalogMetadata> metadata;
    auto anchor=signer.anchor;anchor.minimumCatalogSetGeneration=1;
    Require(Load(self,anchor,state,observed,metadata),"real CNG verifies complete index and BOTH catalogs/roles");
    Check(state.Highest()==7&&!state.LegacyAllowed()&&metadata->indexed&&metadata->variants.size()==2,"complete acceptance latches before any module matching");
    Check(metadata->variants[0]->catalogSHA256==variants[0].row.catalogSHA256&&metadata->variants[1]->catalogSHA256==variants[1].row.catalogSHA256,
        "metadata preserves distinct complete selected-candidate identities");
    Check(observed.Count()==11&&metadata->publicFiles->Current(),"fixed five presence plus six named leaves remain exact");
    const auto retainedMetadata=metadata;const auto retainedDigest=metadata->variants[0]->catalogSHA256;

    Require(files.Put(V2::CatalogSetLeaf("phase-b",".catalog"),variants[1].catalog+"x"),"mutate owned second nonselected catalog");
    Check(!retainedMetadata->publicFiles->Current(),"known artifact version change invalidates old public snapshot immediately");
    V2::CatalogSetRollback incomplete;
    Check(!Load(self,anchor,incomplete,observed,metadata)&&!metadata&&incomplete.Highest()==0,"one invalid leaf rejects whole set without permanently latching");
    Check(retainedMetadata->variants[0]->catalogSHA256==retainedDigest,"older immutable metadata is not overwritten by later attempt");
    PutVariant(files,variants[1]);
    Check(Load(self,anchor,state,observed,metadata),"same exact accepted index after owned leaf restoration");

    auto invalidSignedLeaf=variants[1];invalidSignedLeaf.signature=std::string(64,'\0');
    invalidSignedLeaf.row.signatureSHA256=V2::CatalogSHA256(invalidSignedLeaf.signature,nullptr);
    PutVariant(files,invalidSignedLeaf);PutIndex(files,signer,SetData({variants[0],invalidSignedLeaf}));
    V2::CatalogSetRollback badSignature;
    Check(!Load(self,anchor,badSignature,observed,metadata)&&badSignature.Highest()==0,
        "matching row SHA and valid index cannot replace each catalog CNG signature");
    PutVariant(files,variants[1]);PutIndex(files,signer,set);

    auto invalidRole=variants[1];invalidRole.roles+='\n';invalidRole.row.rolesBytes=uint32_t(invalidRole.roles.size());
    invalidRole.row.rolesSHA256=V2::PatchRoleSHA256(invalidRole.roles);V2::Catalog reboundCatalog;
    Require(V2::ParseCatalog(invalidRole.catalog,reboundCatalog),"owned role-negative catalog setup");
    reboundCatalog.patchCatalog=invalidRole.row.rolesSHA256;invalidRole.catalog=V2::CanonicalCatalog(reboundCatalog);
    invalidRole.signature=signer.Sign(invalidRole.catalog);invalidRole.row.catalogBytes=uint32_t(invalidRole.catalog.size());
    invalidRole.row.catalogSHA256=V2::CatalogSHA256(invalidRole.catalog,nullptr);
    invalidRole.row.signatureSHA256=V2::CatalogSHA256(invalidRole.signature,nullptr);
    PutVariant(files,invalidRole);PutIndex(files,signer,SetData({variants[0],invalidRole}));
    V2::CatalogSetRollback badRoles;
    Check(!Load(self,anchor,badRoles,observed,metadata)&&badRoles.Highest()==0,
        "matching signed catalog and role digest still require canonical role semantics");
    PutVariant(files,variants[1]);PutIndex(files,signer,set);
    Require(files.Put("qqt-memory-v2.catalog-set.sig",std::string(64,'\0')),"invalid owned index signature");
    V2::CatalogSetRollback badIndex;
    Check(!Load(self,anchor,badIndex,observed,metadata)&&badIndex.Highest()==0,"index actual CNG signature required");
    PutIndex(files,signer,set);

    auto alternate=set;alternate.compositionSHA256=Digest('f');PutIndex(files,signer,alternate);
    Check(!Load(self,anchor,state,observed,metadata)&&state.Highest()==7,"valid same-generation other canonical digest rejected");
    auto lower=set;lower.generation=6;PutIndex(files,signer,lower);
    Check(!Load(self,anchor,state,observed,metadata)&&state.Highest()==7,"valid lower signed generation rejected");
    auto higher=set;higher.generation=8;PutIndex(files,signer,higher);
    Check(Load(self,anchor,state,observed,metadata)&&state.Highest()==8,"higher fully verified set accepted");
    auto floor=anchor;floor.minimumCatalogSetGeneration=9;V2::CatalogSetRollback floorState;
    Check(!Load(self,floor,floorState,observed,metadata)&&floorState.Minimum()==9,"loader itself enforces immutable positive floor");
    floor.minimumCatalogSetGeneration=0;
    Check(!Load(self,floor,floorState,observed,metadata)&&floorState.Minimum()==9,"lower reconfiguration input cannot lower prior floor");

    PutLegacy(files,variants[0]);
    V2::CatalogSetRollback mixed;
    Check(!Load(self,signer.anchor,mixed,observed,metadata)&&mixed.Highest()==0,"new plus legacy files never accepted together");
    RemoveIndex(files);
    Check(!Load(self,signer.anchor,state,observed,metadata),"accepted new set disappearing cannot enable valid legacy");
    V2::CatalogSetRollback explicitLegacy;
    Check(Load(self,signer.anchor,explicitLegacy,observed,metadata)&&!metadata->indexed&&explicitLegacy.LegacyAllowed(),
        "explicit fresh zero-floor legacy works only when both new names absent");
    Require(files.Put("qqt-memory-v2.catalog-set",V2::CanonicalCatalogSet(set)),"owned incomplete new index without signature");
    V2::CatalogSetRollback partial;
    Check(!Load(self,signer.anchor,partial,observed,metadata)&&partial.Highest()==0,"one new file blocks fallback without latching invalid set");
    RemoveIndex(files);
    Check(!Load(self,anchor,partial,observed,metadata)&&!partial.LegacyAllowed(),"positive floor disallows legacy after new files absent");
    Require(files.Remove("qqt-memory-v2.catalog.sig"),"owned incomplete legacy triplet");
    V2::CatalogSetRollback incompleteLegacy;
    Check(!Load(self,signer.anchor,incompleteLegacy,observed,metadata),"partial legacy rejects");
    RemoveLegacy(files);

    // Actual source is invoked only with the immutable zero anchor. This is
    // not a fake complete game inventory or a signed qualified sample.
    V2::RuntimeQualificationSource source;V2::CatalogTrustAnchor zero;
    source.Configure(reinterpret_cast<HMODULE>(uintptr_t(1)),zero);
    Check(!source.Begin(),"zero anchor actual source is unqualified with a nonmodule sentinel");
    V2::CatalogSetRollback zeroState;V2::CatalogArtifactSnapshot noFiles;
    Check(!Load(reinterpret_cast<HMODULE>(uintptr_t(1)),zero,zeroState,noFiles,metadata)&&noFiles.Count()==0,
        "zero anchor metadata loader records no public probes");
    V2::QualificationMeasurement empty;
    Check(V2::LoadOwnQualification(self,signer.anchor,empty).Digest()==V2::zeroDigest,"retired stateless convenience cannot bypass lifetime latch");
}
}
int main(int argc,char**){
    if(argc!=1)return 2;
    try{
        const HMODULE self=GetModuleHandleW(nullptr);Require(self!=nullptr,"own executable HMODULE prerequisite");
        OwnedArtifacts files(self);TemporarySigningKey signer;
        Require(signer.Create(),"temporary process-only CNG keypair prerequisite");
        ReaderChecks(files);MetadataChecks(self,files,signer);
        Check(files.Empty(),"only successfully owned artifact objects cleaned by verified handles");
    }catch(const std::exception& error){std::fprintf(stderr,"PREREQUISITE/EXCEPTION %s\n",error.what());if(!failures)++failures;}
    catch(...){std::fprintf(stderr,"UNEXPECTED EXCEPTION\n");++failures;}
    std::printf("A13 actual own-artifact/CNG metadata acceptance: %u checks / %u failures\n",checks,failures);
    std::printf("NOT_RUNTIME_QUALIFICATION; PUBLIC_BASELINE_LABELS_ONLY; NO_ORIGINAL_PE_OR_GAME\n");
    return failures?23:0;
}
