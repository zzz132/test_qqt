// Isolated original-GFX geometry experiment. No player process is loaded.
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <cstdio>
#include <cstring>
#include <cwchar>
#include <cstdint>
#include <vector>
#include <cstdarg>
#include "third_party/d3d8.h"
static void ScaleLog(const char* format,...) { va_list args;va_start(args,format);vprintf(format,args);va_end(args);printf("\n"); }
#include "hd_image_adapter.h"

template<class T> static T Method(void* object,int slot) {
    return reinterpret_cast<T>((*static_cast<void***>(object))[slot]);
}
static LRESULT CALLBACK Window(HWND hwnd,UINT message,WPARAM w,LPARAM l) {
    return DefWindowProcW(hwnd,message,w,l);
}
int main(int argc,char** argv) {
    const bool runtime=argc==2 && std::strcmp(argv[1],"--runtime")==0;
    SetProcessDPIAware();
    if(FAILED(CoInitializeEx(nullptr,COINIT_APARTMENTTHREADED)))return 1;
    HMODULE gfx=LoadLibraryW(L"GFX.dll");if(!gfx)return 2;
    auto create=reinterpret_cast<void*(__cdecl*)()>(GetProcAddress(gfx,"CreateInterface"));
    if(!create)return 3;
    void* api=create();if(!api)return 4;
    if(!runtime && !QqtHD::Install())return 18;
    WNDCLASSW wc{};wc.hInstance=GetModuleHandleW(nullptr);wc.lpfnWndProc=Window;wc.lpszClassName=L"QQTang.Gfx.HDGeometryQA";
    if(!RegisterClassW(&wc))return 5;
    HWND hwnd=CreateWindowW(wc.lpszClassName,L"QQTang geometry test",WS_POPUP,0,0,800,600,nullptr,nullptr,wc.hInstance,nullptr);
    if(!hwnd)return 6;
    using Init=bool(__thiscall*)(void*,HWND,int,int,bool);
    if(!Method<Init>(api,51)(api,hwnd,800,600,false))return 7;
    auto* device=*reinterpret_cast<IDirect3DDevice8**>(static_cast<char*>(api)+0x24);
    auto capture=reinterpret_cast<HRESULT(__cdecl*)(void*,const wchar_t*)>(GetProcAddress(GetModuleHandleW(L"d3d8.dll"),"CaptureGfxAssetPng"));
    auto trace=reinterpret_cast<void(__cdecl*)(int)>(GetProcAddress(GetModuleHandleW(L"d3d8.dll"),"EnableGfxGeometryTrace"));
    auto traceFrame=reinterpret_cast<void(__cdecl*)(unsigned)>(GetProcAddress(GetModuleHandleW(L"d3d8.dll"),"SetGfxGeometryTraceFrame"));
    auto runtimeGeometry=reinterpret_cast<int(__cdecl*)(void*,DWORD,DWORD*)>(GetProcAddress(GetModuleHandleW(L"d3d8.dll"),"GetHDImageGeometry"));
    if(!capture || !device)return 8;
    if(runtime && !runtimeGeometry)return 20;
    using Upload=DWORD(__thiscall*)(void*,DWORD*);
    using Begin=HRESULT(__thiscall*)(void*);
    using Draw=int(__thiscall*)(void*,DWORD,int,int,DWORD,int);
    using ColorDraw=int(__thiscall*)(void*,DWORD,int,int,DWORD,DWORD);
    using Quad=DWORD(__thiscall*)(void*,const float*,DWORD,DWORD,DWORD);
    using End=HRESULT(__thiscall*)(void*);
    using Release=void(__thiscall*)(void*,DWORD);
    printf("QUAD_RVA %lx\n",static_cast<unsigned long>(reinterpret_cast<uintptr_t>(Method<Quad>(api,70))-reinterpret_cast<uintptr_t>(gfx)));
    std::vector<DWORD> backgroundPixels(800*600,0xff6f7591);
    DWORD backgroundDesc[7]={0x08,800,600,800*4,0,0,DWORD(reinterpret_cast<uintptr_t>(backgroundPixels.data()))};
    DWORD background=Method<Upload>(api,56)(api,backgroundDesc);
    if(!background)return 9;
    FILE* file=fopen("jobs.bin","rb");if(!file)return 10;
    char magic[8];DWORD count=0;
    if(fread(magic,1,8,file)!=8 || std::memcmp(magic,"QQTHDG02",8)!=0 || fread(&count,4,1,file)!=1 || count>10000)return 11;
    CreateDirectoryW(L"captures",nullptr);
    unsigned failures=0;
    for(DWORD index=0;index<count;++index) {
        DWORD wh[3]{},options[3]{};float vertices[20]{};
        if(fread(wh,4,3,file)!=3 || wh[0]==0 || wh[1]==0 || wh[0]>8192 || wh[1]>8192)return 12;
        if(fread(options,4,3,file)!=3 || fread(vertices,4,20,file)!=20)return 13;
        if(wh[2]!=3 && wh[2]!=8 && wh[2]!=16)return 19;
        DWORD bpp=wh[2]==8?4:wh[2]==16?3:2;
        std::vector<unsigned char> pixels(size_t(wh[0])*wh[1]*(wh[2]==8?4:3));
        if(fread(pixels.data(),1,pixels.size(),file)!=pixels.size())return 14;
        // Match the actual Client decoder's padded row geometry; fill padding
        // with nonzero sentinels so source-key matching proves padding is ignored.
        DWORD stride=(wh[0]*bpp+7)&~7u;
        std::vector<unsigned char> padded(size_t(stride)*wh[1]+(wh[2]==3?size_t(stride/2)*wh[1]:0),0xa5);
        for(DWORD y=0;y<wh[1];++y) {
            std::memcpy(padded.data()+size_t(y)*stride,pixels.data()+size_t(y)*wh[0]*bpp,wh[0]*bpp);
            if(wh[2]==3)std::memcpy(padded.data()+size_t(stride)*wh[1]+size_t(y)*(stride/2),
                pixels.data()+size_t(wh[0])*wh[1]*2+size_t(y)*wh[0],wh[0]);
        }
        DWORD plane=DWORD(reinterpret_cast<uintptr_t>(padded.data()));
        DWORD desc[7]={wh[2],wh[0],wh[1],stride,wh[2]==3?plane:0,
            wh[2]==3?plane+stride*wh[1]:0,wh[2]==3?0:plane};
        DWORD image=Method<Upload>(api,56)(api,desc);
        QqtHD::Geometry geometry{};
        DWORD dimensions[4]{};
        bool mapped=runtime?runtimeGeometry(api,image,dimensions)!=0:QqtHD::Lookup(api,image,geometry);
        if(runtime && mapped)geometry={dimensions[0],dimensions[1],dimensions[2],dimensions[3]};
        HRESULT hr=image?Method<Begin>(api,54)(api):E_FAIL;
        if(SUCCEEDED(hr) && !Method<Draw>(api,58)(api,background,0,0,0,255))hr=E_FAIL;
        DWORD quad=0;
        if(SUCCEEDED(hr)) {
            if(traceFrame)traceFrame(index);
            if(trace)trace(1);
            if(options[0]==0)quad=Method<Draw>(api,58)(api,image,8,8,options[2],int(options[1]>>24));
            else if(options[0]==2)quad=Method<ColorDraw>(api,59)(api,image,8,8,0,options[1]);
            else quad=Method<Quad>(api,70)(api,vertices,image,options[1],options[2]);
        }
        HRESULT end=Method<End>(api,55)(api);if(SUCCEEDED(hr))hr=end;
        if(trace)trace(0); // GFX queues sprites and submits them during End.
        wchar_t path[80];swprintf(path,80,L"captures/%04lu.png",index);
        if(SUCCEEDED(hr))hr=capture(device,path);
        if(image)Method<Release>(api,57)(api,image);
        if(FAILED(hr))++failures;
        printf("FRAME %lu %lu %lu %lu %lu %u %lu %lu %08lx\n",index,wh[0],wh[1],image,quad,unsigned(mapped),geometry.width,geometry.height,static_cast<unsigned long>(hr));fflush(stdout);
    }
    const bool trailing=fgetc(file)!=EOF;fclose(file);
    Method<Release>(api,57)(api,background);
    if(trailing)return 15;
    printf("DONE %lu %u\n",count,failures);fflush(stdout);
    return failures?16:0;
}
