#pragma once
#include <vector>
#include <map>
#include "gdi_present.h"
#include "sharp_bilinear.h"
#include "master_art_policy.h"

// Redirect the original draw calls to a physical-size target. The game's
// matrices, logical viewport and input coordinates remain in their own space;
// rasterization happens at the output resolution, before any texture sampling.
class NativeFrame {
    IDirect3DDevice8* device_;
    ScaleWindow& window_;
    QqtGdi::Presenter gdi_;
    QqtSharp::Filter stretch_;
    IDirect3DSurface8 *logicalBack_ = nullptr, *logicalDepth_ = nullptr;
    IDirect3DSwapChain8* chain_ = nullptr;
    IDirect3DSurface8 *target_ = nullptr, *depth_ = nullptr;
    IDirect3DSurface8* output_ = nullptr;
    D3DVIEWPORT8 viewport_{};
    UINT width_ = 0, height_ = 0;
    UINT clientWidth_ = 0, clientHeight_ = 0;
    bool active_ = false, recording_ = false, recordedViewport_ = false;
    D3DVIEWPORT8 pendingViewport_{};
    std::map<DWORD, D3DVIEWPORT8> stateViewports_;
#ifdef QQT_SCALE_TEST
    unsigned presents_=0, sharpPrepared_=0, sharpResolved_=0, nativeDetailed_=0;
#endif

    ScaleArea Area() const { return FitScaleArea(width_,height_,window_.logicalWidth,window_.logicalHeight); }
    HRESULT ClearOutputBlack(DWORD count,const D3DRECT* rects) {
        // D3D8 Clear is clipped to the current viewport. Temporarily use the
        // entire physical target to initialize it or clear only its margins.
        D3DVIEWPORT8 saved{};
        HRESULT hr=device_->GetViewport(&saved);
        if(FAILED(hr))return hr;
        D3DVIEWPORT8 full{0,0,width_,height_,0,1};
        hr=device_->SetViewport(&full);
        if(SUCCEEDED(hr))hr=device_->Clear(count,rects,D3DCLEAR_TARGET,0xff000000,1,0);
        HRESULT restored=device_->SetViewport(&saved);
        return FAILED(hr)?hr:restored;
    }
    HRESULT ClearBars() {
        auto area=Area();
        D3DRECT bars[4]{};DWORD count=0;
        if(area.y>0)bars[count++]={0,0,LONG(width_),area.y};
        if(area.y+area.height<int(height_))bars[count++]={0,area.y+area.height,LONG(width_),LONG(height_)};
        if(area.x>0)bars[count++]={0,area.y,area.x,area.y+area.height};
        if(area.x+area.width<int(width_))bars[count++]={area.x+area.width,area.y,LONG(width_),area.y+area.height};
        return count?ClearOutputBlack(count,bars):S_OK;
    }
    D3DVIEWPORT8 Physical(const D3DVIEWPORT8& input) const {
        auto area=Area();
        auto x=[&](UINT v) { return UINT(MulDiv(v,area.width,window_.logicalWidth)); };
        auto y=[&](UINT v) { return UINT(MulDiv(v,area.height,window_.logicalHeight)); };
        return {UINT(area.x)+x(input.X),UINT(area.y)+y(input.Y),
                x(input.X+input.Width)-x(input.X),y(input.Y+input.Height)-y(input.Y),input.MinZ,input.MaxZ};
    }
    void ReleaseOutput() {
        if(active_ && logicalBack_) device_->SetRenderTarget(logicalBack_,logicalDepth_);
        active_=false;
        Drop(depth_);Drop(target_);Drop(output_);stretch_.Reset();Drop(chain_);
        width_=height_=clientWidth_=clientHeight_=0;
    }
public:
    NativeFrame(IDirect3DDevice8* device,ScaleWindow& window):device_(device),window_(window) {}
    ~NativeFrame() { Reset(); }
    void Reset() {
        gdi_.Reset();
        ReleaseOutput();Drop(logicalDepth_);Drop(logicalBack_);
        stateViewports_.clear();recording_=recordedViewport_=false;
    }
    bool Active() const { return active_; }
    ScaleArea OutputArea() const { return Area(); }
    ScaleArea PresentationArea() const { return FitScaleArea(clientWidth_,clientHeight_,window_.logicalWidth,window_.logicalHeight); }
    IDirect3DSurface8* Target() const { return target_; }
    IDirect3DSurface8* LogicalBack() const { return logicalBack_; }
#ifdef QQT_SCALE_TEST
    unsigned TestPresentCount() const { return presents_; }
    unsigned TestSharpPrepared() const { return sharpPrepared_; }
    unsigned TestSharpResolved() const { return sharpResolved_; }
    unsigned TestNativeDetailed() const { return nativeDetailed_; }
    const std::vector<DWORD>& TestPresented() const { return gdi_.TestPresented(); }
    IDirect3DSurface8* TestOutputSurface() const { return output_; }
#endif
    HRESULT Prepare() {
        if(!window_.windowed || !window_.hwnd || IsIconic(window_.hwnd)) return S_OK;
        RECT client{};
        if(!GetClientRect(window_.hwnd,&client) || client.right<=0 || client.bottom<=0) return S_OK;
        window_.nativeArtSize.store(client.right==800 && client.bottom==600,std::memory_order_relaxed);
        if(!logicalBack_) {
            HRESULT hr=device_->GetBackBuffer(0,D3DBACKBUFFER_TYPE_MONO,&logicalBack_);
            if(FAILED(hr)) return hr;
            hr=device_->GetDepthStencilSurface(&logicalDepth_);
            if(FAILED(hr) && hr!=D3DERR_NOTFOUND) return hr;
            hr=device_->GetViewport(&viewport_);
            if(FAILED(hr)) return hr;
        }
        IDirect3DSurface8* current=nullptr;
        HRESULT hr=device_->GetRenderTarget(&current);
        if(FAILED(hr)) return hr;
        const bool main=current==logicalBack_ || current==target_;
        Drop(current);
        if(!main) { active_=false;return S_OK; }
        const bool recreated=!target_ || clientWidth_!=UINT(client.right) || clientHeight_!=UINT(client.bottom);
        if(recreated) {
            ReleaseOutput();
            D3DSURFACE_DESC desc{};hr=logicalBack_->GetDesc(&desc);
            if(FAILED(hr)) return hr;
            D3DPRESENT_PARAMETERS pp{};
            pp.BackBufferWidth=client.right;pp.BackBufferHeight=client.bottom;
            pp.BackBufferFormat=desc.Format;pp.BackBufferCount=1;
            pp.SwapEffect=D3DSWAPEFFECT_COPY;pp.Windowed=TRUE;pp.hDeviceWindow=window_.hwnd;
#ifdef QQT_SCALE_TEST
            pp.Flags=D3DPRESENTFLAG_LOCKABLE_BACKBUFFER;
#endif
            hr=device_->CreateAdditionalSwapChain(&pp,&chain_);
            if(SUCCEEDED(hr)) hr=chain_->GetBackBuffer(0,D3DBACKBUFFER_TYPE_MONO,&output_);
            if(FAILED(hr)) { ReleaseOutput();return hr; }
            clientWidth_=width_=client.right;clientHeight_=height_=client.bottom;
            const ScaleArea fit=PresentationArea();
            D3DSURFACE_DESC z{};
            if(logicalDepth_ && FAILED(hr=logicalDepth_->GetDesc(&z))) {ReleaseOutput();return hr;}
            if(QqtDisplayOptions::EnabledAtStartup() && !QqtMasterArt::AtMasterSize(fit.width,fit.height) &&
               QqtSharp::Fractional(fit,window_.logicalWidth,window_.logicalHeight)) {
                const UINT lw=window_.logicalWidth,lh=window_.logicalHeight;
                const UINT multiple=std::max((UINT(fit.width)+lw-1)/lw,(UINT(fit.height)+lh-1)/lh);
                if(stretch_.Prepare(device_,desc.Format,lw*multiple,lh*multiple,fit)) {
#ifdef QQT_SCALE_TEST
                    ++sharpPrepared_;
#endif
                    D3DSURFACE_DESC rt{};hr=stretch_.Source()->GetDesc(&rt);
                    if(SUCCEEDED(hr) && logicalDepth_)
                        hr=device_->CreateDepthStencilSurface(rt.Width,rt.Height,z.Format,D3DMULTISAMPLE_NONE,&depth_);
                    if(SUCCEEDED(hr)) {target_=stretch_.Source();width_=lw*multiple;height_=lh*multiple;}
                    else {Drop(depth_);stretch_.Reset();}
                }
            }
            if(!target_) {
                target_=output_;hr=S_OK;
                if(logicalDepth_)hr=device_->CreateDepthStencilSurface(width_,height_,z.Format,D3DMULTISAMPLE_NONE,&depth_);
            }
            target_->AddRef();
            if(FAILED(hr)) {ReleaseOutput();return hr;}
        }
        hr=device_->SetRenderTarget(target_,depth_);
        if(SUCCEEDED(hr)) {
            active_=true;
            // GFX may begin a resized frame with only a small dirty tile.
            // No pixel in the new output may contain uninitialized old data.
            if(recreated)hr=ClearOutputBlack(0,nullptr);
            if(FAILED(hr)){ReleaseOutput();return hr;}
            auto view=Physical(viewport_);hr=device_->SetViewport(&view);
        }
        // A failed bind/viewport must not leave an output that a same-size
        // retry would reuse without completing its black initialization.
        if(FAILED(hr))ReleaseOutput();
        return hr;
    }
    HRESULT SetViewport(const D3DVIEWPORT8* view) {
        if(!view) return D3DERR_INVALIDCALL;
        auto actual=active_?Physical(*view):*view;
        HRESULT hr=device_->SetViewport(&actual);
        if(SUCCEEDED(hr)) {
            if(recording_) { pendingViewport_=*view;recordedViewport_=true; }
            else viewport_=*view;
        }
        return hr;
    }
    HRESULT GetViewport(D3DVIEWPORT8* view) {
        if(!view) return D3DERR_INVALIDCALL;
        if(!active_) return device_->GetViewport(view);
        *view=viewport_;return S_OK;
    }
    HRESULT GetRenderTarget(IDirect3DSurface8** surface) {
        if(!surface) return D3DERR_INVALIDCALL;
        if(!active_) return device_->GetRenderTarget(surface);
        *surface=logicalBack_;logicalBack_->AddRef();return S_OK;
    }
    HRESULT SetRenderTarget(IDirect3DSurface8* surface,IDirect3DSurface8* depth) {
        if(surface==logicalBack_ && target_) {
            HRESULT hr=device_->SetRenderTarget(target_,depth==logicalDepth_?depth_:depth);
            if(SUCCEEDED(hr)) {
                active_=true;viewport_={0,0,UINT(window_.logicalWidth),UINT(window_.logicalHeight),0,1};
                auto actual=Physical(viewport_);hr=device_->SetViewport(&actual);
            }
            return hr;
        }
        HRESULT hr=device_->SetRenderTarget(surface,depth);
        if(SUCCEEDED(hr)) { active_=false;device_->GetViewport(&viewport_); }
        return hr;
    }
    HRESULT Clear(DWORD count,const D3DRECT* rects,DWORD flags,D3DCOLOR color,float z,DWORD stencil) {
        HRESULT hr=Prepare();if(FAILED(hr)) return hr;
        if(!active_) return device_->Clear(count,rects,flags,color,z,stencil);
        auto area=Area();
        if(count==0 && (flags&D3DCLEAR_TARGET)) {
            hr=ClearBars();if(FAILED(hr))return hr;
        }
        if(count==0) {
            // Preserve the game's current sub-viewport clear semantics.
            // Clearing the whole scene here would erase retained content.
            return device_->Clear(0,nullptr,flags,color,z,stencil);
        }
        if(!rects) return D3DERR_INVALIDCALL;
        std::vector<D3DRECT> mapped(count);
        for(DWORD i=0;i<count;++i) mapped[i]={
            area.x+MulDiv(rects[i].x1,area.width,window_.logicalWidth),
            area.y+MulDiv(rects[i].y1,area.height,window_.logicalHeight),
            area.x+MulDiv(rects[i].x2,area.width,window_.logicalWidth),
            area.y+MulDiv(rects[i].y2,area.height,window_.logicalHeight)};
        return device_->Clear(count,mapped.data(),flags,color,z,stencil);
    }
    void ProtectRoomTab(unsigned slot,const RECT& bounds) {
        if(WantsNativeDetail())gdi_.ProtectRoomTab(slot,bounds);
    }
    bool WantsNativeDetail() const {
        // The master atlas changes texture selection, not the user's native
        // 800px clarity mode. Its logical-size alternates still need the
        // existing local detail pass, with the same protected room-tab areas.
        // Exact 1200px masters keep their direct physical-grid presentation.
        return QqtGdi::NativeClarityEnabled() && AtNativeSize();
    }
    bool AtNativeSize() const {
        RECT client{};
        return window_.windowed && window_.logicalWidth==800 && window_.logicalHeight==600 &&
            !IsIconic(window_.hwnd) &&
            GetClientRect(window_.hwnd,&client) && client.right==800 && client.bottom==600;
    }
    HRESULT PresentNativeDetail(IDirect3DSurface8* surface) {
        const HRESULT result=gdi_.Present(device_,surface,window_.hwnd,true);
#ifdef QQT_SCALE_TEST
        if(SUCCEEDED(result))++nativeDetailed_;
#endif
        return result;
    }
    HRESULT Present() {
        if(!chain_ || !active_) return D3DERR_INVALIDCALL;
        if(stretch_.Source()) {
            const HRESULT resolved=stretch_.Resolve(device_,output_);
            if(FAILED(resolved))return resolved;
#ifdef QQT_SCALE_TEST
            ++sharpResolved_;
#endif
        }
        RECT r{0,0,LONG(clientWidth_),LONG(clientHeight_)};
        HRESULT hr=D3DERR_INVALIDCALL;
        const bool nativeDetail=clientWidth_==800 && clientHeight_==600 && WantsNativeDetail();
        if(nativeDetail || QqtGdi::Enabled()) {
            hr=nativeDetail ? PresentNativeDetail(output_) : gdi_.Present(device_,output_,window_.hwnd);
            if(FAILED(hr))gdi_.Failure(hr);
        }
        if(FAILED(hr))hr=chain_->Present(&r,&r,window_.hwnd,nullptr);
#ifdef QQT_SCALE_TEST
        if(SUCCEEDED(hr))++presents_;
#endif
        return hr;
    }
    HRESULT CreateStateBlock(D3DSTATEBLOCKTYPE type,DWORD* token) {
        HRESULT hr=device_->CreateStateBlock(type,token);
        if(SUCCEEDED(hr) && type!=D3DSBT_PIXELSTATE) stateViewports_[*token]=viewport_;
        return hr;
    }
    HRESULT BeginStateBlock() {
        HRESULT hr=device_->BeginStateBlock();
        if(SUCCEEDED(hr)) { recording_=true;recordedViewport_=false; }
        return hr;
    }
    HRESULT EndStateBlock(DWORD* token) {
        HRESULT hr=device_->EndStateBlock(token);
        if(SUCCEEDED(hr)) {
            if(recordedViewport_) stateViewports_[*token]=pendingViewport_;
            recording_=recordedViewport_=false;
        }
        return hr;
    }
    HRESULT CaptureStateBlock(DWORD token) {
        HRESULT hr=device_->CaptureStateBlock(token);
        if(SUCCEEDED(hr) && stateViewports_.count(token)) stateViewports_[token]=viewport_;
        return hr;
    }
    HRESULT ApplyStateBlock(DWORD token) {
        HRESULT hr=device_->ApplyStateBlock(token);
        auto it=stateViewports_.find(token);
        if(SUCCEEDED(hr) && it!=stateViewports_.end()) hr=SetViewport(&it->second);
        return hr;
    }
    HRESULT DeleteStateBlock(DWORD token) {
        HRESULT hr=device_->DeleteStateBlock(token);
        if(SUCCEEDED(hr)) stateViewports_.erase(token);
        return hr;
    }
};
