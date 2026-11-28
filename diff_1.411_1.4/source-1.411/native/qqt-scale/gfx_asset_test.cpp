// Disposable, hidden-window probe of a pinned original GFX.dll. No Client.exe,
// account, game network, fullscreen mode or desktop setting is involved.
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <cstdio>
#include <cstring>
#include <cwchar>
#include <cstdint>
#include <vector>
#include "third_party/d3d8.h"

template<class T> static T Method(void* object,int slot) {
    return reinterpret_cast<T>((*static_cast<void***>(object))[slot]);
}
static LRESULT CALLBACK Window(HWND hwnd,UINT message,WPARAM w,LPARAM l) {
    return DefWindowProcW(hwnd,message,w,l);
}
int main(int argc,char** argv) {
    if(argc>2 || (argc==2 && std::strcmp(argv[1],"--packed-bgr24")!=0))return 17;
    const bool packed24=argc==2;
    SetProcessDPIAware();
    if(FAILED(CoInitializeEx(nullptr,COINIT_APARTMENTTHREADED)))return 1;
    HMODULE gfx=LoadLibraryW(L"GFX.dll");if(!gfx)return 2;
    auto create=reinterpret_cast<void*(__cdecl*)()>(GetProcAddress(gfx,"CreateInterface"));
    if(!create)return 3;
    void* api=create();if(!api)return 4;
    WNDCLASSW wc{};wc.hInstance=GetModuleHandleW(nullptr);wc.lpfnWndProc=Window;wc.lpszClassName=L"QQTang.Gfx.AssetQA.Batch";
    if(!RegisterClassW(&wc))return 5;
    HWND hwnd=CreateWindowW(wc.lpszClassName,L"QQTang asset test",WS_POPUP,0,0,800,600,nullptr,nullptr,wc.hInstance,nullptr);
    if(!hwnd)return 6;
    using Init=bool(__thiscall*)(void*,HWND,int,int,bool);
    if(!Method<Init>(api,51)(api,hwnd,800,600,false))return 7; // false = windowed
    auto* device=*reinterpret_cast<IDirect3DDevice8**>(static_cast<char*>(api)+0x24);
    auto capture=reinterpret_cast<HRESULT(__cdecl*)(void*,const wchar_t*)>(GetProcAddress(GetModuleHandleW(L"d3d8.dll"),"CaptureGfxAssetPng"));
    if(!capture || !device)return 8;
    D3DCAPS8 caps{};if(FAILED(device->GetDeviceCaps(&caps)))return 9;
    printf("CAPS %lu %lu\n",caps.MaxTextureWidth,caps.MaxTextureHeight);fflush(stdout);
    printf("PIXEL_FORMAT %s\n",packed24?"BGR24":"BGRA32");
    auto* renderer=static_cast<unsigned char*>(api)+4;
    printf("TILING %lu %lu\n",*reinterpret_cast<DWORD*>(renderer+0x69898),
        *reinterpret_cast<DWORD*>(renderer+0x6989c));fflush(stdout);
    FILE* file=fopen("jobs.bin","rb");if(!file)return 10;
    char magic[8];DWORD count=0;
    if(fread(magic,1,8,file)!=8 || std::memcmp(magic,"QQTQA001",8)!=0 || fread(&count,4,1,file)!=1 || count>10000)return 11;
    using Upload=DWORD(__thiscall*)(void*,DWORD*);
    using Begin=HRESULT(__thiscall*)(void*);
    using Draw=int(__thiscall*)(void*,DWORD,int,int,DWORD,int);
    using End=HRESULT(__thiscall*)(void*);
    using Release=void(__thiscall*)(void*,DWORD);
    // GFX queues its own black clear until End. Queue a real opaque background
    // image rather than clearing D3D directly before those commands flush.
    std::vector<DWORD> backgroundPixels(800*600,0xff6f7591);
    DWORD backgroundDesc[7]={0x08,800,600,800*4,0,0,DWORD(reinterpret_cast<uintptr_t>(backgroundPixels.data()))};
    DWORD background=Method<Upload>(api,56)(api,backgroundDesc);
    if(!background)return 16;
    CreateDirectoryW(L"captures",nullptr);
    unsigned failures=0;
    for(DWORD index=0;index<count;++index) {
        DWORD wh[2]{};
        if(fread(wh,4,2,file)!=2 || wh[0]==0 || wh[1]==0 || wh[0]>8192 || wh[1]>8192)return 12;
        const size_t length=size_t(wh[0])*wh[1]*4;
        std::vector<unsigned char> pixels(length);
        if(fread(pixels.data(),1,length,file)!=length)return 13;
        DWORD desc[7]={0x08,wh[0],wh[1],wh[0]*4,0,0,DWORD(reinterpret_cast<uintptr_t>(pixels.data()))};
        std::vector<unsigned char> packed;
        if(packed24) {
            packed.resize(size_t(wh[0])*wh[1]*3);
            for(size_t p=0;p<length/4;++p) {
                if(pixels[p*4+3]!=255)return 18;
                std::memcpy(packed.data()+p*3,pixels.data()+p*4,3);
            }
            desc[0]=0x10;desc[3]=wh[0]*3;
            desc[6]=DWORD(reinterpret_cast<uintptr_t>(packed.data()));
        }
        DWORD image=Method<Upload>(api,56)(api,desc);
        HRESULT hr=image?S_OK:E_FAIL;
        if(image) {
            // Read-only diagnostic of the version-pinned GFX surface entry.
            auto* pool=static_cast<unsigned char*>(api)+4+0x60054;
            auto* entry=*reinterpret_cast<unsigned char**>(pool+4)+(image&0xffff)*0x20;
            DWORD handle=**reinterpret_cast<DWORD**>(entry+0x14);
            using TextureEntry=void*(__thiscall*)(void*,DWORD);
            auto lookup=reinterpret_cast<TextureEntry>(reinterpret_cast<uintptr_t>(gfx)+0x8e74);
            auto* tex=static_cast<unsigned char*>(lookup(reinterpret_cast<void*>(reinterpret_cast<uintptr_t>(gfx)+0x4e128),handle));
            if(tex)printf("SURFACE %lu %lu %lu %.9g %.9g %lu %lu\n",index,
                *reinterpret_cast<DWORD*>(entry+4),*reinterpret_cast<DWORD*>(entry+8),
                double(*reinterpret_cast<float*>(tex+0xc)),double(*reinterpret_cast<float*>(tex+0x10)),
                *reinterpret_cast<DWORD*>(tex+0x1c),*reinterpret_cast<DWORD*>(tex+0x20));
        }
        // Capture all portions of a wide/tall frame by panning inside the
        // unchanged 800x600 logical viewport. Never shrink it to fit the probe.
        unsigned views=0;
        for(DWORD y=0;y<wh[1] && SUCCEEDED(hr);y+=580)for(DWORD x=0;x<wh[0] && SUCCEEDED(hr);x+=780) {
            hr=Method<Begin>(api,54)(api);
            if(SUCCEEDED(hr) && !Method<Draw>(api,58)(api,background,0,0,0,255))hr=E_FAIL;
            if(SUCCEEDED(hr) && !Method<Draw>(api,58)(api,image,8-int(x),8-int(y),0,255))hr=E_FAIL;
            HRESULT end=Method<End>(api,55)(api);if(SUCCEEDED(hr))hr=end;
            wchar_t path[80];swprintf(path,80,L"captures/%04lu-%02u.png",index,views);
            if(SUCCEEDED(hr))hr=capture(device,path);
            ++views;
        }
        if(image)Method<Release>(api,57)(api,image);
        if(FAILED(hr))++failures;
        printf("FRAME %lu %lu %lu %lu %u %08lx\n",index,wh[0],wh[1],image,views,static_cast<unsigned long>(hr));fflush(stdout);
    }
    const bool trailing=fgetc(file)!=EOF;fclose(file);
    Method<Release>(api,57)(api,background);
    if(trailing)return 14;
    printf("DONE %lu %u\n",count,failures);fflush(stdout);
    // Process exit owns GFX's worker thread. Its destructor contract is not
    // inferred from virtual method names, and no client-owned object exists.
    return failures?15:0;
}
