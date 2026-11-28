#pragma once
#include <vector>
#include <algorithm>
#include <cstdint>
#include <cstring>
#include <cmath>
#include "scene_replay.h"
#include "spectator_viewport.h"

// All GPU work stays on Present's thread. JPEG and networking run in the
// feature module's worker. At most one frame awaits encoding. Modern paired
// components fit the full 800x600 screen into the compatible 600x520 wire.
class SpectatorFrame {
    IDirect3DSurface8* readback_ = nullptr;
    D3DSURFACE_DESC readbackDesc_{};
    IDirect3DTexture8* view_ = nullptr;
    std::vector<uint32_t> pixels_;
    unsigned version_ = 0;
    // Dimensions belong to the last successfully uploaded viewer texture.
    int viewWidth_ = 0, viewHeight_ = 0;
    SceneReplay sceneReplay_;
public:
    ~SpectatorFrame() { Reset(); }
    void Reset() { sceneReplay_.Reset(); Drop(readback_); Drop(view_); version_ = 0; viewWidth_ = viewHeight_ = 0; }
    bool Capture(IDirect3DDevice8* device, IDirect3DSurface8* target, const ScaleArea& area, bool whole=false) {
        if (!target || area.width <= 0 || area.height <= 0) return false;
        D3DSURFACE_DESC desc{};
        if (FAILED(target->GetDesc(&desc)) || desc.MultiSampleType != D3DMULTISAMPLE_NONE) return false;
        if (desc.Format != D3DFMT_X8R8G8B8 && desc.Format != D3DFMT_A8R8G8B8 && desc.Format != D3DFMT_R5G6B5) return false;
        if (area.x < 0 || area.y < 0 || area.x + area.width > int(desc.Width) || area.y + area.height > int(desc.Height)) return false;
        if (!readback_ || desc.Width != readbackDesc_.Width || desc.Height != readbackDesc_.Height || desc.Format != readbackDesc_.Format) {
            Drop(readback_);
            if (FAILED(device->CreateImageSurface(desc.Width, desc.Height, desc.Format, &readback_))) return false;
            readbackDesc_ = desc;
        }
        if (FAILED(device->CopyRects(target, nullptr, 0, readback_, nullptr))) return false;
        D3DLOCKED_RECT bits{};
        if (FAILED(readback_->LockRect(&bits, nullptr, D3DLOCK_READONLY))) return false;
        pixels_.resize(600 * 520);
        for (int y = 0; y < 520; ++y) {
            if(whole && (y<35 || y>=485)) {std::fill(pixels_.begin()+y*600,pixels_.begin()+(y+1)*600,0xff000000u);continue;}
            const int sy = area.y + (whole?(2*(y-35)+1)*area.height/900:(2*(y+20)+1)*area.height/1200);
            const auto* row = static_cast<const unsigned char*>(bits.pBits) + sy * bits.Pitch;
            for (int x = 0; x < 600; ++x) {
                const int sx = area.x + (whole?(2*x+1)*area.width/1200:(2*(x+8)+1)*area.width/1600);
                uint32_t color = 0;
                if (desc.Format == D3DFMT_R5G6B5) {
                    uint16_t p = 0; std::memcpy(&p, row + sx * 2, 2);
                    color = (((p >> 11) * 255 / 31) << 16) | ((((p >> 5) & 63) * 255 / 63) << 8) | ((p & 31) * 255 / 31);
                } else std::memcpy(&color, row + sx * 4, 4);
                pixels_[y * 600 + x] = color | 0xff000000;
            }
        }
        readback_->UnlockRect(); return true;
    }
    void Present(IDirect3DDevice8* device, IDirect3DSurface8* target, const ScaleArea& area) {
        HMODULE module = GetModuleHandleW(L"qqtfeatures.pyd");
        if (!module) return;
        using Request = int (__cdecl*)();
        using Submit = void (__cdecl*)(const uint32_t*);
        using Read = int (__cdecl*)(uint32_t*, unsigned*);
        using ReadEx = int (__cdecl*)(uint32_t*, unsigned*, int*);
        auto request = reinterpret_cast<Request>(GetProcAddress(module, "QqtScreenRequest"));
        auto submit = reinterpret_cast<Submit>(GetProcAddress(module, "QqtScreenSubmit"));
        auto wholeSubmit = reinterpret_cast<Submit>(GetProcAddress(module, "QqtScreenSubmitFullView"));
        auto read = reinterpret_cast<Read>(GetProcAddress(module, "QqtScreenRead"));
        auto readEx = reinterpret_cast<ReadEx>(GetProcAddress(module, "QqtScreenReadEx"));
        if (request && submit && request() && Capture(device, target, area,wholeSubmit!=nullptr)) (wholeSubmit?wholeSubmit:submit)(pixels_.data());
        auto endFrame = reinterpret_cast<void (__cdecl*)()>(GetProcAddress(module, "QqtScreenEndFrame"));
        if (endFrame) endFrame();
        if(sceneReplay_.Present(device,area)) {Drop(view_);version_=0;viewWidth_=viewHeight_=0;return;}
        if (!read && !readEx) return;
        pixels_.resize(600 * 520);
        // The optional paired export returns frame pixels and content
        // bounds under the same lock. Old peers keep their entire crop.
        int bounds[]{0, 0, 600, 520};
        int result = readEx ? readEx(pixels_.data(), &version_, bounds) : read(pixels_.data(), &version_);
        const auto content = QqtSpectatorViewport::CheckedContent(bounds);
        if (!result) { Drop(view_); version_ = 0; viewWidth_ = viewHeight_ = 0; return; }
        if (!view_) {
            if (FAILED(device->CreateTexture(1024, 1024, 1, 0, D3DFMT_A8R8G8B8, D3DPOOL_MANAGED, &view_))) { version_ = 0; return; }
            result = 2;
        }
        if (result == 2) {
            D3DLOCKED_RECT bits{};
            if (FAILED(view_->LockRect(0, &bits, nullptr, 0))) { version_ = 0; return; }
            // Keep only this frame's trusted content at texture origin. The
            // one-pixel duplicated right/bottom border prevents LINEAR from
            // sampling padding or the full-view wire canvas's black bars.
            for (int y = 0; y < content.height; ++y) {
                auto* row = static_cast<unsigned char*>(bits.pBits) + y * bits.Pitch;
                std::memcpy(row, pixels_.data() + (content.y + y) * 600 + content.x,
                            size_t(content.width) * 4);
                std::memcpy(row + content.width * 4, row + (content.width - 1) * 4, 4);
            }
            std::memcpy(static_cast<unsigned char*>(bits.pBits) + content.height * bits.Pitch,
                        static_cast<unsigned char*>(bits.pBits) + (content.height - 1) * bits.Pitch,
                        size_t(content.width + 1) * 4);
            if (FAILED(view_->UnlockRect(0))) { version_ = 0; return; }
            viewWidth_ = content.width; viewHeight_ = content.height;
        }
        if (viewWidth_ <= 0 || viewHeight_ <= 0) return;
        const auto view = QqtSpectatorViewport::Fit(area.x, area.y, area.width, area.height,
                                                   viewWidth_, viewHeight_);
        // Preserve exact source pixels at unit scale; all other interpolation
        // remains fixed-function GPU work, never a CPU resample on Present.
        const bool unitScale = std::abs(view.right - view.left - viewWidth_) < .0001f &&
                               std::abs(view.bottom - view.top - viewHeight_) < .0001f;
        const DWORD filter = unitScale ? D3DTEXF_POINT : D3DTEXF_LINEAR;
        DWORD state = 0;
        if (FAILED(device->CreateStateBlock(D3DSBT_ALL, &state))) return;
        device->SetPixelShader(0); device->SetVertexShader(D3DFVF_XYZRHW | D3DFVF_TEX1);
        device->SetTexture(0, view_);
        device->SetRenderState(D3DRS_ZENABLE, FALSE); device->SetRenderState(D3DRS_ZWRITEENABLE, FALSE);
        device->SetRenderState(D3DRS_STENCILENABLE, FALSE); device->SetRenderState(D3DRS_ALPHATESTENABLE, FALSE);
        device->SetRenderState(D3DRS_ALPHABLENDENABLE, FALSE); device->SetRenderState(D3DRS_FOGENABLE, FALSE);
        device->SetRenderState(D3DRS_LIGHTING, FALSE); device->SetRenderState(D3DRS_CULLMODE, D3DCULL_NONE);
        device->SetRenderState(D3DRS_COLORWRITEENABLE, 15);
        device->SetTextureStageState(0, D3DTSS_COLOROP, D3DTOP_SELECTARG1);
        device->SetTextureStageState(0, D3DTSS_COLORARG1, D3DTA_TEXTURE);
        device->SetTextureStageState(0, D3DTSS_ALPHAOP, D3DTOP_DISABLE);
        device->SetTextureStageState(0, D3DTSS_TEXCOORDINDEX, 0);
        device->SetTextureStageState(0, D3DTSS_TEXTURETRANSFORMFLAGS, D3DTTFF_DISABLE);
        const HRESULT minimum = device->SetTextureStageState(0, D3DTSS_MINFILTER, filter);
        const HRESULT magnification = device->SetTextureStageState(0, D3DTSS_MAGFILTER, filter);
        const HRESULT mipmap = device->SetTextureStageState(0, D3DTSS_MIPFILTER, D3DTEXF_NONE);
        const HRESULT addressU = device->SetTextureStageState(0, D3DTSS_ADDRESSU, D3DTADDRESS_CLAMP);
        const HRESULT addressV = device->SetTextureStageState(0, D3DTSS_ADDRESSV, D3DTADDRESS_CLAMP);
        if (FAILED(minimum) || FAILED(magnification) || FAILED(mipmap) ||
            FAILED(addressU) || FAILED(addressV)) {
            device->SetTextureStageState(0, D3DTSS_MINFILTER, D3DTEXF_POINT);
            device->SetTextureStageState(0, D3DTSS_MAGFILTER, D3DTEXF_POINT);
        }
        device->SetTextureStageState(1, D3DTSS_COLOROP, D3DTOP_DISABLE);
        if (SUCCEEDED(device->BeginScene())) {
            struct Vertex { float x, y, z, rhw, u, v; };
            const float left = view.left - .5f, top = view.top - .5f;
            const float right = view.right - .5f, bottom = view.bottom - .5f;
            const float u0 = 0, v0 = 0;
            const float u1 = viewWidth_ / 1024.0f;
            const float v1 = viewHeight_ / 1024.0f;
            Vertex vertices[]{{left,top,0,1,u0,v0},{right,top,0,1,u1,v0},
                              {left,bottom,0,1,u0,v1},{right,bottom,0,1,u1,v1}};
            device->DrawPrimitiveUP(D3DPT_TRIANGLESTRIP, 2, vertices, sizeof(Vertex));
            device->EndScene();
        }
        device->ApplyStateBlock(state); device->DeleteStateBlock(state);
    }
#ifdef QQT_SCALE_TEST
    const std::vector<uint32_t>& Pixels() const { return pixels_; }
#endif
};
