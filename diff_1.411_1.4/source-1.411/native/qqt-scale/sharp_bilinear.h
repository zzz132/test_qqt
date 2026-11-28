#pragma once
#include "sharp_bilinear_axis.h"
#include <algorithm>
#include <limits>
#include <vector>

// A presentation-only resolve. A logical pixel covers the same area at every
// subpixel phase. Render HD art on an integer grid first, then integrate each
// output pixel there. Original art matches sharp bilinear; genuine HD details
// inside the logical pixel survive. Both passes run on the existing D3D8 GPU.
namespace QqtSharp {
inline bool Fractional(ScaleArea fit, UINT logicalW, UINT logicalH) {
    if (!logicalW || !logicalH || fit.width < int(logicalW) || fit.height < int(logicalH)) return false;
    return (UINT(fit.width) % logicalW) != 0 || (UINT(fit.height) % logicalH) != 0;
}
struct Texture {
    IDirect3DTexture8* texture = nullptr;
    IDirect3DSurface8* surface = nullptr;
    UINT width = 0, height = 0;
    void Reset() { Drop(surface); Drop(texture); width = height = 0; }
    bool Create(IDirect3DDevice8* device, UINT w, UINT h, D3DFORMAT format) {
        D3DCAPS8 caps{};
        if (!w || !h || FAILED(device->GetDeviceCaps(&caps))) return false;
        const auto nextPower = [](UINT n) { UINT p = 1; while (p < n && p < 0x80000000u) p *= 2; return p; };
        const bool square = (caps.TextureCaps & D3DPTEXTURECAPS_SQUAREONLY) != 0;
        if (square) w = h = std::max(w,h);
        UINT tw = w, th = h;
        if ((caps.TextureCaps & D3DPTEXTURECAPS_POW2) && !(caps.TextureCaps & D3DPTEXTURECAPS_NONPOW2CONDITIONAL)) {
            tw = nextPower(w); th = nextPower(h);
        }
        if (tw > caps.MaxTextureWidth || th > caps.MaxTextureHeight) return false;
        HRESULT hr = device->CreateTexture(tw, th, 1, D3DUSAGE_RENDERTARGET, format, D3DPOOL_DEFAULT, &texture);
        if (FAILED(hr) && (tw != nextPower(tw) || th != nextPower(th))) {
            tw = nextPower(tw); th = nextPower(th);
            if (tw <= caps.MaxTextureWidth && th <= caps.MaxTextureHeight)
                hr = device->CreateTexture(tw,th,1,D3DUSAGE_RENDERTARGET,format,D3DPOOL_DEFAULT,&texture);
        }
        if (FAILED(hr) || FAILED(texture->GetSurfaceLevel(0,&surface))) { Reset(); return false; }
        width = tw; height = th;
        return true;
    }
};
class Filter {
    struct Vertex { float x,y,z,rhw,u0,v0,u1,v1; };
    Texture input_, middle_;
    std::vector<Vertex> columns_, rows_;
    UINT sourceW_ = 0, sourceH_ = 0;
    ScaleArea fit_{};
    D3DFORMAT format_ = D3DFMT_UNKNOWN;

    static void Axis(std::vector<Vertex>& vertices, bool horizontal, UINT source, UINT count,
                     UINT cross, const Texture& tex, float x, float y) {
        // D3D8 XYZRHW uses integer pixel centres. The half-pixel end pairs cover
        // the outermost samples as well. Geometry is reused until the next resize.
        vertices.clear(); vertices.reserve(2*(size_t(count)+2));
        for (int i = -1; i <= int(count); ++i) {
            const UINT pixel = i < 0 ? 0u : std::min(UINT(i),count-1);
            const float coord = i < 0 ? -0.5f : i == int(count) ? float(count)-0.5f : float(i);
            const auto pair = AxisSamples(pixel,source,count);
            if (horizontal) {
                float a=pair.first/tex.width, b=pair.second/tex.width, end=float(cross)/tex.height;
                vertices.push_back({x+coord,y-.5f,0,1,a,0,b,0});
                vertices.push_back({x+coord,y+cross-.5f,0,1,a,end,b,end});
            } else {
                float a=pair.first/tex.height, b=pair.second/tex.height, end=float(cross)/tex.width;
                vertices.push_back({x-.5f,y+coord,0,1,0,a,0,b});
                vertices.push_back({x+cross-.5f,y+coord,0,1,end,a,end,b});
            }
        }
    }

    static HRESULT Configure(IDirect3DDevice8* d) {
        HRESULT hr=d->SetPixelShader(0);
        if (SUCCEEDED(hr)) hr=d->SetVertexShader(D3DFVF_XYZRHW|D3DFVF_TEX2);
        auto rs=[&](D3DRENDERSTATETYPE k,DWORD v){if(SUCCEEDED(hr))hr=d->SetRenderState(k,v);};
        rs(D3DRS_ZENABLE,FALSE); rs(D3DRS_ZWRITEENABLE,FALSE); rs(D3DRS_STENCILENABLE,FALSE);
        rs(D3DRS_ALPHATESTENABLE,FALSE); rs(D3DRS_ALPHABLENDENABLE,FALSE); rs(D3DRS_FOGENABLE,FALSE);
        rs(D3DRS_LIGHTING,FALSE); rs(D3DRS_CLIPPING,FALSE); rs(D3DRS_CLIPPLANEENABLE,0);
        rs(D3DRS_FILLMODE,D3DFILL_SOLID); rs(D3DRS_CULLMODE,D3DCULL_NONE); rs(D3DRS_COLORWRITEENABLE,15);
        rs(D3DRS_WRAP0,0); rs(D3DRS_WRAP1,0); rs(D3DRS_DITHERENABLE,FALSE);
        rs(D3DRS_TEXTUREFACTOR,0x80808080u);
        auto ts=[&](DWORD stage,D3DTEXTURESTAGESTATETYPE k,DWORD v){if(SUCCEEDED(hr))hr=d->SetTextureStageState(stage,k,v);};
        for (DWORD s=0;s<2;++s) {
            ts(s,D3DTSS_TEXCOORDINDEX,s); ts(s,D3DTSS_TEXTURETRANSFORMFLAGS,D3DTTFF_DISABLE);
            ts(s,D3DTSS_ADDRESSU,D3DTADDRESS_CLAMP); ts(s,D3DTSS_ADDRESSV,D3DTADDRESS_CLAMP);
            ts(s,D3DTSS_MAGFILTER,D3DTEXF_LINEAR); ts(s,D3DTSS_MINFILTER,D3DTEXF_LINEAR);
            ts(s,D3DTSS_MIPFILTER,D3DTEXF_NONE); ts(s,D3DTSS_RESULTARG,D3DTA_CURRENT);
            ts(s,D3DTSS_COLORARG1,D3DTA_TEXTURE); ts(s,D3DTSS_COLORARG2,D3DTA_CURRENT);
            ts(s,D3DTSS_ALPHAARG1,D3DTA_TEXTURE); ts(s,D3DTSS_ALPHAARG2,D3DTA_CURRENT);
            ts(s,D3DTSS_COLOROP,s?D3DTOP_BLENDFACTORALPHA:D3DTOP_SELECTARG1);
            ts(s,D3DTSS_ALPHAOP,s?D3DTOP_BLENDFACTORALPHA:D3DTOP_SELECTARG1);
        }
        ts(2,D3DTSS_COLOROP,D3DTOP_DISABLE);ts(2,D3DTSS_ALPHAOP,D3DTOP_DISABLE);
        return hr;
    }
    static HRESULT Pass(IDirect3DDevice8* d, IDirect3DSurface8* out, IDirect3DTexture8* in,
                        const std::vector<Vertex>& mesh, bool bars) {
        HRESULT hr=d->SetTexture(0,nullptr);
        if (SUCCEEDED(hr)) hr=d->SetTexture(1,nullptr);
        if (SUCCEEDED(hr)) hr=d->SetRenderTarget(out,nullptr);
        D3DSURFACE_DESC desc{};
        if (SUCCEEDED(hr)) hr=out->GetDesc(&desc);
        const D3DVIEWPORT8 view{0,0,desc.Width,desc.Height,0,1};
        if (SUCCEEDED(hr)) hr=d->SetViewport(&view);
        if (bars && SUCCEEDED(hr)) hr=d->Clear(0,nullptr,D3DCLEAR_TARGET,0xff000000,1,0);
        if (SUCCEEDED(hr)) hr=d->SetTexture(0,in);
        if (SUCCEEDED(hr)) hr=d->SetTexture(1,in);
        if (SUCCEEDED(hr)) hr=d->DrawPrimitiveUP(D3DPT_TRIANGLESTRIP,UINT(mesh.size()-2),mesh.data(),sizeof(Vertex));
        return hr;
    }

public:
    Filter()=default;
    Filter(const Filter&)=delete;
    Filter& operator=(const Filter&)=delete;
    ~Filter(){Reset();}
    void Reset(){input_.Reset();middle_.Reset();columns_.clear();rows_.clear();sourceW_=sourceH_=0;fit_={};format_=D3DFMT_UNKNOWN;}
    IDirect3DSurface8* Source() const { return input_.surface; }
    bool Prepare(IDirect3DDevice8* d,D3DFORMAT fmt,UINT sourceW,UINT sourceH,ScaleArea dest) {
        if (input_.surface && sourceW_==sourceW && sourceH_==sourceH && format_==fmt &&
            fit_.x==dest.x && fit_.y==dest.y && fit_.width==dest.width && fit_.height==dest.height) return true;
        Reset();
        if (!sourceW || !sourceH || dest.width<=0 || dest.height<=0 ||
            uint64_t(sourceW)>2ull*unsigned(dest.width) || uint64_t(sourceH)>2ull*unsigned(dest.height)) return false;
        D3DCAPS8 caps{};
        if (FAILED(d->GetDeviceCaps(&caps)) || caps.MaxSimultaneousTextures<2 || caps.MaxTextureBlendStages<2 ||
            !(caps.TextureOpCaps&D3DTEXOPCAPS_BLENDFACTORALPHA)) return false;
        if (!input_.Create(d,sourceW,sourceH,fmt) ||
            (!middle_.Create(d,UINT(dest.width),sourceH,D3DFMT_A8R8G8B8) && !middle_.Create(d,UINT(dest.width),sourceH,fmt))) {
            Reset();return false;
        }
        try {
            Axis(columns_,true,sourceW,UINT(dest.width),sourceH,input_,0,0);
            Axis(rows_,false,sourceH,UINT(dest.height),UINT(dest.width),middle_,float(dest.x),float(dest.y));
        } catch (const std::bad_alloc&) {Reset();return false;}
        sourceW_=sourceW;sourceH_=sourceH;format_=fmt;fit_=dest;
        return true;
    }
    HRESULT Resolve(IDirect3DDevice8* d,IDirect3DSurface8* out) {
        if (!Source() || !out) return D3DERR_INVALIDCALL;
        IDirect3DSurface8 *saved=nullptr,*depth=nullptr;
        D3DVIEWPORT8 viewport{};DWORD state=0;
        HRESULT hr=d->GetRenderTarget(&saved);
        if (FAILED(hr)) return hr;
        const HRESULT z=d->GetDepthStencilSurface(&depth);
        if (FAILED(z) && z!=D3DERR_NOTFOUND) {Drop(saved);return z;}
        hr=d->GetViewport(&viewport);
        if (SUCCEEDED(hr)) hr=d->CreateStateBlock(D3DSBT_ALL,&state);
        if (FAILED(hr)) {Drop(saved);Drop(depth);return hr;}
        hr=Configure(d);
        bool began=false;
        if (SUCCEEDED(hr)) {hr=d->BeginScene();began=SUCCEEDED(hr);}
        if (SUCCEEDED(hr)) hr=Pass(d,middle_.surface,input_.texture,columns_,false);
        D3DSURFACE_DESC desc{};
        if (SUCCEEDED(hr)) hr=out->GetDesc(&desc);
        if (SUCCEEDED(hr)) hr=Pass(d,out,middle_.texture,rows_,UINT(fit_.width)!=desc.Width || UINT(fit_.height)!=desc.Height);
        if (began) {const HRESULT end=d->EndScene();if(SUCCEEDED(hr))hr=end;}
        // Unbind sampled targets before reattaching the original target.
        d->SetTexture(0,nullptr);d->SetTexture(1,nullptr);
        const HRESULT rt=d->SetRenderTarget(saved,depth), st=d->ApplyStateBlock(state), vp=d->SetViewport(&viewport);
        d->DeleteStateBlock(state);Drop(depth);Drop(saved);
        return FAILED(rt)?rt:FAILED(st)?st:FAILED(vp)?vp:hr;
    }
};
}
