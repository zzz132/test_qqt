#include "scaler.cpp"
#include <cstdio>
#include <cstdlib>
static void Check(bool ok,const char* message) { if(!ok){fprintf(stderr,"FAIL: %s\n",message);std::exit(1);} }
static void HR(HRESULT hr,const char* message) { if(FAILED(hr)){fprintf(stderr,"FAIL: %s %08lx\n",message,hr);std::exit(1);} }
static LRESULT CALLBACK HiddenTestWindow(HWND hwnd,UINT message,WPARAM w,LPARAM l) {
    if(message==WM_GETMINMAXINFO) {
        auto* limits=reinterpret_cast<MINMAXINFO*>(l);
        limits->ptMaxSize={8192,8192};limits->ptMaxTrackSize={8192,8192};return 0;
    }
    return DefWindowProcW(hwnd,message,w,l);
}
int main() {
    SetProcessDPIAware();
    Check(QqtNativeLoginReady() && QqtNativeLoginPanelReady(),"run in build directory containing login assets");
    Check(std::fabs(loginBrandWidth/300.0f-0.9f)<0.00001f && std::fabs(loginBrandHeight/224.0f-0.9f)<0.00001f,"brand is ten percent smaller in both dimensions");
    Check(std::fabs(loginBrandX+loginBrandWidth/2-615.0f)<0.00001f && std::fabs(loginBrandY+loginBrandHeight/2-146.0f)<0.00001f,"smaller brand retains its center");
    Check(GetFileAttributesA(noticeFile)!=INVALID_FILE_ATTRIBUTES,"high-resolution scrolling notice asset is present");
    WNDCLASSW wc{};wc.lpfnWndProc=HiddenTestWindow;wc.hInstance=GetModuleHandleW(nullptr);wc.lpszClassName=L"QQT.Login.State.Test";
    Check(RegisterClassW(&wc)!=0,"class");
    HWND hwnd=CreateWindowW(wc.lpszClassName,L"login state test",WS_POPUP,0,0,1200,900,nullptr,nullptr,wc.hInstance,nullptr);
    auto* api=QqtDirect3DCreate8(D3D_SDK_VERSION);Check(api!=nullptr,"factory");
    D3DDISPLAYMODE mode{};HR(api->GetAdapterDisplayMode(0,&mode),"mode");
    D3DPRESENT_PARAMETERS pp{};pp.BackBufferWidth=800;pp.BackBufferHeight=600;pp.BackBufferFormat=mode.Format;
    pp.BackBufferCount=1;pp.SwapEffect=D3DSWAPEFFECT_COPY;pp.Windowed=TRUE;pp.hDeviceWindow=hwnd;
    IDirect3DDevice8* device=nullptr;
    HR(api->CreateDevice(0,D3DDEVTYPE_HAL,hwnd,D3DCREATE_SOFTWARE_VERTEXPROCESSING,&pp,&device),"device");
    SetWindowLongPtrW(hwnd,GWLP_WNDPROC,LONG_PTR(HiddenTestWindow));
    RECT bounds{0,0,1200,900};AdjustWindowRectEx(&bounds,DWORD(GetWindowLongPtrW(hwnd,GWL_STYLE)),FALSE,0);
    SetWindowPos(hwnd,nullptr,0,0,bounds.right-bounds.left,bounds.bottom-bounds.top,SWP_NOMOVE|SWP_NOZORDER|SWP_NOACTIVATE);
    RECT actual{};GetClientRect(hwnd,&actual);Check(actual.right==1200&&actual.bottom==900,"hidden test has full 1200x900 render area");
    HR(device->Clear(0,nullptr,D3DCLEAR_TARGET,0xff000000,1,0),"clear");
    struct Vertex { float x,y,z;DWORD color; } triangle[]={{0,0,0,0xff00ff00},{20,0,0,0xff00ff00},{0,20,0,0xff00ff00}};
    IDirect3DVertexBuffer8* vb=nullptr;
    HR(device->CreateVertexBuffer(sizeof(triangle),0,D3DFVF_XYZ|D3DFVF_DIFFUSE,D3DPOOL_MANAGED,&vb),"vertex buffer");
    BYTE* data=nullptr;HR(vb->Lock(0,0,&data,0),"lock");std::memcpy(data,triangle,sizeof(triangle));HR(vb->Unlock(),"unlock");
    HR(device->SetStreamSource(0,vb,sizeof(Vertex)),"bind vertex buffer");
    HR(device->SetVertexShader(D3DFVF_XYZ|D3DFVF_DIFFUSE),"bind FVF");
    device->SetRenderState(D3DRS_ALPHABLENDENABLE,FALSE);
    device->SetTextureStageState(0,D3DTSS_COLOROP,D3DTOP_SELECTARG1);
    device->SetTextureStageState(0,D3DTSS_COLORARG1,D3DTA_DIFFUSE);
    QqtMarkLoginFrame();HR(device->BeginScene(),"begin with login paint");
    IDirect3DVertexBuffer8* after=nullptr;UINT stride=0;DWORD fvf=0,blend=1;
    HR(device->GetStreamSource(0,&after,&stride),"read stream");HR(device->GetVertexShader(&fvf),"read FVF");
    HR(device->GetRenderState(D3DRS_ALPHABLENDENABLE,&blend),"read blend");
    printf("stream before=%p after=%p stride=%u FVF=%lx blend=%lu\n",static_cast<void*>(vb),static_cast<void*>(after),stride,fvf,blend);
    Check(after==vb && stride==sizeof(Vertex),"login paint preserves native vertex stream");Drop(after);
    Check(fvf==(D3DFVF_XYZ|D3DFVF_DIFFUSE) && !blend,"login paint preserves FVF/blend");
    HR(device->DrawPrimitive(D3DPT_TRIANGLELIST,0,1),"native draw after artwork");HR(device->EndScene(),"end");
    // The original login renderer clears 64x64 cursor tiles between presents.
    // The login activation must persist so those tiles regain their artwork.
    HR(device->Present(nullptr,nullptr,nullptr,nullptr),"present active login");
    D3DRECT tile{320,270,384,334};
    HR(device->Clear(1,&tile,D3DCLEAR_TARGET,0xff000000,1,0),"redraw cursor tile");
    D3DLOCKED_RECT pixels{};
    auto* target=static_cast<Device*>(device)->TestNativeTarget();
    HR(target->LockRect(&pixels,nullptr,D3DLOCK_READONLY),"lock restored tile");
    DWORD restored=reinterpret_cast<DWORD*>(static_cast<char*>(pixels.pBits)+450*pixels.Pitch)[530]&0xffffff;
    HR(target->UnlockRect(),"unlock restored tile");
    Check(restored!=0,"login artwork restores the cleared cursor tile after Present");
    auto pixel=[&](int x,int y) {
        D3DLOCKED_RECT image{};
        HR(target->LockRect(&image,nullptr,D3DLOCK_READONLY),"lock login control");
        DWORD value=reinterpret_cast<DWORD*>(static_cast<char*>(image.pBits)+y*image.Pitch)[x]&0xffffff;
        HR(target->UnlockRect(),"unlock login control");
        return value;
    };
    Check((loginControlState&3)==2 && !(loginControlState&4) && !(loginControlState&8),
        "default login FPS selection is fixed 256");
    Check(QqtSetLoginControls(128,0,0)==1,"clear login controls");
    HR(device->Clear(0,nullptr,D3DCLEAR_TARGET,0xff000000,1,0),"repaint unchecked controls");
    DWORD unchecked=pixel(722,630), rate128=pixel(897,783);
    DWORD rate64Before=pixel(800,783), rate256Before=pixel(996,783);
    Check(QqtSetLoginControls(64,1,1)==1,"select visible login controls");
    HR(device->Clear(0,nullptr,D3DCLEAR_TARGET,0xff000000,1,0),"repaint checked controls");
    Check(pixel(722,630)!=unchecked,"show-password checkmark must visibly change");
    Check(pixel(800,783)!=rate64Before,"64 FPS underline must visibly appear");
    Check(pixel(897,783)!=rate128,"128 FPS underline must visibly clear");
    Check(QqtSetLoginControls(256,0,0)==1,"select 256 FPS");
    HR(device->Clear(0,nullptr,D3DCLEAR_TARGET,0xff000000,1,0),"repaint 256 controls");
    Check(pixel(996,783)!=rate256Before,"256 FPS underline must visibly appear");
    Check(pixel(800,783)==rate64Before,"only one FPS underline is painted");
    const DWORD before512=pixel(1096,783), beforeInput=pixel(930,841), beforeHD=pixel(1065,841);
    Check(QqtSetLoginOptions(512,0,0,1,0)==1,"select 512 FPS and independent input");
    HR(device->Clear(0,nullptr,D3DCLEAR_TARGET,0xff000000,1,0),"paint new display choices");
    Check(pixel(1096,783)!=before512 && pixel(930,841)!=beforeInput && pixel(1065,841)==beforeHD,
          "display, input and graphics states are drawn independently");
    Check(QqtSetLoginOptions(512,0,0,0,1)==1,"switch to optional HD");
    HR(device->Clear(0,nullptr,D3DCLEAR_TARGET,0xff000000,1,0),"paint HD selection");
    Check(pixel(1096,783)!=before512 && pixel(930,841)==beforeInput && pixel(1065,841)!=beforeHD,
          "HD remains visible with thousand-Hz input off");
    Check(QqtSetLoginControls(45,0,0)==0 && QqtSetLoginControls(60,0,0)==0 &&
          QqtSetLoginControls(144,0,0)==0 && QqtSetLoginControls(300,0,0)==0,
          "retired FPS options must be rejected");
    auto frame=[&]() {
        D3DLOCKED_RECT bits{};HR(target->LockRect(&bits,nullptr,D3DLOCK_READONLY),"read scrolling notice");
        std::vector<DWORD> result(1200*900);
        for(int y=0;y<900;++y)std::memcpy(result.data()+y*1200,static_cast<char*>(bits.pBits)+y*bits.Pitch,1200*4);
        HR(target->UnlockRect(),"unlock scrolling notice");return result;
    };
    loginNoticeStartedAt=GetTickCount();
    HR(device->Clear(0,nullptr,D3DCLEAR_TARGET,0xff000000,1,0),"paint first notice frame");
    auto firstNotice=frame();
    loginNoticeStartedAt=GetTickCount()-2000;
    const DWORD started=loginNoticeStartedAt;QqtMarkLoginFrame();
    Check(loginNoticeStartedAt==started,"per-frame login marking does not restart scrolling");
    HR(device->Clear(0,nullptr,D3DCLEAR_TARGET,0xff000000,1,0),"paint advanced notice frame");
    auto movedNotice=frame();
    unsigned changed=0,escaped=0,white=0;
    for(int y=0;y<900;++y)for(int x=0;x<1200;++x) {
        size_t n=size_t(y)*1200+x;
        const bool inside=x>=81&&x<1152&&y>=861&&y<894;
        if(firstNotice[n]!=movedNotice[n]){++changed;if(!inside)++escaped;}
        DWORD rgb=movedNotice[n]&0xffffff;
        if(inside && (rgb&255)>245 && ((rgb>>8)&255)>245 && ((rgb>>16)&255)>245)++white;
    }
    Check(changed>100 && white>100,"high-resolution white notice visibly scrolls");
    Check(escaped==0,"scrolling never changes any pixels above or outside the bottom text viewport");
    printf("notice scroll changed=%u white=%u escaped=%u; brand_scale=0.9\n",changed,white,escaped);
    Check(QqtStopLoginFrame()==1,"stop login painter");
    HR(device->Clear(1,&tile,D3DCLEAR_TARGET,0xff000000,1,0),"clear after leaving login");
    HR(target->LockRect(&pixels,nullptr,D3DLOCK_READONLY),"lock inactive tile");
    DWORD inactive=reinterpret_cast<DWORD*>(static_cast<char*>(pixels.pBits)+450*pixels.Pitch)[530]&0xffffff;
    HR(target->UnlockRect(),"unlock inactive tile");
    Check(inactive==0,"login artwork must not paint after leaving login");
    QqtMarkLoginFrame();
    for (POINT size : {POINT{1590,1061},POINT{1920,1080},POINT{1000,1000}}) {
        // Present restores the production window hook. Only this hidden test
        // bypasses monitor track limits to exercise offscreen output sizes.
        SetWindowLongPtrW(hwnd,GWLP_WNDPROC,LONG_PTR(HiddenTestWindow));
        RECT full{0,0,size.x,size.y};
        AdjustWindowRectEx(&full,DWORD(GetWindowLongPtrW(hwnd,GWL_STYLE)),FALSE,0);
        SetWindowPos(hwnd,nullptr,0,0,full.right-full.left,full.bottom-full.top,SWP_NOMOVE|SWP_NOZORDER|SWP_NOACTIVATE);
        HR(device->Clear(0,nullptr,D3DCLEAR_TARGET,0xff000000,1,0),"repaint fitted 4:3 login");
        auto* resized=static_cast<Device*>(device)->TestNativeTarget();
        D3DSURFACE_DESC description{};HR(resized->GetDesc(&description),"fitted login size");
        Check(description.Width==UINT(size.x)&&description.Height==UINT(size.y),"login retains full output resolution");
        auto area=FitScaleArea(size.x,size.y,800,600);
        D3DLOCKED_RECT fitted{};
        HR(resized->LockRect(&fitted,nullptr,D3DLOCK_READONLY),"read fitted login");
        unsigned bars=0;
        for (int y=0;y<size.y;++y) {
            auto* row=reinterpret_cast<DWORD*>(static_cast<char*>(fitted.pBits)+y*fitted.Pitch);
            for (int x=0;x<size.x;++x) if(x<area.x||x>=area.x+area.width||y<area.y||y>=area.y+area.height) {
                Check((row[x]&0xffffff)==0,"login never paints into the black bars");
                ++bars;
            }
        }
        for (int y : {area.y+area.height/4,area.y+area.height/2,area.y+area.height*3/4}) {
            auto* row=reinterpret_cast<DWORD*>(static_cast<char*>(fitted.pBits)+y*fitted.Pitch);
            Check((row[area.x]&0xffffff)!=0&&(row[area.x+area.width-1]&0xffffff)!=0,"login background reaches both edges of the 4:3 scene");
        }
        HR(resized->UnlockRect(),"unlock fitted login");
        HR(device->Present(nullptr,nullptr,nullptr,nullptr),"present fitted login");
        printf("login 4:3 %ldx%ld: black_bar_pixels=%u\n",size.x,size.y,bars);
    }
    Check(QqtStopLoginFrame()==1,"stop fitted login painter");
    Drop(vb);Check(device->Release()==0,"device release");Check(api->Release()==0,"factory release");DestroyWindow(hwnd);
    puts("PASS: login keeps 4:3 with clean black bars, survives cursor tile clears, preserves native controls, and stops on exit");
}
