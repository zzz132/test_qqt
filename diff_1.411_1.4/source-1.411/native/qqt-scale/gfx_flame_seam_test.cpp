// Hidden original-GFX test; never loads a player Client.exe.
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <algorithm>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <thread>
#include <vector>
#include "third_party/d3d8.h"
template<class T> static T Method(void* api,int slot) {
    return reinterpret_cast<T>((*static_cast<void***>(api))[slot]);
}
static void Check(bool ok,const char* label) {
    if(!ok){fprintf(stderr,"FAIL %s\n",label);std::exit(1);}
}
static LRESULT CALLBACK Window(HWND hwnd,UINT message,WPARAM w,LPARAM l) {
    if(message==WM_GETMINMAXINFO) {
        auto* limits=reinterpret_cast<MINMAXINFO*>(l);
        limits->ptMaxSize={8192,8192};limits->ptMaxTrackSize={8192,8192};return 0;
    }
    return DefWindowProcW(hwnd,message,w,l);
}
// Different from the native predecessor, so the scaler's procedure recovery
// preserves this test-only hook. Only our hidden window bypasses monitor limits.
static LRESULT CALLBACK TestSize(HWND h,UINT m,WPARAM w,LPARAM l) { return Window(h,m,w,l); }
using Upload=DWORD(__thiscall*)(void*,DWORD*);
using WrapCache=DWORD(__thiscall*)(void*,DWORD,DWORD,DWORD,DWORD);
using ReleaseCache=void(__thiscall*)(void*,DWORD,DWORD,DWORD);
using WaitRenderer=bool(__thiscall*)(void*,DWORD);
using UnlockRenderer=void(__thiscall*)(void*);
using Draw=DWORD(__thiscall*)(void*,DWORD,int,int,DWORD,int);
using ColorDraw=DWORD(__thiscall*)(void*,DWORD,int,int,DWORD,DWORD);
using Quad=DWORD(__thiscall*)(void*,float*,DWORD,DWORD,DWORD);
using PolygonDraw=DWORD(__thiscall*)(void*,float*,DWORD,DWORD,DWORD,DWORD);
struct Frame { DWORD image,asynchronous,baseline,reference,width,height;int x,y; };
int main() {
    SetProcessDPIAware();Check(SUCCEEDED(CoInitializeEx(nullptr,COINIT_APARTMENTTHREADED)),"COM");
    HMODULE gfx=LoadLibraryW(L"GFX.dll");Check(gfx!=nullptr,"GFX");
    void* api=reinterpret_cast<void*(__cdecl*)()>(GetProcAddress(gfx,"CreateInterface"))();Check(api!=nullptr,"factory");
    WNDCLASSW wc{};wc.hInstance=GetModuleHandleW(nullptr);wc.lpfnWndProc=Window;wc.lpszClassName=L"QQTang.FlameSeam.QA";
    Check(RegisterClassW(&wc)!=0,"class");
    HWND hwnd=CreateWindowW(wc.lpszClassName,L"hidden flame seam QA",WS_POPUP,0,0,800,600,nullptr,nullptr,wc.hInstance,nullptr);
    using Init=bool(__thiscall*)(void*,HWND,int,int,bool);
    Check(hwnd && Method<Init>(api,51)(api,hwnd,800,600,false),"init");
    SetWindowLongPtrW(hwnd,GWLP_WNDPROC,LONG_PTR(TestSize));
    HMODULE proxy=GetModuleHandleW(L"d3d8.dll");
    auto capture=reinterpret_cast<HRESULT(__cdecl*)(void*,const wchar_t*)>(GetProcAddress(proxy,"CaptureGfxAssetPng"));
    auto lookup=reinterpret_cast<int(__cdecl*)(void*,DWORD,DWORD*)>(GetProcAddress(proxy,"GetHDImageGeometry"));
    auto lookupCache=reinterpret_cast<int(__cdecl*)(void*,DWORD,DWORD*)>(GetProcAddress(proxy,"GetHDFlameCacheGeometry"));
    Check(capture && lookup && lookupCache,"test-only exports");
    auto* device=*reinterpret_cast<IDirect3DDevice8**>(static_cast<char*>(api)+0x24);
    auto nativeQuad=reinterpret_cast<Quad>(reinterpret_cast<uintptr_t>(gfx)+0x12e4);
    auto nativeUpload=reinterpret_cast<Upload>(reinterpret_cast<uintptr_t>(gfx)+0x1140);
    FILE* file=fopen("frames.bin","rb");Check(file!=nullptr,"frames");
    char magic[8]{};DWORD count=0;
    Check(fread(magic,1,8,file)==8 && !std::memcmp(magic,"QFSEAM02",8) && fread(&count,4,1,file)==1 && count==69,"header");
    std::vector<Frame> frames;
    for(DWORD i=0;i<count;++i) {
        DWORD shape[4]{};Check(fread(shape,4,4,file)==4,"shape");
        DWORD w=shape[0],h=shape[1],stride=(w*2+7)&~7u;
        Check(w && h && w<=40 && h<=40,"dimensions");
        std::vector<unsigned char> rgb(size_t(stride)*h,0xa5),alpha(size_t(stride/2)*h,0xa5);
        for(DWORD y=0;y<h;++y)Check(fread(rgb.data()+y*stride,1,w*2,file)==w*2,"RGB565");
        for(DWORD y=0;y<h;++y)Check(fread(alpha.data()+y*(stride/2),1,w,file)==w,"alpha32");
        DWORD desc[7]={3,w,h,stride,DWORD(uintptr_t(rgb.data())),DWORD(uintptr_t(alpha.data())),0};
        DWORD image=Method<Upload>(api,56)(api,desc),geometry[4]{};
        Check(image && lookup(api,image,geometry) && geometry[0]==w && geometry[1]==h,"pinned original flame, unchanged logical dimensions");
        DWORD baseline=nativeUpload(api,desc);Check(baseline!=0,"unpatched negative control");
        DWORD cache=0,discarded=0;
        // Real loader-thread upload, followed by the client's main-thread cache
        // handoff. The upload must finish copying before its DIMG buffer dies.
        std::thread loader([&] {
            cache=Method<Upload>(api,73)(api,desc);
            discarded=Method<Upload>(api,73)(api,desc);
        });
        loader.join();
        Check(cache && discarded && lookupCache(api,cache,geometry) &&
            geometry[0]==w && geometry[1]==h && geometry[2]==w+2 && geometry[3]==h+2,"asynchronous flame cache geometry");
        Method<ReleaseCache>(api,74)(api,discarded,w,h);
        Check(!lookupCache(api,discarded,geometry),"unused preload release forgets cache geometry");
        std::fill(rgb.begin(),rgb.end(),0);std::fill(alpha.begin(),alpha.end(),0);
        Check(Method<WaitRenderer>(api,75)(api,INFINITE),"cache handoff renderer lock");
        DWORD asynchronous=Method<WrapCache>(api,72)(api,cache,w,h,3);
        Method<UnlockRenderer>(api,76)(api);
        Check(asynchronous && !lookupCache(api,cache,geometry) && lookup(api,asynchronous,geometry) &&
            geometry[0]==w && geometry[1]==h && geometry[2]==w+2 && geometry[3]==h+2,"cache consumed into original logical image geometry");
        // Independent NumPy edge-padding oracle, uploaded through original GFX.
        DWORD pw=w+2,ph=h+2,ps=(pw*2+7)&~7u;
        std::vector<unsigned char> paddedRGB(size_t(ps)*ph),paddedAlpha(size_t(ps/2)*ph);
        for(DWORD y=0;y<ph;++y)Check(fread(paddedRGB.data()+y*ps,1,pw*2,file)==pw*2,"reference RGB565");
        for(DWORD y=0;y<ph;++y)Check(fread(paddedAlpha.data()+y*(ps/2),1,pw,file)==pw,"reference alpha32");
        DWORD padded[7]={3,pw,ph,ps,DWORD(uintptr_t(paddedRGB.data())),DWORD(uintptr_t(paddedAlpha.data())),0};
        DWORD reference=nativeUpload(api,padded);Check(reference!=0,"reference upload");
        frames.push_back({image,asynchronous,baseline,reference,w,h,int(shape[2]),int(shape[3])});
    }
    Check(fgetc(file)==EOF,"no trailing bytes");fclose(file);
    // Unrelated gameplay sprites retain the native wrapper even if 40x40.
    std::vector<DWORD> other(40*40,0xff23c091);DWORD otherDesc[7]={8,40,40,160,0,0,DWORD(uintptr_t(other.data()))};
    DWORD unrelated=Method<Upload>(api,56)(api,otherDesc),geometry[4]{};
    Check(unrelated && !lookup(api,unrelated,geometry),"unrelated sprite fallback");
    DWORD otherCache=Method<Upload>(api,73)(api,otherDesc);
    Check(otherCache && !lookupCache(api,otherCache,geometry),"unrelated asynchronous sprite fallback");
    DWORD otherImage=Method<WrapCache>(api,72)(api,otherCache,40,40,8);
    Check(otherImage && !lookup(api,otherImage,geometry),"unrelated cache image fallback");
    std::vector<DWORD> bg(800*600,0xff7e643d);DWORD bgDesc[7]={8,800,600,3200,0,0,DWORD(uintptr_t(bg.data()))};
    DWORD background=Method<Upload>(api,56)(api,bgDesc);Check(background!=0,"background");
    FILE* floorFile=fopen("floor.bin","rb");Check(floorFile!=nullptr,"snow floor");
    Check(fread(magic,1,8,floorFile)==8 && !std::memcmp(magic,"QFSNOW01",8),"snow header");
    std::vector<unsigned char> floorRGB(40*40*2),floorAlpha(40*40);
    Check(fread(floorRGB.data(),1,floorRGB.size(),floorFile)==floorRGB.size() &&
          fread(floorAlpha.data(),1,floorAlpha.size(),floorFile)==floorAlpha.size() && fgetc(floorFile)==EOF,"snow pixels");
    fclose(floorFile);
    DWORD floorDesc[7]={3,40,40,80,DWORD(uintptr_t(floorRGB.data())),DWORD(uintptr_t(floorAlpha.data())),0};
    DWORD floor=Method<Upload>(api,56)(api,floorDesc);Check(floor!=0,"snow upload");
    using Scene=HRESULT(__thiscall*)(void*);
    CreateDirectoryW(L"captures",nullptr);
    for(int size:{800,1200,1228,1364,1600,1760,2000}) {
        RECT bounds{0,0,size,size*3/4};
        AdjustWindowRectEx(&bounds,DWORD(GetWindowLongPtrW(hwnd,GWL_STYLE)),FALSE,DWORD(GetWindowLongPtrW(hwnd,GWL_EXSTYLE)));
        SetWindowPos(hwnd,nullptr,0,0,bounds.right-bounds.left,bounds.bottom-bounds.top,SWP_NOACTIVATE|SWP_NOMOVE|SWP_NOZORDER);
        RECT actual{};GetClientRect(hwnd,&actual);Check(actual.right==size && actual.bottom==size*3/4,"physical test size");
        for(int loadPath=0;loadPath<2;++loadPath)for(int layout=0;layout<3;++layout)for(int method=0;method<(layout==0?7:5);++method)for(int reference=0;reference<2;++reference) {
            Check(SUCCEEDED(Method<Scene>(api,54)(api)),"begin");
            Method<Draw>(api,58)(api,background,0,0,0,255);
            for(int y=-31;y<600;y+=40)for(int x=-31;x<800;x+=40)Method<Draw>(api,58)(api,floor,x,y,0,255);
            auto drawFrame=[&](size_t i,int baseX,int baseY) {
                const auto& f=frames[i];int x=baseX+f.x,y=baseY+f.y;
                const DWORD image=loadPath?f.asynchronous:f.image;
                const bool crop=method>=5;
                const float border=reference && !crop?1.0f:0.0f;
                float left=float(x-400)-border,top=float(300-y)+border;
                float right=left+(crop?f.width-5:f.width)+border*2,bottom=top-(crop?f.height-7:f.height)-border*2;
                const DWORD color=method==1?0x80f08040:0xffffffff,flags=method==4?0x200:0;
                const float nearEdge=layout==1?-0.5f:0.0f;
                const float u0=crop?(reference?3.0f:2.0f):reference?0.0f:nearEdge;
                const float v0=crop?(reference?4.0f:3.0f):reference?0.0f:nearEdge;
                const float u1=crop?f.width-(reference?2.0f:3.0f):f.width+(reference?2.0f:0.5f);
                const float v1=crop?f.height-(reference?3.0f:4.0f):f.height+(reference?2.0f:0.5f);
                float vertices[20]={left,bottom,1,u0,v1,left,top,1,u0,v0,
                    right,top,1,u1,v0,right,bottom,1,u1,v1};
                if(reference) {
                    if(flags)for(int v=0;v<4;++v)vertices[v*5]=v<2?right:left;
                    nativeQuad(api,vertices,f.reference,color,flags);
                } else if(method==0 || method==4)Method<Draw>(api,58)(api,image,x,y,flags,255);
                else if(method==1)Method<ColorDraw>(api,59)(api,image,x,y,0,color);
                else if(method==2 || method==5)Method<Quad>(api,70)(api,vertices,image,color,flags);
                else Method<PolygonDraw>(api,71)(api,vertices,4,image,color,flags);
            };
            if(layout<2) {
                for(size_t i=0;i<frames.size();++i)for(int adjoining=0;adjoining<2;++adjoining) {
                    int x=layout==0?9+int(i%8)*96+adjoining*40:9+int(i%12)*64;
                    int y=layout==0?9+int(i/8)*64:9+int(i/12)*96+adjoining*40;
                    drawFrame(i,x,y);
                }
            } else {
                // Real cross: centre, four body directions and all four tips.
                const size_t first[10]={0,4,11,18,25,32,39,46,53,60};
                for(size_t phase=0;phase<4;++phase) {
                    int x=169+int(phase%2)*320,y=129+int(phase/2)*280;
                    drawFrame(phase,x,y);
                    drawFrame(first[1]+phase,x+40,y);drawFrame(first[5]+phase,x+80,y);
                    drawFrame(first[2]+phase,x,y-40);drawFrame(first[6]+phase,x,y-80);
                    drawFrame(first[3]+phase,x-40,y);drawFrame(first[7]+phase,x-80,y);
                    drawFrame(first[4]+phase,x,y+40);drawFrame(first[8]+phase,x,y+80);
                }
            }
            Check(SUCCEEDED(Method<Scene>(api,55)(api)),"end");
            wchar_t path[80];swprintf(path,80,L"captures/%d-%d-%d-%d-%d.png",size,loadPath,layout,method,reference);
            Check(SUCCEEDED(capture(device,path)),"capture");
        }
        // Direct independent seam check scenes: matched early body/tip phases,
        // against an unpatched native image negative control, over a solid floor.
        for(int loadPath=0;loadPath<3;++loadPath) {
            Check(SUCCEEDED(Method<Scene>(api,54)(api)),"seam begin");
            Method<Draw>(api,58)(api,background,0,0,0,255);
            for(size_t phase=0;phase<4;++phase) {
                int x=89+int(phase)*180,y=169;
                auto draw=[&](size_t frame,int px,int py) {
                    const auto& f=frames[frame];
                    const DWORD image=loadPath==2?f.baseline:loadPath==1?f.asynchronous:f.image;
                    Method<Draw>(api,58)(api,image,px+f.x,py+f.y,0,255);
                };
                draw(phase,x,y);
                draw(11+phase,x,y-40);draw(39+phase,x,y-80);
                draw(25+phase,x,y+40);draw(53+phase,x,y+80);
            }
            Check(SUCCEEDED(Method<Scene>(api,55)(api)),"seam end");
            wchar_t path[80];swprintf(path,80,L"captures/seams-%d-%d.png",size,loadPath);
            Check(SUCCEEDED(capture(device,path)),"direct seam capture");
        }
        printf("PASS 69 sync/async frames, cache lifetime, layouts/crops and initial phase scenes, %d x %d\n",size,size*3/4);fflush(stdout);
    }
    using Release=void(__thiscall*)(void*,DWORD);
    for(const auto& f:frames) {
        Method<Release>(api,57)(api,f.image);Method<Release>(api,57)(api,f.asynchronous);
        Check(!lookup(api,f.image,geometry) && !lookup(api,f.asynchronous,geometry),"release forgets flame geometry");
        Method<Release>(api,57)(api,f.reference);Method<Release>(api,57)(api,f.baseline);
    }
    puts("DONE");return 0;
}
