#define INITGUID
#include "compat.h"
#include "window.h"
#include "scale_math.h"
#include <algorithm>
#include <new>
#include <cmath>

template<class T> static void Drop(T*& p) { if (p) { p->Release(); p = nullptr; } }
#include "native_frame.h"
#include "dirty_cache.h"
#include "login_painter.h"
#include "hd_image_adapter.h"
#include "font_sampling.h"
#include "smooth_text.h"
#include "spectator_frame.h"
#include "practice_video_capture.h"
#include "scene_capture.h"

static void DrawPracticeHint(IDirect3DDevice8* device, const ScaleArea& area = {0,0,800,600}) {
    using ReadHint = int (__cdecl*)(int*);
    HMODULE module = GetModuleHandleW(L"qqtfeatures.pyd");
    if (!module) return;
    auto read = reinterpret_cast<ReadHint>(GetProcAddress(module, "QqtPracticeHint"));
    int hint[4] = {};
    if (!read || !read(hint)) return;
    DWORD state = 0;
    if (FAILED(device->CreateStateBlock(D3DSBT_ALL, &state))) return;
    device->SetPixelShader(0);
    device->SetVertexShader(D3DFVF_XYZRHW | D3DFVF_DIFFUSE);
    device->SetTexture(0, nullptr);
    device->SetRenderState(D3DRS_ZENABLE, FALSE);
    device->SetRenderState(D3DRS_ZWRITEENABLE, FALSE);
    device->SetRenderState(D3DRS_STENCILENABLE, FALSE);
    device->SetRenderState(D3DRS_ALPHATESTENABLE, FALSE);
    device->SetRenderState(D3DRS_ALPHABLENDENABLE, FALSE);
    device->SetRenderState(D3DRS_FOGENABLE, FALSE);
    device->SetRenderState(D3DRS_LIGHTING, FALSE);
    device->SetRenderState(D3DRS_CULLMODE, D3DCULL_NONE);
    device->SetRenderState(D3DRS_COLORWRITEENABLE, 15);
    device->SetTextureStageState(0, D3DTSS_COLOROP, D3DTOP_SELECTARG1);
    device->SetTextureStageState(0, D3DTSS_COLORARG1, D3DTA_DIFFUSE);
    device->SetTextureStageState(0, D3DTSS_ALPHAOP, D3DTOP_DISABLE);
    device->SetTextureStageState(1, D3DTSS_COLOROP, D3DTOP_DISABLE);
    if (SUCCEEDED(device->BeginScene())) {
        struct Vertex { float x, y, z, rhw; DWORD color; };
        auto arc = [&](float x, float y, int segments, float radius, DWORD color) {
            Vertex vertices[65];
            for (int i = 0; i <= segments; ++i) {
                float angle = -1.57079633f + 6.28318531f * i / 64;
                vertices[i] = {area.x + (x + radius * std::cos(angle)) * area.width / 800.0f,
                               area.y + (y + radius * std::sin(angle)) * area.height / 600.0f, 0, 1, color};
            }
            if (segments) device->DrawPrimitiveUP(D3DPT_LINESTRIP, segments, vertices, sizeof(Vertex));
        };
        for (int width = 0; width < 3; ++width) {
            arc(710, 430, 64, 28.0f + width, 0xff6c8490);
            int progress = hint[0] == 2 ? 64 : hint[0] == 1 ? std::min(64, hint[1] * 64 / 500) : 0;
            const DWORD color = hint[0] == 2 ? 0xff4cff88 : 0xffffd450;
            arc(710, 430, progress, 28.0f + width, color);
            // Native 15x13 playfield: origin (8,20), cells 40x40. Restrict the
            // marker to visible cells; the sidebar remains valid on other maps.
            if (hint[0] && hint[2] >= 0 && hint[2] < 13 && hint[3] >= 0 && hint[3] < 15) {
                const float x = 28.0f + hint[3] * 40, y = 40.0f + hint[2] * 40;
                arc(x, y, 64, 18.0f + width, 0xff6c8490);
                arc(x, y, progress, 18.0f + width, color);
            }
        }
        device->EndScene();
    }
    device->ApplyStateBlock(state);
    device->DeleteStateBlock(state);
}

class Factory;
#ifdef QQT_SCALE_TEST
class Device;
static Device* testCurrentDevice = nullptr;
#endif

class Device final : public IDirect3DDevice8 {
    friend class Factory;
    IDirect3DDevice8* real_;
    IDirect3D8* owner_;
    LONG refs_ = 1;
    D3DPRESENT_PARAMETERS params_{};
    ScaleWindow window_{};
    NativeFrame frame_;
    DirtyCache dirtyCache_;
    LoginPainter loginPainter_;
    SpectatorFrame spectatorFrame_;
    PracticeVideoCapture practiceVideo_;
    SceneCapture sceneCapture_;
    QqtSharp::Filter fallbackStretch_;
    HRESULT PresentOriginal(const RECT* src,const RECT* dst,HWND window,const RGNDATA* dirty) {
        const auto whole=[](const RECT* rect) {
            return !rect || (!rect->left && !rect->top && rect->right==800 && rect->bottom==600);
        };
        if(!dirty && whole(src) && whole(dst) && (!window || window==window_.hwnd) && frame_.WantsNativeDetail()) {
            IDirect3DSurface8* back=nullptr;
            if(SUCCEEDED(real_->GetBackBuffer(0,D3DBACKBUFFER_TYPE_MONO,&back))) {
                const HRESULT hr=frame_.PresentNativeDetail(back);
                Drop(back);
                if(SUCCEEDED(hr))return hr;
            }
        }
        return real_->Present(src,dst,window,dirty);
    }
    bool sceneOpen_=false;
    bool FractionalTextScale() const {
        const auto area=frame_.PresentationArea();
        return frame_.Active() && (area.width%800!=0 || area.height%600!=0);
    }
    bool FractionalTextLayout() const {
        // GFX queues glyphs before its first BeginScene creates the native
        // target. Use the same fitted output area while building their UVs.
        RECT client{};
        if(!window_.windowed || params_.MultiSampleType!=D3DMULTISAMPLE_NONE || !GetClientRect(window_.hwnd,&client))return false;
        const auto area=FitScaleArea(client.right,client.bottom,window_.logicalWidth,window_.logicalHeight);
        return area.width>0 && area.height>0 && (area.width%800!=0 || area.height%600!=0);
    }
    HRESULT PaintLogin(const D3DRECT& clip) {
        if(!frame_.Active())return S_OK;
        bool ownScene=!sceneOpen_;
        HRESULT hr=ownScene?real_->BeginScene():S_OK;
        if(FAILED(hr))return hr;
        hr=loginPainter_.Paint(real_,frame_.OutputArea(),clip);
        if(ownScene) { HRESULT end=real_->EndScene();if(SUCCEEDED(hr))hr=end; }
        return hr;
    }
#ifdef QQT_RENDER_TRACE
    unsigned traceFrame_=0, traceDraws_=0, traceOutside_=0, traceBegins_=0;
    bool traceInScene_=false;
    unsigned traceOther_[3]{};
    unsigned traceCopies_=0,traceClears_=0;
#endif
    IDirect3DTexture8* texture_ = nullptr;
    IDirect3DSurface8* textureSurface_ = nullptr;
    IDirect3DSwapChain8* chain_ = nullptr;
    IDirect3DSurface8* target_ = nullptr;
    UINT width_ = 0, height_ = 0, textureWidth_ = 0, textureHeight_ = 0;
    HRESULT lastError_ = S_OK;
    ULONGLONG retryAt_ = 0;

    void ClearResources() {
        fallbackStretch_.Reset();
        Drop(target_); Drop(chain_); Drop(textureSurface_); Drop(texture_);
        width_ = height_ = textureWidth_ = textureHeight_ = 0;
    }

    HRESULT Resources(UINT width, UINT height, const D3DSURFACE_DESC& source) {
        if (target_ && width_ == width && height_ == height) return S_OK;
        ClearResources();
        D3DPRESENT_PARAMETERS pp = params_;
        pp.BackBufferWidth = width; pp.BackBufferHeight = height;
        pp.BackBufferCount = 1; pp.BackBufferFormat = source.Format;
        pp.MultiSampleType = D3DMULTISAMPLE_NONE;
        pp.SwapEffect = D3DSWAPEFFECT_COPY;
        pp.Windowed = TRUE; pp.EnableAutoDepthStencil = FALSE;
        pp.FullScreen_RefreshRateInHz = 0; pp.FullScreen_PresentationInterval = 0;
        pp.hDeviceWindow = window_.hwnd;
        pp.Flags = 0;
#ifdef QQT_SCALE_TEST
        pp.Flags = D3DPRESENTFLAG_LOCKABLE_BACKBUFFER;
#endif
        HRESULT hr = real_->CreateAdditionalSwapChain(&pp, &chain_);
        if (FAILED(hr)) return hr;
        hr = chain_->GetBackBuffer(0, D3DBACKBUFFER_TYPE_MONO, &target_);
        if (FAILED(hr)) return hr;
        // Power-of-two render texture also works on pre-NPOT D3D8 hardware.
        textureWidth_ = textureHeight_ = 1;
        while (textureWidth_ < source.Width) textureWidth_ *= 2;
        while (textureHeight_ < source.Height) textureHeight_ *= 2;
        hr = real_->CreateTexture(textureWidth_, textureHeight_, 1, D3DUSAGE_RENDERTARGET,
                                 source.Format, D3DPOOL_DEFAULT, &texture_);
        if (FAILED(hr)) return hr;
        hr = texture_->GetSurfaceLevel(0, &textureSurface_);
        if (FAILED(hr)) return hr;
        width_ = width; height_ = height;
        ScaleLog("GPU point scale %ux%u -> %ux%u; no CPU readback", source.Width, source.Height, width, height);
        return S_OK;
    }

public:
    Device(IDirect3DDevice8* real, IDirect3D8* owner, const D3DPRESENT_PARAMETERS& pp, HWND focus)
        : real_(real), owner_(owner), params_(pp), frame_(real,window_), dirtyCache_(real,frame_,window_) {
        owner_->AddRef();
        dirtyCache_.Observe([this](D3DPRIMITIVETYPE type,unsigned count,const void* data,unsigned stride) {
            sceneCapture_.Draw(real_,frame_,type,0,count,data,stride);
        });
#ifdef QQT_SCALE_TEST
        testCurrentDevice = this;
#endif
        AttachScaleWindow(window_, pp.hDeviceWindow ? pp.hDeviceWindow : focus,
                          pp.BackBufferWidth, pp.BackBufferHeight, pp.Windowed != FALSE);
    }
    ~Device() {
#ifdef QQT_SCALE_TEST
        if (testCurrentDevice == this) testCurrentDevice = nullptr;
#endif
        DetachScaleWindow(window_); ClearResources(); owner_->Release();
    }
    HRESULT STDMETHODCALLTYPE QueryInterface(REFIID iid, void** out) noexcept override {
        if (!out) return E_POINTER;
        if (iid == IID_IUnknown || iid == IID_IDirect3DDevice8) {
            *out = static_cast<IDirect3DDevice8*>(this); AddRef(); return S_OK;
        }
        *out = nullptr; return E_NOINTERFACE;
    }
    ULONG STDMETHODCALLTYPE AddRef() noexcept override { real_->AddRef(); return InterlockedIncrement(&refs_); }
    ULONG STDMETHODCALLTYPE Release() noexcept override {
        LONG refs = InterlockedDecrement(&refs_);
        auto* real = real_;
        if (!refs) delete this; // Release private surfaces before the native device.
        real->Release();
        return refs;
    }
    HRESULT STDMETHODCALLTYPE GetDirect3D(IDirect3D8** out) noexcept override {
        if (!out) return D3DERR_INVALIDCALL;
        *out = owner_; owner_->AddRef(); return S_OK;
    }
    HRESULT STDMETHODCALLTYPE Reset(D3DPRESENT_PARAMETERS* pp) noexcept override {
        sceneCapture_.Reset();spectatorFrame_.Reset();dirtyCache_.Reset();loginPainter_.Reset();frame_.Reset();ClearResources(); retryAt_ = 0;
        sceneOpen_=false;
        HRESULT hr = real_->Reset(pp);
        if (SUCCEEDED(hr) && pp) {
            params_ = *pp;
            AttachScaleWindow(window_, pp->hDeviceWindow ? pp->hDeviceWindow : window_.hwnd,
                              pp->BackBufferWidth, pp->BackBufferHeight, pp->Windowed != FALSE);
        }
        ScaleLog("device Reset hr=%08lx", hr);
        return hr;
    }

    HRESULT ScaleFrame(UINT width, UINT height) {
        IDirect3DSurface8 *back = nullptr, *savedTarget = nullptr, *savedDepth = nullptr;
        DWORD state = 0;
        D3DVIEWPORT8 viewport{};
        D3DSURFACE_DESC desc{};
        HRESULT hr = real_->GetBackBuffer(0, D3DBACKBUFFER_TYPE_MONO, &back);
        if (FAILED(hr)) return hr;
        hr = back->GetDesc(&desc);
        if (SUCCEEDED(hr) && desc.MultiSampleType != D3DMULTISAMPLE_NONE) hr = D3DERR_NOTAVAILABLE;
        if (SUCCEEDED(hr)) hr = Resources(width, height, desc);
        RECT source{0, 0, LONG(desc.Width), LONG(desc.Height)};
        POINT origin{};
        const auto fit=FitScaleArea(width,height,desc.Width,desc.Height);
        if (SUCCEEDED(hr) && QqtDisplayOptions::EnabledAtStartup() && !QqtMasterArt::AtMasterSize(fit.width,fit.height) &&
            QqtSharp::Fractional(fit,desc.Width,desc.Height) &&
            fallbackStretch_.Prepare(real_,desc.Format,desc.Width,desc.Height,fit)) {
            HRESULT scaled=real_->CopyRects(back,&source,1,fallbackStretch_.Source(),&origin);
            if (SUCCEEDED(scaled)) scaled=fallbackStretch_.Resolve(real_,target_);
            if (SUCCEEDED(scaled)) {Drop(back);return scaled;}
        }
        if (SUCCEEDED(hr)) hr = real_->CopyRects(back, &source, 1, textureSurface_, &origin);
        Drop(back);
        if (FAILED(hr)) return hr;
        hr = real_->GetRenderTarget(&savedTarget);
        if (FAILED(hr)) return hr;
        // A device without a depth buffer legitimately returns NOTFOUND.
        HRESULT depthHR = real_->GetDepthStencilSurface(&savedDepth);
        if (FAILED(depthHR) && depthHR != D3DERR_NOTFOUND) { Drop(savedTarget); return depthHR; }
        hr = real_->GetViewport(&viewport);
        if (SUCCEEDED(hr)) hr = real_->CreateStateBlock(D3DSBT_ALL, &state);
        if (FAILED(hr)) { Drop(savedTarget); Drop(savedDepth); return hr; }
        hr = real_->SetRenderTarget(target_, nullptr);
        if (SUCCEEDED(hr)) {
            D3DVIEWPORT8 view{0, 0, width, height, 0.0f, 1.0f};
            hr = real_->SetViewport(&view);
        }
        auto rs = [&](D3DRENDERSTATETYPE key, DWORD value) { if (SUCCEEDED(hr)) hr = real_->SetRenderState(key, value); };
        auto ts = [&](DWORD stage, D3DTEXTURESTAGESTATETYPE key, DWORD value) { if (SUCCEEDED(hr)) hr = real_->SetTextureStageState(stage, key, value); };
        rs(D3DRS_ZENABLE, FALSE); rs(D3DRS_ZWRITEENABLE, FALSE);
        rs(D3DRS_STENCILENABLE, FALSE); rs(D3DRS_ALPHATESTENABLE, FALSE);
        rs(D3DRS_ALPHABLENDENABLE, FALSE); rs(D3DRS_FOGENABLE, FALSE);
        rs(D3DRS_LIGHTING, FALSE); rs(D3DRS_CULLMODE, D3DCULL_NONE);
        rs(D3DRS_CLIPPING, FALSE); rs(D3DRS_CLIPPLANEENABLE, 0);
        rs(D3DRS_FILLMODE, D3DFILL_SOLID); rs(D3DRS_COLORWRITEENABLE, 15);
        ts(0, D3DTSS_COLOROP, D3DTOP_SELECTARG1); ts(0, D3DTSS_COLORARG1, D3DTA_TEXTURE);
        ts(0, D3DTSS_ALPHAOP, D3DTOP_SELECTARG1); ts(0, D3DTSS_ALPHAARG1, D3DTA_TEXTURE);
        ts(0, D3DTSS_TEXCOORDINDEX, 0); ts(0, D3DTSS_TEXTURETRANSFORMFLAGS, D3DTTFF_DISABLE);
        ts(0, D3DTSS_ADDRESSU, D3DTADDRESS_CLAMP); ts(0, D3DTSS_ADDRESSV, D3DTADDRESS_CLAMP);
        ts(0, D3DTSS_MAGFILTER, D3DTEXF_POINT); ts(0, D3DTSS_MINFILTER, D3DTEXF_POINT);
        ts(0, D3DTSS_MIPFILTER, D3DTEXF_NONE); ts(1, D3DTSS_COLOROP, D3DTOP_DISABLE);
        if (SUCCEEDED(hr)) hr = real_->SetPixelShader(0);
        if (SUCCEEDED(hr)) hr = real_->SetVertexShader(D3DFVF_XYZRHW | D3DFVF_TEX1);
        if (SUCCEEDED(hr)) hr = real_->SetTexture(0, texture_);
        if (SUCCEEDED(hr)) hr = real_->Clear(0, nullptr, D3DCLEAR_TARGET, 0xff000000, 1.0f, 0);
        if (SUCCEEDED(hr)) hr = real_->BeginScene();
        if (SUCCEEDED(hr)) {
            struct Vertex { float x, y, z, rhw, u, v; };
            auto area = FitScaleArea(width, height, desc.Width, desc.Height);
            float left = float(area.x) - 0.5f, top = float(area.y) - 0.5f;
            float right = float(area.x + area.width) - 0.5f, bottom = float(area.y + area.height) - 0.5f;
            float u = float(desc.Width) / textureWidth_, v = float(desc.Height) / textureHeight_;
            // Resolve exact texel-edge ties consistently across both triangles.
            float du = 1.0f / (textureWidth_ * 8192.0f), dv = 1.0f / (textureHeight_ * 8192.0f);
            Vertex quad[]{{left,top,0,1,du,dv},{right,top,0,1,u+du,dv},
                          {left,bottom,0,1,du,v+dv},{right,bottom,0,1,u+du,v+dv}};
            hr = real_->DrawPrimitiveUP(D3DPT_TRIANGLESTRIP, 2, quad, sizeof(Vertex));
            HRESULT endHR = real_->EndScene();
            if (SUCCEEDED(hr)) hr = endHR;
        }
        // SetRenderTarget resets the viewport, so restore target first, then state.
        HRESULT restoreHR = real_->SetRenderTarget(savedTarget, savedDepth);
        HRESULT stateHR = real_->ApplyStateBlock(state);
        HRESULT viewportHR = real_->SetViewport(&viewport);
        real_->DeleteStateBlock(state);
        Drop(savedDepth); Drop(savedTarget);
        if (FAILED(restoreHR)) return restoreHR;
        if (FAILED(stateHR)) return stateHR;
        if (FAILED(viewportHR)) return viewportHR;
        return hr;
    }

    HRESULT STDMETHODCALLTYPE Present(const RECT* src, const RECT* dst, HWND overrideWindow, const RGNDATA* dirty) noexcept override {
#ifdef QQT_RENDER_TRACE
        if(++traceFrame_%300==0 && traceFrame_<=900) ScaleLog("login trace frame=%u draws=%u others=%u,%u,%u outside=%u begins=%u active=%d src=%p dst=%p dirty=%p",traceFrame_,traceDraws_,traceOther_[0],traceOther_[1],traceOther_[2],traceOutside_,traceBegins_,int(frame_.Active()),static_cast<const void*>(src),static_cast<const void*>(dst),static_cast<const void*>(dirty));
        traceDraws_=traceOutside_=traceBegins_=0;
        traceOther_[0]=traceOther_[1]=traceOther_[2]=0;
#endif
        LoginNotice::state.Refresh();
        if(frame_.Active() && LoginNotice::state.active && LoginNotice::state.dirty) {
            const auto area=frame_.OutputArea();
            D3DRECT noticeClip{area.x+335*area.width/800,area.y+LoginNotice::Y*area.height/600,
                area.x+782*area.width/800,area.y+(LoginNotice::Y+LoginNotice::H)*area.height/600};
            HRESULT noticeHR=PaintLogin(noticeClip);if(FAILED(noticeHR))return noticeHR;
        }
        loginPainter_.EndFrame();
        sceneCapture_.Present(frame_);
        DrawPracticeHint(real_,frame_.Active()?frame_.OutputArea():ScaleArea{0,0,800,600});
        const bool recordWanted = PracticeVideoCapture::Wanted();
        IDirect3DSurface8* screenTarget = nullptr;
        if (SUCCEEDED(real_->GetRenderTarget(&screenTarget))) {
            spectatorFrame_.Present(real_, screenTarget, frame_.Active()?frame_.OutputArea():ScaleArea{0,0,800,600});
            if (recordWanted) {
                auto* videoTarget=frame_.Active()?frame_.Target():screenTarget;
                practiceVideo_.Capture(real_,videoTarget,frame_.Active()?frame_.OutputArea():ScaleArea{0,0,800,600});
            }
            screenTarget->Release();
        }
        MaintainScaleWindow(window_);
        const auto fullLogical=[&](const RECT* r) {
            return !r || (r->left==0 && r->top==0 && r->right==window_.logicalWidth && r->bottom==window_.logicalHeight);
        };
        // Dirty regions refer to the logical backbuffer. Rendered pixels live
        // in the native COPY chain; present that whole retained image instead
        // of silently presenting the stale logical surface. Explicit full
        // logical rectangles are equivalent to NULL for this output mapping.
        if(frame_.Active() && fullLogical(src) && fullLogical(dst) && !IsIconic(window_.hwnd) &&
           (!overrideWindow || overrideWindow==window_.hwnd)) {
            return frame_.Present();
        }
        // Cropped/foreign presentation still uses the original API, but must
        // first resolve the current image into the surface that API presents.
        if(frame_.Active()) {
            HRESULT hr=dirtyCache_.ResolveLogical(sceneOpen_);
            if(FAILED(hr))return hr;
        }
        RECT client{};
        // Fullscreen, cropped Present, foreign target windows, minimized windows
        // and device-loss paths retain the native renderer's exact behavior.
        if (!window_.windowed || !window_.hwnd || src || dst || dirty ||
            (overrideWindow && overrideWindow != window_.hwnd) ||
            IsIconic(window_.hwnd) || !GetClientRect(window_.hwnd, &client) ||
            client.right <= 0 || client.bottom <= 0 ||
            (client.right == window_.logicalWidth && client.bottom == window_.logicalHeight) ||
            GetTickCount64() < retryAt_) return PresentOriginal(src, dst, overrideWindow, dirty);
        HRESULT hr = real_->TestCooperativeLevel();
        if (SUCCEEDED(hr)) hr = ScaleFrame(client.right, client.bottom);
        if (SUCCEEDED(hr)) {
            RECT area{0, 0, client.right, client.bottom};
            // Exact 1:1 presentation; the enlarged image goes straight to the swap chain.
            hr = chain_->Present(&area, &area, window_.hwnd, nullptr);
        }
        if (SUCCEEDED(hr)) { lastError_ = S_OK; return hr; }
        if (hr != lastError_) ScaleLog("scale fallback hr=%08lx (native presentation retained)", hr);
        lastError_ = hr; retryAt_ = GetTickCount64() + 1000;
        ClearResources();
        return PresentOriginal(src, dst, overrideWindow, dirty);
    }
#ifdef QQT_SCALE_TEST
    NativeFrame& TestFrame() { return frame_; }
    IDirect3DSurface8* TestTarget() { return target_; }
    IDirect3DSurface8* TestNativeTarget() { return frame_.Target(); }
    IDirect3DSurface8* TestDisplaySurface() { return frame_.TestOutputSurface(); }
    HWND TestWindow() const { return window_.hwnd; }
    unsigned TestNativePresents() const { return frame_.TestPresentCount(); }
    void TestSceneArm(int (__cdecl* asset)(const unsigned char*,unsigned,unsigned,const unsigned char*),void (__cdecl* submit)(const unsigned char*,unsigned)) {
        RECT r{};GetClientRect(window_.hwnd,&r);
        sceneCapture_.ArmTest(asset,submit,FitScaleArea(r.right,r.bottom,800,600));
    }
    unsigned TestSceneStatus() const {return sceneCapture_.TestStatus();}
    bool TestSpectatorCapture(bool whole) {return spectatorFrame_.Capture(real_,frame_.Target(),frame_.OutputArea(),whole);}
    const std::vector<uint32_t>& TestSpectatorPixels() const {return spectatorFrame_.Pixels();}
#endif
    HRESULT STDMETHODCALLTYPE BeginScene() noexcept override {
        dirtyCache_.Dirty();
#ifdef QQT_RENDER_TRACE
        ++traceBegins_;traceInScene_=true;
#endif
        HRESULT hr=frame_.Prepare();if(FAILED(hr))return hr;
        hr=real_->BeginScene();
        sceneOpen_=SUCCEEDED(hr);
        return hr;
    }
    HRESULT STDMETHODCALLTYPE EndScene() noexcept override {
#ifdef QQT_RENDER_TRACE
        traceInScene_=false;
#endif
        HRESULT hr=real_->EndScene();if(SUCCEEDED(hr))sceneOpen_=false;return hr;
    }
    HRESULT STDMETHODCALLTYPE DrawPrimitive(D3DPRIMITIVETYPE type,UINT start,UINT count) noexcept override {
        dirtyCache_.Dirty();
        QqtText::Sampling textSampling(real_,FractionalTextScale());
        sceneCapture_.Draw(real_,frame_,type,start,count);
#if defined(QQT_SCALE_TEST) && defined(QQT_SCALE_GEOMETRY_TRACE)
        TraceGfxPrimitive(real_,type,start,count);
#endif
        HRESULT hr=real_->DrawPrimitive(type,start,count);
#ifdef QQT_RENDER_TRACE
        ++traceDraws_;if(!traceInScene_)++traceOutside_;
        if(traceFrame_==300 && traceDraws_<=8) {
            DWORD fvf=0;real_->GetVertexShader(&fvf);
            D3DVIEWPORT8 view{};real_->GetViewport(&view);
            ScaleLog("login draw fvf=%lx hr=%lx viewport=%lu,%lu count=%u",fvf,hr,view.Width,view.Height,count);
        }
#endif
        return hr;
    }
    HRESULT STDMETHODCALLTYPE DrawIndexedPrimitive(D3DPRIMITIVETYPE type,UINT min,UINT num,UINT start,UINT count) noexcept override {
        dirtyCache_.Dirty();
        QqtText::Sampling textSampling(real_,FractionalTextScale());
        IDirect3DIndexBuffer8* buffer=nullptr;UINT base=0;BYTE* indices=nullptr;D3DINDEXBUFFER_DESC description{};
        unsigned entries=type==D3DPT_TRIANGLELIST?count*3:type==D3DPT_TRIANGLESTRIP || type==D3DPT_TRIANGLEFAN?count+2:type==D3DPT_LINELIST?count*2:type==D3DPT_LINESTRIP?count+1:count;
        if(sceneCapture_.Active() && SUCCEEDED(real_->GetIndices(&buffer,&base)) && buffer && SUCCEEDED(buffer->GetDesc(&description))) {
            unsigned width=description.Format==D3DFMT_INDEX16?2:4;
            if(entries<=8192 && uint64_t(start+entries)*width<=description.Size && SUCCEEDED(buffer->Lock(start*width,entries*width,&indices,(description.Usage&D3DUSAGE_WRITEONLY)?0:D3DLOCK_READONLY))) {
                // D3D8 indices are relative to base, not to MinIndex.
                sceneCapture_.Draw(real_,frame_,type,base,count,nullptr,0,indices,description.Format,min+num);
                buffer->Unlock();
            }
        }
        Drop(buffer);
#if defined(QQT_SCALE_TEST) && defined(QQT_SCALE_GEOMETRY_TRACE)
        TraceGfxIndexedPrimitive(real_,type,min,num,count);
#endif
#ifdef QQT_RENDER_TRACE
        ++traceOther_[0];
#endif
        return real_->DrawIndexedPrimitive(type,min,num,start,count);
    }
    HRESULT STDMETHODCALLTYPE DrawPrimitiveUP(D3DPRIMITIVETYPE type,UINT count,const void* data,UINT stride) noexcept override {
        dirtyCache_.Dirty();
        QqtText::Sampling textSampling(real_,FractionalTextScale());
        sceneCapture_.Draw(real_,frame_,type,0,count,data,stride);
#if defined(QQT_SCALE_TEST) && defined(QQT_SCALE_GEOMETRY_TRACE)
        TraceGfxPrimitive(real_,type,0,count,data,stride);
#endif
#ifdef QQT_RENDER_TRACE
        ++traceOther_[1];
#endif
        return real_->DrawPrimitiveUP(type,count,data,stride);
    }
    HRESULT STDMETHODCALLTYPE DrawIndexedPrimitiveUP(D3DPRIMITIVETYPE type,UINT min,UINT num,UINT count,const void* indices,D3DFORMAT format,const void* data,UINT stride) noexcept override {
        dirtyCache_.Dirty();
        QqtText::Sampling textSampling(real_,FractionalTextScale());
        sceneCapture_.Draw(real_,frame_,type,0,count,data,stride,indices,format,min+num);
#if defined(QQT_SCALE_TEST) && defined(QQT_SCALE_GEOMETRY_TRACE)
        TraceGfxPrimitive(real_,type,min,count,data,stride,num);
#endif
#ifdef QQT_RENDER_TRACE
        ++traceOther_[2];
#endif
        return real_->DrawIndexedPrimitiveUP(type,min,num,count,indices,format,data,stride);
    }
    HRESULT STDMETHODCALLTYPE CopyRects(IDirect3DSurface8* source,const RECT* r,UINT n,IDirect3DSurface8* dest,const POINT* p) noexcept override {
#ifdef QQT_RENDER_TRACE
        if(++traceCopies_<=12) {
            D3DSURFACE_DESC a{},b{};source->GetDesc(&a);dest->GetDesc(&b);
            ScaleLog("copy source=%ux%u dest=%ux%u rects=%u",a.Width,a.Height,b.Width,b.Height,n);
        }
#endif
        return dirtyCache_.Copy(source,r,n,dest,p,sceneOpen_);
    }
    HRESULT STDMETHODCALLTYPE SetTexture(DWORD stage,IDirect3DBaseTexture8* texture) noexcept override {
        return real_->SetTexture(stage,dirtyCache_.Texture(texture));
    }
    HRESULT STDMETHODCALLTYPE GetTexture(DWORD stage,IDirect3DBaseTexture8** texture) noexcept override {
        HRESULT hr=real_->GetTexture(stage,texture);
        if(SUCCEEDED(hr) && texture && *texture) {
            auto* original=dirtyCache_.Original(*texture);
            if(original!=*texture) { original->AddRef();(*texture)->Release();*texture=original; }
        }
        return hr;
    }
    HRESULT STDMETHODCALLTYPE Clear(DWORD n,const D3DRECT* r,DWORD f,D3DCOLOR c,float z,DWORD s) noexcept override {
        dirtyCache_.Dirty();
#ifdef QQT_RENDER_TRACE
        if(++traceClears_<=30)ScaleLog("clear rects=%lu flags=%lu color=%lx r=%ld,%ld,%ld,%ld active=%d",n,f,c,r?r[0].x1:0,r?r[0].y1:0,r?r[0].x2:0,r?r[0].y2:0,int(frame_.Active()));
#endif
        HRESULT hr=frame_.Prepare();if(FAILED(hr))return hr;
        // GFX redraws dirty 64px tiles. Restore artwork only within the tile
        // that was cleared, before its original controls and text are drawn.
        hr=frame_.Clear(n,r,f,c,z,s);
        if(SUCCEEDED(hr))sceneCapture_.Clear(real_,frame_,n,r,f,c,z);
        if(SUCCEEDED(hr) && frame_.Active() && (f&D3DCLEAR_TARGET)) {
            auto area=frame_.OutputArea();
            auto paint=[&](const D3DRECT& rect) {
                D3DRECT physical{area.x+MulDiv(rect.x1,area.width,window_.logicalWidth),
                    area.y+MulDiv(rect.y1,area.height,window_.logicalHeight),
                    area.x+MulDiv(rect.x2,area.width,window_.logicalWidth),
                    area.y+MulDiv(rect.y2,area.height,window_.logicalHeight)};
                return PaintLogin(physical);
            };
            if(n==0) {
                D3DVIEWPORT8 v{};hr=frame_.GetViewport(&v);
                if(SUCCEEDED(hr))hr=paint({LONG(v.X),LONG(v.Y),LONG(v.X+v.Width),LONG(v.Y+v.Height)});
            } else for(DWORD i=0;i<n && SUCCEEDED(hr);++i)hr=paint(r[i]);
        }
        if(FAILED(hr))ScaleLog("native clear/art failed hr=%08lx scene=%d",hr,int(sceneOpen_));
        return hr;
    }
    HRESULT STDMETHODCALLTYPE SetViewport(const D3DVIEWPORT8* v) noexcept override { return frame_.SetViewport(v); }
    HRESULT STDMETHODCALLTYPE GetViewport(D3DVIEWPORT8* v) noexcept override { return frame_.GetViewport(v); }
    HRESULT STDMETHODCALLTYPE GetRenderTarget(IDirect3DSurface8** s) noexcept override { return frame_.GetRenderTarget(s); }
    HRESULT STDMETHODCALLTYPE SetRenderTarget(IDirect3DSurface8* s,IDirect3DSurface8* z) noexcept override { return frame_.SetRenderTarget(s,z); }
    HRESULT STDMETHODCALLTYPE CreateStateBlock(D3DSTATEBLOCKTYPE t,DWORD* s) noexcept override { return frame_.CreateStateBlock(t,s); }
    HRESULT STDMETHODCALLTYPE BeginStateBlock() noexcept override { return frame_.BeginStateBlock(); }
    HRESULT STDMETHODCALLTYPE EndStateBlock(DWORD* s) noexcept override { return frame_.EndStateBlock(s); }
    HRESULT STDMETHODCALLTYPE CaptureStateBlock(DWORD s) noexcept override { return frame_.CaptureStateBlock(s); }
    HRESULT STDMETHODCALLTYPE ApplyStateBlock(DWORD s) noexcept override { return frame_.ApplyStateBlock(s); }
    HRESULT STDMETHODCALLTYPE DeleteStateBlock(DWORD s) noexcept override { return frame_.DeleteStateBlock(s); }
#include "device_forward.inl"
};

class Factory final : public IDirect3D8 {
    IDirect3D8* real_;
    LONG refs_ = 1;
public:
    explicit Factory(IDirect3D8* real) : real_(real) {}
    HRESULT STDMETHODCALLTYPE QueryInterface(REFIID iid, void** out) noexcept override {
        if (!out) return E_POINTER;
        if (iid == IID_IUnknown || iid == IID_IDirect3D8) { *out = static_cast<IDirect3D8*>(this); AddRef(); return S_OK; }
        *out = nullptr; return E_NOINTERFACE;
    }
    ULONG STDMETHODCALLTYPE AddRef() noexcept override { real_->AddRef(); return InterlockedIncrement(&refs_); }
    ULONG STDMETHODCALLTYPE Release() noexcept override {
        LONG refs = InterlockedDecrement(&refs_);
        real_->Release();
        if (!refs) delete this;
        return refs;
    }
    HRESULT STDMETHODCALLTYPE CreateDevice(UINT adapter, D3DDEVTYPE type, HWND focus, DWORD flags,
                                            D3DPRESENT_PARAMETERS* pp, IDirect3DDevice8** out) noexcept override {
        if (!pp || !out) return D3DERR_INVALIDCALL;
        IDirect3DDevice8* real = nullptr;
        HRESULT hr = real_->CreateDevice(adapter, type, focus, flags, pp, &real);
        if (FAILED(hr)) return hr;
        auto* wrapper = new (std::nothrow) Device(real, this, *pp, focus);
        if (!wrapper) { real->Release(); *out = nullptr; return E_OUTOFMEMORY; }
        QqtHD::nativeArtSize=[](IDirect3DDevice8* device) {
            return static_cast<Device*>(device)->window_.nativeArtSize.load(std::memory_order_relaxed);
        };
        QqtHD::stretchArtSize=[](IDirect3DDevice8* device) {
            return static_cast<Device*>(device)->window_.stretchArtSize.load(std::memory_order_relaxed);
        };
        QqtHD::protectRoomTab=[](IDirect3DDevice8* device,unsigned slot,const RECT& bounds){
            static_cast<Device*>(device)->frame_.ProtectRoomTab(slot,bounds);
        };
        QqtHD::fractionalMapScale=[](IDirect3DDevice8* device){return static_cast<Device*>(device)->FractionalTextLayout();};
        QqtHD::InstallConfigured();
        if(QqtDisplayOptions::EnabledAtStartup()) {
            QqtText::fractionalScale=[](IDirect3DDevice8* device){return static_cast<Device*>(device)->FractionalTextLayout();};
            QqtText::InstallConfigured();
#if !defined(QQT_SCALE_TEST) || !defined(QQT_FONT_SAMPLING_BASELINE)
            try { QqtFont::Install(); }
            catch(const std::bad_alloc&) { ScaleLog("font sampling unavailable; original renderer retained"); }
#endif
        }
        *out = wrapper;
        return hr;
    }
#include "factory_forward.inl"
};

extern "C" IDirect3D8* WINAPI QqtDirect3DCreate8(UINT version) {
    // An absolute system path avoids recursion and never downloads/replaces a driver.
    static HMODULE systemD3D = []() -> HMODULE {
        wchar_t path[MAX_PATH];
        UINT len = GetSystemDirectoryW(path, MAX_PATH);
        if (!len || len + 10 >= MAX_PATH) return nullptr;
        wcscat_s(path, L"\\d3d8.dll");
        return LoadLibraryW(path);
    }();
    if (!systemD3D) return nullptr;
    auto create = reinterpret_cast<IDirect3D8* (WINAPI*)(UINT)>(GetProcAddress(systemD3D, "Direct3DCreate8"));
    if (!create) return nullptr;
    auto* real = create(version);
    if (!real) return nullptr;
    InstallClientInputMapping();
    auto* wrapper = new (std::nothrow) Factory(real);
    if (!wrapper) real->Release();
    return wrapper;
}
