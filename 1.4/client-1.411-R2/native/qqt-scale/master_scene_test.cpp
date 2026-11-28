// Draw real DIMG planes with the shipping GFX in a private non-activating window.
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include "third_party/d3d8.h"
#include <algorithm>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <string>
#include <vector>

template<class T> static T call(void* api,int slot) {return reinterpret_cast<T>((*static_cast<void***>(api))[slot]);}
static void check(bool value,const char* message) {if(!value){std::fprintf(stderr,"FAIL %s\n",message);std::exit(2);}}
using Init=bool(__thiscall*)(void*,HWND,int,int,bool);
using Upload=DWORD(__thiscall*)(void*,DWORD*);
using Wrap=DWORD(__thiscall*)(void*,DWORD,DWORD,DWORD,DWORD);
using Release=void(__thiscall*)(void*,DWORD);
using ReleaseCache=void(__thiscall*)(void*,DWORD,DWORD,DWORD);
using Destroy=void*(__thiscall*)(void*,DWORD);
using Flow=HRESULT(__thiscall*)(void*);
using Draw=DWORD(__thiscall*)(void*,DWORD,int,int,DWORD,int);
static void read(FILE* f,void* dst,size_t n){check(std::fread(dst,1,n,f)==n,"truncated scene");}
static void pump(){MSG m;while(PeekMessageW(&m,nullptr,0,0,PM_REMOVE)){TranslateMessage(&m);DispatchMessageW(&m);}}
struct Item {DWORD image;int x,y;};
static void resizeClient(HWND w,int width) {
    const int height=width*3/4;
    RECT outer{},inner{};check(GetWindowRect(w,&outer)&&GetClientRect(w,&inner),"geometry");
    check(SetWindowPos(w,nullptr,0,0,width+outer.right-outer.left-inner.right,height+outer.bottom-outer.top-inner.bottom,
          SWP_NOMOVE|SWP_NOZORDER|SWP_NOACTIVATE)!=FALSE,"resize");pump();
    check(GetClientRect(w,&inner) && inner.right==width && inner.bottom==height,"client size");
}
static void capture(HWND w,int width,int height,const std::string& filename) {
    HDC dc=GetDC(w), mem=CreateCompatibleDC(dc);BITMAPINFO bi{};
    bi.bmiHeader.biSize=sizeof(BITMAPINFOHEADER);bi.bmiHeader.biWidth=width;bi.bmiHeader.biHeight=-height;
    bi.bmiHeader.biPlanes=1;bi.bmiHeader.biBitCount=32;bi.bmiHeader.biCompression=BI_RGB;
    void* data=nullptr;auto image=CreateDIBSection(dc,&bi,DIB_RGB_COLORS,&data,nullptr,0);
    check(image && data,"window capture buffer");auto old=SelectObject(mem,image);
    check(PrintWindow(w,mem,3)!=0,"capture private client");GdiFlush();
    FILE* f=std::fopen(filename.c_str(),"wb");check(f!=nullptr,"output");
    check(std::fwrite(data,4,size_t(width)*height,f)==size_t(width)*height,"window pixels");std::fclose(f);
    SelectObject(mem,old);DeleteObject(image);DeleteDC(mem);ReleaseDC(w,dc);
}
int main(int argc,char** argv){
    check(argc==3,"scene output-prefix mode");
    bool cached=std::strstr(argv[2],"cached")!=nullptr;
    SetProcessDPIAware();check(SUCCEEDED(CoInitializeEx(nullptr,COINIT_APARTMENTTHREADED)),"COM");
    HMODULE lib=LoadLibraryW(L"GFX.dll");check(lib,"GFX");
    auto factory=reinterpret_cast<void*(__cdecl*)()>(GetProcAddress(lib,"CreateInterface"));check(factory,"factory");
    WNDCLASSW wc{};wc.lpfnWndProc=DefWindowProcW;wc.hInstance=GetModuleHandleW(nullptr);wc.lpszClassName=L"QQT.PrecomputedMaster";
    check(RegisterClassW(&wc)!=0,"class");
    HWND w=CreateWindowExW(WS_EX_NOACTIVATE,wc.lpszClassName,L"",WS_POPUP,0,0,800,600,nullptr,nullptr,wc.hInstance,nullptr);
    void* gfx=factory();check(w && gfx && call<Init>(gfx,51)(gfx,w,800,600,false),"GFX device");
    auto dev=*reinterpret_cast<IDirect3DDevice8**>(static_cast<char*>(gfx)+0x24);
    SetWindowLongPtrW(w,GWL_EXSTYLE,GetWindowLongPtrW(w,GWL_EXSTYLE)|WS_EX_LAYERED|WS_EX_TRANSPARENT|WS_EX_NOACTIVATE|WS_EX_TOOLWINDOW);
    check(SetLayeredWindowAttributes(w,0,0,LWA_ALPHA)!=FALSE,"private window");
    ShowWindow(w,SW_SHOWNOACTIVATE);UpdateWindow(w);pump();
    resizeClient(w,std::strstr(argv[2],"small")?800:1200);
    auto counter=reinterpret_cast<unsigned(__cdecl*)()>(GetProcAddress(GetModuleHandleW(L"d3d8.dll"),"MasterReductionCount"));
    auto observe=[&] {if(counter)std::printf("%u ",counter());};
    observe();
    FILE* f=std::fopen("scene.bin","rb");check(f,"input");DWORD count;read(f,&count,4);
    std::vector<Item> scene;
    for(DWORD i=0;i<count;++i) {
        DWORD meta[5];read(f,meta,sizeof(meta));auto [x,y,mode,iw,ih]=meta;
        const DWORD bpp=mode==3?2:(mode==16?3:4), stride=(iw*bpp+7)&~7u;
        check(iw && ih && iw<=2048 && ih<=2048 && (mode==3 || mode==16 || mode==8),"dimensions");
        std::vector<unsigned char> pixels(size_t(stride)*ih),alpha(mode==3?size_t(stride/2)*ih:0);
        for(DWORD line=0;line<ih;++line)read(f,pixels.data()+size_t(line)*stride,iw*bpp);
        if(mode==3)for(DWORD line=0;line<ih;++line)read(f,alpha.data()+size_t(line)*stride/2,iw);
        DWORD rgb=DWORD(reinterpret_cast<uintptr_t>(pixels.data())),a=DWORD(reinterpret_cast<uintptr_t>(alpha.data()));
        DWORD desc[7]={mode,iw,ih,stride,mode==3?rgb:0,mode==3?a:0,mode==3?0:rgb};
        DWORD image=0;
        if(cached) {
            DWORD unused=call<Upload>(gfx,73)(gfx,desc);check(unused,"unused preload");
            call<ReleaseCache>(gfx,74)(gfx,unused,iw,ih);
            DWORD cache=call<Upload>(gfx,73)(gfx,desc);check(cache,"preload");
            image=call<Wrap>(gfx,72)(gfx,cache,iw,ih,mode);
        }
        else image=call<Upload>(gfx,56)(gfx,desc);
        check(image,"upload");scene.push_back({image,int(x),int(y)});
    }
    std::fclose(f);
    observe();
    int phase=0;
    for(int width : {800,1200,960,800}) {
        int height=width*3/4;
        resizeClient(w,width);
        for(int repeat=0;repeat<3;++repeat) {
            check(SUCCEEDED(call<Flow>(gfx,54)(gfx)),"begin");
            check(SUCCEEDED(dev->Clear(0,nullptr,D3DCLEAR_TARGET,0xff24334b,1,0)),"background");
            for(const auto& item:scene)check(call<Draw>(gfx,58)(gfx,item.image,item.x,item.y,0,255)==1,"draw");
            check(SUCCEEDED(call<Flow>(gfx,55)(gfx)),"end");
            check(SUCCEEDED(dev->Present(nullptr,nullptr,nullptr,nullptr)),"present");pump();Sleep(35);
        }
        capture(w,width,height,std::string(argv[1])+"-"+std::to_string(phase++)+".bgra");observe();
    }
    for(const auto& item:scene)call<Release>(gfx,57)(gfx,item.image);
    call<Destroy>(gfx,77)(gfx,1);
    if(counter)std::puts("");
    DestroyWindow(w);CoUninitialize();
    return 0;
}
