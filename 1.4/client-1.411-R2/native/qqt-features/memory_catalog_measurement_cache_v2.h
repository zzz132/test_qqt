#pragma once
#include <algorithm>
#include <cstddef>
#include <cstdint>
#include <string>
#include <utility>
#include <vector>

// File measurement only. No approved catalog, module lease, scope, patch
// witness or qualification token is stored or returned by this cache.
// The existing monitor owner serializes access; no lock spans native hashing.
namespace QqtMemoryCatalogMeasurementV2 {
inline constexpr size_t maxFiles=64;
inline constexpr uint64_t failedHashRetryMilliseconds=5000;
struct FileIdentity {
    uintptr_t module=0;
    std::wstring path;
    uint32_t timestamp=0,imageSize=0,attributes=0,volumeSerial=0,linkCount=0;
    uint64_t fileIndex=0,fileSize=0,creationTime=0,lastWriteTime=0;
    int64_t changeTime=0;
    bool operator==(const FileIdentity& other)const{
        return module==other.module&&path==other.path&&timestamp==other.timestamp&&imageSize==other.imageSize&&
            attributes==other.attributes&&volumeSerial==other.volumeSerial&&linkCount==other.linkCount&&
            fileIndex==other.fileIndex&&fileSize==other.fileSize&&creationTime==other.creationTime&&
            lastWriteTime==other.lastWriteTime&&changeTime==other.changeTime;
    }
};
enum class LookupResult { Measure,Reuse,Backoff,Invalid };
inline bool MeasuredDigest(const std::string& value){
    if(value.size()!=64)return false;
    for(char c:value)if(!((c>='0'&&c<='9')||(c>='a'&&c<='f')))return false;
    return true;
}
class Cache {
public:
    bool SynchronizeInventory(const std::vector<uintptr_t>& modules){
        if(modules.empty()||modules.size()>maxFiles||!modules.front()||
           !std::is_sorted(modules.begin(),modules.end())||
           std::adjacent_find(modules.begin(),modules.end())!=modules.end()){
            Clear();return false;
        }
        if(modules!=inventory_){entries_.clear();inventory_=modules;}
        return true;
    }
    void Clear(){entries_.clear();inventory_.clear();}
    void ClearFailures(){
        entries_.erase(std::remove_if(entries_.begin(),entries_.end(),
            [](const Entry& entry){return entry.failed;}),entries_.end());
    }
    void Forget(uintptr_t module){
        entries_.erase(std::remove_if(entries_.begin(),entries_.end(),
            [=](const Entry& entry){return entry.identity.module==module;}),entries_.end());
    }
    LookupResult Lookup(const FileIdentity& identity,uint64_t now,std::string& digest){
        digest.clear();
        if(!KnownIdentity(identity)){Forget(identity.module);return LookupResult::Invalid;}
        auto entry=Find(identity.module);
        if(entry==entries_.end())return LookupResult::Measure;
        if(!(entry->identity==identity)){entries_.erase(entry);return LookupResult::Measure;}
        if(!entry->digest.empty()){digest=entry->digest;return LookupResult::Reuse;}
        if(entry->failed&&now>=entry->failedAt&&now-entry->failedAt<failedHashRetryMilliseconds)
            return LookupResult::Backoff;
        // Rollback and the exact expiry boundary permit a new attempt. The
        // old failure must not revive if a later clock value returns to it.
        entries_.erase(entry);return LookupResult::Measure;
    }
    bool RememberMeasured(const FileIdentity& identity,const std::string& digest){
        if(!KnownIdentity(identity)||!MeasuredDigest(digest)){Forget(identity.module);return false;}
        return Store(Entry{identity,digest,0,false});
    }
    bool RememberFailedHash(const FileIdentity& identity,uint64_t now){
        if(!KnownIdentity(identity)){Forget(identity.module);return false;}
        return Store(Entry{identity,{},now,true});
    }
    size_t Size()const{return entries_.size();}
private:
    struct Entry {FileIdentity identity;std::string digest;uint64_t failedAt=0;bool failed=false;};
    std::vector<Entry>::iterator Find(uintptr_t module){
        return std::find_if(entries_.begin(),entries_.end(),
            [=](const Entry& entry){return entry.identity.module==module;});
    }
    bool KnownIdentity(const FileIdentity& identity)const{
        // Timestamp, volume and file IDs may legitimately be zero. API success
        // and the caller's before/after equality establish measurement identity.
        return identity.module&&!identity.path.empty()&&identity.imageSize&&
            std::binary_search(inventory_.begin(),inventory_.end(),identity.module);
    }
    bool Store(Entry value){
        auto old=Find(value.identity.module);
        if(old!=entries_.end()){*old=std::move(value);return true;}
        if(entries_.size()>=maxFiles)return false;
        entries_.push_back(std::move(value));return true;
    }
    std::vector<uintptr_t> inventory_;
    std::vector<Entry> entries_;
};

// Production and owned counting fixtures use this same decision path. The
// adapters supply identity observations, one hash operation and the existing
// monotonic clock. A returned SHA is still only a completed file measurement.
template<class ReadIdentity,class HashFile,class Clock>
bool Measure(Cache& cache,uintptr_t module,ReadIdentity readIdentity,HashFile hashFile,Clock clock,std::string& digest){
    digest.clear();
    try{
        FileIdentity before;
        if(!readIdentity(before)||before.module!=module){cache.Forget(module);return false;}
        const auto lookup=cache.Lookup(before,clock(),digest);
        if(lookup==LookupResult::Invalid||lookup==LookupResult::Backoff)return false;
        if(lookup==LookupResult::Measure)digest=hashFile();
        // A hit must pass the same complete after-key check as a fresh hash.
        FileIdentity after;
        if(!readIdentity(after)||!(before==after)){
            cache.Forget(module);digest.clear();return false;
        }
        if(!MeasuredDigest(digest)){
            cache.RememberFailedHash(before,clock());digest.clear();return false;
        }
        if(lookup==LookupResult::Measure&&!cache.RememberMeasured(before,digest)){
            cache.Forget(module);digest.clear();return false;
        }
        return true;
    }catch(...){cache.Forget(module);digest.clear();throw;}
}
} // namespace QqtMemoryCatalogMeasurementV2
