#pragma once
#include <algorithm>
#include <memory>
#include "memory_cold_worker_win32.h"
#include "memory_window_v2_native.h"
#include "memory_patch_registry_runtime_v2.h"
#include "memory_catalog_measurement_cache_v2.h"

// Concrete current-process module measurement, with temporary loader references.
// No process enumeration, external handle, code scan, patch write or native hook.
// Caller is the existing monitor owner and keeps the lease alive over BOTH reads.
namespace QqtMemoryWindowV2 {
inline bool EnumerateOwnCatalogModules(std::vector<HMODULE>& out){
    out.clear();const HMODULE kernel=GetModuleHandleW(L"kernel32.dll");
    using Enumerate=BOOL(WINAPI*)(HANDLE,HMODULE*,DWORD,LPDWORD);
    const auto enumerate=reinterpret_cast<Enumerate>(GetProcAddress(kernel,"K32EnumProcessModules"));
    if(!enumerate)return false;
    std::array<HMODULE,64> modules{};DWORD needed=0;
    if(!enumerate(GetCurrentProcess(),modules.data(),DWORD(sizeof(modules)),&needed)||!needed||needed>sizeof(modules)||needed%sizeof(HMODULE))return false;
    out.assign(modules.begin(),modules.begin()+needed/sizeof(HMODULE));
    std::sort(out.begin(),out.end(),[](HMODULE a,HMODULE b){return reinterpret_cast<uintptr_t>(a)<reinterpret_cast<uintptr_t>(b);});
    return std::adjacent_find(out.begin(),out.end())==out.end();
}
struct OwnCatalogFile {
    HMODULE handle=nullptr;std::wstring path;BY_HANDLE_FILE_INFORMATION facts{};int64_t changed=0;
    uint32_t timestamp=0,imageSize=0;std::string sha256;
};
inline bool OwnCatalogHeaders(HMODULE module,uint32_t& timestampOut,uint32_t& imageSizeOut){
    const auto base=reinterpret_cast<uintptr_t>(module);IMAGE_DOS_HEADER dos{};IMAGE_NT_HEADERS32 nt{};
    if(!base||!QqtIntegrity15::ReadHeader(base,dos)||dos.e_magic!=IMAGE_DOS_SIGNATURE||dos.e_lfanew<LONG(sizeof(dos))||dos.e_lfanew>16*1024*1024||
        !QqtIntegrity15::ReadHeader(base+uint32_t(dos.e_lfanew),nt)||nt.Signature!=IMAGE_NT_SIGNATURE||nt.FileHeader.Machine!=IMAGE_FILE_MACHINE_I386||nt.OptionalHeader.Magic!=IMAGE_NT_OPTIONAL_HDR32_MAGIC||
        !nt.OptionalHeader.SizeOfImage||uint64_t(base)+nt.OptionalHeader.SizeOfImage>(uint64_t(1)<<32))return false;
    timestampOut=nt.FileHeader.TimeDateStamp;imageSizeOut=nt.OptionalHeader.SizeOfImage;return true;
}
inline uint64_t OwnCatalogPair(DWORD high,DWORD low){return (uint64_t(high)<<32)|low;}
inline QqtMemoryCatalogMeasurementV2::FileIdentity OwnCatalogIdentity(const OwnCatalogFile& file){
    const auto& facts=file.facts;
    QqtMemoryCatalogMeasurementV2::FileIdentity out;
    out.module=reinterpret_cast<uintptr_t>(file.handle);out.path=file.path;
    out.timestamp=file.timestamp;out.imageSize=file.imageSize;
    out.attributes=facts.dwFileAttributes;out.volumeSerial=facts.dwVolumeSerialNumber;out.linkCount=facts.nNumberOfLinks;
    out.fileIndex=OwnCatalogPair(facts.nFileIndexHigh,facts.nFileIndexLow);
    out.fileSize=OwnCatalogPair(facts.nFileSizeHigh,facts.nFileSizeLow);
    out.creationTime=OwnCatalogPair(facts.ftCreationTime.dwHighDateTime,facts.ftCreationTime.dwLowDateTime);
    out.lastWriteTime=OwnCatalogPair(facts.ftLastWriteTime.dwHighDateTime,facts.ftLastWriteTime.dwLowDateTime);
    out.changeTime=file.changed;return out;
}
inline bool ObserveOwnCatalogFileIdentity(HMODULE module,OwnCatalogFile& out){
    out={};out.handle=module;
    if(!OwnCatalogHeaders(module,out.timestamp,out.imageSize))return false;
    std::array<wchar_t,32768> name{};const auto length=GetModuleFileNameW(module,name.data(),DWORD(name.size()));
    if(!length||length>=name.size())return false;
    out.path.assign(name.data(),length);
    // An excluded module remains unmeasurable; never manufacture full inventory.
    if(!QqtOwnDirectoryIO::ContainsFile(out.path.c_str()))return false;
    return QqtIntegrity15::FileFacts(out.path.c_str(),out.facts,out.changed);
}
inline bool ObserveOwnCatalogFile(HMODULE module,QqtMemoryCatalogMeasurementV2::Cache& cache,OwnCatalogFile& out){
    out={};std::string digest;
    const auto readIdentity=[&](QqtMemoryCatalogMeasurementV2::FileIdentity& identity){
        OwnCatalogFile observed;
        if(!ObserveOwnCatalogFileIdentity(module,observed))return false;
        identity=OwnCatalogIdentity(observed);out=std::move(observed);return true;
    };
    const auto hashFile=[&](){QqtIntegrity15::FileHash hash;return hash.Compute(out.path.c_str());};
    if(!QqtMemoryCatalogMeasurementV2::Measure(cache,reinterpret_cast<uintptr_t>(module),
        readIdentity,hashFile,[](){return GetTickCount64();},digest))return false;
    out.sha256=std::move(digest);return true;
}
struct ApprovedCatalogVariant {
    std::string id,catalogSHA256,signatureSHA256,rolesSHA256;
    Catalog catalog;PatchRoles roles;std::array<unsigned char,64> signature{};
};
struct ApprovedCatalogMetadata {
    bool indexed=false;uint32_t generation=0;
    std::string indexSHA256,releaseID,compositionSHA256,fingerprint;
    std::vector<std::shared_ptr<const ApprovedCatalogVariant>> variants;
    std::shared_ptr<const CatalogArtifactSnapshot> publicFiles;
};
inline bool ReadApprovedCatalogVariant(CatalogArtifactSnapshot& files,const CatalogTrustAnchor& anchor,
    const CatalogSetVariant* expected,std::shared_ptr<const ApprovedCatalogVariant>& out){
    out.reset();const bool indexed=expected!=nullptr;
    const std::string catalogLeaf=indexed?CatalogSetLeaf(expected->id,".catalog"):"qqt-memory-v2.catalog";
    const std::string signatureLeaf=indexed?CatalogSetLeaf(expected->id,".catalog.sig"):"qqt-memory-v2.catalog.sig";
    const std::string roleLeaf=indexed?CatalogSetLeaf(expected->id,".patch-roles"):"qqt-memory-v2.patch-roles";
    std::string catalogBytes,signatureBytes,roleBytes;
    if(!files.Read(catalogLeaf,maxCatalogArtifactBytes,indexed?expected->catalogBytes:0,catalogBytes)||
       !files.Read(signatureLeaf,64,64,signatureBytes)||
       !files.Read(roleLeaf,maxPatchRoleBytes,indexed?expected->rolesBytes:0,roleBytes))return false;
    auto value=std::make_shared<ApprovedCatalogVariant>();
    value->id=indexed?expected->id:std::string{};
    value->catalogSHA256=CatalogSHA256(catalogBytes,nullptr);
    value->signatureSHA256=CatalogSHA256(signatureBytes,nullptr);value->rolesSHA256=PatchRoleSHA256(roleBytes);
    if(!CatalogSetDigest(value->catalogSHA256)||!CatalogSetDigest(value->signatureSHA256)||!CatalogSetDigest(value->rolesSHA256)||
       (indexed&&(value->catalogSHA256!=expected->catalogSHA256||value->signatureSHA256!=expected->signatureSHA256||value->rolesSHA256!=expected->rolesSHA256))||
       !ParseCatalog(catalogBytes,value->catalog)||value->catalog.patchCatalog!=value->rolesSHA256)return false;
    std::memcpy(value->signature.data(),signatureBytes.data(),value->signature.size());
    if(!VerifyCatalogSignature(catalogBytes,value->signature,const_cast<CatalogTrustAnchor*>(&anchor))||
       !ParsePatchRoles(roleBytes,value->catalog,value->roles))return false;
    out=std::move(value);return true;
}
inline bool LoadApprovedCatalogMetadata(HMODULE sampler,const CatalogTrustAnchor& anchor,CatalogSetRollback& rollback,
    CatalogArtifactSnapshot& observed,std::shared_ptr<const ApprovedCatalogMetadata>& out){
    out.reset();observed={};
    bool anchored=false;for(auto b:anchor.publicXY)anchored|=b!=0;
    if(!anchored||!sampler)return false;
    rollback.RaiseMinimum(anchor.minimumCatalogSetGeneration);
    if(!observed.Initialize(sampler))return false;
    const auto index=observed.Probe("qqt-memory-v2.catalog-set");
    const auto indexSignature=observed.Probe("qqt-memory-v2.catalog-set.sig");
    const std::array<CatalogArtifactObservation,3> legacy{{observed.Probe("qqt-memory-v2.catalog"),
        observed.Probe("qqt-memory-v2.catalog.sig"),observed.Probe("qqt-memory-v2.patch-roles")}};
    const bool newFormat=index.presence!=CatalogArtifactPresence::Absent||indexSignature.presence!=CatalogArtifactPresence::Absent;
    auto metadata=std::make_shared<ApprovedCatalogMetadata>();
    if(newFormat){
        // Unknown/unreadable presence is never proof of absence. Either new
        // fixed name prevents a legacy fallback for this complete attempt.
        if(index.presence!=CatalogArtifactPresence::Regular||indexSignature.presence!=CatalogArtifactPresence::Regular)return false;
        for(const auto& old:legacy)if(old.presence!=CatalogArtifactPresence::Absent)return false;
        std::string indexBytes,signatureBytes;CatalogSet parsed;
        if(!observed.Read("qqt-memory-v2.catalog-set",maxCatalogSetBytes,0,indexBytes)||
           !observed.Read("qqt-memory-v2.catalog-set.sig",64,64,signatureBytes)||!ParseCatalogSet(indexBytes,parsed))return false;
        std::array<unsigned char,64> signature{};std::memcpy(signature.data(),signatureBytes.data(),signature.size());
        const std::string digest=CatalogSHA256(indexBytes,nullptr);
        if(!CatalogSetDigest(digest)||!VerifyCatalogSignature(indexBytes,signature,const_cast<CatalogTrustAnchor*>(&anchor))||
           !rollback.CanAccept(parsed.generation,digest))return false;
        uint64_t total=indexBytes.size()+signatureBytes.size();
        for(const auto& item:parsed.variants){std::shared_ptr<const ApprovedCatalogVariant> variant;
            total+=uint64_t(item.catalogBytes)+64+item.rolesBytes;
            if(total>maxCatalogSetPublicBytes||!ReadApprovedCatalogVariant(observed,anchor,&item,variant))return false;
            metadata->variants.push_back(std::move(variant));
        }
        // Latch only after every named leaf and the complete observed file
        // set remains exact. A valid set with zero inventory matches STILL
        // consumes this anti-rollback generation for this source lifetime.
        if(!observed.Current()||!rollback.AcceptVerified(parsed.generation,digest))return false;
        metadata->indexed=true;metadata->generation=parsed.generation;metadata->indexSHA256=digest;
        metadata->releaseID=parsed.releaseID;metadata->compositionSHA256=parsed.compositionSHA256;
        metadata->fingerprint="set:"+digest+':'+CatalogSHA256(signatureBytes,nullptr);
    }else{
        if(!rollback.LegacyAllowed())return false;
        for(const auto& old:legacy)if(old.presence!=CatalogArtifactPresence::Regular)return false;
        std::shared_ptr<const ApprovedCatalogVariant> variant;
        if(!ReadApprovedCatalogVariant(observed,anchor,nullptr,variant)||!observed.Current())return false;
        metadata->fingerprint="legacy:"+variant->catalogSHA256+':'+variant->signatureSHA256+':'+variant->rolesSHA256;
        metadata->variants.push_back(std::move(variant));
    }
    metadata->publicFiles=std::make_shared<CatalogArtifactSnapshot>(observed);out=std::move(metadata);return true;
}
class OwnCatalogLease {
public:
    OwnCatalogLease()=default;OwnCatalogLease(const OwnCatalogLease&)=delete;OwnCatalogLease& operator=(const OwnCatalogLease&)=delete;
    ~OwnCatalogLease(){
        alive_->store(false,std::memory_order_release);
        // Unsubscribe every cross-image callback before releasing any image.
        patches_.reset();for(auto h:held_)QqtMemoryCold::RetainedModules::Instance().Release(h);
    }
    QualificationMeasurement Observe()const{
        try{
            auto out=measurement_;out.monotonicNow=GetTickCount64();std::vector<HMODULE> current;
            if(!alive_->load(std::memory_order_acquire)||
               (publicFiles_&&!publicFiles_->Current())||!EnumerateOwnCatalogModules(current)||current!=held_||
               reinterpret_cast<uintptr_t>(GetModuleHandleW(nullptr))!=fixed_.main||
               reinterpret_cast<uintptr_t>(GetModuleHandleW(L"QQTSection.dll"))!=fixed_.section){
                alive_->store(false,std::memory_order_release);
                out.componentInventoryComplete=out.moduleLifetimesProved=false;return out;
            }
            for(const auto& x:files_){BY_HANDLE_FILE_INFORMATION facts{};int64_t changed=0;uint32_t stamp=0,size=0;
                if(!OwnCatalogHeaders(x.handle,stamp,size)||stamp!=x.timestamp||size!=x.imageSize||
                   !QqtIntegrity15::FileFacts(x.path.c_str(),facts,changed)||changed!=x.changed||
                   !QqtIntegrity15::SameFileVersion(facts,x.facts)){
                    alive_->store(false,std::memory_order_release);
                    out.componentInventoryComplete=false;return out;
                }
            }
            if(patches_)patches_->Apply(out);
            return out;
        }catch(...){
            // Known metadata, inventory or file failure revokes all prior
            // token copies from this lease; no observation can revive it.
            alive_->store(false,std::memory_order_release);throw;
        }
    }
    std::string SelectedDigest()const{return selected_?selected_->catalogSHA256:std::string{};}
    std::string SelectedVariantID()const{return selected_?selected_->id:std::string{};}
private:
    friend class OwnModuleCatalogTracker;friend class RuntimeQualificationSource;
    QualificationMeasurement measurement_;FixedCatalogImages fixed_;
    std::shared_ptr<std::atomic<bool>> alive_=std::make_shared<std::atomic<bool>>(true);
    std::vector<HMODULE> held_;std::vector<OwnCatalogFile> files_;
    std::unique_ptr<ProcessPatchLease> patches_;
    // Exact selected immutable metadata lives with THIS retained attempt.
    // Observing an older lease cannot read a later source's selected variant.
    std::shared_ptr<const ApprovedCatalogVariant> selected_;
    std::shared_ptr<const CatalogArtifactSnapshot> publicFiles_;
    CatalogTrustAnchor anchor_;std::weak_ptr<const unsigned char> sourceIdentity_;
};
class OwnModuleCatalogTracker {
public:
    void DiscardFailedMeasurements(){cache_.ClearFailures();}
    // This serial names a retained sampling lease, NOT a permanent loader
    // generation. File hash cache is reused only through the A10 full identity
    // path. One measured inventory is shared by every variant comparison.
    std::unique_ptr<OwnCatalogLease> Begin(HMODULE sampler,
        const std::vector<std::shared_ptr<const ApprovedCatalogVariant>>& variants){
        if(!sampler||variants.empty()||variants.size()>maxCatalogSetVariants||serial_==UINT64_MAX)return {};
        std::vector<Catalog> catalogs;catalogs.reserve(variants.size());
        for(const auto& item:variants){
            if(!item||CanonicalCatalog(item->catalog).empty()||CanonicalPatchRoles(item->roles,item->catalog).empty())return {};
            catalogs.push_back(item->catalog);
        }
        auto lease=std::make_unique<OwnCatalogLease>();std::vector<HMODULE> listed;
        if(!EnumerateOwnCatalogModules(listed)){cache_.Clear();return {};}
        std::vector<uintptr_t> inventory;inventory.reserve(listed.size());
        for(const auto h:listed)inventory.push_back(reinterpret_cast<uintptr_t>(h));
        if(!cache_.SynchronizeInventory(inventory))return {};
        for(const auto h:listed){HMODULE retained=nullptr;
            if(!QqtMemoryCold::RetainedModules::Instance().Retain(h,retained)){cache_.Clear();return {};}
            try{lease->held_.push_back(retained);}catch(...){QqtMemoryCold::RetainedModules::Instance().Release(retained);throw;}
            if(retained!=h){cache_.Clear();return {};}
        }
        std::vector<HMODULE> after;if(!EnumerateOwnCatalogModules(after)||after!=listed){cache_.Clear();return {};}
        const uint64_t serial=++serial_;
        const FixedCatalogImages fixed{reinterpret_cast<uintptr_t>(GetModuleHandleW(nullptr)),
            reinterpret_cast<uintptr_t>(GetModuleHandleW(L"QQTSection.dll")),reinterpret_cast<uintptr_t>(sampler)};
        std::vector<MeasuredCatalogImage> measured;measured.reserve(listed.size());
        for(const auto h:listed){OwnCatalogFile file;if(!ObserveOwnCatalogFile(h,cache_,file))return {};
            measured.push_back({reinterpret_cast<uintptr_t>(h),file.timestamp,file.imageSize,file.sha256});
            lease->files_.push_back(std::move(file));
        }
        size_t selected=variants.size();std::vector<uint32_t> ids;
        if(!SelectUniqueCatalog(catalogs,measured,fixed,selected,ids))return {};
        lease->selected_=variants[selected];lease->fixed_=fixed;
        auto& m=lease->measurement_;m.components=lease->selected_->catalog.components;
        std::vector<RetainedPatchModule> patchModules;patchModules.reserve(measured.size());
        for(size_t i=0;i<measured.size();++i){const auto& file=lease->files_[i];const auto id=ids[i];
            if(id<=2)m.modules[id-1]={reinterpret_cast<uintptr_t>(file.handle),serial,true};
            patchModules.push_back({id,file.timestamp,file.imageSize,file.handle,file.sha256});
        }
        m.monotonicNow=GetTickCount64();m.componentInventoryComplete=true;m.moduleLifetimesProved=true;m.moduleLifetimeAlive=lease->alive_;
        std::sort(patchModules.begin(),patchModules.end(),[](const RetainedPatchModule& a,const RetainedPatchModule& b){return a.id<b.id;});
        lease->patches_=ProcessPatchLease::Acquire(lease->selected_->catalog,lease->selected_->roles,patchModules,serial);
        if(lease->patches_)lease->patches_->Apply(m);
        return lease;
    }
    // Existing measurement-only callers can still supply one complete catalog.
    // This overload supplies no signature/source identity and grants no token.
    std::unique_ptr<OwnCatalogLease> Begin(HMODULE sampler,const Catalog& reviewed,const PatchRoles& roles){
        auto item=std::make_shared<ApprovedCatalogVariant>();item->catalog=reviewed;item->roles=roles;
        item->catalogSHA256=CatalogSHA256(CanonicalCatalog(reviewed),nullptr);
        return Begin(sampler,std::vector<std::shared_ptr<const ApprovedCatalogVariant>>{std::move(item)});
    }
private:
    uint64_t serial_=0;QqtMemoryCatalogMeasurementV2::Cache cache_;
};
// Owner-thread source. The public-document cache has a 5s maximum refresh gap
// but EVERY use first compares exact artifact identities and presence. It never
// caches a qualification token, retained module lease or patch witness. Cold IO
// is still synchronous owner work; this is NOT a hard wall-time budget.
class RuntimeQualificationSource {
public:
    RuntimeQualificationSource()=default;
    RuntimeQualificationSource(const RuntimeQualificationSource&)=delete;
    RuntimeQualificationSource& operator=(const RuntimeQualificationSource&)=delete;
    ~RuntimeQualificationSource(){RevokeLeases();sourceIdentity_.reset();}
    void Configure(HMODULE sampler,const CatalogTrustAnchor& rootAnchor){
        RevokeLeases();sampler_=sampler;anchor_=rootAnchor;
        rollback_.RaiseMinimum(rootAnchor.minimumCatalogSetGeneration);
        anchor_.minimumCatalogSetGeneration=rollback_.Minimum();
        metadata_.reset();observed_={};selectedDigest_.clear();lastRefresh_=0;hasRefresh_=valid_=false;
        // The accepted generation/digest and the maximum floor deliberately
        // survive Configure on this source object, including zero-anchor calls.
        tracker_.DiscardFailedMeasurements();
    }
    std::unique_ptr<OwnCatalogLease> Begin(){
        try{
            bool anchored=false;for(auto b:anchor_.publicXY)anchored|=b!=0;
            if(!anchored||!sampler_){Invalidate();return {};}
            // No public file presence/read (nor module inventory measurement)
            // occurs before this immutable nonzero-anchor check.
            const uint64_t now=GetTickCount64();
            const bool unchanged=hasRefresh_&&observed_.Current();
            if(!unchanged)RevokeLeases();
            if(!hasRefresh_||!unchanged||now<lastRefresh_||now-lastRefresh_>=5000){
                const std::string previous=valid_&&metadata_?metadata_->fingerprint:std::string{};
                CatalogArtifactSnapshot observation;std::shared_ptr<const ApprovedCatalogMetadata> refreshed;
                lastRefresh_=now;hasRefresh_=true;
                const bool loaded=LoadApprovedCatalogMetadata(sampler_,anchor_,rollback_,observation,refreshed);
                observed_=std::move(observation);
                if(!loaded){Invalidate();return {};}
                if(previous!=refreshed->fingerprint){RevokeLeases();tracker_.DiscardFailedMeasurements();}
                metadata_=std::move(refreshed);valid_=true;
            }
            if(!valid_||!metadata_)return {};
            auto lease=tracker_.Begin(sampler_,metadata_->variants);
            if(!lease){RevokeLeases();selectedDigest_.clear();return {};}
            if(!sourceIdentity_)sourceIdentity_=std::make_shared<const unsigned char>(0);
            const auto selected=lease->SelectedDigest();
            if(!selectedDigest_.empty()&&selectedDigest_!=selected)RevokeLeases();
            selectedDigest_=selected;
            leases_.erase(std::remove_if(leases_.begin(),leases_.end(),[](const std::weak_ptr<std::atomic<bool>>& weak){
                const auto live=weak.lock();return !live||!live->load(std::memory_order_acquire);
            }),leases_.end());
            // A normal owner holds one lease across two observations. Bound
            // externally retained valid copies as well; no unbounded journal.
            if(leases_.size()>=64)return {};
            lease->publicFiles_=metadata_->publicFiles;lease->anchor_=anchor_;lease->sourceIdentity_=sourceIdentity_;
            leases_.push_back(lease->alive_);return lease;
        }catch(...){Invalidate();return {};}
    }
    Input Observe(const Context& context,const std::array<ModuleState,2>& fallback,const OwnCatalogLease* lease)const{
        Input out;out.context=context;out.measurement.modules=fallback;out.measurement.monotonicNow=GetTickCount64();
        try{
            if(!lease||!sourceIdentity_||lease->sourceIdentity_.lock()!=sourceIdentity_||!lease->selected_||!lease->publicFiles_)return out;
            out.measurement=lease->Observe();
            // All metadata and the Root anchor belong to the same retained
            // lease. A later Begin/Configure cannot substitute another catalog.
            out.qualification=QualificationToken::Verify(lease->selected_->catalog,lease->selected_->signature,out.measurement,
                CatalogSHA256,VerifyCatalogSignature,const_cast<CatalogTrustAnchor*>(&lease->anchor_));
            return out;
        }catch(...){out.qualification={};out.measurement={};out.measurement.modules=fallback;out.measurement.monotonicNow=GetTickCount64();return out;}
    }
private:
    void RevokeLeases()noexcept{
        for(const auto& weak:leases_)if(const auto live=weak.lock())live->store(false,std::memory_order_release);
        leases_.clear();
    }
    void Invalidate()noexcept{RevokeLeases();valid_=false;metadata_.reset();selectedDigest_.clear();}
    HMODULE sampler_=nullptr;CatalogTrustAnchor anchor_;CatalogSetRollback rollback_;
    std::shared_ptr<const ApprovedCatalogMetadata> metadata_;CatalogArtifactSnapshot observed_;
    std::shared_ptr<const unsigned char> sourceIdentity_;
    std::vector<std::weak_ptr<std::atomic<bool>>> leases_;std::string selectedDigest_;
    uint64_t lastRefresh_=0;bool hasRefresh_=false,valid_=false;OwnModuleCatalogTracker tracker_;
};
} // namespace QqtMemoryWindowV2
