#pragma once
#include <windows.h>
#include <cwchar>
#include <iterator>

namespace QqtDisplayOptions {
inline bool ConfigPath(wchar_t (&path)[32768]) {
    const DWORD length=GetModuleFileNameW(nullptr,path,DWORD(std::size(path)));
    if(!length || length>=std::size(path))return false;
    wchar_t* slash=std::wcsrchr(path,L'\\');
    constexpr wchar_t suffix[]=L"config\\HDUI.ini";
    if(!slash || size_t(slash+1-path)+std::size(suffix)>std::size(path))return false;
    std::wmemcpy(slash+1,suffix,std::size(suffix));
    return true;
}
inline int Preference(int value=-1) {
    wchar_t path[32768]{};
    if(!ConfigPath(path))return value==-1?0:-1;
    if(value==-1)return GetPrivateProfileIntW(L"Renderer",L"hdEnabled",0,path)==1 ? 1 : 0;
    if(value!=0 && value!=1)return -1;
    return WritePrivateProfileStringW(L"Renderer",L"hdEnabled",value?L"1":L"0",path) ? value : -1;
}
inline bool EnabledAtStartup() {
    // The login screen may change the saved choice while a device or scene is live.
    static const bool enabled=Preference()==1;
    return enabled;
}
}
