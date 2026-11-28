#pragma once
#include "memory_window_v2.h"
#include "integrity15.h"
#include "memory_catalog_artifact_v2.h"

namespace QqtMemoryWindowV2 {
static_assert(sizeof(void*)==4,"memorywindow-v2 native adapter requires Windows x86");
inline bool OwnImageReadable(uintptr_t address,size_t size,uintptr_t base,uint32_t imageSize) {
    if(!size||!base||address<base||uint64_t(address)+size>uint64_t(base)+imageSize)return false;
    MEMORY_BASIC_INFORMATION p{};
    if(VirtualQuery(reinterpret_cast<const void*>(address),&p,sizeof(p))!=sizeof(p)||p.State!=MEM_COMMIT||p.Type!=MEM_IMAGE||
        reinterpret_cast<uintptr_t>(p.AllocationBase)!=base||(p.Protect&(PAGE_GUARD|PAGE_NOACCESS))||
        uint64_t(address)+size>uint64_t(reinterpret_cast<uintptr_t>(p.BaseAddress))+p.RegionSize)return false;
    // A legal installer with a temporarily writable code page is health only.
    const DWORD protection=p.Protect&0xff;
    return protection==PAGE_READONLY||protection==PAGE_EXECUTE_READ;
}
inline bool ReadOwnWindow(uintptr_t address,void* output,size_t size,size_t& count,void*) {
    count=0;if(!output)return false;
    const std::array<uintptr_t,2> bases{{reinterpret_cast<uintptr_t>(GetModuleHandleW(nullptr)),reinterpret_cast<uintptr_t>(GetModuleHandleW(L"QQTSection.dll"))}};
    for(const auto& w:windows){
        const auto base=bases[w.module-1];if(!base||address!=base+w.rva||size!=w.width)continue;
        if(!OwnImageReadable(address,size,base,imageSizes[w.module-1]))return false;
        SIZE_T received=0;const bool read=ReadProcessMemory(GetCurrentProcess(),reinterpret_cast<const void*>(address),output,size,&received)!=FALSE;
        count=static_cast<size_t>(received);return read&&received==size&&OwnImageReadable(address,size,base,imageSizes[w.module-1]);
    }
    return false;
}
inline std::string CommandMAC(const std::array<unsigned char,32>& key,const std::array<unsigned char,16>& identity,const std::string& command){
    constexpr char domain[]="QQTang memorywindow command v2";QqtIntegrity15::MAC mac;return mac.Compute(key,identity,domain,sizeof(domain),command);
}
inline std::string NoticeMAC(const std::array<unsigned char,32>& key,const std::array<unsigned char,16>& identity,const std::string& notice){
    constexpr char domain[]="QQTang memorywindow notice v2";QqtIntegrity15::MAC mac;return mac.Compute(key,identity,domain,sizeof(domain),notice);
}
struct CatalogTrustAnchor {
    // Root's reviewed, immutable P-256 public X||Y, each 32-byte big endian.
    // Missing/all-zero anchor cannot qualify a sample. No private key here.
    std::array<unsigned char,64> publicXY{};
    // A final new-format Root anchor pins a positive reviewed generation floor.
    // Zero preserves explicit legacy compatibility for existing source callers.
    uint32_t minimumCatalogSetGeneration=0;
};
inline bool CatalogSHA256Raw(const std::string& bytes,std::array<unsigned char,32>& digest){
    if(bytes.empty()||bytes.size()>16384)return false;
    BCRYPT_ALG_HANDLE algorithm=nullptr;BCRYPT_HASH_HANDLE hash=nullptr;DWORD size=0,written=0;std::vector<unsigned char> object;
    bool ok=false;
    if(BCryptOpenAlgorithmProvider(&algorithm,BCRYPT_SHA256_ALGORITHM,nullptr,0)>=0&&
        BCryptGetProperty(algorithm,BCRYPT_OBJECT_LENGTH,reinterpret_cast<PUCHAR>(&size),sizeof(size),&written,0)>=0&&written==sizeof(size)&&size){
        object.resize(size);
        if(BCryptCreateHash(algorithm,&hash,object.data(),size,nullptr,0,0)>=0&&
            BCryptHashData(hash,reinterpret_cast<PUCHAR>(const_cast<char*>(bytes.data())),ULONG(bytes.size()),0)>=0&&
            BCryptFinishHash(hash,digest.data(),ULONG(digest.size()),0)>=0)ok=true;
    }
    if(hash)BCryptDestroyHash(hash);
    if(algorithm)BCryptCloseAlgorithmProvider(algorithm,0);
    if(!ok)digest={};
    return ok;
}
inline std::string CatalogSHA256(const std::string& bytes,void*){
    std::array<unsigned char,32> digest{};if(!CatalogSHA256Raw(bytes,digest))return {};
    constexpr char hex[]="0123456789abcdef";std::string out;for(auto b:digest){out+=hex[b>>4];out+=hex[b&15];}return out;
}
inline bool VerifyCatalogSignature(const std::string& bytes,const std::array<unsigned char,64>& signature,void* argument){
    const auto* anchor=static_cast<const CatalogTrustAnchor*>(argument);if(!anchor)return false;
    bool present=false;for(auto b:anchor->publicXY)present|=b!=0;if(!present)return false;
    std::array<unsigned char,32> digest{};if(!CatalogSHA256Raw(bytes,digest))return false;
    struct PublicBlob{BCRYPT_ECCKEY_BLOB header;std::array<unsigned char,64> xy;} blob{};
    blob.header.dwMagic=BCRYPT_ECDSA_PUBLIC_P256_MAGIC;blob.header.cbKey=32;blob.xy=anchor->publicXY;
    BCRYPT_ALG_HANDLE algorithm=nullptr;BCRYPT_KEY_HANDLE key=nullptr;bool ok=false;
    if(BCryptOpenAlgorithmProvider(&algorithm,BCRYPT_ECDSA_P256_ALGORITHM,nullptr,0)>=0&&
        BCryptImportKeyPair(algorithm,nullptr,BCRYPT_ECCPUBLIC_BLOB,&key,reinterpret_cast<PUCHAR>(&blob),ULONG(sizeof(blob)),0)>=0){
        ok=BCryptVerifySignature(key,nullptr,digest.data(),ULONG(digest.size()),const_cast<PUCHAR>(signature.data()),ULONG(signature.size()),0)>=0;
    }
    if(key)BCryptDestroyKey(key);
    if(algorithm)BCryptCloseAlgorithmProvider(algorithm,0);
    return ok;
}
inline bool ReadOwnCatalogArtifact(HMODULE sampler,bool signature,std::string& bytes){
    bytes.clear();std::wstring directory;
    if(!CatalogArtifactDirectory(sampler,directory))return false;
    CatalogArtifactObservation observed;
    return ReadCatalogArtifact(directory,signature?"qqt-memory-v2.catalog.sig":"qqt-memory-v2.catalog",
        signature?64:maxCatalogArtifactBytes,signature?64:0,bytes,observed);
}
inline QualificationToken LoadOwnQualification(HMODULE sampler,const CatalogTrustAnchor& anchor,const QualificationMeasurement& measurement){
    // Retired single-shot convenience: no production caller existed in the
    // reviewed composition. It cannot prove the source-lifetime new-format
    // latch, exact complete selection or Configure floor. Keep its ABI/source
    // signature for compatibility, but issue no qualification. Production uses
    // the stateful RuntimeQualificationSource; QualificationToken::Verify stays
    // the unchanged lower-level cryptographic/lifetime primitive.
    (void)sampler;(void)anchor;(void)measurement;return {};
}
} // namespace QqtMemoryWindowV2
