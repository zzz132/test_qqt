#pragma once
#include <windows.h>
#include <algorithm>
#include <vector>
#include <string>
#include <cstdint>
namespace QqtSceneCodec {
// z_stream uses the shipped zlib C ABI. Check complete consumption and a
// bounded output; uncompress() alone would accept trailing compressed input.
inline bool InflateBounded(const std::vector<unsigned char>& encoded,size_t limit,std::vector<unsigned char>& output) {
    if(encoded.empty() || encoded.size()>UINT32_MAX || !limit || limit>=UINT32_MAX)return false;
    struct Stream {
        unsigned char* next_in;unsigned avail_in;unsigned long total_in;
        unsigned char* next_out;unsigned avail_out;unsigned long total_out;
        char* msg;void* state;
        void* (__cdecl* alloc)(void*,unsigned,unsigned);void (__cdecl* free)(void*,void*);void* opaque;
        int data_type;unsigned long adler,reserved;
    };
    static HMODULE module=[]()->HMODULE {
        HMODULE found=GetModuleHandleW(L"zlib1.dll");if(found)return found;
        HMODULE owner=nullptr;wchar_t file[32768];
        if(!GetModuleHandleExW(GET_MODULE_HANDLE_EX_FLAG_FROM_ADDRESS|GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT,reinterpret_cast<LPCWSTR>(&InflateBounded),&owner))return nullptr;
        DWORD size=GetModuleFileNameW(owner,file,32768);if(!size || size>=32768)return nullptr;
        std::wstring path(file,size);auto slash=path.find_last_of(L"\\/");if(slash==std::wstring::npos)return nullptr;
        path.resize(slash+1);path+=L"zlib1.dll";
        return LoadLibraryExW(path.c_str(),nullptr,LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|LOAD_LIBRARY_SEARCH_DEFAULT_DIRS);
    }();
    if(!module)return false;
    using Init=int(__cdecl*)(Stream*,const char*,int);using Run=int(__cdecl*)(Stream*,int);using End=int(__cdecl*)(Stream*);using Version=const char*(__cdecl*)();
    static auto init=reinterpret_cast<Init>(GetProcAddress(module,"inflateInit_"));
    static auto run=reinterpret_cast<Run>(GetProcAddress(module,"inflate"));
    static auto end=reinterpret_cast<End>(GetProcAddress(module,"inflateEnd"));
    static auto version=reinterpret_cast<Version>(GetProcAddress(module,"zlibVersion"));
    if(!init || !run || !end || !version)return false;
    Stream stream{};if(init(&stream,version(),sizeof(stream))!=0)return false;
    stream.next_in=const_cast<unsigned char*>(encoded.data());
    stream.avail_in=static_cast<unsigned>(encoded.size());
    int result;
    do {
        try {
            output.resize((std::min)(size_t(stream.total_out) + 64*1024, limit + 1));
        } catch (...) {
            end(&stream);
            output.clear();
            return false;
        }
        stream.next_out=output.data()+stream.total_out;
        stream.avail_out=static_cast<unsigned>(output.size()-stream.total_out);
        result=run(&stream,0);
    } while(result==0 && !stream.avail_out && stream.total_out<=limit);
    const size_t size=stream.total_out;
    const bool okay=result==1 && stream.total_in==encoded.size() && !stream.avail_in && size<=limit;
    const int close=end(&stream);if(!okay || close!=0){output.clear();return false;}
    output.resize(size);return true;
}
inline bool Inflate(const std::vector<unsigned char>& encoded,size_t limit,std::vector<unsigned char>& output) {
    constexpr size_t SceneLimit = 4*1024*1024+4096;
    return encoded.size()<=SceneLimit && limit<=SceneLimit && InflateBounded(encoded,limit,output);
}
}
