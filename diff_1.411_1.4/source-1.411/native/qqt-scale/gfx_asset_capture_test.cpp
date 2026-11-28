// Test-only capture export. Never ship or install this DLL in a player client.
#define QQT_SCALE_TEST
#ifdef QQT_SCALE_GEOMETRY_TRACE
#define INITGUID
#include "compat.h"
#include <cstdio>
#include <cstdint>
#include "gfx_geometry_trace.h"
#endif
#include "scaler.cpp"
#include <wincodec.h>
#include <vector>

extern "C" __declspec(dllexport) HRESULT __cdecl CaptureGfxAssetPng(void*, const wchar_t*);
extern "C" __declspec(dllexport) HRESULT __cdecl CaptureCurrentGfxAssetPng(const wchar_t* path) {
    return CaptureGfxAssetPng(testCurrentDevice, path);
}

static LRESULT CALLBACK CaptureTestWindow(HWND hwnd,UINT message,WPARAM w,LPARAM l) {
    if(message==WM_GETMINMAXINFO) {
        auto* limits=reinterpret_cast<MINMAXINFO*>(l);
        limits->ptMaxSize={8192,8192};limits->ptMaxTrackSize={8192,8192};return 0;
    }
    return DefWindowProcW(hwnd,message,w,l);
}
extern "C" __declspec(dllexport) int __cdecl ResizeCurrentGfxTestWindow(int width,int height) {
    if(!testCurrentDevice || width<800 || height<600 || width>4096 || height>4096)return 0;
    HWND hwnd=testCurrentDevice->TestWindow();DWORD pid=0;
    GetWindowThreadProcessId(hwnd,&pid);if(pid!=GetCurrentProcessId())return 0;
    RECT frame{};AdjustWindowRectEx(&frame,DWORD(GetWindowLongPtrW(hwnd,GWL_STYLE)),FALSE,0);
    const LONG_PTR previous=SetWindowLongPtrW(hwnd,GWLP_WNDPROC,LONG_PTR(CaptureTestWindow));
    if(!previous)return 0;
    BOOL result=SetWindowPos(hwnd,nullptr,0,0,width+frame.right-frame.left,height+frame.bottom-frame.top,
                             SWP_NOMOVE|SWP_NOZORDER|SWP_NOACTIVATE);
    SetWindowLongPtrW(hwnd,GWLP_WNDPROC,previous);
    RECT client{};return result && GetClientRect(hwnd,&client) && client.right==width && client.bottom==height;
}

extern "C" __declspec(dllexport) int __cdecl GetHDImageGeometry(void* api,DWORD image,DWORD* dimensions) {
    QqtHD::Geometry geometry{};
    if(!dimensions || !QqtHD::Lookup(api,image,geometry))return 0;
    dimensions[0]=geometry.logicalWidth;dimensions[1]=geometry.logicalHeight;
    dimensions[2]=geometry.width;dimensions[3]=geometry.height;
    return 1;
}
// QA-only observations: no export or callback is added to the player DLL.
extern "C" __declspec(dllexport) int __cdecl GetHDPixelCacheStatus(uint64_t* values) {
    if(!values)return 0;
    const auto counters=QqtHD::pixelCache.Inspect();
    values[0]=counters.hits;values[1]=counters.misses;
    values[2]=counters.prepared;values[3]=counters.rejected;
    values[4]=counters.residentBytes;values[5]=counters.residentEntries;
    values[6]=counters.working?1:0;
    return 1;
}
extern "C" __declspec(dllexport) int __cdecl CheckHDPixelCachePlanes() {
    for(const auto& item:QqtHD::assets) {
        const auto& record=item.second;
        const QqtHDPixels::Key key{record.pixels,record.width,record.height};
        auto plane=QqtHD::pixelCache.Get(key);
        if(!plane)continue;
        QqtHD::Digest actual{};
        if(!QqtHD::FileHash(*plane,actual) || actual!=key.digest)return 0;
    }
    return 1;
}
extern "C" __declspec(dllexport) int __cdecl GetHDFlameCacheGeometry(void* api,DWORD cache,DWORD* dimensions) {
    if(!dimensions)return 0;
    std::lock_guard<std::mutex> lock(QqtHD::imageMutex);
    auto found=QqtHD::flameCaches.find({reinterpret_cast<uintptr_t>(api),cache});
    if(found==QqtHD::flameCaches.end())return 0;
    const auto& geometry=found->second;
    dimensions[0]=geometry.logicalWidth;dimensions[1]=geometry.logicalHeight;
    dimensions[2]=geometry.width;dimensions[3]=geometry.height;
    return 1;
}

#ifdef QQT_SCALE_GEOMETRY_TRACE
extern "C" __declspec(dllexport) void __cdecl EnableGfxGeometryTrace(int enabled) {
    gfxGeometryTraceEnabled=enabled!=0;
}
extern "C" __declspec(dllexport) void __cdecl SetGfxGeometryTraceFrame(unsigned frame) {
    gfxGeometryTraceFrame=frame;
}
#endif

extern "C" __declspec(dllexport) HRESULT __cdecl CaptureGfxAssetPng(void* wrapper,const wchar_t* path) {
    if(!wrapper || !path)return E_INVALIDARG;
    auto* surface=static_cast<Device*>(wrapper)->TestNativeTarget();
    if(!surface)return E_FAIL;
    D3DSURFACE_DESC desc{};
    HRESULT hr=surface->GetDesc(&desc);
    if(FAILED(hr))return hr;
    if(desc.Format!=D3DFMT_X8R8G8B8 && desc.Format!=D3DFMT_A8R8G8B8)return E_NOTIMPL;
    D3DLOCKED_RECT bits{};
    hr=surface->LockRect(&bits,nullptr,D3DLOCK_READONLY);
    if(FAILED(hr))return hr;
    std::vector<unsigned char> pixels(size_t(desc.Width)*desc.Height*4);
    for(UINT y=0;y<desc.Height;++y) {
        const auto* source=static_cast<const unsigned char*>(bits.pBits)+y*bits.Pitch;
        auto* dest=pixels.data()+size_t(y)*desc.Width*4;
        for(UINT x=0;x<desc.Width;++x) {
            dest[x*4]=source[x*4];dest[x*4+1]=source[x*4+1];dest[x*4+2]=source[x*4+2];
            dest[x*4+3]=255; // GPU output is a composited, opaque framebuffer.
        }
    }
    surface->UnlockRect();
    IWICImagingFactory* factory=nullptr;
    IWICStream* stream=nullptr;
    IWICBitmapEncoder* encoder=nullptr;
    IWICBitmapFrameEncode* frame=nullptr;
    IPropertyBag2* options=nullptr;
    hr=CoCreateInstance(CLSID_WICImagingFactory,nullptr,CLSCTX_INPROC_SERVER,IID_IWICImagingFactory,reinterpret_cast<void**>(&factory));
    if(SUCCEEDED(hr))hr=factory->CreateStream(&stream);
    if(SUCCEEDED(hr))hr=stream->InitializeFromFilename(path,GENERIC_WRITE);
    if(SUCCEEDED(hr))hr=factory->CreateEncoder(GUID_ContainerFormatPng,nullptr,&encoder);
    if(SUCCEEDED(hr))hr=encoder->Initialize(stream,WICBitmapEncoderNoCache);
    if(SUCCEEDED(hr))hr=encoder->CreateNewFrame(&frame,&options);
    if(SUCCEEDED(hr))hr=frame->Initialize(options);
    if(SUCCEEDED(hr))hr=frame->SetSize(desc.Width,desc.Height);
    WICPixelFormatGUID format=GUID_WICPixelFormat32bppBGRA;
    if(SUCCEEDED(hr))hr=frame->SetPixelFormat(&format);
    if(SUCCEEDED(hr) && !IsEqualGUID(format,GUID_WICPixelFormat32bppBGRA))hr=E_NOTIMPL;
    if(SUCCEEDED(hr))hr=frame->WritePixels(desc.Height,desc.Width*4,UINT(pixels.size()),pixels.data());
    if(SUCCEEDED(hr))hr=frame->Commit();
    if(SUCCEEDED(hr))hr=encoder->Commit();
    Drop(options);Drop(frame);Drop(encoder);Drop(stream);Drop(factory);
    return hr;
}
