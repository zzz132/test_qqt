#pragma once
#include <windows.h>
#include <vector>
#include <cstdint>
#include <cstring>
#include <string>

// The game ships zlib1.dll. Resolve its C ABI from the loaded copy or the
// absolute sibling of this component; never change global DLL search paths.
namespace QqtSceneCodec {
inline std::vector<unsigned char> Deflate(const unsigned char* data,size_t length) {
    using Compress=int(__cdecl*)(unsigned char*,unsigned long*,const unsigned char*,unsigned long,int);
    static Compress compress=[]()->Compress {
        HMODULE module=GetModuleHandleW(L"zlib1.dll");
        if(!module) {
            HMODULE owner=nullptr;wchar_t file[32768];
            if(!GetModuleHandleExW(GET_MODULE_HANDLE_EX_FLAG_FROM_ADDRESS|GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT,reinterpret_cast<LPCWSTR>(&Deflate),&owner))return nullptr;
            DWORD n=GetModuleFileNameW(owner,file,32768);if(!n || n>=32768)return nullptr;
            std::wstring path(file,n);auto slash=path.find_last_of(L"\\/");if(slash==std::wstring::npos)return nullptr;
            path.resize(slash+1);path+=L"zlib1.dll";
            module=LoadLibraryExW(path.c_str(),nullptr,LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|LOAD_LIBRARY_SEARCH_DEFAULT_DIRS);
        }
        return module?reinterpret_cast<Compress>(GetProcAddress(module,"compress2")):nullptr;
    }();
    if(!compress || !data || !length || length>4*1024*1024+4096)return {};
    unsigned long capacity=static_cast<unsigned long>(length+length/1000+128);
    std::vector<unsigned char> result(capacity);
    if(compress(result.data(),&capacity,data,static_cast<unsigned long>(length),1)!=0)return {};
    result.resize(capacity);return result;
}
inline void U16(std::vector<unsigned char>& out,unsigned value) {out.push_back(static_cast<unsigned char>(value));out.push_back(static_cast<unsigned char>(value>>8));}
inline void U32(std::vector<unsigned char>& out,uint32_t value) {for(unsigned i=0;i<4;++i)out.push_back(static_cast<unsigned char>(value>>(i*8)));}
inline void Float(std::vector<unsigned char>& out,float value) {uint32_t bits=0;std::memcpy(&bits,&value,4);U32(out,bits);}
}
