#pragma once
#include "native_size_clarity_policy.h"

// Presentation-only unsharp mask. The retained game image is restored after
// Present, so dirty rectangles never sharpen an already filtered frame.
class FrameClarity {
    IDirect3DDevice8* device_ = nullptr;
    IDirect3DTexture8* texture_ = nullptr;
    IDirect3DSurface8* copy_ = nullptr;
    DWORD shader_ = 0;
    UINT width_ = 0, height_ = 0, tw_ = 0, th_ = 0;
    D3DFORMAT format_ = D3DFMT_UNKNOWN;
    bool unsupported_ = false;
#ifdef QQT_SCALE_TEST
    unsigned bypasses_ = 0, filtered_ = 0;
#endif
public:
    ~FrameClarity() { Reset(); }
    void Reset() {
        Drop(copy_); Drop(texture_);
        if (shader_ && device_) device_->DeletePixelShader(shader_);
        shader_ = 0; device_ = nullptr; width_ = height_ = 0; unsupported_ = false;
    }
#ifdef QQT_SCALE_TEST
    unsigned TestBypasses() const { return bypasses_; }
    unsigned TestFiltered() const { return filtered_; }
#endif
    template<class PresentFn>
    HRESULT Present(IDirect3DDevice8* device, IDirect3DSurface8* source, PresentFn present,
                    ScaleArea area = {0,0,0,0}, FrameClarityOutput output = {}) {
        if (!source || unsupported_) return present();
        D3DSURFACE_DESC desc{};
        if (FAILED(source->GetDesc(&desc)) || desc.MultiSampleType != D3DMULTISAMPLE_NONE) return present();
        if (desc.Width < 3 || desc.Height < 3) return present();
        if (area.width <= 0 || area.height <= 0) area = {0,0,int(desc.Width),int(desc.Height)};
        // Native-size output already rasterized at its final pixel grid.
        // Keep HD textures, fonts and all draw calls; omit only this optional
        // full-frame sharpen/copy/restore pass. Large/unknown output is intact.
        if (NativeSizeClarityBypass(output, desc.Width, desc.Height, area)) {
#ifdef QQT_SCALE_TEST
            ++bypasses_;
#endif
            return present();
        }
        device_ = device;
        if (!shader_) {
            // ps.1.1: center * 1.1875 - (three equilateral neighbour samples) * .0625.
            // Balanced offsets preserve flat colours and avoid a directional shift.
            constexpr DWORD dst = 0x80000000u | D3DSP_WRITEMASK_ALL;
            constexpr DWORD src = 0x80000000u | D3DSP_NOSWIZZLE;
            const DWORD code[] = {
                D3DPS_VERSION(1,1),
                D3DSIO_TEX, dst | D3DSPR_TEXTURE,
                D3DSIO_TEX, dst | D3DSPR_TEXTURE | 1,
                D3DSIO_TEX, dst | D3DSPR_TEXTURE | 2,
                D3DSIO_TEX, dst | D3DSPR_TEXTURE | 3,
                D3DSIO_MUL, dst, src | D3DSPR_TEXTURE | 1, src | D3DSPR_CONST | 1,
                D3DSIO_MAD, dst, src | D3DSPR_TEXTURE | 2, src | D3DSPR_CONST | 1, src,
                D3DSIO_MAD, dst, src | D3DSPR_TEXTURE | 3, src | D3DSPR_CONST | 1, src,
                D3DSIO_MAD, dst, src | D3DSPR_TEXTURE, src | D3DSPR_CONST, src | D3DSPSM_NEG,
                D3DSIO_ADD, dst, src, src | D3DSPR_TEXTURE,
                D3DSIO_MOV, 0x80080000u, src | D3DSPR_TEXTURE,
                D3DSIO_END
            };
            if (FAILED(device->CreatePixelShader(code, &shader_))) {
                unsupported_ = true; ScaleLog("frame clarity unavailable; original presentation retained"); return present();
            }
        }
        if (!texture_ || width_ != desc.Width || height_ != desc.Height || format_ != desc.Format) {
            Drop(copy_); Drop(texture_);
            width_ = desc.Width; height_ = desc.Height; format_ = desc.Format;
            tw_ = th_ = 1;
            while (tw_ < width_) tw_ *= 2;
            while (th_ < height_) th_ *= 2;
            if (FAILED(device->CreateTexture(tw_, th_, 1, D3DUSAGE_RENDERTARGET, format_, D3DPOOL_DEFAULT, &texture_)) ||
                FAILED(texture_->GetSurfaceLevel(0, &copy_))) { Drop(texture_); return present(); }
        }
        RECT rect{0,0,LONG(width_),LONG(height_)}; POINT origin{0,0};
        if (FAILED(device->CopyRects(source, &rect, 1, copy_, &origin))) return present();
        DWORD state = 0; IDirect3DSurface8* target = nullptr; IDirect3DSurface8* depth = nullptr;
        D3DVIEWPORT8 viewport{};
        if (FAILED(device->CreateStateBlock(D3DSBT_ALL, &state))) return present();
        device->GetRenderTarget(&target); device->GetDepthStencilSurface(&depth); device->GetViewport(&viewport);
        HRESULT hr = device->SetRenderTarget(source, nullptr);
        D3DVIEWPORT8 full{0,0,width_,height_,0,1};
        if (SUCCEEDED(hr)) hr = device->SetViewport(&full);
        device->SetPixelShader(shader_);
        device->SetVertexShader(D3DFVF_XYZRHW | D3DFVF_TEX4);
        const float constants[8] = {.1875f,.1875f,.1875f,.1875f,.0625f,.0625f,.0625f,.0625f};
        device->SetPixelShaderConstant(0, constants, 2);
        for (DWORD stage=0; stage<4; ++stage) {
            device->SetTexture(stage, texture_);
            device->SetTextureStageState(stage,D3DTSS_TEXCOORDINDEX,stage);
            device->SetTextureStageState(stage,D3DTSS_TEXTURETRANSFORMFLAGS,D3DTTFF_DISABLE);
            device->SetTextureStageState(stage,D3DTSS_MINFILTER,D3DTEXF_LINEAR);
            device->SetTextureStageState(stage,D3DTSS_MAGFILTER,D3DTEXF_LINEAR);
            device->SetTextureStageState(stage,D3DTSS_MIPFILTER,D3DTEXF_NONE);
            device->SetTextureStageState(stage,D3DTSS_ADDRESSU,D3DTADDRESS_CLAMP);
            device->SetTextureStageState(stage,D3DTSS_ADDRESSV,D3DTADDRESS_CLAMP);
        }
        for (auto setting : {D3DRS_ZENABLE,D3DRS_ZWRITEENABLE,D3DRS_STENCILENABLE,D3DRS_ALPHATESTENABLE,
                             D3DRS_ALPHABLENDENABLE,D3DRS_FOGENABLE,D3DRS_LIGHTING}) device->SetRenderState(setting,FALSE);
        device->SetRenderState(D3DRS_CULLMODE,D3DCULL_NONE);
        device->SetRenderState(D3DRS_COLORWRITEENABLE,15);
        device->SetRenderState(D3DRS_FILLMODE,D3DFILL_SOLID);
        struct Vertex { float x,y,z,rhw,uv[8]; } vertices[4]{};
        const float offsets[4][2] = {{0,0},{0,-1},{.8660254f,.5f},{-.8660254f,.5f}};
        for (int i=0;i<4;++i) {
            // Preserve letterbox bars and the outside pixel; never sample NPOT padding.
            float x=float(area.x+((i&1)?area.width-1:1)), y=float(area.y+((i&2)?area.height-1:1));
            vertices[i].x=x-.5f; vertices[i].y=y-.5f; vertices[i].rhw=1;
            for (int j=0;j<4;++j) { vertices[i].uv[j*2]=(x+offsets[j][0])/tw_; vertices[i].uv[j*2+1]=(y+offsets[j][1])/th_; }
        }
        if (SUCCEEDED(hr)) hr=device->BeginScene();
        if (SUCCEEDED(hr)) { hr=device->DrawPrimitiveUP(D3DPT_TRIANGLESTRIP,2,vertices,sizeof(Vertex)); device->EndScene(); }
        device->SetRenderTarget(target,depth); device->ApplyStateBlock(state); device->SetViewport(&viewport);
        device->DeleteStateBlock(state); Drop(depth); Drop(target);
        if (FAILED(hr)) device->CopyRects(copy_, &rect, 1, source, &origin);
#ifdef QQT_SCALE_TEST
        if (SUCCEEDED(hr)) ++filtered_;
#endif
        HRESULT result=present();
        // Restore even when Present reports device loss; Reset will release resources.
        HRESULT restore=device->CopyRects(copy_, &rect, 1, source, &origin);
        return FAILED(result)?result:restore;
    }
};
