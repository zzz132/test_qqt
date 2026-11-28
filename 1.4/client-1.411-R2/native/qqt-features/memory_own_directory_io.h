#pragma once
#ifndef NOMINMAX
#define NOMINMAX
#endif
#include <windows.h>
#include <winternl.h>
#include <array>
#include <cstring>
#include <mutex>
#include <string>
#include <vector>

// File IO is confined to the directory of this process's executable. The one
// trusted root may resolve a compatibility junction once. Descendant opens are
// single-component, relative to retained handles, and never follow reparses.
// This does not certify an excluded module or a complete process inventory.
namespace QqtOwnDirectoryIO {
constexpr ULONG dontReparse = 0x00001000;
constexpr ULONG caseInsensitive = 0x00000040;
constexpr ULONG fileOpen = 1;
constexpr ULONG directoryFile = 0x00000001;
constexpr ULONG sequentialOnly = 0x00000004;
constexpr ULONG synchronousNonalert = 0x00000020;
constexpr ULONG nonDirectoryFile = 0x00000040;
constexpr ULONG openReparsePoint = 0x00200000;
constexpr DWORD reparseEncountered = 4395;

#ifdef QQT_OWN_DIRECTORY_IO_TEST
struct Counters { unsigned rootOpens=0,relativeOpens=0,attributeQueries=0,outside=0,reparses=0; };
inline Counters counters;
#define QQT_OWN_IO_COUNT(field) (++::QqtOwnDirectoryIO::counters.field)
#else
#define QQT_OWN_IO_COUNT(field) ((void)0)
#endif

class Handle {
public:
    explicit Handle(HANDLE value=INVALID_HANDLE_VALUE):value_(value){}
    ~Handle(){Reset();}
    Handle(const Handle&)=delete;Handle& operator=(const Handle&)=delete;
    HANDLE Get()const{return value_;}
    HANDLE Release(){HANDLE result=value_;value_=INVALID_HANDLE_VALUE;return result;}
    void Reset(HANDLE next=INVALID_HANDLE_VALUE){const DWORD error=GetLastError();
        if(value_!=INVALID_HANDLE_VALUE)CloseHandle(value_);value_=next;SetLastError(error);}
private:HANDLE value_;
};

inline bool EqualPrefix(const std::wstring& value,const std::wstring& prefix){
    return value.size()>=prefix.size()&&prefix.size()<=32767&&
        CompareStringOrdinal(value.data(),int(prefix.size()),prefix.data(),int(prefix.size()),TRUE)==CSTR_EQUAL;
}

// Pure lexical normalization; never query a drive, path, file or ancestor.
inline bool Normalize(const wchar_t* input,std::wstring& out,bool directory=false){
    out.clear();if(!input)return false;
    size_t size=0;while(size<32768&&input[size])++size;
    if(!size||size>=32768)return false;
    out.assign(input,size);
    for(auto& ch:out)if(ch==L'/')ch=L'\\';
    if(out.compare(0,4,L"\\\\?\\")==0)out.erase(0,4);
    if(out.size()<3||!((out[0]>=L'A'&&out[0]<=L'Z')||(out[0]>=L'a'&&out[0]<=L'z'))||
       out[1]!=L':'||out[2]!=L'\\')return false;
    if(directory&&out.back()!=L'\\')out.push_back(L'\\');
    size_t start=3;unsigned count=0;
    for(size_t i=3;i<=out.size();++i){
        if(i<out.size()&&out[i]!=L'\\'){
            if(out[i]<32||out[i]==L':'||out[i]==L'*'||out[i]==L'?'||out[i]==L'"'||
               out[i]==L'<'||out[i]==L'>'||out[i]==L'|')return false;
            continue;
        }
        if(i==start){if(directory&&i==out.size())break;return false;}
        const auto part=out.substr(start,i-start);
        if(part==L"."||part==L".."||part.back()==L'.'||part.back()==L' '||++count>64)return false;
        start=i+1;
    }
    if(!directory&&out.back()==L'\\')return false;
    return true;
}

using Create = NTSTATUS(NTAPI*)(PHANDLE,ACCESS_MASK,POBJECT_ATTRIBUTES,PIO_STATUS_BLOCK,
    PLARGE_INTEGER,ULONG,ULONG,ULONG,ULONG,PVOID,ULONG);
using DosError = ULONG(NTAPI*)(NTSTATUS);
template<class T> inline T Symbol(HMODULE module,const char* name){
    T result=nullptr;const FARPROC symbol=GetProcAddress(module,name);
    static_assert(sizeof(result)==sizeof(symbol),"Windows function pointer ABI");
    std::memcpy(&result,&symbol,sizeof(result));return result;
}
inline HANDLE RelativeOpen(HANDLE parent,const std::wstring& component,DWORD access,DWORD share,ULONG options){
    static const HMODULE ntdll=GetModuleHandleW(L"ntdll.dll");
    static const Create create=ntdll?Symbol<Create>(ntdll,"NtCreateFile"):nullptr;
    static const DosError dos=ntdll?Symbol<DosError>(ntdll,"RtlNtStatusToDosError"):nullptr;
    if(!create||!dos||component.empty()||component.size()>32767){SetLastError(ERROR_NOT_SUPPORTED);return INVALID_HANDLE_VALUE;}
    UNICODE_STRING name{};name.Buffer=const_cast<PWSTR>(component.data());
    name.Length=USHORT(component.size()*sizeof(wchar_t));name.MaximumLength=name.Length;
    OBJECT_ATTRIBUTES attributes{};attributes.Length=sizeof(attributes);attributes.RootDirectory=parent;
    attributes.ObjectName=&name;attributes.Attributes=caseInsensitive|dontReparse;
    IO_STATUS_BLOCK status{};HANDLE handle=INVALID_HANDLE_VALUE;
    QQT_OWN_IO_COUNT(relativeOpens);
    const NTSTATUS result=create(&handle,ACCESS_MASK(access|SYNCHRONIZE),&attributes,&status,nullptr,
        FILE_ATTRIBUTE_NORMAL,share,fileOpen,options|synchronousNonalert|openReparsePoint,nullptr,0);
    if(result<0){const DWORD error=dos(result);if(error==reparseEncountered)QQT_OWN_IO_COUNT(reparses);
        SetLastError(error);return INVALID_HANDLE_VALUE;}
    return handle;
}

class Scope {
public:
    Scope()=default;Scope(const Scope&)=delete;Scope& operator=(const Scope&)=delete;
    bool ContainsDirectory(const std::wstring& path){
        std::wstring relative;return Relative(path.c_str(),relative,true);
    }
    bool ContainsFile(const wchar_t* path){
        std::wstring relative;return Relative(path,relative,false);
    }
    HANDLE Open(const wchar_t* path,DWORD access,DWORD share,bool allowDirectory=false,bool sequential=false){
        try{
            std::wstring relative;if(!Relative(path,relative,false))return INVALID_HANDLE_VALUE;
            HANDLE parent=root_.Get();std::array<Handle,64> parents;size_t depth=0;
            size_t start=0;
            for(;;){
                const auto slash=relative.find(L'\\',start);
                if(slash==std::wstring::npos)break;
                if(depth>=parents.size()){SetLastError(ERROR_FILENAME_EXCED_RANGE);return INVALID_HANDLE_VALUE;}
                Handle next(RelativeOpen(parent,relative.substr(start,slash-start),
                    FILE_READ_ATTRIBUTES|FILE_TRAVERSE,FILE_SHARE_READ|FILE_SHARE_WRITE,directoryFile));
                if(next.Get()==INVALID_HANDLE_VALUE)return INVALID_HANDLE_VALUE;
                if(!Check(next.Get(),true))return INVALID_HANDLE_VALUE;
                // Retain every ancestor until the leaf open and attribute checks finish.
                parents[depth].Reset(next.Release());parent=parents[depth++].Get();start=slash+1;
            }
            ULONG options=allowDirectory?0:nonDirectoryFile;if(sequential)options|=sequentialOnly;
            Handle file(RelativeOpen(parent,relative.substr(start),access,share,options));
            if(file.Get()==INVALID_HANDLE_VALUE||!Check(file.Get(),allowDirectory))return INVALID_HANDLE_VALUE;
            return file.Release();
        }catch(...){SetLastError(ERROR_NOT_ENOUGH_MEMORY);return INVALID_HANDLE_VALUE;}
    }
private:
    static bool Check(HANDLE handle,bool allowDirectory){
        BY_HANDLE_FILE_INFORMATION info{};QQT_OWN_IO_COUNT(attributeQueries);
        if(GetFileType(handle)!=FILE_TYPE_DISK||!GetFileInformationByHandle(handle,&info))return false;
        if(info.dwFileAttributes&FILE_ATTRIBUTE_REPARSE_POINT){QQT_OWN_IO_COUNT(reparses);SetLastError(reparseEncountered);return false;}
        if(!allowDirectory&&(info.dwFileAttributes&FILE_ATTRIBUTE_DIRECTORY)){SetLastError(ERROR_DIRECTORY);return false;}
        return true;
    }
    bool Ensure(){
        std::lock_guard<std::mutex> lock(mutex_);
        if(root_.Get()!=INVALID_HANDLE_VALUE)return true;
        const uint64_t now=GetTickCount64();if(failed_&&now>=failedAt_&&now-failedAt_<5000){SetLastError(ERROR_NOT_READY);return false;}
        failed_=true;failedAt_=now;
        try{
            std::array<wchar_t,32768> path{};const DWORD count=GetModuleFileNameW(nullptr,path.data(),DWORD(path.size()));
            std::wstring image;if(!count||count>=path.size()||!Normalize(path.data(),image))return false;
            const auto slash=image.find_last_of(L'\\');if(slash==std::wstring::npos)return false;
            const auto alias=image.substr(0,slash+1);
            const auto drive=alias.substr(0,3);const UINT type=GetDriveTypeW(drive.c_str());
            if(type!=DRIVE_FIXED&&type!=DRIVE_REMOVABLE&&type!=DRIVE_RAMDISK&&type!=DRIVE_CDROM){SetLastError(ERROR_NOT_SUPPORTED);return false;}
            // The only full-path open: this already-known executable directory.
            QQT_OWN_IO_COUNT(rootOpens);
            Handle root(CreateFileW(alias.c_str(),FILE_READ_ATTRIBUTES|FILE_TRAVERSE,
                FILE_SHARE_READ|FILE_SHARE_WRITE,nullptr,OPEN_EXISTING,FILE_FLAG_BACKUP_SEMANTICS,nullptr));
            if(root.Get()==INVALID_HANDLE_VALUE)return false;
            std::array<wchar_t,32768> resolved{};const DWORD length=GetFinalPathNameByHandleW(root.Get(),resolved.data(),DWORD(resolved.size()),0);
            std::wstring final;if(!length||length>=resolved.size()||!Normalize(resolved.data(),final,true))return false;
            BY_HANDLE_FILE_INFORMATION info{};if(!GetFileInformationByHandle(root.Get(),&info)||
                !(info.dwFileAttributes&FILE_ATTRIBUTE_DIRECTORY)||GetFileType(root.Get())!=FILE_TYPE_DISK)return false;
            alias_=alias;final_=std::move(final);root_.Reset(root.Release());failed_=false;return true;
        }catch(...){SetLastError(ERROR_NOT_ENOUGH_MEMORY);return false;}
    }
    bool Relative(const wchar_t* path,std::wstring& relative,bool directory){
        relative.clear();std::wstring normalized;
        if(!Normalize(path,normalized,directory)){QQT_OWN_IO_COUNT(outside);SetLastError(ERROR_ACCESS_DENIED);return false;}
        if(!Ensure())return false;
        const std::wstring* selected=nullptr;
        if(EqualPrefix(normalized,alias_))selected=&alias_;else if(EqualPrefix(normalized,final_))selected=&final_;
        if(!selected){QQT_OWN_IO_COUNT(outside);SetLastError(ERROR_ACCESS_DENIED);return false;}
        relative=normalized.substr(selected->size());
        if(directory){if(!relative.empty()&&relative.back()==L'\\')relative.pop_back();return true;}
        if(relative.empty()){SetLastError(ERROR_INVALID_NAME);return false;}
        return true;
    }
    std::mutex mutex_;Handle root_;std::wstring alias_,final_;bool failed_=false;uint64_t failedAt_=0;
};
inline Scope& ProcessScope(){static Scope scope;return scope;}
inline HANDLE Open(const wchar_t* path,DWORD access,DWORD share,bool allowDirectory=false,bool sequential=false){
    return ProcessScope().Open(path,access,share,allowDirectory,sequential);
}
inline bool ContainsDirectory(const std::wstring& path){return ProcessScope().ContainsDirectory(path);}
inline bool ContainsFile(const wchar_t* path){return ProcessScope().ContainsFile(path);}
} // namespace QqtOwnDirectoryIO
#undef QQT_OWN_IO_COUNT
