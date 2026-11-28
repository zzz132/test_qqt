#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <cstdio>
#include <cstring>
#include <vector>
#include "third_party/d3d8.h"
template<class T>static T Method(void* api,int index){return reinterpret_cast<T>((*static_cast<void***>(api))[index]);}
static LRESULT CALLBACK Window(HWND hwnd,UINT msg,WPARAM w,LPARAM l){return DefWindowProcW(hwnd,msg,w,l);}
int main() {
    SetProcessDPIAware();CoInitializeEx(nullptr,COINIT_APARTMENTTHREADED);
    HMODULE gfx=LoadLibraryW(L"GFX.dll");if(!gfx)return 2;
    auto create=reinterpret_cast<void*(__cdecl*)()>(GetProcAddress(gfx,"CreateInterface"));if(!create)return 3;
    void* api=create();WNDCLASSW wc{};wc.hInstance=GetModuleHandleW(nullptr);wc.lpfnWndProc=Window;wc.lpszClassName=L"QQT.SceneFixture";RegisterClassW(&wc);
    HWND hwnd=CreateWindowW(wc.lpszClassName,L"QQT.SceneFixture",WS_POPUP,0,0,800,600,nullptr,nullptr,wc.hInstance,nullptr);
    using Init=bool(__thiscall*)(void*,HWND,int,int,bool);if(!Method<Init>(api,51)(api,hwnd,800,600,false))return 4;
    HMODULE proxy=GetModuleHandleW(L"d3d8.dll");
    auto arm=reinterpret_cast<void(__cdecl*)()>(GetProcAddress(proxy,"ArmSceneCaptureFixture"));
    auto status=reinterpret_cast<unsigned(__cdecl*)()>(GetProcAddress(proxy,"ReadSceneCaptureFixtureStatus"));
    auto capture=reinterpret_cast<HRESULT(__cdecl*)(void*,const wchar_t*)>(GetProcAddress(proxy,"CaptureGfxAssetPng"));if(!arm||!status||!capture)return 5;
    auto pcCapture=reinterpret_cast<int(__cdecl*)(const wchar_t*,int)>(GetProcAddress(proxy,"CaptureSpectatorCompatibilityFixture"));if(!pcCapture)return 18;
    using Upload=DWORD(__thiscall*)(void*,DWORD*);using Draw=DWORD(__thiscall*)(void*,DWORD,int,int,DWORD,int);using Frame=HRESULT(__thiscall*)(void*);
    FILE* jobs=fopen("jobs.bin","rb");if(!jobs)return 6;DWORD count=0;if(fread(&count,4,1,jobs)!=1||count>4096)return 7;
    std::vector<DWORD> images;
    for(DWORD i=0;i<count;++i){DWORD header[4]{};if(fread(header,4,4,jobs)!=4)return 8;const DWORD mode=header[0],w=header[1],h=header[2],stride=header[3];
        if(!w||!h||w>4096||h>4096||stride>65536||(mode!=3&&mode!=8&&mode!=16))return 9;
        std::vector<unsigned char> plane(size_t(stride)*h);if(fread(plane.data(),1,plane.size(),jobs)!=plane.size())return 10;
        std::vector<unsigned char> alpha;if(mode==3){alpha.resize(size_t(stride/2)*h);if(fread(alpha.data(),1,alpha.size(),jobs)!=alpha.size())return 11;}
        DWORD descriptor[7]={mode,w,h,stride,mode==3?DWORD(uintptr_t(plane.data())):0,mode==3?DWORD(uintptr_t(alpha.data())):0,mode!=3?DWORD(uintptr_t(plane.data())):0};
        DWORD image=Method<Upload>(api,56)(api,descriptor);if(!image)return 12;images.push_back(image);
    }
    fclose(jobs);CreateDirectoryW(L"captures",nullptr);
    for(unsigned f=0;f<3;++f){arm();if(FAILED(Method<Frame>(api,54)(api)))return 13;
        for(unsigned i=0;i<images.size();++i){int x=i==0?0:i==1?625:40+int(i%8)*55+int(f)*3,y=i==0?0:i==1?30:70+int(i/8)*70;
            if(!Method<Draw>(api,58)(api,images[i],x,y,0,i>1?220:255))return 14;}
        using Text=DWORD(__thiscall*)(void*,int,int,const char*,DWORD,int);
        char timer[32];snprintf(timer,sizeof(timer),"24:%02u",59-f);Method<Text>(api,60)(api,646,70,timer,0xffffffff,18);
        Method<Text>(api,60)(api,640,130,"HP 1700/1700",0xffffe080,12);
        char label[64]{};WideCharToMultiByte(936,0,L"探险时间与玩家",-1,label,sizeof(label),nullptr,nullptr);Method<Text>(api,60)(api,640,160,label,0xffffffff,12);
        if(FAILED(Method<Frame>(api,55)(api)))return 15;
        unsigned s=status();printf("FRAME %u STATUS %u clear=%u failed=%u commands=%u\n",f,s,s&1,(s>>1)&1,s>>2);
        auto* device=*reinterpret_cast<IDirect3DDevice8**>(static_cast<char*>(api)+0x24);
        for(int rs:{D3DRS_SRCBLEND,D3DRS_DESTBLEND,D3DRS_ALPHAFUNC,D3DRS_ZFUNC,D3DRS_TEXTUREFACTOR,D3DRS_CULLMODE,D3DRS_LIGHTING,D3DRS_SPECULARENABLE}){DWORD v=0;device->GetRenderState(D3DRENDERSTATETYPE(rs),&v);printf("RS %d %lu\n",rs,v);}
        for(int ts:{D3DTSS_COLOROP,D3DTSS_COLORARG1,D3DTSS_COLORARG2,D3DTSS_ALPHAOP,D3DTSS_ALPHAARG1,D3DTSS_ALPHAARG2,D3DTSS_ADDRESSU,D3DTSS_ADDRESSV,D3DTSS_TEXTURETRANSFORMFLAGS}){DWORD v=0;device->GetTextureStageState(0,D3DTEXTURESTAGESTATETYPE(ts),&v);printf("TS %d %lu\n",ts,v);}
        wchar_t file[40];swprintf(file,40,L"captures/reference-%u.png",f);if(FAILED(capture(device,file)))return 16;
        swprintf(file,40,L"captures/pc-full-%u.bgra",f);if(!pcCapture(file,1))return 19;
        swprintf(file,40,L"captures/pc-crop-%u.bgra",f);if(!pcCapture(file,0))return 20;
        if((s&3)!=1)return 17;
    }
    using Release=void(__thiscall*)(void*,DWORD);for(DWORD image:images)Method<Release>(api,57)(api,image);
    // The pinned GFX owns a render thread. Only release uploaded resources;
    // process exit owns the engine, as in gfx_asset_test.cpp.
    fflush(stdout);return 0;
}
