#pragma once
#include <cstring>
#include <vector>
#include <new>
#include "native_detail_800.h"
#include "display_options.h"

namespace QqtGdi {
inline bool RendererFlag(const wchar_t* key) {
    wchar_t file[32768]{};
    const DWORD length=GetModuleFileNameW(nullptr,file,32768);
    if(!length || length>=32768)return false;
    wchar_t* slash=wcsrchr(file,wchar_t(92));
    if(!slash || size_t(slash-file)+20>=32768)return false;
    wcscpy_s(slash+1,32768-size_t(slash+1-file),L"config\\HDUI.ini");
    return GetPrivateProfileIntW(L"Renderer",key,0,file)==1;
}
inline bool Enabled() {
    static const bool value=RendererFlag(L"gdi");
    return value;
}
inline bool NativeClarityEnabled() {
    return QqtDisplayOptions::EnabledAtStartup();
}
inline bool Pack(const void* source,int pitch,unsigned width,unsigned height,D3DFORMAT format,std::vector<DWORD>& pixels) {
    const unsigned bytes=format==D3DFMT_R5G6B5?2u:4u;
    if(!source || !width || !height || width>8192 || height>8192 ||
       (format!=D3DFMT_R5G6B5 && format!=D3DFMT_X8R8G8B8 && format!=D3DFMT_A8R8G8B8) ||
       pitch<0 || size_t(pitch)<size_t(width)*bytes)return false;
    pixels.resize(size_t(width)*height);
    for(unsigned y=0;y<height;++y) {
        const auto* row=static_cast<const unsigned char*>(source)+size_t(y)*pitch;
        DWORD* target=pixels.data()+size_t(y)*width;
        if(bytes==4)std::memcpy(target,row,size_t(width)*4);
        else for(unsigned x=0;x<width;++x) {
            unsigned short pixel=0;std::memcpy(&pixel,row+x*2,2);
            target[x]=0xff000000u|(((pixel>>11)*255/31)<<16)|((((pixel>>5)&63)*255/63)<<8)|((pixel&31)*255/31);
        }
    }
    return true;
}
class Presenter {
    IDirect3DSurface8* staging_=nullptr;
    D3DSURFACE_DESC saved_{};
    std::vector<DWORD> pixels_;
    QqtNativeDetail::FrameCache detail_;
#ifdef QQT_SCALE_TEST
    std::vector<DWORD> testPresented_;
public:
    const std::vector<DWORD>& TestPresented() const { return testPresented_; }
private:
#endif
    bool announced_=false;
    HRESULT previousError_=S_OK;
public:
    ~Presenter(){Reset();}
    void ProtectRoomTab(unsigned slot,const RECT& r){detail_.ProtectRoomTab(slot,r);}
    void Reset(){Drop(staging_);saved_={};pixels_.clear();detail_.Reset();announced_=false;previousError_=S_OK;}
    HRESULT Present(IDirect3DDevice8* device,IDirect3DSurface8* surface,HWND window,bool nativeDetail=false) noexcept {
        try {
            if(!device || !surface || !IsWindow(window) || IsIconic(window))return D3DERR_INVALIDCALL;
            D3DSURFACE_DESC desc{};HRESULT result=surface->GetDesc(&desc);
            if(FAILED(result))return result;
            if(desc.MultiSampleType!=D3DMULTISAMPLE_NONE || !desc.Width || !desc.Height || desc.Width>8192 || desc.Height>8192)return D3DERR_INVALIDCALL;
            if(!staging_ || saved_.Width!=desc.Width || saved_.Height!=desc.Height || saved_.Format!=desc.Format){
                Drop(staging_);result=device->CreateImageSurface(desc.Width,desc.Height,desc.Format,&staging_);
                if(FAILED(result))return result;saved_=desc;
            }
            result=device->CopyRects(surface,nullptr,0,staging_,nullptr);
            if(FAILED(result))return result;
            D3DLOCKED_RECT lock{};result=staging_->LockRect(&lock,nullptr,D3DLOCK_READONLY);
            if(FAILED(result))return result;
            bool packed=false;
            try{packed=Pack(lock.pBits,lock.Pitch,desc.Width,desc.Height,desc.Format,pixels_);}
            catch(...){staging_->UnlockRect();throw;}
            const HRESULT unlocked=staging_->UnlockRect();
            if(FAILED(unlocked))return unlocked;if(!packed)return D3DERR_INVALIDCALL;
            RECT client{};if(!GetClientRect(window,&client) || client.right<=0 || client.bottom<=0)return D3DERR_INVALIDCALL;
            const DWORD* displayPixels=pixels_.data();
            if(nativeDetail) {
                if(desc.Width!=800 || desc.Height!=600 || client.right!=800 || client.bottom!=600)
                    return D3DERR_INVALIDCALL;
                displayPixels=detail_.Update(pixels_.data());
            }
#ifdef QQT_SCALE_TEST
            testPresented_.assign(displayPixels,displayPixels+size_t(desc.Width)*desc.Height);
#endif
            HDC dc=GetDC(window);if(!dc)return E_FAIL;
            BITMAPINFO bitmap{};bitmap.bmiHeader.biSize=sizeof(BITMAPINFOHEADER);
            bitmap.bmiHeader.biWidth=LONG(desc.Width);bitmap.bmiHeader.biHeight=-LONG(desc.Height);
            bitmap.bmiHeader.biPlanes=1;bitmap.bmiHeader.biBitCount=32;bitmap.bmiHeader.biCompression=BI_RGB;
            int drawn=0;
            if(client.right==LONG(desc.Width) && client.bottom==LONG(desc.Height))
                drawn=SetDIBitsToDevice(dc,0,0,desc.Width,desc.Height,0,0,0,desc.Height,displayPixels,&bitmap,DIB_RGB_COLORS);
            else drawn=StretchDIBits(dc,0,0,client.right,client.bottom,0,0,desc.Width,desc.Height,displayPixels,&bitmap,DIB_RGB_COLORS,SRCCOPY);
            GdiFlush();ReleaseDC(window,dc);
            if(drawn==0 || drawn==int(GDI_ERROR))return E_FAIL;
            if(!announced_){ScaleLog("GDI compatibility presentation active: %ux%u; original native frame retained",desc.Width,desc.Height);announced_=true;}
            previousError_=S_OK;return S_OK;
        }catch(const std::bad_alloc&){return E_OUTOFMEMORY;}
        catch(...){return E_FAIL;}
    }
    void Failure(HRESULT result){if(result!=previousError_){ScaleLog("GDI compatibility presentation failed hr=%08lx; native presentation retained",result);previousError_=result;}}
};
}
