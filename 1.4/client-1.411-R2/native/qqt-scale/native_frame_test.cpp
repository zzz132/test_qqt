#include "scaler.cpp"
#include <cstdio>
#include <cstdlib>
static void Check(bool ok,const char* text) { if(!ok) { fprintf(stderr,"FAIL: %s\n",text);std::exit(1); } }
static void HR(HRESULT hr,const char* text) { if(FAILED(hr)) { fprintf(stderr,"FAIL: %s %08lx\n",text,hr);std::exit(1); } }
static LRESULT CALLBACK HiddenTestWindow(HWND hwnd,UINT message,WPARAM w,LPARAM l) {
    if(message==WM_GETMINMAXINFO) {
        auto* limits=reinterpret_cast<MINMAXINFO*>(l);
        limits->ptMaxSize={8192,8192};limits->ptMaxTrackSize={8192,8192};return 0;
    }
    return DefWindowProcW(hwnd,message,w,l);
}
int main() {
    SetProcessDPIAware();
    WNDCLASSW wc{};wc.lpfnWndProc=HiddenTestWindow;wc.hInstance=GetModuleHandleW(nullptr);wc.lpszClassName=L"QQTang.NativeRaster.Test";
    Check(RegisterClassW(&wc)!=0,"class");
    HWND hwnd=CreateWindowW(wc.lpszClassName,L"native raster test",WS_POPUP,0,0,800,600,nullptr,nullptr,wc.hInstance,nullptr);
    auto* api=QqtDirect3DCreate8(D3D_SDK_VERSION);Check(api!=nullptr,"factory");
    D3DDISPLAYMODE mode{};HR(api->GetAdapterDisplayMode(0,&mode),"mode");
    D3DPRESENT_PARAMETERS pp{};pp.BackBufferWidth=800;pp.BackBufferHeight=600;pp.BackBufferFormat=mode.Format;
    pp.BackBufferCount=1;pp.SwapEffect=D3DSWAPEFFECT_COPY;pp.Windowed=TRUE;pp.hDeviceWindow=hwnd;
    pp.Flags=D3DPRESENTFLAG_LOCKABLE_BACKBUFFER;
    IDirect3DDevice8* device=nullptr;
    HR(api->CreateDevice(0,D3DDEVTYPE_HAL,hwnd,D3DCREATE_SOFTWARE_VERTEXPROCESSING,&pp,&device),"device");
    auto* wrapped=static_cast<Device*>(device);
    // Only this hidden raster test bypasses the production window hook's
    // monitor track limits. Render 1080p/offscreen sizes even on a smaller
    // remote desktop; never call ChangeDisplaySettings.
    SetWindowLongPtrW(hwnd,GWLP_WNDPROC,LONG_PTR(HiddenTestWindow));
    RECT frame{};AdjustWindowRectEx(&frame,DWORD(GetWindowLongPtrW(hwnd,GWL_STYLE)),FALSE,0);
    for(int cycle=0;cycle<2;++cycle) {
        for(POINT wanted : {POINT{800,600},POINT{973,730},POINT{1200,900},POINT{1590,1061},POINT{1600,1200},POINT{1920,1080},POINT{1000,1000}}) {
            SetWindowPos(hwnd,nullptr,0,0,wanted.x+frame.right-frame.left,wanted.y+frame.bottom-frame.top,SWP_NOMOVE|SWP_NOZORDER|SWP_NOACTIVATE);
            RECT client{};GetClientRect(hwnd,&client);
            Check(client.right==wanted.x && client.bottom==wanted.y,"test window reaches requested dimensions without changing desktop mode");
            D3DRECT firstTile{10,20,40,50};
            HR(device->Clear(1,&firstTile,D3DCLEAR_TARGET,0xff102030,1,0),"first clear is only a dirty tile");
            auto area=FitScaleArea(client.right,client.bottom,800,600);
            Check(area.width<=client.right&&area.height<=client.bottom&&std::abs(area.width*600-area.height*800)<800,"native output retains 4:3 within integer-pixel rounding");
            D3DSURFACE_DESC output{};HR(wrapped->TestNativeTarget()->GetDesc(&output),"native dimensions");
            Check(output.Width==UINT(client.right)&&output.Height==UINT(client.bottom),"physical render size");
            D3DRECT firstPhysical{area.x+MulDiv(10,area.width,800),area.y+MulDiv(20,area.height,600),
                area.x+MulDiv(40,area.width,800),area.y+MulDiv(50,area.height,600)};
            D3DLOCKED_RECT first{};
            HR(wrapped->TestNativeTarget()->LockRect(&first,nullptr,D3DLOCK_READONLY),"read first dirty frame");
            for(int y=0;y<client.bottom;++y) {
                auto* row=reinterpret_cast<DWORD*>(static_cast<char*>(first.pBits)+y*first.Pitch);
                for(int x=0;x<client.right;++x) {
                    bool tile=x>=firstPhysical.x1&&x<firstPhysical.x2&&y>=firstPhysical.y1&&y<firstPhysical.y2;
                    Check((row[x]&0xffffff)==(tile?0x102030u:0u),"new output outside first dirty tile is initialized black");
                }
            }
            HR(wrapped->TestNativeTarget()->UnlockRect(),"unlock first dirty frame");
            // Seed the whole physical target, including margins, to catch a
            // clear restricted to the fitted viewport leaving stale borders.
            D3DLOCKED_RECT seeded{};
            HR(wrapped->TestNativeTarget()->LockRect(&seeded,nullptr,0),"seed native target");
            for(int y=0;y<client.bottom;++y) {
                auto* row=reinterpret_cast<DWORD*>(static_cast<char*>(seeded.pBits)+y*seeded.Pitch);
                for(int x=0;x<client.right;++x)row[x]=0xff660077;
            }
            HR(wrapped->TestNativeTarget()->UnlockRect(),"unlock seeded target");
            HR(device->Clear(0,nullptr,D3DCLEAR_TARGET,0xff203040,1,0),"clear scene and black margins");
            HR(wrapped->TestNativeTarget()->LockRect(&seeded,nullptr,D3DLOCK_READONLY),"read cleared margins");
            for(int y=0;y<client.bottom;++y) {
                auto* row=reinterpret_cast<DWORD*>(static_cast<char*>(seeded.pBits)+y*seeded.Pitch);
                for(int x=0;x<client.right;++x) {
                    bool scene=x>=area.x&&x<area.x+area.width&&y>=area.y&&y<area.y+area.height;
                    Check((row[x]&0xffffff)==(scene?0x203040u:0u),"scene clear color must not leak into black bars or leave stale pixels");
                }
            }
            HR(wrapped->TestNativeTarget()->UnlockRect(),"unlock cleared margins");
            D3DVIEWPORT8 partial{100,100,200,150,0,1};
            HR(device->SetViewport(&partial),"set partial scene viewport");
            HR(device->Clear(0,nullptr,D3DCLEAR_TARGET,0xff405060,1,0),"clear only current sub-viewport");
            D3DVIEWPORT8 partialAfter{};HR(device->GetViewport(&partialAfter),"read retained partial viewport");
            Check(std::memcmp(&partial,&partialAfter,sizeof(partial))==0,"bar cleanup preserves the logical viewport");
            D3DRECT partialPhysical{area.x+MulDiv(100,area.width,800),area.y+MulDiv(100,area.height,600),
                area.x+MulDiv(300,area.width,800),area.y+MulDiv(250,area.height,600)};
            HR(wrapped->TestNativeTarget()->LockRect(&seeded,nullptr,D3DLOCK_READONLY),"read partial scene clear");
            for(int y=0;y<client.bottom;++y) {
                auto* row=reinterpret_cast<DWORD*>(static_cast<char*>(seeded.pBits)+y*seeded.Pitch);
                for(int x=0;x<client.right;++x) {
                    bool scene=x>=area.x&&x<area.x+area.width&&y>=area.y&&y<area.y+area.height;
                    bool part=x>=partialPhysical.x1&&x<partialPhysical.x2&&y>=partialPhysical.y1&&y<partialPhysical.y2;
                    Check((row[x]&0xffffff)==(part?0x405060u:scene?0x203040u:0u),"partial clear preserves surrounding scene and black bars");
                }
            }
            HR(wrapped->TestNativeTarget()->UnlockRect(),"unlock partial scene clear");
            D3DVIEWPORT8 wholeScene{0,0,800,600,0,1};HR(device->SetViewport(&wholeScene),"restore full scene viewport");
            HR(device->Clear(0,nullptr,D3DCLEAR_TARGET,0xff000000,1,0),"clear triangle background");
            D3DVIEWPORT8 view{};HR(device->GetViewport(&view),"logical viewport");
            Check(view.Width==800&&view.Height==600,"game viewport preserved");
            // A subpixel triangle is rasterized independently at each output size.
            // Its sloped edge must follow the physical grid, not a scaled 800x600 bitmap.
            D3DMATRIX identity{};identity._11=identity._22=identity._33=identity._44=1;
            D3DMATRIX projection{};projection._11=2.0f/800;projection._22=-2.0f/600;projection._33=1;
            projection._41=-1;projection._42=1;projection._44=1;
            HR(device->SetTransform(D3DTS_WORLD,&identity),"world");HR(device->SetTransform(D3DTS_VIEW,&identity),"view");
            HR(device->SetTransform(D3DTS_PROJECTION,&projection),"projection");
            HR(device->SetVertexShader(D3DFVF_XYZ|D3DFVF_DIFFUSE),"FVF");
            device->SetRenderState(D3DRS_LIGHTING,FALSE);device->SetRenderState(D3DRS_ZENABLE,FALSE);
            device->SetRenderState(D3DRS_CULLMODE,D3DCULL_NONE);device->SetRenderState(D3DRS_ALPHABLENDENABLE,FALSE);
            device->SetTextureStageState(0,D3DTSS_COLOROP,D3DTOP_SELECTARG1);device->SetTextureStageState(0,D3DTSS_COLORARG1,D3DTA_DIFFUSE);
            device->SetTextureStageState(1,D3DTSS_COLOROP,D3DTOP_DISABLE);
            struct Vertex { float x,y,z;DWORD color; } triangle[]={{100.25f,100.25f,0,0xffffffff},{700.25f,100.25f,0,0xffffffff},{100.25f,500.25f,0,0xffffffff}};
            HR(device->BeginScene(),"begin");HR(device->DrawPrimitiveUP(D3DPT_TRIANGLELIST,1,triangle,sizeof(Vertex)),"draw original geometry");HR(device->EndScene(),"end");
            D3DLOCKED_RECT bits{};HR(wrapped->TestNativeTarget()->LockRect(&bits,nullptr,D3DLOCK_READONLY),"read native raster");
            unsigned tested=0,failures=0,subpixelDifferences=0;
            for(int y=0;y<client.bottom;++y) for(int x=0;x<client.right;++x) {
                float lx=float(x-area.x)*800/area.width,ly=float(y-area.y)*600/area.height;
                float edge=(lx-100.25f)/600+(ly-100.25f)/400;
                DWORD pixel=reinterpret_cast<DWORD*>(static_cast<char*>(bits.pBits)+y*bits.Pitch)[x]&0xffffff;
                bool inside=lx>=100.25f&&ly>=100.25f&&edge<=1;
                // D3D8 driver edge rounding varies by a fraction of one physical pixel.
                if(std::abs(lx-100.25f)>1&&std::abs(ly-100.25f)>1&&std::abs(edge-1)>0.004f) {
                    ++tested;if(pixel!=(inside?0xffffffu:0u)) ++failures;
                }
                int ox=ScaleCoordinate(x-area.x,800,area.width),oy=ScaleCoordinate(y-area.y,600,area.height);
                bool oldInside=ox>=100.25f&&oy>=100.25f&&(float(ox)-100.25f)/600+(float(oy)-100.25f)/400<=1;
                if((pixel!=0)!=oldInside) ++subpixelDifferences;
            }
            HR(wrapped->TestNativeTarget()->UnlockRect(),"unlock");
            Check(failures==0,"native triangle coverage at preserved 4:3 scale with black bars");
            if(client.right==1200&&client.bottom==900) Check(subpixelDifferences>100,"not a nearest-neighbor enlargement");
            DWORD token=0;HR(device->CreateStateBlock(D3DSBT_ALL,&token),"capture viewport block");
            D3DVIEWPORT8 cropped{10,20,400,300,0,1};HR(device->SetViewport(&cropped),"crop");HR(device->ApplyStateBlock(token),"restore block");
            HR(device->GetViewport(&view),"read restored view");Check(view.Width==800&&view.Height==600,"state block logical restore");HR(device->DeleteStateBlock(token),"delete block");
            IDirect3DSurface8* logical=nullptr;HR(device->GetRenderTarget(&logical),"logical render target");
            D3DSURFACE_DESC logicalDesc{};HR(logical->GetDesc(&logicalDesc),"logical target desc");Check(logicalDesc.Width==800&&logicalDesc.Height==600,"target query compatibility");
            // Reproduce GFX cursor/dirty-tile save, clear, restore. The old
            // CopyRects forwarder copied a stale, black logical backbuffer.
            IDirect3DTexture8* cache=nullptr;IDirect3DSurface8* tile=nullptr;
            HR(device->CreateTexture(128,128,1,0,mode.Format,D3DPOOL_MANAGED,&cache),"cache texture");
            HR(cache->GetSurfaceLevel(0,&tile),"cache surface");
            RECT savedRect{430,270,494,334};POINT tileOrigin{16,16};
            HR(device->CopyRects(logical,&savedRect,1,tile,&tileOrigin),"save visible HD tile");
            D3DRECT erased{430,270,494,334};
            HR(device->Clear(1,&erased,D3DCLEAR_TARGET,0xff800000,1,0),"erase dirty tile");
            RECT tileRect{16,16,80,80};POINT restoredOrigin{430,270};
            HR(device->CopyRects(tile,&tileRect,1,logical,&restoredOrigin),"restore dirty tile");
            HR(wrapped->TestNativeTarget()->LockRect(&bits,nullptr,D3DLOCK_READONLY),"read restored tile");
            unsigned restoreFailures=0,restoreChecked=0;
            for(int y=0;y<client.bottom;++y)for(int x=0;x<client.right;++x) {
                float lx=float(x-area.x)*800/area.width,ly=float(y-area.y)*600/area.height;
                if(lx<433||lx>491||ly<273||ly>331)continue;
                float edge=(lx-100.25f)/600+(ly-100.25f)/400;
                if(std::abs(edge-1)<.02f)continue;
                DWORD pixel=reinterpret_cast<DWORD*>(static_cast<char*>(bits.pBits)+y*bits.Pitch)[x]&0xffffff;
                ++restoreChecked;
                if(pixel!=(edge<1?0xffffffu:0u))++restoreFailures;
            }
            HR(wrapped->TestNativeTarget()->UnlockRect(),"unlock restored tile");
            Check(restoreChecked>500 && restoreFailures==0,"restored tile contains original scene, not black or erase colour");
            // Cached tiles are also reused through SetTexture. Queries must
            // still return the game's logical texture and dimensions.
            HR(device->SetTexture(0,cache),"bind cached texture");
            IDirect3DBaseTexture8* queried=nullptr;HR(device->GetTexture(0,&queried),"query logical cached texture");
            Check(queried==cache,"cached texture query identity");Drop(queried);
            HR(device->SetVertexShader(D3DFVF_XYZ|D3DFVF_TEX1),"cached sprite FVF");
            HR(device->SetTextureStageState(0,D3DTSS_COLOROP,D3DTOP_SELECTARG1),"cached sprite color");
            HR(device->SetTextureStageState(0,D3DTSS_COLORARG1,D3DTA_TEXTURE),"cached sprite texture");
            struct Sprite { float x,y,z,u,v; } sprite[]={{200,350,0,.125f,.125f},{264,350,0,.625f,.125f},
                {200,414,0,.125f,.625f},{264,414,0,.625f,.625f}};
            HR(device->BeginScene(),"cached sprite begin");HR(device->DrawPrimitiveUP(D3DPT_TRIANGLESTRIP,2,sprite,sizeof(Sprite)),"draw HD cached sprite");HR(device->EndScene(),"cached sprite end");
            HR(wrapped->TestNativeTarget()->LockRect(&bits,nullptr,D3DLOCK_READONLY),"read cached sprite");
            unsigned spriteChecked=0,spriteFailures=0;
            for(int y=0;y<client.bottom;++y)for(int x=0;x<client.right;++x) {
                float lx=float(x-area.x)*800/area.width,ly=float(y-area.y)*600/area.height;
                if(lx<203||lx>261||ly<353||ly>411)continue;
                float sx=430+lx-200,sy=270+ly-350;
                float edge=(sx-100.25f)/600+(sy-100.25f)/400;
                if(std::abs(edge-1)<.02f)continue;
                DWORD pixel=reinterpret_cast<DWORD*>(static_cast<char*>(bits.pBits)+y*bits.Pitch)[x]&0xffffff;
                ++spriteChecked;if(pixel!=(edge<1?0xffffffu:0u))++spriteFailures;
            }
            HR(wrapped->TestNativeTarget()->UnlockRect(),"unlock cached sprite");
            Check(spriteChecked>500 && spriteFailures==0,"cached texture draws captured scene without black blocks");
            HR(device->SetTexture(0,nullptr),"unbind cache");HR(device->GetTexture(0,&queried),"query unbound texture");
            Check(!queried,"null texture stays unbound");
            HR(device->BeginScene(),"scene with tile copies");
            HR(device->CopyRects(logical,&savedRect,1,tile,&tileOrigin),"capture inside active scene");
            HR(device->CopyRects(tile,&tileRect,1,logical,&restoredOrigin),"restore inside active scene");
            HR(device->EndScene(),"tile-copy scene end");
            HR(device->GetViewport(&view),"viewport after cache blits");Check(view.Width==800&&view.Height==600,"cache blits preserve viewport");
            // Dirty-region presentation must use the image actually rendered,
            // including at logical-size windows. GFX can pass explicit full
            // rectangles as well as NULL; neither may show the stale buffer.
            struct Region { RGNDATAHEADER header; RECT rect; } region{};
            region.header.dwSize=sizeof(RGNDATAHEADER);region.header.iType=RDH_RECTANGLES;
            region.header.nCount=1;region.header.nRgnSize=sizeof(RECT);
            region.header.rcBound=region.rect=RECT{430,270,494,334};
            unsigned presents=wrapped->TestNativePresents();
            HR(device->Present(nullptr,nullptr,nullptr,reinterpret_cast<RGNDATA*>(&region)),"dirty-region present");
            Check(wrapped->TestNativePresents()==presents+1,"dirty-region present uses native image instead of stale logical backbuffer");
            RECT whole{0,0,800,600};
            HR(device->Present(&whole,&whole,hwnd,reinterpret_cast<RGNDATA*>(&region)),"explicit full logical present");
            Check(wrapped->TestNativePresents()==presents+2,"full rectangles present native image");
            RECT crop{90,90,130,130};
            HR(device->Present(&crop,&crop,hwnd,nullptr),"cropped compatibility present");
            Check(wrapped->TestNativePresents()==presents+2,"crop keeps original presentation contract");
            HR(logical->LockRect(&bits,nullptr,D3DLOCK_READONLY),"read logical resolve after crop");
            DWORD resolved=reinterpret_cast<DWORD*>(static_cast<char*>(bits.pBits)+120*bits.Pitch)[120]&0xffffff;
            HR(logical->UnlockRect(),"unlock logical resolve");
            Check(resolved==0xffffff,"cropped compatibility buffer contains current native scene");
            // Present reinstates the production hook. Continue testing sizes
            // independently of this remote monitor's physical track limits.
            SetWindowLongPtrW(hwnd,GWLP_WNDPROC,LONG_PTR(HiddenTestWindow));
            Drop(tile);Drop(cache);Drop(logical);
            printf("PASS native %ldx%ld cycle=%d checked=%u changed_from_bitmap=%u\n",client.right,client.bottom,cycle,tested,subpixelDifferences);
        }
        HR(device->Reset(&pp),"reset with native resources");
    }
    Check(device->Release()==0,"device release");Check(api->Release()==0,"factory release");DestroyWindow(hwnd);
    puts("PASS: direct native raster, preserved 4:3, black bars, resize, state blocks, reset and release");
}
