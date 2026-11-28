#include "scaler.cpp"
#include <cstdio>
#include <cstdlib>
static void Check(bool ok, const char* what) { if (!ok) { fprintf(stderr,"FAIL: %s\n",what);std::exit(1); } }
int main() {
    SetProcessDPIAware();
    WNDCLASSW wc{}; wc.lpfnWndProc=DefWindowProcW;wc.hInstance=GetModuleHandleW(nullptr);wc.lpszClassName=L"QQTang.SpectatorCrop.Test";
    Check(RegisterClassW(&wc)!=0,"register hidden window");
    HWND hwnd=CreateWindowW(wc.lpszClassName,L"spectator crop test",WS_POPUP,0,0,800,600,nullptr,nullptr,wc.hInstance,nullptr);
    auto* api=QqtDirect3DCreate8(D3D_SDK_VERSION); Check(api!=nullptr,"D3D8");
    D3DDISPLAYMODE mode{};api->GetAdapterDisplayMode(0,&mode);
    D3DPRESENT_PARAMETERS pp{};pp.BackBufferWidth=800;pp.BackBufferHeight=600;pp.BackBufferFormat=mode.Format;
    pp.BackBufferCount=1;pp.SwapEffect=D3DSWAPEFFECT_COPY;pp.Windowed=TRUE;pp.hDeviceWindow=hwnd;
    IDirect3DDevice8* device=nullptr;
    Check(SUCCEEDED(api->CreateDevice(0,D3DDEVTYPE_HAL,hwnd,D3DCREATE_SOFTWARE_VERTEXPROCESSING,&pp,&device)),"device");
    auto* wrapped=static_cast<Device*>(device);
    for (POINT size : {POINT{800,600},POINT{1200,900},POINT{1228,921}}) {
        SetWindowLongPtrW(hwnd,GWLP_WNDPROC,LONG_PTR(DefWindowProcW));
        RECT rect{0,0,size.x,size.y};AdjustWindowRectEx(&rect,DWORD(GetWindowLongPtrW(hwnd,GWL_STYLE)),FALSE,0);
        SetWindowPos(hwnd,nullptr,0,0,rect.right-rect.left,rect.bottom-rect.top,SWP_NOMOVE|SWP_NOZORDER|SWP_NOACTIVATE);
        RECT client{};GetClientRect(hwnd,&client);
        Check(SUCCEEDED(device->Clear(0,nullptr,D3DCLEAR_TARGET,0xffdd1133,1,0)),"outside viewport clear");
        D3DRECT field{8,20,608,540};
        Check(SUCCEEDED(device->Clear(1,&field,D3DCLEAR_TARGET,0xff11dd66,1,0)),"battle viewport clear");
        SpectatorFrame capture;
        Check(capture.Capture(device,wrapped->TestNativeTarget(),FitScaleArea(client.right,client.bottom,800,600)),"GPU readback and cropped frame");
        Check(capture.Pixels().size()==600*520,"600x520 frame");
        for(auto pixel:capture.Pixels()) Check(pixel==0xff11dd66,"no lobby/sidebar/private-chat pixels in stream");
        std::printf("PASS battle-only crop %ldx%ld\n",size.x,size.y);
    }
    device->Release();api->Release();DestroyWindow(hwnd);return 0;
}
