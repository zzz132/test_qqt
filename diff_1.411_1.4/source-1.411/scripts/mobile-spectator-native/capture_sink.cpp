// Isolated capture sink for the ORIGINAL production d3d8.dll. Never ship it.
#include "../../native/qqt-features/scene_codec.h"
#include <string>
#include <cstdio>

static unsigned frames=0;
static bool Write(const std::wstring& path,const std::vector<unsigned char>& bytes) {
    HANDLE f=CreateFileW(path.c_str(),GENERIC_WRITE,0,nullptr,CREATE_ALWAYS,FILE_ATTRIBUTE_NORMAL,nullptr);
    if(f==INVALID_HANDLE_VALUE)return false;
    DWORD written=0;bool okay=WriteFile(f,bytes.data(),static_cast<DWORD>(bytes.size()),&written,nullptr)!=0&&written==bytes.size();CloseHandle(f);return okay;
}
extern "C" __declspec(dllexport) int __cdecl QqtSceneRequest() {return 1;}
extern "C" __declspec(dllexport) int __cdecl QqtSceneAsset(const unsigned char* hash,unsigned width,unsigned height,const unsigned char* rgba) {
    if(!hash||!rgba||!width||!height||width>1024||height>1024)return 0;
    CreateDirectoryW(L"scene-assets",nullptr);std::wstring name=L"scene-assets/";
    for(unsigned i=0;i<32;++i){name+=L"0123456789abcdef"[hash[i]>>4];name+=L"0123456789abcdef"[hash[i]&15];}
    std::vector<unsigned char> raw{'Q','S','A','2'};raw.insert(raw.end(),hash,hash+32);
    QqtSceneCodec::U16(raw,width);QqtSceneCodec::U16(raw,height);raw.insert(raw.end(),{'R','G','B','A'});raw.insert(raw.end(),rgba,rgba+size_t(width)*height*4);
    auto zipped=QqtSceneCodec::Deflate(raw.data(),raw.size());return !zipped.empty()&&Write(name+L".z",zipped);
}
extern "C" __declspec(dllexport) void __cdecl QqtSceneSubmit(const unsigned char* data,unsigned length) {
    if(!data||length<20||std::memcmp(data,"QSC2",4))return;
    wchar_t file[64];swprintf(file,64,L"scene-%04u.raw",++frames);std::vector<unsigned char> raw(data,data+length);
    if(!Write(file,raw))return;
    auto zipped=QqtSceneCodec::Deflate(data,length);swprintf(file,64,L"scene-%04u.z",frames);if(!zipped.empty())Write(file,zipped);
}
extern "C" __declspec(dllexport) unsigned __cdecl CaptureFrameCount() {return frames;}
