// Root-only Windows x86 fixture. AUTHOR: NOT_COMPILED / NOT_RUN.
// Reads only this executable's own module/file and one newly created text file.
// No supplied game image, other process, trust anchor, catalog, scope, observer
// or QualificationToken is used. No production header is rewritten or mocked.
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
#include <array>
#include <cstdio>
#include <string>
#include <utility>
#include <vector>
#include "memory_catalog_runtime_v2.h"

static_assert(sizeof(void*)==4,"Use the pinned x86 compiler, not an x64 build.");
namespace {
namespace V2=QqtMemoryWindowV2;
namespace M=QqtMemoryCatalogMeasurementV2;
unsigned checks=0,failures=0,moduleHashes=0,fileHashes=0;
void Check(bool condition,const char* label){
    ++checks;
    if(!condition){++failures;std::fprintf(stderr,"FAIL %s\n",label);}
}
struct RetainedSelf {
    HMODULE module=nullptr;
    bool Acquire(){
        const HMODULE self=GetModuleHandleW(nullptr);
        if(!self||!GetModuleHandleExW(GET_MODULE_HANDLE_EX_FLAG_FROM_ADDRESS,
            reinterpret_cast<LPCWSTR>(self),&module))return false;
        return module==self;
    }
    ~RetainedSelf(){if(module)FreeLibrary(module);}
};
struct OwnedText {
    std::wstring path;
    bool owned=false;
    bool Create(){
        std::array<wchar_t,32768> temporary{};
        const DWORD count=GetTempPathW(DWORD(temporary.size()),temporary.data());
        if(!count||count>=temporary.size())return false;
        const auto suffix=std::to_wstring(GetCurrentProcessId())+L"-"+std::to_wstring(GetTickCount64());
        for(unsigned attempt=0;attempt<32;++attempt){
            path=std::wstring(temporary.data(),count)+L"qqt-s03-a10-owned-"+suffix+L"-"+std::to_wstring(attempt)+L".txt";
            HANDLE file=CreateFileW(path.c_str(),GENERIC_WRITE,FILE_SHARE_READ|FILE_SHARE_WRITE|FILE_SHARE_DELETE,
                nullptr,CREATE_NEW,FILE_ATTRIBUTE_NORMAL,nullptr);
            if(file!=INVALID_HANDLE_VALUE){CloseHandle(file);owned=true;return true;}
            if(GetLastError()!=ERROR_FILE_EXISTS&&GetLastError()!=ERROR_ALREADY_EXISTS)return false;
        }
        return false;
    }
    bool Write(const std::string& bytes){
        if(!owned)return false;
        HANDLE file=CreateFileW(path.c_str(),GENERIC_WRITE,FILE_SHARE_READ|FILE_SHARE_WRITE|FILE_SHARE_DELETE,
            nullptr,OPEN_EXISTING,FILE_ATTRIBUTE_NORMAL,nullptr);
        if(file==INVALID_HANDLE_VALUE)return false;
        LARGE_INTEGER start{};DWORD written=0;
        const bool ok=SetFilePointerEx(file,start,nullptr,FILE_BEGIN)&&SetEndOfFile(file)&&
            WriteFile(file,bytes.data(),DWORD(bytes.size()),&written,nullptr)&&written==bytes.size()&&FlushFileBuffers(file);
        CloseHandle(file);return ok;
    }
    bool Remove(){
        if(!owned)return false;
        const bool removed=DeleteFileW(path.c_str())!=FALSE;
        if(removed)owned=false;
        return removed;
    }
    ~OwnedText(){if(owned)DeleteFileW(path.c_str());}
};

// Transparent counted COMPOSITION of the same production Measure helper and
// native identity/hash callbacks. The only addition is a counter immediately
// before the real FileHash::Compute call. This is not a hook into the separate
// unmodified ObserveOwnCatalogFile wrapper; that wrapper is also invoked below.
bool CountedModule(M::Cache& cache,HMODULE module,V2::OwnCatalogFile& out){
    out={};std::string digest;
    const auto read=[&](M::FileIdentity& identity){
        V2::OwnCatalogFile current;
        if(!V2::ObserveOwnCatalogFileIdentity(module,current))return false;
        identity=V2::OwnCatalogIdentity(current);out=std::move(current);return true;
    };
    const auto hash=[&](){
        ++moduleHashes;
        QqtIntegrity15::FileHash actual;
        return actual.Compute(out.path.c_str());
    };
    if(!M::Measure(cache,reinterpret_cast<uintptr_t>(module),read,hash,[](){return GetTickCount64();},digest))return false;
    out.sha256=std::move(digest);return true;
}
bool OwnModuleChecks(){
    RetainedSelf self;
    if(!self.Acquire()){Check(false,"own executable loader reference prerequisite");return false;}
    const auto address=reinterpret_cast<uintptr_t>(self.module);
    M::Cache direct;
    Check(direct.SynchronizeInventory({address}),"fixture-only one-module measurement inventory");
    V2::OwnCatalogFile first;
    if(!V2::ObserveOwnCatalogFile(self.module,direct,first)){
        Check(false,"unmodified production wrapper measures own executable");return false;
    }
    Check(M::MeasuredDigest(first.sha256)&&direct.Size()==1,"real wrapper stores one complete disk measurement");
    const auto firstIdentity=V2::OwnCatalogIdentity(first);
    V2::OwnCatalogFile reused;
    Check(CountedModule(direct,self.module,reused)&&reused.sha256==first.sha256&&moduleHashes==0,
        "real wrapper measurement is reused without a counted hash callback");

    M::Cache counted;
    Check(counted.SynchronizeInventory({address}),"fresh own-module counted inventory");
    for(unsigned attempt=0;attempt<20;++attempt){
        V2::OwnCatalogFile measured;
        Check(CountedModule(counted,self.module,measured),"actual complete native identity/hash path");
        Check(V2::OwnCatalogIdentity(measured)==firstIdentity&&measured.sha256==first.sha256,
            "own executable stays the same complete identity and measured digest");
    }
    Check(moduleHashes==1,"twenty stable native measurements call real BCrypt file hash once");
    // This direct wrapper call has no test counter. Its return/digest checks
    // establish shared cache interoperability, not a new hash-count claim.
    V2::OwnCatalogFile final;
    Check(V2::ObserveOwnCatalogFile(self.module,counted,final)&&V2::OwnCatalogIdentity(final)==firstIdentity&&final.sha256==first.sha256,
        "unmodified wrapper can consume the counted composition's cache");
    return true;
}

bool CountedOwnedText(M::Cache& cache,OwnedText& file,bool changeBeforeAfter,std::string& digest){
    unsigned observations=0;
    bool mutationAttempted=false,mutationSucceeded=false;
    const auto read=[&](M::FileIdentity& identity){
        ++observations;
        if(observations==2&&changeBeforeAfter){
            mutationAttempted=true;
            mutationSucceeded=file.Write("QQT S03 A10 own text: third and deliberately longer version\n");
            if(!mutationSucceeded)return false;
        }
        V2::OwnCatalogFile facts;
        // These two fields are explicit FILE-SLOT labels, not measured module
        // facts. This text file is not a PE and is never passed to the module
        // tracker, a catalog verifier or any qualification function.
        facts.handle=reinterpret_cast<HMODULE>(uintptr_t(1));facts.imageSize=1;
        facts.path=file.path;
        if(!QqtIntegrity15::FileFacts(file.path.c_str(),facts.facts,facts.changed))return false;
        identity=V2::OwnCatalogIdentity(facts);return true;
    };
    const auto hash=[&](){
        ++fileHashes;
        QqtIntegrity15::FileHash actual;
        return actual.Compute(file.path.c_str());
    };
    const bool measured=M::Measure(cache,uintptr_t(1),read,hash,[](){return GetTickCount64();},digest);
    if(changeBeforeAfter)Check(mutationAttempted&&mutationSucceeded,"owned after-key mutation prerequisite actually completed");
    return measured;
}
bool OwnTextVersionChecks(){
    OwnedText file;
    if(!file.Create()||!file.Write("QQT S03 A10 own text v1\n")){
        Check(false,"new own non-PE text file prerequisite");return false;
    }
    M::Cache cache;std::string first,reused,changed;
    Check(cache.SynchronizeInventory({1}),"owned text-slot inventory is explicit fixture data");
    Check(CountedOwnedText(cache,file,false,first)&&fileHashes==1,"native hash of new own text");
    Check(CountedOwnedText(cache,file,false,reused)&&fileHashes==1&&first==reused,"unchanged native file facts reuse text hash");
    Check(file.Write("QQT S03 A10 own text: second longer version\n"),"change only own text file");
    Check(CountedOwnedText(cache,file,false,changed)&&fileHashes==2&&changed!=first,"real file size/version change rehashes immediately");
    Check(!CountedOwnedText(cache,file,true,reused)&&reused.empty()&&cache.Size()==0&&fileHashes==2,
        "cache hit rejects actual file change between before and after identity reads");
    Check(CountedOwnedText(cache,file,false,reused)&&fileHashes==3&&reused!=changed,
        "changed after-key forces fresh complete hash on recovery");
    Check(file.Remove(),"remove only fixture-created text file");
    Check(!CountedOwnedText(cache,file,false,changed)&&changed.empty()&&cache.Size()==0&&fileHashes==3,
        "real missing-file identity failure evicts cached measurement without a hash");
    return true;
}
}
int main(int argc,char**){
    if(argc!=1){std::fprintf(stderr,"This fixture accepts no external file or module path.\n");return 2;}
    const bool moduleOK=OwnModuleChecks();
    const bool textOK=OwnTextVersionChecks();
    std::printf("{\"checks\":%u,\"failures\":%u,\"counted_own_module_FileHash_calls\":%u,\"counted_own_text_FileHash_calls\":%u,\"module_prerequisite\":%s,\"text_prerequisite\":%s,\"actual_Win32_and_BCrypt\":true,\"production_wrapper_macros_or_edits\":false,\"text_file_module_labels_are_fixture_only\":true,\"qualified_catalog_or_game_proved\":false}\n",
        checks,failures,moduleHashes,fileHashes,moduleOK?"true":"false",textOK?"true":"false");
    return failures?23:0;
}
