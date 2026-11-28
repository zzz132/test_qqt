#include "scaler.cpp"
#include <cstdlib>
static void Check(bool ok,const char* message) { if(!ok) { fprintf(stderr,"FAIL %s\n",message); std::exit(1); } }
static void HR(HRESULT hr,const char* message) { if(FAILED(hr)) { fprintf(stderr,"FAIL %s %08lx\n",message,hr);std::exit(1); } }
int main() {
    wchar_t path[MAX_PATH]{}; GetSystemDirectoryW(path,MAX_PATH); wcscat_s(path,L"\\d3d8.dll");
    HMODULE module=LoadLibraryW(path); Check(module!=nullptr,"system D3D8");
    auto create=reinterpret_cast<IDirect3D8* (WINAPI*)(UINT)>(GetProcAddress(module,"Direct3DCreate8"));
    auto* factory=create(D3D_SDK_VERSION);
    HWND window=CreateWindowW(L"STATIC",L"Clarity GPU test",WS_POPUP,0,0,800,600,nullptr,nullptr,GetModuleHandleW(nullptr),nullptr);
    D3DPRESENT_PARAMETERS pp{};pp.BackBufferWidth=800;pp.BackBufferHeight=600;pp.BackBufferFormat=D3DFMT_X8R8G8B8;
    pp.BackBufferCount=1;pp.SwapEffect=D3DSWAPEFFECT_COPY;pp.Windowed=TRUE;pp.hDeviceWindow=window;
    IDirect3DDevice8* device=nullptr;
    HR(factory->CreateDevice(0,D3DDEVTYPE_HAL,window,D3DCREATE_SOFTWARE_VERTEXPROCESSING,&pp,&device),"device");
    FrameClarity clarity;
    for (auto size:{POINT{800,600},POINT{973,730},POINT{1600,1200}}) {
        IDirect3DSurface8* target=nullptr;
        HR(device->CreateRenderTarget(size.x,size.y,D3DFMT_X8R8G8B8,D3DMULTISAMPLE_NONE,TRUE,&target),"target");
        D3DLOCKED_RECT lock{};
        HR(target->LockRect(&lock,nullptr,0),"fill");
        for(int y=0;y<size.y;++y) for(int x=0;x<size.x;++x) {
            unsigned value=x==size.x/2?160:128;
            reinterpret_cast<DWORD*>(static_cast<char*>(lock.pBits)+y*lock.Pitch)[x]=0xff000000u|value*0x010101;
        }
        HR(target->UnlockRect(),"fill unlock");
        D3DVIEWPORT8 view{3,4,300,200,.2f,.8f};HR(device->SetViewport(&view),"sentinel viewport");
        HR(device->SetRenderState(D3DRS_ALPHABLENDENABLE,TRUE),"sentinel blend");
        for(int pass=0;pass<3;++pass) {
            HR(clarity.Present(device,target,[&]() -> HRESULT {
                HR(target->LockRect(&lock,nullptr,D3DLOCK_READONLY),"filtered pixels");
                auto* row=reinterpret_cast<DWORD*>(static_cast<char*>(lock.pBits)+(size.y/2)*lock.Pitch);
                Check((row[10]&0xffffff)==0x808080,"flat colour preserved");
                Check((row[size.x/2]&255)>160 && (row[size.x/2]&255)<170,"mild edge enhancement active");
                Check((row[size.x-1]&0xffffff)==0x808080,"padding never leaks at border");
                HR(target->UnlockRect(),"filtered unlock");return S_OK;
            }),"filter presentation");
            HR(target->LockRect(&lock,nullptr,D3DLOCK_READONLY),"restored pixels");
            for(int y=0;y<size.y;++y) for(int x=0;x<size.x;++x) {
                unsigned expected=x==size.x/2?160:128;
                Check((reinterpret_cast<DWORD*>(static_cast<char*>(lock.pBits)+y*lock.Pitch)[x]&0xffffff)==expected*0x010101,"retained pixels restored without feedback");
            }
            HR(target->UnlockRect(),"restored unlock");
            D3DVIEWPORT8 actual{};DWORD blend=0;
            HR(device->GetViewport(&actual),"viewport");HR(device->GetRenderState(D3DRS_ALPHABLENDENABLE,&blend),"blend");
            Check(memcmp(&actual,&view,sizeof(view))==0 && blend==TRUE,"render state restored");
        }
        Drop(target);printf("clarity %ldx%ld passed\n",size.x,size.y);
    }
    clarity.Reset();HR(device->Reset(&pp),"device reset after filter");
    Drop(device);Drop(factory);DestroyWindow(window);FreeLibrary(module);return 0;
}
