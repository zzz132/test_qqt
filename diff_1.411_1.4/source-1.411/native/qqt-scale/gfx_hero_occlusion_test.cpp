// Hidden original-GFX sprite and draw-order experiment. No player Client.exe.
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <cstdio>
#include <vector>
#include <cstdlib>
#include <cstring>
#include <map>
#include "third_party/d3d8.h"
template<class T>T method(void* object,int slot){return reinterpret_cast<T>((*static_cast<void***>(object))[slot]);}
LRESULT CALLBACK wnd(HWND h,UINT m,WPARAM w,LPARAM l){
    if(m==WM_GETMINMAXINFO){auto* limits=reinterpret_cast<MINMAXINFO*>(l);limits->ptMaxSize={8192,8192};limits->ptMaxTrackSize={8192,8192};return 0;}
    return DefWindowProcW(h,m,w,l);
}
int main(int argc,char** argv){
    SetProcessDPIAware();CoInitializeEx(nullptr,COINIT_APARTMENTTHREADED);
    HMODULE gfx=LoadLibraryW(L"GFX.dll");if(!gfx)return 1;
    auto create=reinterpret_cast<void*(__cdecl*)()>(GetProcAddress(gfx,"CreateInterface"));
    WNDCLASSW wc{};wc.hInstance=GetModuleHandleW(nullptr);wc.lpfnWndProc=wnd;wc.lpszClassName=L"QQT.Map.Order.Quality";
    RegisterClassW(&wc);HWND hwnd=CreateWindowW(wc.lpszClassName,L"Map pixel QA",WS_POPUP,0,0,800,600,nullptr,nullptr,wc.hInstance,nullptr);
    void* api=create();using Init=bool(__thiscall*)(void*,HWND,int,int,bool);
    if(!method<Init>(api,51)(api,hwnd,800,600,false))return 2;
    SetWindowLongPtrW(hwnd,GWLP_WNDPROC,reinterpret_cast<LONG_PTR>(wnd));
    auto resize=[&](int width){RECT r{0,0,width,width*3/4};AdjustWindowRectEx(&r,DWORD(GetWindowLongPtrW(hwnd,GWL_STYLE)),FALSE,DWORD(GetWindowLongPtrW(hwnd,GWL_EXSTYLE)));SetWindowPos(hwnd,nullptr,0,0,r.right-r.left,r.bottom-r.top,SWP_NOMOVE|SWP_NOZORDER|SWP_NOACTIVATE);};
    const int width=argc>1?atoi(argv[1]):1200;resize(width);
    using Upload=DWORD(__thiscall*)(void*,DWORD*);using Frame=HRESULT(__thiscall*)(void*);
    using Wrap=DWORD(__thiscall*)(void*,DWORD,DWORD,DWORD,DWORD);
    using ReleaseCache=void(__thiscall*)(void*,DWORD,DWORD,DWORD);
    using Draw=DWORD(__thiscall*)(void*,DWORD,int,int,DWORD,int);
    using Release=void(__thiscall*)(void*,DWORD);
    using Capture=HRESULT(__cdecl*)(void*,const wchar_t*);
    auto capture=reinterpret_cast<Capture>(GetProcAddress(GetModuleHandleW(L"d3d8.dll"),"CaptureGfxAssetPng"));
    auto* device=*reinterpret_cast<IDirect3DDevice8**>(static_cast<char*>(api)+0x24);
    if(!capture || !device)return 3;
    const bool asynchronous=argc>2 && std::strcmp(argv[2],"async")==0;
    FILE* file=fopen("hero.bin","rb");if(!file)return 4;
    char magic[8];DWORD count=0;
    if(fread(magic,1,8,file)!=8 || std::memcmp(magic,"QHEROQA1",8) || fread(&count,4,1,file)!=1 || count>32)return 5;
    struct Tile{DWORD image;int x,y,w,h;};std::map<DWORD,Tile> tiles;
    for(DWORD index=0;index<count;++index){
        // Full-map floor/background planes (e.g. Golden Armor) are 600px wide.
        DWORD meta[5]{};if(fread(meta,4,5,file)!=5 || !meta[1] || !meta[2] || meta[1]>1024 || meta[2]>1024)return 6;
        DWORD w=meta[1],h=meta[2],stride=(w*2+7)&~7u;
        std::vector<unsigned char> rgb(size_t(stride)*h),alpha(size_t(stride/2)*h);
        for(DWORD y=0;y<h;++y)if(fread(rgb.data()+size_t(y)*stride,2,w,file)!=w)return 7;
        for(DWORD y=0;y<h;++y)if(fread(alpha.data()+size_t(y)*(stride/2),1,w,file)!=w)return 8;
        DWORD descriptor[7]={3,w,h,stride,DWORD(uintptr_t(rgb.data())),DWORD(uintptr_t(alpha.data())),0};
        DWORD image=0;
        if(asynchronous) {
            if(index%5==0){DWORD unused=method<Upload>(api,73)(api,descriptor);if(!unused)return 9;method<ReleaseCache>(api,74)(api,unused,w,h);}
            DWORD cache=method<Upload>(api,73)(api,descriptor);if(!cache)return 9;
            image=method<Wrap>(api,72)(api,cache,w,h,3);
        } else image=method<Upload>(api,56)(api,descriptor);
        if(!image)return 9;
        tiles[meta[0]-12000]={image,int(meta[3]),int(meta[4]),int(w),int(h)};
    }
    DWORD layers[3][195]{};if(fread(layers,4,3*195,file)!=3*195 || fgetc(file)!=EOF)return 16;fclose(file);
    FILE* offsetFile=fopen("map-offsets.bin","rb");if(!offsetFile)return 17;
    DWORD offsetCount=0;if(fread(&offsetCount,4,1,offsetFile)!=1 || offsetCount>32)return 18;
    std::map<DWORD,POINT> offsets;
    for(DWORD index=0;index<offsetCount;++index){int record[3]{};if(fread(record,4,3,offsetFile)!=3)return 18;offsets[DWORD(record[0])]={record[1],record[2]};}
    if(fgetc(offsetFile)!=EOF)return 18;fclose(offsetFile);
    if(!tiles.count(1) || !tiles.count(3) || !tiles.count(4) || !tiles.count(11))return 10;
    std::vector<DWORD> background(800*600,0xff204964);
    DWORD bgDescriptor[7]={8,800,600,800*4,0,0,DWORD(uintptr_t(background.data()))};
    DWORD bg=method<Upload>(api,56)(api,bgDescriptor);if(!bg)return 11;
    auto image=[&](DWORD number,int x,int y){const auto& t=tiles.at(number);const auto offset=offsets.at(number);method<Draw>(api,58)(api,t.image,x-offset.x+t.x,y-offset.y+t.y,0,255);};
    auto start=[&](){method<Frame>(api,54)(api);method<Draw>(api,58)(api,bg,0,0,0,255);};
    auto finish=[&](const wchar_t* path){method<Frame>(api,55)(api);return SUCCEEDED(capture(device,path));};
    start();unsigned index=0;
    for(const auto& item:tiles){const auto& t=item.second;method<Draw>(api,58)(api,t.image,20+int(index%6)*125,25+int(index/6)*180,0,255);++index;}
    if(!finish(L"swatches.png"))return 12;
    const wchar_t* paths[3]={L"gold-only.png",L"brick-only.png",L"composition.png"};
    for(int frame=0;frame<3;++frame){
        start();
        for(int scenario=0;scenario<8;++scenario){
            const int x=45+scenario%4*190,bottom=160+scenario/4*240;
            const bool adjacent=(scenario&2)!=0,brickLast=(scenario&1)!=0;
            const DWORD brick=scenario<4?3:4;
            // Same-cell, adjacent-cell, and both command orders distinguish
            // layer order from any texture/geometry expansion.
            auto gold=[&](){if(frame!=1)image(11,x,bottom-40);};
            auto stone=[&](){if(frame!=0)image(brick,x,bottom-40+(adjacent?40:0));};
            if(brickLast){gold();stone();}else{stone();gold();}
        }
        if(!finish(paths[frame]))return 13;
    }
    start();
    for(int layer=2;layer>=0;--layer)for(int cell=0;cell<195;++cell){
        const DWORD number=layers[layer][cell]>=12000?layers[layer][cell]-12000:0;
        if(tiles.count(number))image(number,8+cell%15*40,20+cell/15*40);
    }
    if(!finish(L"actual-hero-map.png"))return 19;
    DWORD mag=0,min=0,addressU=0,addressV=0;
    device->GetTextureStageState(0,D3DTSS_MAGFILTER,&mag);device->GetTextureStageState(0,D3DTSS_MINFILTER,&min);
    device->GetTextureStageState(0,D3DTSS_ADDRESSU,&addressU);device->GetTextureStageState(0,D3DTSS_ADDRESSV,&addressV);
    printf("path=%s sampler mag=%lu min=%lu addressU=%lu addressV=%lu\n",asynchronous?"async":"sync",mag,min,addressU,addressV);
    // Resize after upload: integer paths must select their retained native
    // handles rather than keeping a texture chosen at initial window size.
    resize(800);start();index=0;
    for(const auto& item:tiles){method<Draw>(api,58)(api,item.second.image,20+int(index%6)*125,25+int(index/6)*180,0,255);++index;}
    if(!finish(L"resize-800.png"))return 14;
    resize(1200);start();index=0;
    for(const auto& item:tiles){method<Draw>(api,58)(api,item.second.image,20+int(index%6)*125,25+int(index/6)*180,0,255);++index;}
    if(!finish(L"resize-1200.png"))return 15;
    for(const auto& item:tiles)method<Release>(api,57)(api,item.second.image);
    method<Release>(api,57)(api,bg);
    puts("PASS hidden original GFX map swatches, both composition orders and resizing");return 0;
}
