// Hidden D3D8 correctness test only. No FPS/performance claim or game process.
#include "compat.h"
#include "scale_math.h"
#include "native_size_clarity_window.h"
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <initializer_list>
template<class T>static void Drop(T*& object){if(object){object->Release();object=nullptr;}}
static void ScaleLog(const char*,...){}
#include "frame_clarity.h"
static unsigned checks=0;
static void Check(bool value,const char* why){++checks;if(!value){std::fprintf(stderr,"FAIL %s\n",why);std::exit(1);}}
static void HR(HRESULT hr,const char* why){++checks;if(FAILED(hr)){std::fprintf(stderr,"FAIL %s %08lx\n",why,hr);std::exit(1);}}
int main(){
    HMODULE user=GetModuleHandleW(L"user32.dll");
    using SetContext=HANDLE(WINAPI*)(HANDLE);
    auto setContext=reinterpret_cast<SetContext>(GetProcAddress(user,"SetThreadDpiAwarenessContext"));
    Check(setContext!=nullptr,"PMv2 API available");
    HANDLE previous=setContext(reinterpret_cast<HANDLE>(-4));
    Check(previous!=nullptr,"test thread uses formal Client manifest's PMv2 context");
    HWND window=CreateWindowW(L"STATIC",L"Hidden native-size clarity test",WS_POPUP,
        20,20,800,600,nullptr,nullptr,GetModuleHandleW(nullptr),nullptr);
    Check(window!=nullptr && !IsWindowVisible(window),"hidden test window cannot take gameplay focus");
    const ScaleArea small{0,0,800,600};
    auto output=NativeSizeClarityWindow(window,true,800,600,small);
    Check(NativeSizeClarityBypass(output,800,600,small),"formal PMv2 actual800x600 metadata really enables bypass");
    // Emulate a caller compatibility override without changing the window or
    // process. Unknown/non-PM contexts must never call an enlarged output small.
    Check(setContext(reinterpret_cast<HANDLE>(-1))!=nullptr,"temporarily use DPI-unaware caller");
    Check(!NativeSizeClarityWindow(window,true,800,600,small).physicalPixels,"DPI-virtualized caller retains clarity");
    Check(setContext(reinterpret_cast<HANDLE>(-4))!=nullptr,"restore PMv2 test thread");
    Check(!NativeSizeClarityWindow(window,false,800,600,small).physicalPixels,"fullscreen keeps original path");
    Check(!NativeSizeClarityWindow(nullptr,true,800,600,small).physicalPixels,"missing window keeps original path");
    Check(!NativeSizeClarityWindow(window,true,800,600,{100,0,800,600}).physicalPixels,"native-size content inside letterbox keeps original path");
    wchar_t path[MAX_PATH]{};GetSystemDirectoryW(path,MAX_PATH);wcscat_s(path,L"\\d3d8.dll");
    HMODULE library=LoadLibraryW(path);Check(library!=nullptr,"system D3D8");
    auto create=reinterpret_cast<IDirect3D8*(WINAPI*)(UINT)>(GetProcAddress(library,"Direct3DCreate8"));
    Check(create!=nullptr,"D3D8 factory export");IDirect3D8* factory=create(D3D_SDK_VERSION);
    Check(factory!=nullptr,"D3D8 factory");
    D3DPRESENT_PARAMETERS pp{};pp.BackBufferWidth=800;pp.BackBufferHeight=600;
    pp.BackBufferFormat=D3DFMT_X8R8G8B8;pp.BackBufferCount=1;pp.SwapEffect=D3DSWAPEFFECT_COPY;
    pp.Windowed=TRUE;pp.hDeviceWindow=window;
    IDirect3DDevice8* device=nullptr;
    HR(factory->CreateDevice(0,D3DDEVTYPE_HAL,window,D3DCREATE_SOFTWARE_VERTEXPROCESSING,&pp,&device),"device");
    FrameClarity clarity;
    struct Case{int sourceWidth,sourceHeight,clientWidth,clientHeight;bool expected,unknown;};
    const Case cases[]={
        {800,600,800,600,true,false}, {1200,900,1200,900,false,false},
        {800,600,800,600,true,false}, {800,600,1200,900,false,false},
        {1000,600,1000,600,false,false}, {973,730,973,730,false,false},
        {1600,1200,1600,1200,false,false}, {800,600,800,600,false,true},
        {800,600,800,600,true,false}};
    for(const auto& test:cases){
        Check(SetWindowPos(window,nullptr,20,20,test.clientWidth,test.clientHeight,
            SWP_NOZORDER|SWP_NOACTIVATE)!=FALSE,"resize hidden window");
        RECT client{};Check(GetClientRect(window,&client)!=FALSE && client.right==test.clientWidth &&
            client.bottom==test.clientHeight,"window reaches requested physical pixels");
        const auto area=FitScaleArea(test.sourceWidth,test.sourceHeight,800,600);
        const auto context=test.unknown?FrameClarityOutput{}:NativeSizeClarityWindow(window,true,800,600,area);
        IDirect3DSurface8* target=nullptr;
        HR(device->CreateRenderTarget(test.sourceWidth,test.sourceHeight,D3DFMT_X8R8G8B8,
            D3DMULTISAMPLE_NONE,TRUE,&target),"target");
        D3DLOCKED_RECT lock{};HR(target->LockRect(&lock,nullptr,0),"fill target");
        for(int y=0;y<test.sourceHeight;++y)for(int x=0;x<test.sourceWidth;++x){
            const unsigned value=x==test.sourceWidth/2?160:128;
            reinterpret_cast<DWORD*>(static_cast<char*>(lock.pBits)+y*lock.Pitch)[x]=0xff000000|value*0x010101;
        }
        HR(target->UnlockRect(),"fill unlock");
        D3DVIEWPORT8 sentinel{3,4,300,200,.2f,.8f};HR(device->SetViewport(&sentinel),"sentinel viewport");
        HR(device->SetRenderState(D3DRS_ALPHABLENDENABLE,TRUE),"sentinel blend");
        for(unsigned pass=0;pass<3;++pass){
            const auto bypassBefore=clarity.TestBypasses(),filterBefore=clarity.TestFiltered();
            unsigned presented=0;
            HR(clarity.Present(device,target,[&]()->HRESULT{
                ++presented;HR(target->LockRect(&lock,nullptr,D3DLOCK_READONLY),"presented pixels");
                auto* row=reinterpret_cast<DWORD*>(static_cast<char*>(lock.pBits)+(test.sourceHeight/2)*lock.Pitch);
                Check((row[10]&0xffffff)==0x808080,"flat scene colour preserved");
                const unsigned center=row[test.sourceWidth/2]&255;
                Check(test.expected?center==160:(center>160&&center<170),"only exact small output omits sharpen; all large/unknown paths retain original effect");
                HR(target->UnlockRect(),"presented unlock");return S_OK;
            },area,context),"presentation");
            Check(presented==1,"one original presentation callback");
            Check(clarity.TestBypasses()==bypassBefore+(test.expected?1u:0u) &&
                clarity.TestFiltered()==filterBefore+(test.expected?0u:1u),"exact bypass/filter branch verified");
            HR(target->LockRect(&lock,nullptr,D3DLOCK_READONLY),"retained pixels");
            auto* row=reinterpret_cast<DWORD*>(static_cast<char*>(lock.pBits)+(test.sourceHeight/2)*lock.Pitch);
            Check((row[test.sourceWidth/2]&255)==160 && (row[10]&255)==128,"retained image never accumulates filter");
            HR(target->UnlockRect(),"retained unlock");
            D3DVIEWPORT8 restored{};DWORD blend=0;
            HR(device->GetViewport(&restored),"read viewport");HR(device->GetRenderState(D3DRS_ALPHABLENDENABLE,&blend),"read blend");
            Check(!std::memcmp(&sentinel,&restored,sizeof(sentinel)) && blend==TRUE,"render state and viewport preserved");
        }
        Drop(target);
        if(test.sourceWidth==1600){clarity.Reset();HR(device->Reset(&pp),"Reset after large filter releases resources");}
    }
    // Early bypass must preserve failure semantics and must also work before
    // allocating any shader/copy resource on a fresh post-Reset object.
    clarity.Reset();IDirect3DSurface8* target=nullptr;
    HR(device->CreateRenderTarget(800,600,D3DFMT_X8R8G8B8,D3DMULTISAMPLE_NONE,TRUE,&target),"final small target");
    SetWindowPos(window,nullptr,20,20,800,600,SWP_NOZORDER|SWP_NOACTIVATE);
    const auto context=NativeSizeClarityWindow(window,true,800,600,small);
    Check(clarity.Present(device,target,[]{return E_FAIL;},small,context)==E_FAIL,"bypass returns original failed Present result");
    Drop(target);clarity.Reset();HR(device->Reset(&pp),"Reset after bypass");
    Drop(device);Drop(factory);DestroyWindow(window);FreeLibrary(library);setContext(previous);
    std::printf("PASS %u hidden D3D8 native-size clarity correctness checks; no FPS/timing/performance claim\n",checks);
}
