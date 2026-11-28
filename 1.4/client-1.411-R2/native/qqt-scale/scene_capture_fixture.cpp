// Test-only fixture DLL. Never ship this file's compiled library.
#include "gfx_asset_capture_test.cpp"
#include <cstdio>
static void WriteSceneFixture(const wchar_t* path,const std::vector<unsigned char>& bytes) {
    HANDLE file=CreateFileW(path,GENERIC_WRITE,0,nullptr,CREATE_ALWAYS,FILE_ATTRIBUTE_NORMAL,nullptr);
    if(file==INVALID_HANDLE_VALUE)return;DWORD written=0;
    ::WriteFile(file,bytes.data(),static_cast<DWORD>(bytes.size()),&written,nullptr);CloseHandle(file);
}
static int __cdecl FixtureSceneAsset(const unsigned char* hash,unsigned w,unsigned h,const unsigned char* rgba) {
    CreateDirectoryW(L"scene-assets",nullptr);
    std::wstring key;for(unsigned i=0;i<32;++i){key+=L"0123456789abcdef"[hash[i]>>4];key+=L"0123456789abcdef"[hash[i]&15];}
    std::vector<unsigned char> raw{'Q','S','A','2'};raw.insert(raw.end(),hash,hash+32);
    QqtSceneCodec::U16(raw,w);QqtSceneCodec::U16(raw,h);raw.insert(raw.end(),{'R','G','B','A'});raw.insert(raw.end(),rgba,rgba+size_t(w)*h*4);
    WriteSceneFixture((L"scene-assets/"+key+L".raw").c_str(),raw);
    auto zipped=QqtSceneCodec::Deflate(raw.data(),raw.size());if(zipped.empty())return 0;
    WriteSceneFixture((L"scene-assets/"+key+L".z").c_str(),zipped);return 1;
}
static void __cdecl FixtureSceneFrame(const unsigned char* data,unsigned size) {
    static unsigned number=0;wchar_t name[80];swprintf(name,80,L"scene-%04u.raw",++number);
    std::vector<unsigned char> raw(data,data+size);WriteSceneFixture(name,raw);
    swprintf(name,80,L"scene-%04u.z",number);WriteSceneFixture(name,QqtSceneCodec::Deflate(data,size));
}
extern "C" __declspec(dllexport) void __cdecl ArmSceneCaptureFixture() {if(testCurrentDevice)testCurrentDevice->TestSceneArm(FixtureSceneAsset,FixtureSceneFrame);}
extern "C" __declspec(dllexport) unsigned __cdecl ReadSceneCaptureFixtureStatus() {return testCurrentDevice?testCurrentDevice->TestSceneStatus():0;}
extern "C" __declspec(dllexport) int __cdecl CaptureSpectatorCompatibilityFixture(const wchar_t* path,int whole) {
    if(!testCurrentDevice || !testCurrentDevice->TestSpectatorCapture(whole!=0))return 0;
    const auto& pixels=testCurrentDevice->TestSpectatorPixels();
    const auto* begin=reinterpret_cast<const unsigned char*>(pixels.data());
    WriteSceneFixture(path,std::vector<unsigned char>(begin,begin+pixels.size()*4));return 1;
}
