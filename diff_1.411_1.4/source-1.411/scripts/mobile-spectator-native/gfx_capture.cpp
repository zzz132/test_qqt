// Hidden original-GFX producer; calls only the version-pinned fixture ABI.
// No Client.exe, desktop input, framebuffer injection or live account is used.
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <objbase.h>
#include <cstdio>
#include <cstdint>
#include <vector>
template<class T>static T Method(void* api,int index){return reinterpret_cast<T>((*static_cast<void***>(api))[index]);}
static LRESULT CALLBACK Window(HWND h,UINT m,WPARAM w,LPARAM l){return DefWindowProcW(h,m,w,l);}
int main(){
    SetProcessDPIAware();CoInitializeEx(nullptr,COINIT_APARTMENTTHREADED);
    HMODULE sink=LoadLibraryW(L"qqtfeatures.pyd");if(!sink)return 2;
    auto count=reinterpret_cast<unsigned(__cdecl*)()>(GetProcAddress(sink,"CaptureFrameCount"));if(!count)return 3;
    HMODULE gfx=LoadLibraryW(L"GFX.dll");if(!gfx)return 4;
    auto create=reinterpret_cast<void*(__cdecl*)()>(GetProcAddress(gfx,"CreateInterface"));if(!create)return 5;void* api=create();
    WNDCLASSW wc{};wc.hInstance=GetModuleHandleW(nullptr);wc.lpfnWndProc=Window;wc.lpszClassName=L"QQT.ProductionSceneCapture";if(!RegisterClassW(&wc))return 6;
    HWND hwnd=CreateWindowW(wc.lpszClassName,L"QQT.ProductionSceneCapture",WS_POPUP,-16000,-16000,800,600,nullptr,nullptr,wc.hInstance,nullptr);if(!hwnd)return 7;
    using Init=bool(__thiscall*)(void*,HWND,int,int,bool);if(!Method<Init>(api,51)(api,hwnd,800,600,false))return 8;
    using Upload=DWORD(__thiscall*)(void*,DWORD*);using Draw=DWORD(__thiscall*)(void*,DWORD,int,int,DWORD,int);using Frame=HRESULT(__thiscall*)(void*);using Text=DWORD(__thiscall*)(void*,int,int,const char*,DWORD,int);
    FILE* jobs=fopen("jobs.bin","rb");if(!jobs)return 9;DWORD n=0;if(fread(&n,4,1,jobs)!=1||n>128)return 10;
    std::vector<DWORD> images;
    for(DWORD i=0;i<n;++i){DWORD header[4]{};if(fread(header,4,4,jobs)!=4)return 11;const DWORD mode=header[0],w=header[1],h=header[2],stride=header[3];if(!w||!h||w>4096||h>4096||stride>65536||(mode!=3&&mode!=8&&mode!=16))return 12;
        std::vector<unsigned char> plane(size_t(stride)*h);if(fread(plane.data(),1,plane.size(),jobs)!=plane.size())return 13;
        std::vector<unsigned char> alpha;if(mode==3){alpha.resize(size_t(stride/2)*h);if(fread(alpha.data(),1,alpha.size(),jobs)!=alpha.size())return 14;}
        DWORD descriptor[7]={mode,w,h,stride,mode==3?DWORD(uintptr_t(plane.data())):0,mode==3?DWORD(uintptr_t(alpha.data())):0,mode!=3?DWORD(uintptr_t(plane.data())):0};DWORD image=Method<Upload>(api,56)(api,descriptor);if(!image)return 15;images.push_back(image);
    }fclose(jobs);
    // Present publishes the previous complete snapshot and arms the next one.
    for(unsigned f=0;f<5;++f){if(FAILED(Method<Frame>(api,54)(api)))return 16;
        for(unsigned i=0;i<images.size();++i){int x=i==0?0:i==1?625:40+int(i%8)*55+int(f)*3,y=i==0?0:i==1?30:70+int(i/8)*70;if(!Method<Draw>(api,58)(api,images[i],x,y,0,i>1?220:255))return 17;}
        char timer[32];snprintf(timer,sizeof(timer),"24:%02u",59-f);Method<Text>(api,60)(api,646,70,timer,0xffffffff,18);Method<Text>(api,60)(api,640,130,"HP 1700/1700",0xffffe080,12);
        if(FAILED(Method<Frame>(api,55)(api)))return 18;
        Sleep(110);
    }
    DWORD foregroundPID=0;GetWindowThreadProcessId(GetForegroundWindow(),&foregroundPID);
    printf("Original GFX + unchanged production d3d8.dll: %u complete snapshots; own foreground=%u; hidden=%u\n",count(),foregroundPID==GetCurrentProcessId(),!IsWindowVisible(hwnd));fflush(stdout);
    return count()>=3&&foregroundPID!=GetCurrentProcessId()?0:19;
}
