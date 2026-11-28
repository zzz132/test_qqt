// Compiles the exact production ModuleCache body, extracted by the runner.
// Host adapters use real owned files, POSIX stat and OpenSSL SHA256. They do
// not emulate Win32 loader/CNG contracts and cannot satisfy the Windows gate.
#include <openssl/evp.h>
#include <sys/stat.h>
#include <algorithm>
#include <array>
#include <cstdint>
#include <filesystem>
#include <fstream>
#include <functional>
#include <iomanip>
#include <iostream>
#include <memory>
#include <sstream>
#include <stdexcept>
#include <string>
#include <utility>
#include <vector>

using DWORD=uint32_t;
using HMODULE=void*;
struct FILETIME {uint32_t dwLowDateTime=0,dwHighDateTime=0;};
struct BY_HANDLE_FILE_INFORMATION {
    DWORD dwFileAttributes=0;FILETIME ftCreationTime{},ftLastAccessTime{},ftLastWriteTime{};
    DWORD dwVolumeSerialNumber=0,nFileSizeHigh=0,nFileSizeLow=0,nNumberOfLinks=0,nFileIndexHigh=0,nFileIndexLow=0;
};
static uint64_t TimeValue(const FILETIME& value){return uint64_t(value.dwHighDateTime)<<32|value.dwLowDateTime;}
static FILETIME FileTime(uint64_t value){return {uint32_t(value),uint32_t(value>>32)};}
static int CompareFileTime(const FILETIME* one,const FILETIME* two){return TimeValue(*one)<TimeValue(*two)?-1:TimeValue(*one)>TimeValue(*two)?1:0;}
static uint64_t clockValue=10000;
static uint64_t GetTickCount64(){return clockValue;}
static std::filesystem::path fixturePath;
static DWORD GetModuleFileNameW(HMODULE,wchar_t* out,DWORD capacity){
    const auto path=fixturePath.wstring();if(path.size()+1>capacity)return capacity;
    std::copy(path.begin(),path.end(),out);out[path.size()]=0;return DWORD(path.size());
}
struct Counts {unsigned metadata=0,hashes=0,opens=0,reads=0,eof=0;} counts;
static unsigned failMetadataAt=0,checks=0;
enum class HashFailure { None,BeforeRead,AfterFirstRead };
static HashFailure nextHashFailure=HashFailure::None;
static std::function<void(BY_HANDLE_FILE_INFORMATION&,int64_t&)> metadataChange;
static std::function<void()> afterHash;
static void Check(bool value,const char* name){++checks;if(!value)throw std::runtime_error(name);}
static std::string HexDigest(const unsigned char* bytes,size_t size){
    constexpr char digits[]="0123456789abcdef";std::string out;
    for(size_t i=0;i<size;++i){out+=digits[bytes[i]>>4];out+=digits[bytes[i]&15];}return out;
}
static std::string Digest(const std::vector<unsigned char>& bytes){
    std::array<unsigned char,EVP_MAX_MD_SIZE> result{};unsigned length=0;
    if(EVP_Digest(bytes.data(),bytes.size(),result.data(),&length,EVP_sha256(),nullptr)!=1||length!=32)
        throw std::runtime_error("host SHA256 failed");
    return HexDigest(result.data(),length);
}
static void Write(const std::filesystem::path& path,const std::vector<unsigned char>& data){
    std::ofstream file(path,std::ios::binary|std::ios::trunc);
    file.write(reinterpret_cast<const char*>(data.data()),std::streamsize(data.size()));
    if(!file)throw std::runtime_error("owned fixture write failed");
}
static uint64_t Inode(const std::filesystem::path& path){
    struct stat facts{};if(::stat(path.c_str(),&facts)!=0)throw std::runtime_error("owned fixture stat failed");
    return uint64_t(facts.st_ino);
}
static void Replace(const std::vector<unsigned char>& data){
    auto next=fixturePath;next+=".replacement";Write(next,data);
    std::filesystem::rename(next,fixturePath);
}

namespace QqtIntegrity15 {
struct ModuleView {uintptr_t base=0;bool verified=false;};
struct ModuleSpec {const char* name;const char* sha256;uint32_t preferredBase,timestamp,imageSize;};
static bool KnownHeaders(uintptr_t base,const ModuleSpec& expected){return base!=0&&expected.imageSize!=0;}
static bool Hex(const std::string& text,size_t size){
    return text.size()==size&&std::all_of(text.begin(),text.end(),[](char c){return (c>='0'&&c<='9')||(c>='a'&&c<='f');});
}
static bool FileFacts(const wchar_t* path,BY_HANDLE_FILE_INFORMATION& out,int64_t& changed){
    ++counts.metadata;if(counts.metadata==failMetadataAt)return false;
    struct stat facts{};const std::filesystem::path file(path);
    if(::stat(file.c_str(),&facts)!=0||!S_ISREG(facts.st_mode))return false;
    out.dwFileAttributes=uint32_t(facts.st_mode);out.dwVolumeSerialNumber=uint32_t(facts.st_dev);
    out.nNumberOfLinks=uint32_t(facts.st_nlink);
    const auto inode=uint64_t(facts.st_ino),size=uint64_t(facts.st_size);
    out.nFileIndexLow=uint32_t(inode);out.nFileIndexHigh=uint32_t(inode>>32);
    out.nFileSizeLow=uint32_t(size);out.nFileSizeHigh=uint32_t(size>>32);
    const auto modified=uint64_t(facts.st_mtim.tv_sec)*1000000000+uint64_t(facts.st_mtim.tv_nsec);
    changed=int64_t(facts.st_ctim.tv_sec)*1000000000+int64_t(facts.st_ctim.tv_nsec);
    // Linux ctime is only a host test adapter for the separate Win32 fields.
    out.ftCreationTime=FileTime(uint64_t(changed));out.ftLastWriteTime=FileTime(modified);
    if(metadataChange)metadataChange(out,changed);
    return true;
}
class FileHash {
public:
    std::string Compute(const wchar_t* path){
        ++counts.hashes;const auto failure=nextHashFailure;nextHashFailure=HashFailure::None;
        std::ifstream file(std::filesystem::path(path),std::ios::binary);++counts.opens;
        if(!file||failure==HashFailure::BeforeRead)return {};
        std::unique_ptr<EVP_MD_CTX,decltype(&EVP_MD_CTX_free)> hash(EVP_MD_CTX_new(),&EVP_MD_CTX_free);
        if(!hash||EVP_DigestInit_ex(hash.get(),EVP_sha256(),nullptr)!=1)throw std::runtime_error("host hash init");
        std::array<unsigned char,65536> buffer{};
        for(;;){
            file.read(reinterpret_cast<char*>(buffer.data()),std::streamsize(buffer.size()));++counts.reads;
            const auto size=file.gcount();
            if(!size){if(file.bad())return {};++counts.eof;break;}
            if(failure==HashFailure::AfterFirstRead)return {};
            if(EVP_DigestUpdate(hash.get(),buffer.data(),size_t(size))!=1)throw std::runtime_error("host hash update");
        }
        std::array<unsigned char,EVP_MAX_MD_SIZE> bytes{};unsigned size=0;
        if(EVP_DigestFinal_ex(hash.get(),bytes.data(),&size)!=1||size!=32)throw std::runtime_error("host hash finish");
        if(afterHash){auto callback=std::move(afterHash);afterHash={};callback();}
        return HexDigest(bytes.data(),size);
    }
};
#include "module_cache_under_test.inc"
} // namespace QqtIntegrity15

struct Row {std::string name;Counts value;};
static std::vector<Row> rows;
static void Reset(){counts={};failMetadataAt=0;nextHashFailure=HashFailure::None;metadataChange={};afterHash={};clockValue=10000;}
static void Record(const std::string& name){rows.push_back({name,counts});}
static void NoProof(const QqtIntegrity15::ModuleCache& cache,uintptr_t base){
    std::wstring path;BY_HANDLE_FILE_INFORMATION facts{};int64_t changed=0;
    Check(!cache.ObservedVersion(base,path,facts,changed),"failure must not expose verified evidence");
}
static int Run(int argc,char** argv){
    Check(argc==2,"owned output directory required");
    std::filesystem::create_directory(argv[1]);fixturePath=std::filesystem::path(argv[1])/"owned.bin";
    std::vector<unsigned char> data(196625);for(size_t i=0;i<data.size();++i)data[i]=static_cast<unsigned char>(i*37+11);
    const auto digest=Digest(data);Write(fixturePath,data);
    const auto path=fixturePath.wstring();constexpr uintptr_t base=0x400000;
    const QqtIntegrity15::ModuleSpec expected{"owned.bin",digest.c_str(),uint32_t(base),77,0x10000};
    const auto inspect=[&](QqtIntegrity15::ModuleCache& cache){return cache.InspectImage(base,path.c_str(),expected);};
    {
        Reset();QqtIntegrity15::ModuleCache cache;nextHashFailure=HashFailure::AfterFirstRead;
        Check(!inspect(cache).verified,"first completed read failure is unknown");NoProof(cache,base);
        Check(counts.hashes==1&&counts.metadata==2&&counts.eof==0,"failed hash requires stable before/after identity");
        for(unsigned i=1;i<20;++i){clockValue=10000+i*250;
            Check(!inspect(cache).verified,"before phase stays unknown in cooldown");
            Check(!inspect(cache).verified,"after phase stays unknown in cooldown");}
        clockValue=14999;Check(!inspect(cache).verified&&counts.hashes==1,"hash retry held through 4999 ms");
        Check(counts.metadata==41,"full identity metadata still observed on each attempt");
        clockValue=15000;Check(inspect(cache).verified&&counts.hashes==2&&counts.eof==1,"exact expiry retries and reaches EOF");
        clockValue=15250;Check(inspect(cache).verified&&counts.hashes==2,"success reuses complete measurement");
        Record("hash_failure_before_and_after_stages_5s");
    }
    {
        Reset();QqtIntegrity15::ModuleCache cache;nextHashFailure=HashFailure::BeforeRead;
        Check(!inspect(cache).verified,"completed pre-read hash failure");
        clockValue=9999;Check(inspect(cache).verified&&counts.hashes==2,"hash failure clock rollback retries");
        clockValue=10100;Check(inspect(cache).verified&&counts.hashes==2,"old failure cannot revive after rollback");
        Record("hash_failure_clock_rollback");
    }
    {
        Reset();QqtIntegrity15::ModuleCache cache;nextHashFailure=HashFailure::AfterFirstRead;
        Check(!inspect(cache).verified,"failed old file version");const auto prior=Inode(fixturePath);
        Replace(data);Check(Inode(fixturePath)!=prior,"actual replacement has a new file identity");
        clockValue=10001;Check(inspect(cache).verified&&counts.hashes==2&&counts.eof==1,"real replacement retries before cooldown expiry");
        Record("hash_failure_real_file_replacement");
    }
    const std::vector<std::pair<std::string,std::function<void(BY_HANDLE_FILE_INFORMATION&,int64_t&)>>> changes={
        {"attributes",[](auto& x,auto&){x.dwFileAttributes^=0x100;}},
        {"volume",[](auto& x,auto&){++x.dwVolumeSerialNumber;}},
        {"links",[](auto& x,auto&){++x.nNumberOfLinks;}},
        {"file_id_high",[](auto& x,auto&){++x.nFileIndexHigh;}},
        {"file_id_low",[](auto& x,auto&){++x.nFileIndexLow;}},
        {"size_high",[](auto& x,auto&){++x.nFileSizeHigh;}},
        {"size_low",[](auto& x,auto&){++x.nFileSizeLow;}},
        {"creation_high",[](auto& x,auto&){++x.ftCreationTime.dwHighDateTime;}},
        {"creation_low",[](auto& x,auto&){++x.ftCreationTime.dwLowDateTime;}},
        {"write_high",[](auto& x,auto&){++x.ftLastWriteTime.dwHighDateTime;}},
        {"write_low",[](auto& x,auto&){++x.ftLastWriteTime.dwLowDateTime;}},
        {"change_time",[](auto&,auto& changed){++changed;}}
    };
    for(const auto& change:changes){
        Reset();QqtIntegrity15::ModuleCache cache;nextHashFailure=HashFailure::BeforeRead;
        Check(!inspect(cache).verified,"field mutation starts from completed failure");metadataChange=change.second;
        clockValue=10001;Check(inspect(cache).verified&&counts.hashes==2,"each full identity field invalidates failure");
        Record("identity_"+change.first);
    }
    for(unsigned failureCall:{1u,2u}){
        Reset();QqtIntegrity15::ModuleCache cache;failMetadataAt=failureCall;
        Check(!inspect(cache).verified,"metadata failure before/after must be unknown");NoProof(cache,base);
        const auto initial=counts;Replace(data);clockValue=14999;
        Check(!inspect(cache).verified&&counts.hashes==initial.hashes&&counts.metadata==initial.metadata,
            "metadata failure coarse cooldown explicitly defers same-path change discovery");
        clockValue=15000;Check(inspect(cache).verified&&counts.hashes==initial.hashes+1,"metadata expiry retries to success");
        Record(failureCall==1?"metadata_before_5s":"metadata_after_5s");
        Reset();QqtIntegrity15::ModuleCache rollback;failMetadataAt=failureCall;
        Check(!inspect(rollback).verified,"metadata rollback starts failed");const auto before=counts.hashes;
        clockValue=9999;Check(inspect(rollback).verified&&counts.hashes==before+1,"metadata clock rollback retries");
        clockValue=10001;Check(inspect(rollback).verified&&counts.hashes==before+1,"metadata failure does not revive");
        Record(failureCall==1?"metadata_before_rollback":"metadata_after_rollback");
    }
    const auto other=std::filesystem::path(argv[1])/"other.bin";Write(other,data);const auto otherPath=other.wstring();
    for(unsigned field=0;field<5;++field){
        Reset();QqtIntegrity15::ModuleCache cache;failMetadataAt=1;
        const std::string wrongDigest(64,'0');auto initial=expected;if(field==2)initial.sha256=wrongDigest.c_str();
        Check(!cache.InspectImage(base,path.c_str(),initial).verified,"metadata request change starts failed");
        auto updated=expected;uintptr_t updatedBase=base;const wchar_t* updatedPath=path.c_str();
        if(field==0)updatedBase+=0x100000;
        if(field==1)updatedPath=otherPath.c_str();
        if(field==3)++updated.timestamp;
        if(field==4)++updated.imageSize;
        clockValue=10001;
        Check(cache.InspectImage(updatedBase,updatedPath,updated).verified&&counts.hashes==1,"request change invalidates coarse failure");
        Record(std::string("metadata_request_change_")+std::to_string(field));
    }
    {
        Reset();QqtIntegrity15::ModuleCache cache;afterHash=[&]{Replace(data);};
        Check(!inspect(cache).verified,"before/after real replacement rejects completed digest");NoProof(cache,base);
        clockValue=10001;Check(inspect(cache).verified&&counts.hashes==2,"unstable identity is remeasured without false cached completion");
        Record("real_replacement_between_before_after");
    }
    {
        Reset();QqtIntegrity15::ModuleCache cache;Check(inspect(cache).verified,"before phase initially verified");
        Replace(data);clockValue=10001;nextHashFailure=HashFailure::AfterFirstRead;
        Check(!inspect(cache).verified&&counts.hashes==2,"after phase genuine hash failure revokes completion");NoProof(cache,base);
        clockValue=10251;Check(!inspect(cache).verified&&counts.hashes==2,"next before phase does not repeat failed after hash");
        clockValue=15001;Check(inspect(cache).verified&&counts.hashes==3,"failed after phase eventually recovers");
        Record("verified_before_failed_after_recovers");
    }
    {
        Reset();QqtIntegrity15::ModuleCache cache;auto changed=data;changed[0]^=0x7f;Replace(changed);
        Check(!inspect(cache).verified&&counts.hashes==1&&counts.eof==1,"complete mismatch is not a crypto failure");
        clockValue=50000;Check(!inspect(cache).verified&&counts.hashes==1,"complete mismatch retains original unchanged-identity behavior");
        Replace(data);Check(inspect(cache).verified&&counts.hashes==2,"complete mismatch recovers on real version change");
        Record("completed_digest_mismatch");
    }
    std::cout<<"{\"scope\":\"EXACT_MODULECACHE_BODY_WITH_HOST_IO_ADAPTERS\",\"checks\":"<<checks
        <<",\"failures\":0,\"windows\":\"NOT_RUN\",\"cases\":[";
    for(size_t i=0;i<rows.size();++i){const auto& row=rows[i];if(i)std::cout<<',';
        std::cout<<"{\"name\":"<<std::quoted(row.name)<<",\"metadata\":"<<row.value.metadata<<",\"hashes\":"<<row.value.hashes
            <<",\"opens\":"<<row.value.opens<<",\"reads\":"<<row.value.reads<<",\"eof\":"<<row.value.eof<<'}';}
    std::cout<<"]}\n";return 0;
}
int main(int argc,char** argv){try{return Run(argc,argv);}catch(const std::exception& error){std::cerr<<"FAIL "<<error.what()<<'\n';return 1;}}
