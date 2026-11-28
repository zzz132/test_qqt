// Original GFX + production scaler wiring, in a hidden window. Test DLL only.
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <cstdint>
#include <vector>
#include "third_party/d3d8.h"

template<class T> static T Method(void* api,int slot) {
    return reinterpret_cast<T>((*static_cast<void***>(api))[slot]);
}
static void Check(bool ok,const char* label) {
    if(!ok){fprintf(stderr,"FAIL %s\n",label);std::exit(1);}
    printf("PASS %s\n",label);fflush(stdout);
}
static LRESULT CALLBACK Window(HWND hwnd,UINT message,WPARAM w,LPARAM l) {
    if(message==WM_GETMINMAXINFO) {
        auto* limits=reinterpret_cast<MINMAXINFO*>(l);
        limits->ptMaxSize={8192,8192};limits->ptMaxTrackSize={8192,8192};return 0;
    }
    return DefWindowProcW(hwnd,message,w,l);
}
using Init=bool(__thiscall*)(void*,HWND,int,int,bool);
using Upload=DWORD(__thiscall*)(void*,DWORD*);
using Release=void(__thiscall*)(void*,DWORD);
using Begin=HRESULT(__thiscall*)(void*);
using End=HRESULT(__thiscall*)(void*);
using Quad=DWORD(__thiscall*)(void*,float*,DWORD,DWORD,DWORD);
using PolygonDraw=DWORD(__thiscall*)(void*,float*,DWORD,DWORD,DWORD,DWORD);
using Destroy=void*(__thiscall*)(void*,DWORD);
using Geometry=int(__cdecl*)(void*,DWORD,DWORD*);
using Capture=HRESULT(__cdecl*)(void*,const wchar_t*);
static DWORD UploadPixels(void* api,Upload upload,std::vector<DWORD>& pixels,DWORD width,DWORD height) {
    DWORD descriptor[7]={8,width,height,width*4,0,0,DWORD(reinterpret_cast<uintptr_t>(pixels.data()))};
    return upload(api,descriptor);
}
static void DrawCapture(void* api,Quad quad,PolygonDraw polygon,DWORD image,DWORD background,
                        float* vertices,DWORD count,bool usePolygon,Capture capture,const wchar_t* path) {
    Check(SUCCEEDED(Method<Begin>(api,54)(api)),"begin");
    using Draw=DWORD(__thiscall*)(void*,DWORD,int,int,DWORD,int);
    Check(Method<Draw>(api,58)(api,background,0,0,0,255)==1,"background");
    // GFX normalizes the supplied polygon in-place; give it a private copy.
    float scratch[20];std::memcpy(scratch,vertices,sizeof(scratch));
    DWORD result=usePolygon?polygon(api,scratch,count,image,0xffffffff,0):quad(api,scratch,image,0xffffffff,0);
    Check(result==0,"draw HRESULT");
    Check(SUCCEEDED(Method<End>(api,55)(api)),"end");
    auto* device=*reinterpret_cast<IDirect3DDevice8**>(static_cast<char*>(api)+0x24);
    Check(SUCCEEDED(capture(device,path)),"capture");
}
int main(int argc,char** argv) {
    const bool expected=argc==2 && std::strcmp(argv[1],"enabled")==0;
    const bool rejected=argc==2 && std::strcmp(argv[1],"corrupt")==0;
    SetProcessDPIAware();Check(SUCCEEDED(CoInitializeEx(nullptr,COINIT_APARTMENTTHREADED)),"COM");
    HMODULE gfx=LoadLibraryW(L"GFX.dll");Check(gfx!=nullptr,"original GFX load");
    auto create=reinterpret_cast<void*(__cdecl*)()>(GetProcAddress(gfx,"CreateInterface"));Check(create!=nullptr,"factory");
    WNDCLASSW wc{};wc.hInstance=GetModuleHandleW(nullptr);wc.lpfnWndProc=Window;wc.lpszClassName=L"QQTang.HDRuntime.QA";
    Check(RegisterClassW(&wc)!=0,"window class");
    HWND hwnd=CreateWindowW(wc.lpszClassName,L"hidden HD runtime test",WS_POPUP,0,0,800,600,nullptr,nullptr,wc.hInstance,nullptr);
    Check(hwnd!=nullptr,"hidden window");
    void* api=create();Check(api!=nullptr,"interface");
    Check(Method<Init>(api,51)(api,hwnd,800,600,false),"native init");
    HMODULE proxy=GetModuleHandleW(L"d3d8.dll");
    using CacheStatus=int(__cdecl*)(uint64_t*);
    auto cacheStatus=reinterpret_cast<CacheStatus>(GetProcAddress(proxy,"GetHDPixelCacheStatus"));
    auto checkPlanes=reinterpret_cast<int(__cdecl*)()>(GetProcAddress(proxy,"CheckHDPixelCachePlanes"));
    uint64_t preparedCache[7]{};
    if(expected) {
        Check(cacheStatus && checkPlanes,"background cache observation exports");
        for(unsigned i=0;i<5000;++i) {
            if(!cacheStatus(preparedCache))Check(false,"cache status");
            if(!preparedCache[6])break;
            Sleep(1);
        }
        Check(!preparedCache[6] && preparedCache[2]>0 && preparedCache[4]>0,
              "verified pixels prepared before native upload");
    }
    auto capture=reinterpret_cast<Capture>(GetProcAddress(proxy,"CaptureGfxAssetPng"));
    auto geometry=reinterpret_cast<Geometry>(GetProcAddress(proxy,"GetHDImageGeometry"));
    Check(capture && geometry,"test-only exports");
    auto* base=reinterpret_cast<unsigned char*>(gfx);
    auto nativeUpload=reinterpret_cast<Upload>(base+0x1140);
    auto nativeQuad=reinterpret_cast<Quad>(base+0x12e4);
    auto nativePolygon=reinterpret_cast<PolygonDraw>(base+0x14ce);
    Check((Method<Upload>(api,56)!=nativeUpload)==(expected || rejected),"configuration gate");
    std::vector<DWORD> source(16*12),hd(32*24),backgroundPixels(800*600,0xff6f7591);
    for(DWORD y=0;y<12;++y)for(DWORD x=0;x<16;++x)source[y*16+x]=0xff000000|((x*13)<<16)|((y*17)<<8)|((x+y)*7);
    for(DWORD y=0;y<24;++y)for(DWORD x=0;x<32;++x)
        hd[y*32+x]=source[(y/2)*16+x/2]^((x+y)%2?0x00030303:0);
    DWORD image=UploadPixels(api,Method<Upload>(api,56),source,16,12);
    Check(image!=0,"source upload");
    DWORD dimensions[4]{};
    Check((geometry(api,image,dimensions)!=0)==expected,"HD lookup");
    if(!expected) {
        Method<Release>(api,57)(api,image);Method<Destroy>(api,77)(api,1);
        DestroyWindow(hwnd);CoUninitialize();puts("DONE fallback");return 0;
    }
    Check(dimensions[0]==16 && dimensions[1]==12 && dimensions[2]==32 && dimensions[3]==24,"logical size retained");
    DWORD reference=UploadPixels(api,nativeUpload,hd,32,24);
    DWORD background=UploadPixels(api,nativeUpload,backgroundPixels,800,600);
    Check(reference && background,"reference uploads");
    CreateDirectoryW(L"captures",nullptr);
    // Compare runtime mapping with explicit physical UVs through original GFX.
    // Full-image edges contain the original half texel; crop edges do not.
    for(int mode=0;mode<4;++mode) {
        const bool crop=mode>=2,polygon=mode%2!=0;
        float logical[20]={-380,268,1,0,crop?5.0f:12.5f,-380,280,1,0,0,
                           -364,280,1,crop?6.0f:16.5f,0,-364,268,1,crop?6.0f:16.5f,crop?5.0f:12.5f};
        float physical[20]={-380,268,1,0,crop?10.0f:24.5f,-380,280,1,0,0,
                            -364,280,1,crop?12.0f:32.5f,0,-364,268,1,crop?12.0f:32.5f,crop?10.0f:24.5f};
        wchar_t actual[80],expectedPath[80];swprintf(actual,80,L"captures/mode-%d-actual.png",mode);
        swprintf(expectedPath,80,L"captures/mode-%d-reference.png",mode);
        DrawCapture(api,Method<Quad>(api,70),Method<PolygonDraw>(api,71),image,background,logical,4,polygon,capture,actual);
        DrawCapture(api,nativeQuad,nativePolygon,reference,background,physical,4,polygon,capture,expectedPath);
    }
    Method<Release>(api,57)(api,image);Check(!geometry(api,image,dimensions),"release forgets geometry");
    source[0]^=0x010101;
    image=UploadPixels(api,Method<Upload>(api,56),source,16,12);
    Check(image && !geometry(api,image,dimensions),"unmatched upload falls back");
    Method<Release>(api,57)(api,image);
    source[0]^=0x010101;
    image=UploadPixels(api,Method<Upload>(api,56),source,16,12);
    Check(image && geometry(api,image,dimensions),"HD reupload");
    Method<Release>(api,57)(api,reference);Method<Release>(api,57)(api,background);
    Method<Destroy>(api,77)(api,1);
    Check(!geometry(api,image,dimensions),"destroy forgets owner geometry");
    // Re-create GFX: stale geometry must not leak into a new interface.
    void* second=create();Check(second!=nullptr,"second interface");
    Check(Method<Init>(second,51)(second,hwnd,800,600,false),"second init");
    image=UploadPixels(second,Method<Upload>(second,56),source,16,12);
    Check(image && geometry(second,image,dimensions),"new interface HD upload");
    Method<Release>(second,57)(second,image);Method<Destroy>(second,77)(second,1);
    uint64_t finalCache[7]{};
    Check(cacheStatus(finalCache) && finalCache[0]>=preparedCache[0]+3,
          "native uploads reused prepared planes across interface recreation");
    Check(checkPlanes()!=0,"original native upload left cached bytes unchanged");
    DestroyWindow(hwnd);CoUninitialize();puts("DONE enabled");return 0;
}
