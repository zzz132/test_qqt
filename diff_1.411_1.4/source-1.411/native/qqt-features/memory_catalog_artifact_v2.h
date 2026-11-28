#pragma once
#include <windows.h>
#include "memory_own_directory_io.h"
#include <array>
#include <string>
#include <stdexcept>
#include <vector>
#include "memory_catalog_set_v2.h"

// Only exact fixed public leaf names beside the current sampler. No directory
// listing, remote fetch, original game control or writable file is opened.
namespace QqtMemoryWindowV2 {
enum class CatalogArtifactPresence : uint32_t { Absent=0,Regular=1,Rejected=2,Unknown=3 };
struct CatalogArtifactIdentity {
    BY_HANDLE_FILE_INFORMATION file{};int64_t changed=0;
};
inline bool SameCatalogArtifactIdentity(const CatalogArtifactIdentity& a,const CatalogArtifactIdentity& b){
    const auto& x=a.file;const auto& y=b.file;
    // Last access time may change because of this read, and is not identity.
    return a.changed==b.changed&&x.dwFileAttributes==y.dwFileAttributes&&x.dwVolumeSerialNumber==y.dwVolumeSerialNumber&&
        x.nNumberOfLinks==y.nNumberOfLinks&&x.nFileIndexHigh==y.nFileIndexHigh&&x.nFileIndexLow==y.nFileIndexLow&&
        x.nFileSizeHigh==y.nFileSizeHigh&&x.nFileSizeLow==y.nFileSizeLow&&
        CompareFileTime(&x.ftCreationTime,&y.ftCreationTime)==0&&CompareFileTime(&x.ftLastWriteTime,&y.ftLastWriteTime)==0;
}
struct CatalogArtifactObservation {
    std::string leaf;CatalogArtifactPresence presence=CatalogArtifactPresence::Unknown;
    DWORD error=0;CatalogArtifactIdentity identity;
    bool operator==(const CatalogArtifactObservation& other)const{
        return leaf==other.leaf&&presence==other.presence&&error==other.error&&
            (presence==CatalogArtifactPresence::Absent||SameCatalogArtifactIdentity(identity,other.identity));
    }
};
struct CatalogArtifactHandle {
    HANDLE value=INVALID_HANDLE_VALUE;
    explicit CatalogArtifactHandle(HANDLE handle):value(handle){}
    ~CatalogArtifactHandle(){if(value!=INVALID_HANDLE_VALUE)CloseHandle(value);}
    CatalogArtifactHandle(const CatalogArtifactHandle&)=delete;
    CatalogArtifactHandle& operator=(const CatalogArtifactHandle&)=delete;
};
inline bool CatalogLocalDirectory(const std::wstring& directory){
    // Pure containment only. Descendant opens enforce the held-root boundary.
    return !directory.empty()&&directory.back()==L'\\'&&QqtOwnDirectoryIO::ContainsDirectory(directory);
}
inline bool CatalogArtifactDirectory(HMODULE sampler,std::wstring& directory){
    directory.clear();if(!sampler)return false;
    std::array<wchar_t,32768> name{};const DWORD length=GetModuleFileNameW(sampler,name.data(),DWORD(name.size()));
    if(!length||length>=name.size())return false;
    std::wstring path(name.data(),length);
    for(auto& c:path)if(c==L'/')c=L'\\';
    const auto slash=path.find_last_of(L'\\');if(slash==std::wstring::npos)return false;
    directory=path.substr(0,slash+1);
    if(!CatalogLocalDirectory(directory)){directory.clear();return false;}
    return true;
}
inline bool CatalogArtifactPath(const std::wstring& directory,const std::string& leaf,std::wstring& path){
    path.clear();if(!CatalogPublicLeaf(leaf)||!CatalogLocalDirectory(directory))return false;
    path=directory;for(unsigned char c:leaf)path.push_back(wchar_t(c));
    return path.size()<32768;
}
inline CatalogArtifactPresence CatalogArtifactFacts(HANDLE file,CatalogArtifactIdentity& identity,DWORD& error){
    identity={};error=0;FILE_BASIC_INFO basic{};
    if(GetFileType(file)!=FILE_TYPE_DISK||!GetFileInformationByHandle(file,&identity.file)||
       !GetFileInformationByHandleEx(file,FileBasicInfo,&basic,sizeof(basic))){error=GetLastError();return CatalogArtifactPresence::Unknown;}
    identity.changed=basic.ChangeTime.QuadPart;
    // Recall/offline attributes may otherwise hydrate remote/cloud data. They
    // are unsupported public inputs, not permission to download anything.
    constexpr DWORD recallAttributes=0x00040000u|0x00400000u;
    if(identity.file.nNumberOfLinks!=1||(identity.file.dwFileAttributes&
       (FILE_ATTRIBUTE_DIRECTORY|FILE_ATTRIBUTE_REPARSE_POINT|FILE_ATTRIBUTE_OFFLINE|recallAttributes)))return CatalogArtifactPresence::Rejected;
    return CatalogArtifactPresence::Regular;
}
inline CatalogArtifactObservation ObserveCatalogArtifact(const std::wstring& directory,const std::string& leaf){
    CatalogArtifactObservation out;out.leaf=leaf;std::wstring path;
    if(!CatalogArtifactPath(directory,leaf,path)){out.error=ERROR_INVALID_NAME;return out;}
    CatalogArtifactHandle file(QqtOwnDirectoryIO::Open(path.c_str(),FILE_READ_ATTRIBUTES,
        FILE_SHARE_READ|FILE_SHARE_WRITE|FILE_SHARE_DELETE,true));
    if(file.value==INVALID_HANDLE_VALUE){
        out.error=GetLastError();
        if(out.error==ERROR_FILE_NOT_FOUND){out.presence=CatalogArtifactPresence::Absent;out.error=0;}
        return out;
    }
    out.presence=CatalogArtifactFacts(file.value,out.identity,out.error);return out;
}
inline bool ReadCatalogArtifact(const std::wstring& directory,const std::string& leaf,size_t maximum,size_t exact,
    std::string& bytes,CatalogArtifactObservation& observation){
    bytes.clear();observation={};observation.leaf=leaf;
    try{
        if(!maximum||maximum>maxCatalogSetRoleBytes||exact>maximum)return false;
        std::wstring path;if(!CatalogArtifactPath(directory,leaf,path)){observation.error=ERROR_INVALID_NAME;return false;}
        // No write or delete sharing during the actual read. Existing writers
        // make this attempt unavailable instead of creating a mixed snapshot.
        CatalogArtifactHandle file(QqtOwnDirectoryIO::Open(path.c_str(),GENERIC_READ,FILE_SHARE_READ));
        if(file.value==INVALID_HANDLE_VALUE){
            observation.error=GetLastError();
            if(observation.error==ERROR_FILE_NOT_FOUND){observation.presence=CatalogArtifactPresence::Absent;observation.error=0;}
            return false;
        }
        observation.presence=CatalogArtifactFacts(file.value,observation.identity,observation.error);
        const auto& before=observation.identity.file;
        if(observation.presence!=CatalogArtifactPresence::Regular||before.nFileSizeHigh||!before.nFileSizeLow||
           before.nFileSizeLow>maximum||(exact&&before.nFileSizeLow!=exact))return false;
        bytes.resize(before.nFileSizeLow);DWORD received=0;
        if(!ReadFile(file.value,&bytes[0],DWORD(bytes.size()),&received,nullptr)||received!=bytes.size()){bytes.clear();return false;}
        CatalogArtifactIdentity after;DWORD afterError=0;
        if(CatalogArtifactFacts(file.value,after,afterError)!=CatalogArtifactPresence::Regular||
           !SameCatalogArtifactIdentity(observation.identity,after)||!CatalogLocalDirectory(directory)){
            bytes.clear();return false;
        }
        // Check that the exact fixed path still names this observed file,
        // rather than accepting a handle after an ancestor/path replacement.
        const auto current=ObserveCatalogArtifact(directory,leaf);
        if(!(current==observation)){bytes.clear();return false;}
        return true;
    }catch(...){bytes.clear();return false;}
}
class CatalogArtifactSnapshot {
public:
    HMODULE sampler=nullptr;std::wstring directory;
    bool Initialize(HMODULE owner){sampler=owner;observed_.clear();return CatalogArtifactDirectory(owner,directory);}
    void Record(const CatalogArtifactObservation& observation){
        for(auto& old:observed_)if(old.leaf==observation.leaf){old=observation;return;}
        if(observed_.size()>=5+3*maxCatalogSetVariants)throw std::length_error("bounded catalog artifact snapshot");
        observed_.push_back(observation);
    }
    CatalogArtifactObservation Probe(const std::string& leaf){auto result=ObserveCatalogArtifact(directory,leaf);Record(result);return result;}
    bool Read(const std::string& leaf,size_t maximum,size_t exact,std::string& bytes){
        CatalogArtifactObservation observed;const bool ok=ReadCatalogArtifact(directory,leaf,maximum,exact,bytes,observed);Record(observed);return ok;
    }
    bool Current()const{
        std::wstring currentDirectory;
        if(!sampler||observed_.empty()||!CatalogArtifactDirectory(sampler,currentDirectory)||currentDirectory!=directory)return false;
        for(const auto& old:observed_)if(!(ObserveCatalogArtifact(directory,old.leaf)==old))return false;
        return true;
    }
    size_t Count()const{return observed_.size();}
private:
    std::vector<CatalogArtifactObservation> observed_;
};
} // namespace QqtMemoryWindowV2
