#include "compat.h"
#include "scale_math.h"
#include <algorithm>
#include <cmath>
#include <cstdint>
#include <cstring>
#include <cstdio>
#include <string>
#include <vector>
template<class T> static void Drop(T*& p){if(p){p->Release();p=nullptr;}}
#include "spectator_frame.h"
static unsigned checks=0,failed=0;
static void Check(bool ok,const char* name){++checks;if(!ok){++failed;std::printf("FAIL %s\n",name);}}
template<class T> static T Proc(HMODULE m,const char* n){FARPROC p=GetProcAddress(m,n);T f{};static_assert(sizeof(f)==sizeof(p),"ABI");std::memcpy(&f,&p,sizeof(f));return f;}
static std::vector<uint32_t> Readback(IDirect3DDevice8* d,IDirect3DSurface8* b){
 D3DSURFACE_DESC desc{};b->GetDesc(&desc);IDirect3DSurface8* image=nullptr;
 if(FAILED(d->CreateImageSurface(desc.Width,desc.Height,desc.Format,&image)))return {};
 if(FAILED(d->CopyRects(b,nullptr,0,image,nullptr))){Drop(image);return {};}
 D3DLOCKED_RECT lock{};std::vector<uint32_t> out;
 if(SUCCEEDED(image->LockRect(&lock,nullptr,D3DLOCK_READONLY))){out.resize(size_t(desc.Width)*desc.Height);
 for(unsigned y=0;y<desc.Height;++y)std::memcpy(out.data()+y*desc.Width,static_cast<char*>(lock.pBits)+y*lock.Pitch,desc.Width*4);
 image->UnlockRect();}Drop(image);return out;}
static uint32_t Pixel(IDirect3DTexture8* t,int x,int y){D3DLOCKED_RECT b{};if(!t||FAILED(t->LockRect(0,&b,nullptr,D3DLOCK_READONLY)))return 0;
 uint32_t c=0;std::memcpy(&c,static_cast<char*>(b.pBits)+y*b.Pitch+x*4,4);t->UnlockRect(0);return c;}
static std::vector<uint32_t> Source(const int* r){std::vector<uint32_t> p(600*520,0xffff00ffu);
 for(int y=0;y<r[3];++y)for(int x=0;x<r[2];++x){unsigned g=((x/2+y/2)&1)?224:32;p[(y+r[1])*600+x+r[0]]=0xff000000u|(g<<16)|(g<<8)|g;}
 for(int x=0;x<r[2];++x){p[r[1]*600+r[0]+x]=0xff20c040;p[(r[1]+r[3]-1)*600+r[0]+x]=0xffe08020;}return p;}
static unsigned C(uint32_t a,int s){return (a>>s)&255;}
static uint32_t Bilinear(const std::vector<uint32_t>& p,const int* r,double x,double y){
 x=std::max(0.0,std::min(double(r[2]-1),x));y=std::max(0.0,std::min(double(r[3]-1),y));
 int x0=int(std::floor(x)),y0=int(std::floor(y)),x1=std::min(x0+1,r[2]-1),y1=std::min(y0+1,r[3]-1);double fx=x-x0,fy=y-y0;uint32_t z=0;
 for(int s:{0,8,16}){auto at=[&](int a,int b){return C(p[(b+r[1])*600+a+r[0]],s);};double v=(at(x0,y0)*(1-fx)+at(x1,y0)*fx)*(1-fy)+(at(x0,y1)*(1-fx)+at(x1,y1)*fx)*fy;z|=uint32_t(std::lround(v))<<s;}return z;}
static void State(IDirect3DDevice8* d,IDirect3DTexture8* sentinel){
 IDirect3DBaseTexture8* t=nullptr;d->GetTexture(0,&t);Check(t==sentinel,"state texture restored");Drop(t);
 struct Pair{D3DTEXTURESTAGESTATETYPE key;DWORD value;};const Pair a[]{{D3DTSS_ADDRESSU,D3DTADDRESS_WRAP},{D3DTSS_ADDRESSV,D3DTADDRESS_MIRROR},{D3DTSS_MINFILTER,D3DTEXF_POINT},{D3DTSS_MAGFILTER,D3DTEXF_POINT},{D3DTSS_MIPFILTER,D3DTEXF_LINEAR}};
 for(auto s:a){DWORD v=0;Check(SUCCEEDED(d->GetTextureStageState(0,s.key,&v))&&v==s.value,"state sampler restored");}
 DWORD v=0;d->GetRenderState(D3DRS_ALPHABLENDENABLE,&v);Check(v==TRUE,"state alpha restored");d->GetRenderState(D3DRS_FOGENABLE,&v);Check(v==TRUE,"state fog restored");}
int wmain(int argc,wchar_t** argv){
 if(argc!=2)return 99;HMODULE fixture=LoadLibraryW(argv[1]);Check(fixture!=nullptr,"own fixture DLL loaded");if(!fixture)return 23;
 using Set=void(__cdecl*)(const uint32_t*,const int*,unsigned,int);using Copies=unsigned(__cdecl*)();Set set=Proc<Set>(fixture,"FixtureSet");Copies copies=Proc<Copies>(fixture,"FixtureCopies");
 Check(set&&copies,"own fixture exports");if(!set||!copies)return 23;
 wchar_t system[MAX_PATH]{};GetSystemDirectoryW(system,MAX_PATH);std::wstring path(system);path+=L"\\d3d8.dll";
 HMODULE runtime=LoadLibraryW(path.c_str());using Create=IDirect3D8*(WINAPI*)(UINT);Create create=runtime?Proc<Create>(runtime,"Direct3DCreate8"):nullptr;
 Check(create!=nullptr,"system D3D8 runtime");if(!create)return 23;
 WNDCLASSW wc{};wc.lpfnWndProc=DefWindowProcW;wc.hInstance=GetModuleHandleW(nullptr);wc.lpszClassName=L"QQT_C34_OWN_HIDDEN";RegisterClassW(&wc);
 HWND hwnd=CreateWindowW(wc.lpszClassName,L"QQT C34 owned hidden fixture",WS_POPUP,0,0,1280,960,nullptr,nullptr,wc.hInstance,nullptr);Check(hwnd&&!IsWindowVisible(hwnd),"own hidden window");
 IDirect3D8* api=create(D3D_SDK_VERSION);D3DDISPLAYMODE mode{};api->GetAdapterDisplayMode(D3DADAPTER_DEFAULT,&mode);Check(mode.Format==D3DFMT_X8R8G8B8||mode.Format==D3DFMT_A8R8G8B8,"32bit adapter");
 D3DPRESENT_PARAMETERS pp{};pp.BackBufferWidth=1280;pp.BackBufferHeight=960;pp.BackBufferFormat=mode.Format;pp.BackBufferCount=1;pp.SwapEffect=D3DSWAPEFFECT_COPY;pp.hDeviceWindow=hwnd;pp.Windowed=TRUE;
 IDirect3DDevice8* device=nullptr;HRESULT made=api->CreateDevice(D3DADAPTER_DEFAULT,D3DDEVTYPE_HAL,hwnd,D3DCREATE_SOFTWARE_VERTEXPROCESSING,&pp,&device);Check(SUCCEEDED(made)&&device,"real HAL device");if(!device){std::printf("CREATE_HR %08lx\n",static_cast<unsigned long>(made));return 23;}
 IDirect3DSurface8* target=nullptr;device->GetBackBuffer(0,D3DBACKBUFFER_TYPE_MONO,&target);IDirect3DTexture8* sentinel=nullptr;device->CreateTexture(4,4,1,0,D3DFMT_A8R8G8B8,D3DPOOL_MANAGED,&sentinel);SpectatorFrame frame;
 auto draw=[&](const ScaleArea& area){device->Clear(0,nullptr,D3DCLEAR_TARGET,0xff010203,1,0);device->SetTexture(0,sentinel);
 device->SetTextureStageState(0,D3DTSS_ADDRESSU,D3DTADDRESS_WRAP);device->SetTextureStageState(0,D3DTSS_ADDRESSV,D3DTADDRESS_MIRROR);device->SetTextureStageState(0,D3DTSS_MINFILTER,D3DTEXF_POINT);device->SetTextureStageState(0,D3DTSS_MAGFILTER,D3DTEXF_POINT);device->SetTextureStageState(0,D3DTSS_MIPFILTER,D3DTEXF_LINEAR);
 device->SetRenderState(D3DRS_ALPHABLENDENABLE,TRUE);device->SetRenderState(D3DRS_FOGENABLE,TRUE);frame.Present(device,target,area);State(device,sentinel);};
 unsigned before=0;unsigned ver=10;int full[]{0,35,600,450};auto p=Source(full);set(p.data(),full,ver,1);ScaleArea large{0,0,1200,900};draw(large);Check(copies()==1,"initial source copy once");auto* view=frame.TestView();Check(view!=nullptr,"uploaded texture exists");
 Check((Pixel(view,0,0)&0xffffff)==(p[35*600]&0xffffff),"crop origin uploaded");Check(Pixel(view,600,449)==Pixel(view,599,449),"right pad");Check(Pixel(view,599,450)==Pixel(view,599,449),"bottom pad");Check(Pixel(view,600,450)==Pixel(view,599,449),"corner pad");
 auto gpu=Readback(device,target);Check(gpu.size()==1280*960,"actual GPU readback");if(gpu.empty())return 23;auto fit=QqtSpectatorViewport::Fit(0,0,1200,900,600,450);unsigned modeled=0,intermediate=0,mismatch=0;int maxError=0;
 for(int y=int(fit.top)+7;y<int(fit.bottom)-7;y+=23)for(int x=int(fit.left)+7;x<int(fit.right)-7;x+=29){double sx=(x-fit.left+.5)*600/(fit.right-fit.left)-.5,sy=(y-fit.top+.5)*450/(fit.bottom-fit.top)-.5;uint32_t want=Bilinear(p,full,sx,sy),got=gpu[y*1280+x];int error=0;for(int s:{0,8,16})error=std::max(error,std::abs(int(C(want,s))-int(C(got,s))));maxError=std::max(maxError,error);if(error>3)++mismatch;if(C(got,0)>35&&C(got,0)<220)++intermediate;++modeled;}
 std::printf("LINEAR pixels=%u mismatch=%u intermediate=%u maxError=%d\n",modeled,mismatch,intermediate,maxError);Check(mismatch==0,"scaled actual pixels match independent bilinear model");Check(intermediate>modeled/3,"scaled real interpolation intermediate colors");
 unsigned edgeSamples=0,edgeMismatch=0;
 for(int edge=0;edge<4;++edge)for(int j=0;j<37;++j){int x=0,y=0;
 if(edge<2){x=int(std::ceil(fit.left-.5))+(edge?int(std::ceil(fit.right-.5))-int(std::ceil(fit.left-.5))-1:0);y=int(fit.top)+j*(int(fit.bottom-fit.top)-1)/36;}
 else{x=int(fit.left)+j*(int(fit.right-fit.left)-1)/36;y=int(std::ceil(fit.top-.5))+(edge==3?int(std::ceil(fit.bottom-.5))-int(std::ceil(fit.top-.5))-1:0);}
 auto want=Bilinear(p,full,(x-fit.left+.5)*600/(fit.right-fit.left)-.5,(y-fit.top+.5)*450/(fit.bottom-fit.top)-.5);auto got=gpu[y*1280+x];
 for(int shift:{0,8,16})if(std::abs(int(C(want,shift))-int(C(got,shift)))>3){++edgeMismatch;break;}++edgeSamples;}
 std::printf("EDGES pixels=%u mismatch=%u\n",edgeSamples,edgeMismatch);Check(edgeMismatch==0,"actual scaled GPU edges exclude source bars and padding");
 for(int y=0;y<450;y+=17)Check((Pixel(view,600,y)&0xffffff)==(p[(y+35)*600+599]&0xffffff),"right edge repeated");
 D3DLOCKED_RECT lock{};uint32_t poison=0xff314159;Check(SUCCEEDED(view->LockRect(0,&lock,nullptr,0)),"cache poison own texture lock");std::memcpy(lock.pBits,&poison,4);view->UnlockRect(0);
 draw({0,0,800,600});Check(copies()==1,"resize same version no source copy");Check(frame.TestView()==view,"resize same texture");Check(Pixel(view,0,0)==poison,"resize no GPU upload");draw(large);Check(copies()==1&&Pixel(view,0,0)==poison,"second resize cached");
 int unit[]{0,35,392,272};p=Source(unit);set(p.data(),unit,++ver,1);draw({0,0,400,300});Check(copies()==2,"new version uploads once");gpu=Readback(device,target);fit=QqtSpectatorViewport::Fit(0,0,400,300,392,272);Check(std::abs(fit.right-fit.left-392)<.001&&std::abs(fit.bottom-fit.top-272)<.001,"actual unit geometry");unsigned exact=0,unitMismatch=0;
 for(int y=int(std::ceil(fit.top-.5));y<int(std::ceil(fit.bottom-.5));++y)for(int x=int(std::ceil(fit.left-.5));x<int(std::ceil(fit.right-.5));++x){int sx=std::clamp(int(std::floor((x-fit.left+.5)*392/(fit.right-fit.left)+.00001)),0,391);int sy=std::clamp(int(std::floor((y-fit.top+.5)*272/(fit.bottom-fit.top)+.00001)),0,271);if((gpu[y*1280+x]&0xffffff)!=(p[(sy+35)*600+sx]&0xffffff))++unitMismatch;++exact;}
 std::printf("UNIT pixels=%u mismatch=%u\n",exact,unitMismatch);Check(unitMismatch==0,"one to one POINT source pixels exact");
 before=copies();view=frame.TestView();draw({0,0,800,600});Check(copies()==before&&frame.TestView()==view,"POINT to LINEAR resize same version no upload or recreate");
 gpu=Readback(device,target);fit=QqtSpectatorViewport::Fit(0,0,800,600,392,272);unsigned resizeMismatch=0,resizeSamples=0;
 for(int y=int(fit.top)+3;y<int(fit.bottom)-3;y+=19)for(int x=int(fit.left)+3;x<int(fit.right)-3;x+=23){auto want=Bilinear(p,unit,(x-fit.left+.5)*392/(fit.right-fit.left)-.5,(y-fit.top+.5)*272/(fit.bottom-fit.top)-.5);auto got=gpu[y*1280+x];for(int shift:{0,8,16})if(std::abs(int(C(want,shift))-int(C(got,shift)))>3){++resizeMismatch;break;}++resizeSamples;}
 std::printf("RESIZE_LINEAR pixels=%u mismatch=%u\n",resizeSamples,resizeMismatch);Check(resizeMismatch==0,"same-version resize selects actual LINEAR");draw({0,0,400,300});Check(copies()==before&&frame.TestView()==view,"LINEAR back to POINT resize still cached");
 int legacy[]{0,0,600,520};p=Source(legacy);set(p.data(),legacy,++ver,1);draw({0,0,800,600});Check(Pixel(frame.TestView(),0,0)==p[0],"legacy origin");Check(Pixel(frame.TestView(),600,520)==p.back(),"legacy corner pad");
 int tiny[]{599,519,1,1};p=Source(tiny);set(p.data(),tiny,++ver,1);draw(large);Check(Pixel(frame.TestView(),1,1)==p.back(),"single pixel bounds corner");
 set(nullptr,nullptr,ver,0);draw(large);Check(frame.TestView()==nullptr,"stop drops texture");set(p.data(),tiny,ver,1);before=copies();draw(large);Check(frame.TestView()!=nullptr&&copies()==before+1,"reactivation same version rebuild");
 frame.Reset();Check(frame.TestView()==nullptr,"reset invalidates cache");before=copies();draw(large);Check(frame.TestView()!=nullptr&&copies()==before+1,"reset rebuild copy");
 frame.Reset();device->SetTexture(0,nullptr);Drop(sentinel);Drop(target);HRESULT reset=device->Reset(&pp);Check(SUCCEEDED(reset),"real device reset");device->GetBackBuffer(0,D3DBACKBUFFER_TYPE_MONO,&target);device->CreateTexture(4,4,1,0,D3DFMT_A8R8G8B8,D3DPOOL_MANAGED,&sentinel);before=copies();draw(large);Check(frame.TestView()!=nullptr&&copies()==before+1,"device reset rebuild");
 LARGE_INTEGER freq{},begin{},end{};QueryPerformanceFrequency(&freq);QueryPerformanceCounter(&begin);for(int i=0;i<30;++i)frame.Present(device,target,large);QueryPerformanceCounter(&end);std::printf("CACHED_PRESENT mean_ms=%.6f iterations=30 copies=%u\n",1000.0*(end.QuadPart-begin.QuadPart)/freq.QuadPart/30,copies());
 frame.Reset();device->SetTexture(0,nullptr);Drop(sentinel);Drop(target);Drop(device);Drop(api);DestroyWindow(hwnd);UnregisterClassW(wc.lpszClassName,wc.hInstance);FreeLibrary(fixture);FreeLibrary(runtime);std::printf("SUMMARY checks=%u failed=%u own_hidden_HAL_only=1 FrameClarity_not_included=1\n",checks,failed);return failed?23:0;}
