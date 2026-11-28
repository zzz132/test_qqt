#include "memory_catalog_measurement_cache_v2.h"
#include <array>
#include <cstdio>
#include <limits>
#include <stdexcept>
#include <string>
#include <vector>

namespace M=QqtMemoryCatalogMeasurementV2;
static unsigned checks=0,failures=0;
static void Check(bool condition,const char* label){
    ++checks;
    if(!condition){++failures;std::fprintf(stderr,"FAIL: %s\n",label);}
}
static M::FileIdentity Identity(uintptr_t module){
    M::FileIdentity value;
    value.module=module;value.path=L"owned-metadata-"+std::to_wstring(module);
    value.imageSize=4096;value.attributes=32;value.linkCount=1;
    value.fileSize=4096;value.creationTime=11;value.lastWriteTime=12;value.changeTime=13;
    // Zero PE timestamp, volume and file ID are deliberate valid controls.
    return value;
}
struct OwnedFile {
    M::FileIdentity identity;
    std::string hash=std::string(64,'a');
    bool readBefore=true,readAfter=true,changeAfter=false,throwAfter=false,throwHash=false;
    bool approved=true;
    unsigned hashCalls=0,identityReads=0;
};
static bool Measure(M::Cache& cache,OwnedFile& file,uint64_t now,std::string& digest){
    unsigned reads=0;
    return M::Measure(cache,file.identity.module,[&](M::FileIdentity& identity){
        ++reads;++file.identityReads;
        if(reads==2&&file.throwAfter)throw std::runtime_error("owned after-key failure");
        if((reads==1&&!file.readBefore)||(reads==2&&!file.readAfter))return false;
        identity=file.identity;
        if(reads==2&&file.changeAfter)++identity.changeTime;
        return true;
    },[&](){
        ++file.hashCalls;
        if(file.throwHash)throw std::runtime_error("owned hash failure");
        return file.hash;
    },[&](){return now;},digest);
}

// Reviewed semantic projection of the preserved a7399c... Win32 source:
// ObserveOwnCatalogFile looked in the previous all-success vector, while
// OwnModuleCatalogTracker::Begin copied the new prefix only after EVERY module
// matched. This projection uses owned text identities and a hash-call counter;
// it is NOT the old Win32 source compiled/executed on this host.
class LegacyAllOrNothingProjection {
public:
    bool Attempt(std::vector<OwnedFile>& files,uint64_t){
        std::vector<Record> prefix;
        for(auto& file:files){
            std::string digest;
            const auto found=std::find_if(cache_.begin(),cache_.end(),[&](const Record& entry){return entry.identity==file.identity;});
            if(found!=cache_.end())digest=found->digest;
            else {++file.hashCalls;digest=file.hash;}
            if(!M::MeasuredDigest(digest)||!file.approved)return false;
            prefix.push_back({file.identity,digest});
        }
        cache_=std::move(prefix);return true;
    }
private:
    struct Record {M::FileIdentity identity;std::string digest;};
    std::vector<Record> cache_;
};
class CurrentMeasurementPath {
public:
    bool Attempt(std::vector<OwnedFile>& files,uint64_t now){
        std::vector<uintptr_t> inventory;
        for(const auto& file:files)inventory.push_back(file.identity.module);
        if(!cache_.SynchronizeInventory(inventory))return false;
        for(auto& file:files){
            std::string digest;
            if(!Measure(cache_,file,now,digest)||!file.approved)return false;
        }
        return true;
    }
private:
    M::Cache cache_;
};
template<class Path>
static unsigned PrefixCounterexample(){
    Path path;
    std::vector<OwnedFile> files{{Identity(1)},{Identity(2)},{Identity(3)}};
    files[2].approved=false;
    // Same driver, bytes, expected calls and assertions in both modes.
    for(unsigned attempt=0;attempt<20;++attempt)
        Check(!path.Attempt(files,uint64_t(attempt)*250),"mismatched catalog never becomes approved from a cached measurement");
    unsigned hashes=0;
    for(const auto& file:files)hashes+=file.hashCalls;
    Check(hashes==3,"twenty cold-prefix mismatch attempts hash each stable file only once");
    files[2].approved=true;
    Check(path.Attempt(files,5000),"explicit later matching contract can use completed measurements");
    return hashes;
}
static void ChangedKeys(){
    using Mutate=void(*)(M::FileIdentity&);
    const std::array<Mutate,12> changes{{
        [](M::FileIdentity& x){x.path+=L"-changed";},
        [](M::FileIdentity& x){++x.timestamp;},
        [](M::FileIdentity& x){++x.imageSize;},
        [](M::FileIdentity& x){++x.attributes;},
        [](M::FileIdentity& x){++x.volumeSerial;},
        [](M::FileIdentity& x){++x.linkCount;},
        [](M::FileIdentity& x){++x.fileIndex;},
        [](M::FileIdentity& x){++x.fileSize;},
        [](M::FileIdentity& x){++x.creationTime;},
        [](M::FileIdentity& x){++x.lastWriteTime;},
        [](M::FileIdentity& x){++x.changeTime;},
        [](M::FileIdentity& x){x.fileIndex=uint64_t(1)<<32;}
    }};
    for(const auto mutate:changes){
        M::Cache cache;OwnedFile file{Identity(1)};std::string digest;
        Check(cache.SynchronizeInventory({1}),"owned inventory accepted");
        Check(Measure(cache,file,0,digest)&&file.hashCalls==1,"initial complete measurement hashes once");
        mutate(file.identity);
        Check(Measure(cache,file,250,digest)&&file.hashCalls==2,"each complete identity field change immediately rehashes");
        Check(Measure(cache,file,500,digest)&&file.hashCalls==2,"changed stable identity reuses its new hash");
    }
}
static void ReadAndVersionFailures(){
    for(unsigned failure=0;failure<4;++failure){
        M::Cache cache;OwnedFile file{Identity(1)};std::string digest;
        Check(cache.SynchronizeInventory({1}),"read-failure inventory");
        Check(Measure(cache,file,0,digest),"complete measurement before read failure");
        if(failure==0)file.readBefore=false;
        if(failure==1)file.readAfter=false;
        if(failure==2)file.changeAfter=true;
        if(failure==3)file.throwAfter=true;
        bool result=false,threw=false;
        try{result=Measure(cache,file,250,digest);}catch(const std::runtime_error&){threw=true;}
        Check(!result&&digest.empty()&&cache.Size()==0,"failed or changed complete key discards cached measurement");
        Check(threw==(failure==3),"owned exception is preserved for caller health handling");
        Check(file.hashCalls==1,"cached hit still observes failing after key without new hash");
        file.readBefore=file.readAfter=true;file.changeAfter=file.throwAfter=false;
        Check(Measure(cache,file,251,digest)&&file.hashCalls==2,"same restored identity must rehash after failed observation");
    }
    M::Cache cache;OwnedFile file{Identity(1)};std::string digest;
    Check(cache.SynchronizeInventory({1}),"unstable failure inventory");
    file.hash.clear();file.changeAfter=true;
    Check(!Measure(cache,file,0,digest)&&cache.Size()==0&&file.hashCalls==1,"unstable failed hash is not assigned a negative identity");
    file.changeAfter=false;
    Check(!Measure(cache,file,1,digest)&&file.hashCalls==2,"post-read version change permits immediate retry");
    file.identity.changeTime++;
    file.readAfter=false;
    Check(!Measure(cache,file,2,digest)&&file.hashCalls==3&&cache.Size()==0,"missing after key never stores old failure backoff");
    file.readAfter=true;file.hash=std::string(64,'b');
    Check(Measure(cache,file,3,digest)&&file.hashCalls==4,"unobserved after key allows recovery with fresh hash");
    file.identity.changeTime++;file.throwHash=true;
    bool threw=false;
    try{(void)Measure(cache,file,4,digest);}catch(const std::runtime_error&){threw=true;}
    Check(threw&&cache.Size()==0&&digest.empty(),"hash exception retains no reusable measurement");
}
static void FailedHashBackoff(){
    M::Cache cache;OwnedFile file{Identity(1)};std::string digest;
    file.hash.clear();Check(cache.SynchronizeInventory({1}),"backoff inventory");
    Check(!Measure(cache,file,100,digest)&&file.hashCalls==1,"first stable hash failure is attempted");
    for(uint64_t now:std::array<uint64_t,4>{{101,350,1000,5099}})
        Check(!Measure(cache,file,now,digest)&&file.hashCalls==1&&digest.empty(),"same complete identity waits less than five seconds");
    Check(!Measure(cache,file,5100,digest)&&file.hashCalls==2,"exact five-second deadline retries");
    file.hash=std::string(64,'c');
    Check(!Measure(cache,file,5101,digest)&&file.hashCalls==2,"recovery without a changed key waits only the bounded remaining delay");
    Check(Measure(cache,file,10100,digest)&&file.hashCalls==3,"successful retry clears the failed entry");
    Check(Measure(cache,file,10101,digest)&&file.hashCalls==3,"successful cached measurement has no old negative timer");

    file.hash.clear();file.identity.changeTime++;
    Check(!Measure(cache,file,11000,digest)&&file.hashCalls==4,"real version change can start a new failed measurement");
    file.identity.changeTime++;
    Check(!Measure(cache,file,11001,digest)&&file.hashCalls==5,"changed version bypasses old failure timer immediately");
    Check(cache.SynchronizeInventory({1,2}),"real inventory change accepted");
    Check(!Measure(cache,file,11002,digest)&&file.hashCalls==6,"inventory change clears negative timer");
    cache.ClearFailures();
    Check(!Measure(cache,file,11003,digest)&&file.hashCalls==7,"new verified approval can clear negative timer explicitly");
    Check(!Measure(cache,file,11002,digest)&&file.hashCalls==8,"monotonic rollback permits an immediate attempt");
    Check(!Measure(cache,file,11003,digest)&&file.hashCalls==8,"failed retry after rollback uses its new timestamp");
    cache.ClearFailures();
    const auto maximum=std::numeric_limits<uint64_t>::max();
    Check(!Measure(cache,file,maximum-1,digest)&&file.hashCalls==9,"failure near clock maximum is represented without addition");
    Check(!Measure(cache,file,maximum,digest)&&file.hashCalls==9,"near-maximum subtraction remains bounded");
    Check(!Measure(cache,file,0,digest)&&file.hashCalls==10,"clock rollback at maximum does not freeze retries");
}
static void InventoryCapacityAndIndependentMeasurements(){
    M::Cache cache;std::vector<uintptr_t> inventory;
    for(uintptr_t i=1;i<=64;++i)inventory.push_back(i);
    Check(cache.SynchronizeInventory(inventory),"sixty-four module inventory accepted");
    for(const auto module:inventory)
        Check(cache.RememberMeasured(Identity(module),std::string(64,'d')),"each bounded slot stores complete measurement only");
    Check(cache.Size()==64,"cache contains exactly sixty-four slots");
    Check(!cache.RememberMeasured(Identity(65),std::string(64,'e'))&&cache.Size()==64,"unlisted sixty-fifth identity cannot displace a confirmed entry");
    cache.ClearFailures();
    std::string digest;
    Check(cache.Lookup(Identity(1),0,digest)==M::LookupResult::Reuse,"approval change does not erase independent successful file measurement");
    inventory.push_back(65);
    Check(!cache.SynchronizeInventory(inventory)&&cache.Size()==0,"oversized inventory fails and clears measurement state");
    Check(cache.Lookup(Identity(1),0,digest)==M::LookupResult::Invalid&&digest.empty(),"invalid inventory cannot return an old measurement");
    Check(!cache.SynchronizeInventory({2,1})&&!cache.SynchronizeInventory({1,1})&&!cache.SynchronizeInventory({0,1}),"unordered duplicate and zero module inventories rejected");
    Check(cache.SynchronizeInventory({1}),"new valid inventory accepted");
    OwnedFile file{Identity(1)};
    Check(Measure(cache,file,0,digest)&&file.hashCalls==1,"zero file ID volume and timestamp are not invented rejection criteria");
    cache.Forget(1);
    Check(Measure(cache,file,1,digest)&&file.hashCalls==2,"explicit eviction forces a new complete measurement");
    Check(cache.SynchronizeInventory({2}),"different retained module identity invalidates previous inventory");
    file.identity=Identity(2);
    Check(Measure(cache,file,2,digest)&&file.hashCalls==3,"new module identity starts its own measurement");
}
int main(int argc,char** argv){
    const std::string mode=argc==2?argv[1]:"";
    unsigned prefixHashes=0;
    if(mode=="--prefix-legacy")prefixHashes=PrefixCounterexample<LegacyAllOrNothingProjection>();
    else if(mode=="--prefix-current")prefixHashes=PrefixCounterexample<CurrentMeasurementPath>();
    else if(mode=="--cache-controls"){
        ChangedKeys();ReadAndVersionFailures();FailedHashBackoff();InventoryCapacityAndIndependentMeasurements();
    }else{
        std::fprintf(stderr,"choose --prefix-legacy, --prefix-current or --cache-controls\n");return 2;
    }
    std::printf("{\"mode\":\"%s\",\"checks\":%u,\"failures\":%u,\"prefix_hash_invocations\":%u,\"owned_text_metadata_only\":true,\"PE_or_native_IO\":false}\n",
        mode.c_str(),checks,failures,prefixHashes);
    return failures?23:0;
}
