#include "scaler.cpp"
#include <cstdio>
#include <cstdlib>
static void Check(bool ok,const char* text){if(!ok){fprintf(stderr,"FAIL %s\n",text);std::exit(1);}}
static void HR(HRESULT hr,const char* text){if(FAILED(hr)){fprintf(stderr,"FAIL %s %08lx\n",text,hr);std::exit(1);}}
static void Save(IDirect3DSurface8* surface,const char* name){D3DSURFACE_DESC d{};surface->GetDesc(&d);D3DLOCKED_RECT lock{};HR(surface->LockRect(&lock,nullptr,D3DLOCK_READONLY),"capture lock");BITMAPFILEHEADER f{};BITMAPINFOHEADER b{};b.biSize=sizeof b;b.biWidth=d.Width;b.biHeight=-LONG(d.Height);b.biPlanes=1;b.biBitCount=32;f.bfType=0x4d42;f.bfOffBits=sizeof f+sizeof b;f.bfSize=f.bfOffBits+d.Width*d.Height*4;std::ofstream out(name,std::ios::binary);out.write(reinterpret_cast<char*>(&f),sizeof f);out.write(reinterpret_cast<char*>(&b),sizeof b);for(UINT y=0;y<d.Height;++y)out.write(static_cast<char*>(lock.pBits)+y*lock.Pitch,d.Width*4);HR(surface->UnlockRect(),"capture unlock");}
static std::vector<unsigned char> Region(IDirect3DSurface8* surface){D3DLOCKED_RECT lock{};HR(surface->LockRect(&lock,nullptr,D3DLOCK_READONLY),"region lock");std::vector<unsigned char> result;for(int y=150;y<300;++y){auto* p=static_cast<unsigned char*>(lock.pBits)+size_t(y)*lock.Pitch+770*4;result.insert(result.end(),p,p+250*4);}surface->UnlockRect();return result;}
int main(){
    Check((InterlockedCompareExchange(&loginControlState,0,0)&3)==1,"first native login selection defaults to 128");
    using namespace LoginNotice;Document d;
    Check(Parse("1\n\nbody",d)&&d.title.empty()&&d.body==L"body","empty title accepted");
    Check(!Parse("1\nx\n\xc0\xaf",d),"reject invalid UTF8");Check(!Parse("1\n"+std::string(513,'x')+"\nbody",d),"reject title overflow");Check(!Parse("1\nx\n"+std::string(96*1024+1,'x'),d),"reject body overflow");
    State isolated;isolated.doc.enabled=true;Check(!isolated.Input(WM_MOUSEWHEEL,WPARAM(WORD(-120))<<16,510,100),"inactive scene passes input");isolated.active=true;Check(!isolated.Input(WM_LBUTTONDOWN,0,600,100),"collapsed panel area passes input");isolated.expanded=true;isolated.maximum=400;
    Check(!isolated.Input(WM_MOUSEWHEEL,0,10,10),"outside passes input");isolated.Scroll(9999);Check(isolated.scroll==400,"bottom clamp");isolated.Scroll(-1);Check(isolated.scroll==0,"top clamp");
    isolated.Input(WM_LBUTTONDOWN,0,X+250,isolated.ThumbY()+4);Check(isolated.dragging,"thumb begins drag");isolated.Input(WM_MOUSEMOVE,0,X+250,1000);Check(isolated.scroll==400,"drag reaches bottom");isolated.Input(WM_LBUTTONUP,0,0,0);Check(!isolated.dragging,"drag ends outside");
    isolated.Input(WM_LBUTTONDOWN,0,X+250,Y+90);Check(isolated.scroll==376,"up arrow scrolls");isolated.Input(WM_LBUTTONDOWN,0,X+250,Y+209);Check(isolated.scroll==400,"down arrow scrolls");isolated.Input(WM_MOUSEWHEEL,WPARAM(WORD(120))<<16,X+20,Y+100);Check(isolated.scroll==364,"wheel scrolls");
    isolated.maximum=INT_MAX;isolated.dragging=true;isolated.dragOffset=4;isolated.Input(WM_MOUSEMOVE,0,X+250,INT_MAX);Check(isolated.scroll==INT_MAX,"extreme drag clamps before multiply");isolated.Input(WM_MOUSEMOVE,0,X+250,INT_MIN);Check(isolated.scroll==0,"negative extreme drag clamps");isolated.dragging=false;
    auto fitted=FitScaleArea(1200,900,800,600);Check(ScaleCoordinate(765-fitted.x,800,fitted.width)==510,"physical logical mapping");
    std::vector<unsigned char> text;state.doc={true,L"",L"short"};state.active=true;Check(LoginNoticeRaster(text)&&state.maximum==0,"short text no overflow");
    state.doc.title=L"Title";Check(LoginNoticeRaster(text)&&state.maximum==0,"nonempty title layout");
    SetProcessDPIAware();WNDCLASSW wc{};wc.lpfnWndProc=DefWindowProcW;wc.hInstance=GetModuleHandleW(nullptr);wc.lpszClassName=L"QQTNoticeHiddenTest";Check(RegisterClassW(&wc)!=0,"window class");
    HWND hwnd=CreateWindowW(wc.lpszClassName,L"notice hidden test",WS_POPUP,0,0,1200,900,nullptr,nullptr,wc.hInstance,nullptr);Check(hwnd!=nullptr,"hidden window");
    auto* api=QqtDirect3DCreate8(D3D_SDK_VERSION);Check(api!=nullptr,"D3D factory");D3DDISPLAYMODE mode{};HR(api->GetAdapterDisplayMode(0,&mode),"display mode");D3DPRESENT_PARAMETERS pp{};pp.BackBufferWidth=800;pp.BackBufferHeight=600;pp.BackBufferFormat=mode.Format;pp.BackBufferCount=1;pp.SwapEffect=D3DSWAPEFFECT_COPY;pp.Windowed=TRUE;pp.hDeviceWindow=hwnd;
    IDirect3DDevice8* device=nullptr;HR(api->CreateDevice(0,D3DDEVTYPE_HAL,hwnd,D3DCREATE_SOFTWARE_VERTEXPROCESSING,&pp,&device),"create device");
    RECT bounds{0,0,1200,900};AdjustWindowRectEx(&bounds,DWORD(GetWindowLongPtrW(hwnd,GWL_STYLE)),FALSE,0);SetWindowPos(hwnd,nullptr,0,0,bounds.right-bounds.left,bounds.bottom-bounds.top,SWP_NOMOVE|SWP_NOZORDER|SWP_NOACTIVATE);
    state.active=false;QqtMarkLoginFrame();Check(state.doc.enabled,"installed default announcement loaded");
    HR(device->Clear(0,nullptr,D3DCLEAR_TARGET,0xff102030,1,0),"clear");
    HR(device->SetVertexShader(D3DFVF_XYZ|D3DFVF_DIFFUSE),"initial FVF");device->SetRenderState(D3DRS_ALPHABLENDENABLE,FALSE);
    HR(device->BeginScene(),"begin");HR(device->EndScene(),"end");HR(device->Present(nullptr,nullptr,nullptr,nullptr),"present initial");
    DWORD shader=0,blend=1;device->GetVertexShader(&shader);device->GetRenderState(D3DRS_ALPHABLENDENABLE,&blend);Check(shader==(D3DFVF_XYZ|D3DFVF_DIFFUSE)&&!blend,"notice restores D3D state");
    auto* target=static_cast<Device*>(device)->TestNativeTarget();Check(target!=nullptr,"native target");Check(state.EntryVisible()&&!state.Visible(),"login initially collapsed with entry");auto collapsed=Region(target);Save(target,"notice-collapsed.bmp");
    Check(GetWindowLongPtrW(hwnd,GWLP_WNDPROC)!=LONG_PTR(DefWindowProcW),"production ScaleWndProc installed");
    auto click=[&](int x,int y){const LPARAM physical=MAKELPARAM(x*3/2,y*3/2);SendMessageW(hwnd,WM_LBUTTONDOWN,MK_LBUTTON,physical);SendMessageW(hwnd,WM_LBUTTONUP,0,physical);};
    click(740,24);Check(state.Visible(),"real scaled window down/up opens notice");HR(device->Present(nullptr,nullptr,nullptr,nullptr),"open notice present");
    {D3DLOCKED_RECT image{};HR(target->LockRect(&image,nullptr,D3DLOCK_READONLY),"thumb position readback");int firstPink=9999,lastPink=-1;
     for(int y=168;y<215;++y)for(int x=1080;x<1160;++x){DWORD c=reinterpret_cast<DWORD*>(static_cast<unsigned char*>(image.pBits)+size_t(y)*image.Pitch)[x];int red=(c>>16)&255,green=(c>>8)&255,blue=c&255;if(red>180 && blue>60 && green<140 && red*2>green*3){firstPink=std::min(firstPink,x);lastPink=std::max(lastPink,x);}}
     target->UnlockRect();printf("Thumb pink GPU bounds x=%d..%d; CB1 reference 1111..1141; shift=%d\n",firstPink,lastPink,firstPink-1111);Check(firstPink==1104 && lastPink==1134,"thumb shifts exactly seven physical pixels left at 1200x900");}
    {const int x=734,y=state.ThumbY()+6;Check(x<X+244 && state.OnThumb(x,y),"new thumb extends left of unchanged rail hit area");SendMessageW(hwnd,WM_LBUTTONDOWN,MK_LBUTTON,MAKELPARAM(x*3/2,y*3/2));Check(state.dragging,"real mapped mouse grabs shifted thumb left edge");SendMessageW(hwnd,WM_MOUSEMOVE,MK_LBUTTON,MAKELPARAM(x*3/2,(y+30)*3/2));SendMessageW(hwnd,WM_LBUTTONUP,0,MAKELPARAM(x*3/2,(y+30)*3/2));Check(!state.dragging && state.scroll>0,"shifted thumb remains draggable");state.Scroll(0);HR(device->Present(nullptr,nullptr,nullptr,nullptr),"reset scroll after shifted thumb test");}
    Save(target,"notice-top.bmp");auto first=Region(target);Check(first!=collapsed,"opened notice visibly replaces collapsed background");Check(state.maximum>0,"long default scrollable");
    state.Scroll(state.maximum);Check(state.dirty,"scroll marks dirty");
    D3DRECT cursorTile{744,180,808,244};HR(device->Clear(1,&cursorTile,D3DCLEAR_TARGET,0xff000000,1,0),"native mouse tile after scroll");Check(state.dirty,"partial cursor paint keeps full notice dirty");
    // No BeginScene, Clear or native cursor tile repaint: Present must refresh text.
    HR(device->Present(nullptr,nullptr,nullptr,nullptr),"scroll present");auto last=Region(target);Check(first!=last,"scroll updates middle text without mouse tile repaint");Save(target,"notice-bottom.bmp");Check(!state.dirty,"scroll redraw consumes dirty");
    click(770,20);Check(!state.Visible()&&state.EntryVisible(),"real scaled close button folds notice");HR(device->Present(nullptr,nullptr,nullptr,nullptr),"closed notice present");Check(Region(target)==collapsed,"closing restores all prior body and original brand pixels");
    click(740,24);Check(state.Visible(),"entry reopens notice");QqtStopLoginFrame();QqtMarkLoginFrame();Check(!state.Visible()&&state.EntryVisible(),"reentering login always defaults collapsed");
    QqtStopLoginFrame();Check(!state.Visible()&&!state.Input(WM_LBUTTONDOWN,0,600,100),"leaving login hides and passes input");
    // Replace only the task-local link with a synthetic 1.5x footer. Never
    // modify the installed source inode behind the temporary hard link.
    Check(DeleteFileA(noticeFile)!=FALSE,"unlink local footer fixture");
    {std::ofstream synthetic(noticeFile,std::ios::binary);UINT width=1536,height=36;synthetic.write("QQTBGRA1",8);synthetic.write(reinterpret_cast<char*>(&width),4);synthetic.write(reinterpret_cast<char*>(&height),4);std::vector<DWORD> green(width*height,0xff00ff00);synthetic.write(reinterpret_cast<char*>(green.data()),green.size()*4);}
    Check(LoginNoticeRowHeight(1536,36)==36 && LoginNoticeRowHeight(2048,48)==48 && LoginNoticeRowHeight(1536,48)==0,"both footer formats validated");
    HR(device->Reset(&pp),"reset for 36px footer");QqtMarkLoginFrame();loginNoticeStartedAt=GetTickCount();HR(device->Clear(0,nullptr,D3DCLEAR_TARGET,0xff102030,1,0),"36px clear");HR(device->BeginScene(),"36px begin");HR(device->EndScene(),"36px end");HR(device->Present(nullptr,nullptr,nullptr,nullptr),"36px present");
    target=static_cast<Device*>(device)->TestNativeTarget();D3DLOCKED_RECT footer{};HR(target->LockRect(&footer,nullptr,D3DLOCK_READONLY),"36px readback");DWORD footerPixel=reinterpret_cast<DWORD*>(static_cast<unsigned char*>(footer.pBits)+875*footer.Pitch)[150]&0xffffff;target->UnlockRect();Check(footerPixel==0x00ff00,"36px synthetic footer rendered at logical 24px height");QqtStopLoginFrame();
    device->Release();api->Release();DestroyWindow(hwnd);puts("PASS default collapsed, real ScaleWndProc scaled clicks open/close, clean body/brand restoration, UTF8, scroll/drag, state restore, 36/48 footer");return 0;
}
