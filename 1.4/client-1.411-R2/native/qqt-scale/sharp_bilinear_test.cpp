#define QQT_SCALE_TEST
#include "scaler.cpp"
#include <cstdio>
#include <cstdlib>
#include <initializer_list>

static void ok(bool value,const char* where) {if(!value){std::fprintf(stderr,"Failed: %s (%lu)\n",where,GetLastError());std::exit(2);}}
static void hr(HRESULT r,const char* where) {if(FAILED(r)){std::fprintf(stderr,"Failed: %s (%08lx)\n",where,r);std::exit(3);}}
static LRESULT CALLBACK procedure(HWND w,UINT m,WPARAM p,LPARAM l) {
    if(m==WM_GETMINMAXINFO){auto* info=reinterpret_cast<MINMAXINFO*>(l);info->ptMaxTrackSize={8192,8192};info->ptMaxSize={8192,8192};return 0;}
    return DefWindowProcW(w,m,p,l);
}
static constexpr int ink=48,back=160;
static constexpr int lines[]={49,54,71,78,115,132,159,184};
static double coverage(double l,double r,double i,double e) {
    return std::max(0.0,std::min(r,e)-std::max(l,i))/(r-l);
}
static void drawDetail(IDirect3DDevice8* d) {
    struct Vertex{float x,y,z;DWORD c;};
    // An ordinary untransformed sub-logical-pixel triangle in the game's input space.
    float a=2.f*310/800-1.f,b=2.f*310.5f/800-1.f;
    const float top=1.f,bottom=-1.f;
    const Vertex v[]={{a,top,.5f,0xff303030},{b,top,.5f,0xff303030},{a,bottom,.5f,0xff303030},{b,bottom,.5f,0xff303030}};
    D3DMATRIX identity{};identity._11=identity._22=identity._33=identity._44=1;
    for(auto trans:{D3DTS_WORLD,D3DTS_VIEW,D3DTS_PROJECTION})hr(d->SetTransform(trans,&identity),"transform");
    hr(d->SetTexture(0,nullptr),"no texture");hr(d->SetVertexShader(D3DFVF_XYZ|D3DFVF_DIFFUSE),"FVF");
    hr(d->SetRenderState(D3DRS_LIGHTING,FALSE),"lighting");hr(d->SetRenderState(D3DRS_ZENABLE,FALSE),"depth");
    hr(d->SetRenderState(D3DRS_CULLMODE,D3DCULL_NONE),"cull");
    hr(d->SetTextureStageState(0,D3DTSS_COLOROP,D3DTOP_SELECTARG1),"diffuse");
    hr(d->SetTextureStageState(0,D3DTSS_COLORARG1,D3DTA_DIFFUSE),"arg");
    hr(d->BeginScene(),"detail begin");hr(d->DrawPrimitiveUP(D3DPT_TRIANGLESTRIP,2,v,sizeof(Vertex)),"detail");
    hr(d->EndScene(),"detail end");
}
int main(){
    SetProcessDPIAware();
    WNDCLASSW wc{};wc.lpfnWndProc=procedure;wc.hInstance=GetModuleHandleW(nullptr);wc.lpszClassName=L"QQTangSharp131GPU";
    ok(RegisterClassW(&wc)!=0,"class");HWND win=CreateWindowExW(WS_EX_TOOLWINDOW|WS_EX_NOACTIVATE,wc.lpszClassName,L"QQTang 1.31 image test",WS_POPUP,0,0,800,600,nullptr,nullptr,wc.hInstance,nullptr);
    ok(win!=nullptr,"own test window");
    auto* api=QqtDirect3DCreate8(D3D_SDK_VERSION);ok(api!=nullptr,"factory");D3DDISPLAYMODE m{};hr(api->GetAdapterDisplayMode(0,&m),"mode");
    D3DPRESENT_PARAMETERS pp{};pp.Windowed=TRUE;pp.hDeviceWindow=win;pp.BackBufferCount=1;pp.BackBufferWidth=800;pp.BackBufferHeight=600;
    pp.BackBufferFormat=m.Format;pp.SwapEffect=D3DSWAPEFFECT_COPY;pp.Flags=D3DPRESENTFLAG_LOCKABLE_BACKBUFFER;
    IDirect3DDevice8* d=nullptr;hr(api->CreateDevice(0,D3DDEVTYPE_HAL,win,D3DCREATE_SOFTWARE_VERTEXPROCESSING,&pp,&d),"real HAL device");
    auto* w=static_cast<Device*>(d);SetWindowLongPtrW(win,GWLP_WNDPROC,LONG_PTR(procedure));
    const POINT sizes[]={{800,600},{1000,750},{1200,900},{1600,1200},{1300,820},{1000,750},{800,600}};
    unsigned total=0;
    for(POINT size:sizes){
        // Present reinstalls the product window subclass. This off-screen QA
        // surface must also cover geometries outside the attached monitor.
        SetWindowLongPtrW(win,GWLP_WNDPROC,LONG_PTR(procedure));
        RECT r={0,0,size.x,size.y};ok(AdjustWindowRectEx(&r,DWORD(GetWindowLongPtrW(win,GWL_STYLE)),FALSE,DWORD(GetWindowLongPtrW(win,GWL_EXSTYLE)))!=FALSE,"outer");
        ok(SetWindowPos(win,nullptr,0,0,r.right-r.left,r.bottom-r.top,SWP_NOMOVE|SWP_NOZORDER|SWP_NOACTIVATE)!=FALSE,"size");
        RECT client{};GetClientRect(win,&client);
        if(client.right!=size.x||client.bottom!=size.y)std::printf("wanted %ldx%ld, actual %ldx%ld\n",size.x,size.y,client.right,client.bottom);
        ok(client.right==size.x&&client.bottom==size.y,"client size");
        const auto area=FitScaleArea(size.x,size.y,800,600);
        hr(d->Clear(0,nullptr,D3DCLEAR_TARGET,0xffa0a0a0,1,0),"back");
        for(int l:lines){
            D3DRECT q{l,0,l+1,600};hr(d->Clear(1,&q,D3DCLEAR_TARGET,0xff303030,1,0),"logical column");
            D3DRECT h{0,l,800,l+1};hr(d->Clear(1,&h,D3DCLEAR_TARGET,0xff303030,1,0),"logical row");
        }
        bool hd=area.width>800;
        if(hd)drawDetail(d);
        const unsigned before=w->TestNativePresents();
        hr(d->Present(nullptr,nullptr,nullptr,nullptr),"actual primary Present");
        ok(w->TestNativePresents()==before+1,"exactly one native presentation");
        auto* out=w->TestDisplaySurface();ok(out!=nullptr,"actual displayed chain");
        D3DLOCKED_RECT locked{};hr(out->LockRect(&locked,nullptr,D3DLOCK_READONLY),"read displayed output");
        unsigned bad=0,compared=0,hdBad=0,hdChecked=0,worst=0;
        for(int y=0;y<size.y;y+=11)for(int x=0;x<size.x;++x){
            const DWORD pix=reinterpret_cast<DWORD*>(static_cast<char*>(locked.pBits)+y*locked.Pitch)[x];
            int expected=0;
            if(x>=area.x && x<area.x+area.width && y>=area.y && y<area.y+area.height){
                double left=double(x-area.x)*800/area.width,right=double(x-area.x+1)*800/area.width;
                double top=double(y-area.y)*600/area.height,bottom=double(y-area.y+1)*600/area.height;
                double cx=0,cy=0;
                for(int l:lines){cx+=coverage(left,right,l,l+1);cy+=coverage(top,bottom,l,l+1);}
                if(hd)cx+=coverage(left,right,310,310.5);
                expected=int(std::lround(back+(ink-back)*(cx+cy-cx*cy)));
                if(hd && left<310.5 && right>310 && cy==0){++hdChecked;if(std::abs(int(pix&255)-expected)>2)++hdBad;}
            }
            ++compared;
            unsigned delta=unsigned(std::max({std::abs(int(pix&255)-expected),std::abs(int((pix>>8)&255)-expected),std::abs(int((pix>>16)&255)-expected)}));
            worst=std::max(worst,delta);
            if(delta>2){if(bad<4)std::printf("  at %d,%d expected %d got %06lx\n",x,y,expected,pix&0xffffff);++bad;}
        }
        hr(out->UnlockRect(),"unlock output");
        std::printf("%ldx%ld checked=%u bad=%u worst=%u high-density=%u/%u\n",size.x,size.y,compared,bad,worst,hdChecked-hdBad,hdChecked);
        total+=bad;ok(!hd||hdChecked>0,"HD sample coverage");
    }
    hr(d->Reset(&pp),"release and reset");d->Release();api->Release();DestroyWindow(win);
    return total?2:0;
}
