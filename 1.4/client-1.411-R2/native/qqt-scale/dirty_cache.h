#pragma once
#include <memory>
#include <functional>

// GFX saves/restores framebuffer tiles through CopyRects. Preserve that API's
// logical surfaces, while retaining a higher-resolution copy for restoration
// and for tiles subsequently drawn as textures. Otherwise it caches the stale
// logical backbuffer, which was never drawn by NativeFrame.
class DirtyCache {
    struct Image {
        IDirect3DTexture8* texture=nullptr;
        IDirect3DSurface8* surface=nullptr;
        UINT width=0,height=0;
        D3DFORMAT format=D3DFMT_UNKNOWN;
        ~Image() { Drop(surface);Drop(texture); }
    };
    struct Tile {
        IDirect3DSurface8* original=nullptr;
        IDirect3DTexture8* originalTexture=nullptr;
        Image image;
        ~Tile() { Drop(originalTexture);Drop(original); }
    };
    IDirect3DDevice8* device_;
    NativeFrame& frame_;
    ScaleWindow& window_;
    Image nativeSnapshot_,logicalResolve_,upload_;
    std::map<IDirect3DSurface8*,std::unique_ptr<Tile>> tiles_;
    bool dirty_=true;
    size_t tileBytes_=0;
    unsigned captures_=0,restores_=0;
    std::function<void(D3DPRIMITIVETYPE,unsigned,const void*,unsigned)> observer_;

    HRESULT Allocate(Image& image,UINT width,UINT height,D3DFORMAT format,bool render) {
        UINT tw=1,th=1;
        while(tw<width)tw*=2;
        while(th<height)th*=2;
        if(image.texture && image.width==tw && image.height==th && image.format==format)return S_OK;
        Drop(image.surface);Drop(image.texture);
        HRESULT hr=device_->CreateTexture(tw,th,1,render?D3DUSAGE_RENDERTARGET:0,format,D3DPOOL_DEFAULT,&image.texture);
        if(SUCCEEDED(hr))hr=image.texture->GetSurfaceLevel(0,&image.surface);
        if(FAILED(hr)) { Drop(image.surface);Drop(image.texture);return hr; }
        image.width=tw;image.height=th;image.format=format;return S_OK;
    }
    HRESULT Snapshot(IDirect3DSurface8* source,Image& image) {
        D3DSURFACE_DESC desc{};
        HRESULT hr=source->GetDesc(&desc);
        if(SUCCEEDED(hr))hr=Allocate(image,desc.Width,desc.Height,desc.Format,false);
        RECT rect{0,0,LONG(desc.Width),LONG(desc.Height)};POINT origin{};
        if(SUCCEEDED(hr))hr=device_->CopyRects(source,&rect,1,image.surface,&origin);
        return hr;
    }
    HRESULT Blit(const Image& source,const RECT& from,IDirect3DSurface8* target,const RECT& to,bool sceneOpen) {
        IDirect3DSurface8 *saved=nullptr,*depth=nullptr;DWORD state=0;
        D3DVIEWPORT8 view{};D3DSURFACE_DESC desc{};
        HRESULT hr=device_->GetRenderTarget(&saved);
        if(FAILED(hr))return hr;
        HRESULT z=device_->GetDepthStencilSurface(&depth);
        if(FAILED(z) && z!=D3DERR_NOTFOUND) { Drop(saved);return z; }
        hr=device_->GetViewport(&view);
        if(SUCCEEDED(hr))hr=device_->CreateStateBlock(D3DSBT_ALL,&state);
        if(FAILED(hr)) { Drop(saved);Drop(depth);return hr; }
        hr=target->GetDesc(&desc);
        if(SUCCEEDED(hr))hr=device_->SetRenderTarget(target,nullptr);
        D3DVIEWPORT8 viewport{0,0,desc.Width,desc.Height,0,1};
        if(SUCCEEDED(hr))hr=device_->SetViewport(&viewport);
        auto rs=[&](D3DRENDERSTATETYPE key,DWORD value) { if(SUCCEEDED(hr))hr=device_->SetRenderState(key,value); };
        auto ts=[&](DWORD stage,D3DTEXTURESTAGESTATETYPE key,DWORD value) { if(SUCCEEDED(hr))hr=device_->SetTextureStageState(stage,key,value); };
        rs(D3DRS_ZENABLE,FALSE);rs(D3DRS_ZWRITEENABLE,FALSE);rs(D3DRS_STENCILENABLE,FALSE);
        rs(D3DRS_ALPHATESTENABLE,FALSE);rs(D3DRS_ALPHABLENDENABLE,FALSE);rs(D3DRS_FOGENABLE,FALSE);
        rs(D3DRS_LIGHTING,FALSE);rs(D3DRS_CULLMODE,D3DCULL_NONE);rs(D3DRS_CLIPPING,FALSE);
        rs(D3DRS_CLIPPLANEENABLE,0);rs(D3DRS_FILLMODE,D3DFILL_SOLID);rs(D3DRS_COLORWRITEENABLE,15);
        ts(0,D3DTSS_COLOROP,D3DTOP_SELECTARG1);ts(0,D3DTSS_COLORARG1,D3DTA_TEXTURE);
        ts(0,D3DTSS_ALPHAOP,D3DTOP_SELECTARG1);ts(0,D3DTSS_ALPHAARG1,D3DTA_TEXTURE);
        ts(0,D3DTSS_TEXCOORDINDEX,0);ts(0,D3DTSS_TEXTURETRANSFORMFLAGS,D3DTTFF_DISABLE);
        ts(0,D3DTSS_ADDRESSU,D3DTADDRESS_CLAMP);ts(0,D3DTSS_ADDRESSV,D3DTADDRESS_CLAMP);
        ts(0,D3DTSS_MAGFILTER,D3DTEXF_LINEAR);ts(0,D3DTSS_MINFILTER,D3DTEXF_LINEAR);
        ts(0,D3DTSS_MIPFILTER,D3DTEXF_NONE);ts(1,D3DTSS_COLOROP,D3DTOP_DISABLE);
        if(SUCCEEDED(hr))hr=device_->SetPixelShader(0);
        if(SUCCEEDED(hr))hr=device_->SetVertexShader(D3DFVF_XYZRHW|D3DFVF_TEX1);
        if(SUCCEEDED(hr))hr=device_->SetTexture(0,source.texture);
        bool began=false;
        if(SUCCEEDED(hr) && !sceneOpen) { hr=device_->BeginScene();began=SUCCEEDED(hr); }
        if(SUCCEEDED(hr)) {
            struct Vertex { float x,y,z,rhw,u,v; };
            float l=float(to.left)-.5f,t=float(to.top)-.5f,r=float(to.right)-.5f,b=float(to.bottom)-.5f;
            float u1=float(from.left)/source.width,v1=float(from.top)/source.height;
            float u2=float(from.right)/source.width,v2=float(from.bottom)/source.height;
            Vertex q[]={{l,t,0,1,u1,v1},{r,t,0,1,u2,v1},{l,b,0,1,u1,v2},{r,b,0,1,u2,v2}};
            if(observer_)observer_(D3DPT_TRIANGLESTRIP,2,q,sizeof(Vertex));
            hr=device_->DrawPrimitiveUP(D3DPT_TRIANGLESTRIP,2,q,sizeof(Vertex));
        }
        if(began) { HRESULT end=device_->EndScene();if(SUCCEEDED(hr))hr=end; }
        HRESULT rt=device_->SetRenderTarget(saved,depth);
        HRESULT st=device_->ApplyStateBlock(state);
        HRESULT vp=device_->SetViewport(&view);
        device_->DeleteStateBlock(state);Drop(depth);Drop(saved);
        if(FAILED(rt))return rt;
        if(FAILED(st))return st;
        if(FAILED(vp))return vp;
        return hr;
    }
    RECT Physical(const RECT& r) const {
        auto a=frame_.OutputArea();
        return {a.x+MulDiv(r.left,a.width,window_.logicalWidth),a.y+MulDiv(r.top,a.height,window_.logicalHeight),
                a.x+MulDiv(r.right,a.width,window_.logicalWidth),a.y+MulDiv(r.bottom,a.height,window_.logicalHeight)};
    }
    RECT TileRect(const Tile& tile,const RECT& r) const {
        D3DSURFACE_DESC d{};tile.original->GetDesc(&d);
        return {MulDiv(r.left,tile.image.width,d.Width),MulDiv(r.top,tile.image.height,d.Height),
                MulDiv(r.right,tile.image.width,d.Width),MulDiv(r.bottom,tile.image.height,d.Height)};
    }
    HRESULT Capture(bool sceneOpen) {
        if(!dirty_)return S_OK;
        HRESULT hr=Snapshot(frame_.Target(),nativeSnapshot_);
        D3DSURFACE_DESC desc{};frame_.LogicalBack()->GetDesc(&desc);
        if(SUCCEEDED(hr))hr=Allocate(logicalResolve_,desc.Width,desc.Height,desc.Format,true);
        auto a=frame_.OutputArea();RECT from{a.x,a.y,a.x+a.width,a.y+a.height};
        RECT to{0,0,LONG(desc.Width),LONG(desc.Height)};POINT origin{};
        if(SUCCEEDED(hr))hr=Blit(nativeSnapshot_,from,logicalResolve_.surface,to,sceneOpen);
        if(SUCCEEDED(hr))hr=device_->CopyRects(logicalResolve_.surface,&to,1,frame_.LogicalBack(),&origin);
        if(SUCCEEDED(hr))dirty_=false;
        return hr;
    }
    Tile* CreateTile(IDirect3DSurface8* original,bool sceneOpen) {
        auto found=tiles_.find(original);if(found!=tiles_.end())return found->second.get();
        D3DSURFACE_DESC d{};if(FAILED(original->GetDesc(&d)))return nullptr;
        // Bound retention: untracked tiles still use the synchronized logical
        // copy, so allocation pressure reduces sharpness instead of blackening.
        UINT w=d.Width*2,h=d.Height*2;
        size_t bytes=size_t(w)*h*4;
        if(tiles_.size()>=16 || bytes>128*1024*1024 || tileBytes_+bytes>128*1024*1024)return nullptr;
        auto tile=std::make_unique<Tile>();
        if(FAILED(Allocate(tile->image,w,h,d.Format,true)))return nullptr;
        original->AddRef();tile->original=original;
        original->GetContainer(IID_IDirect3DTexture8,reinterpret_cast<void**>(&tile->originalTexture));
        HRESULT hr=Snapshot(original,upload_);
        RECT from{0,0,LONG(d.Width),LONG(d.Height)};
        RECT to{0,0,LONG(tile->image.width),LONG(tile->image.height)};
        if(SUCCEEDED(hr))hr=Blit(upload_,from,tile->image.surface,to,sceneOpen);
        if(FAILED(hr))return nullptr;
        auto* result=tile.get();tiles_.emplace(original,std::move(tile));tileBytes_+=bytes;
        return result;
    }
public:
    void Observe(std::function<void(D3DPRIMITIVETYPE,unsigned,const void*,unsigned)> observer) {observer_=std::move(observer);}
    DirtyCache(IDirect3DDevice8* device,NativeFrame& frame,ScaleWindow& window):device_(device),frame_(frame),window_(window) {}
    void Reset() {
        tiles_.clear();tileBytes_=0;dirty_=true;
        for(auto* image : {&nativeSnapshot_,&logicalResolve_,&upload_}) { Drop(image->surface);Drop(image->texture); }
    }
    void Dirty() { dirty_=true; }
    HRESULT ResolveLogical(bool sceneOpen) { return Capture(sceneOpen); }
    IDirect3DBaseTexture8* Texture(IDirect3DBaseTexture8* original) const {
        if(!original)return nullptr;
        for(const auto& pair : tiles_)if(pair.second->originalTexture==original)return pair.second->image.texture;
        return original;
    }
    IDirect3DBaseTexture8* Original(IDirect3DBaseTexture8* physical) const {
        for(const auto& pair : tiles_)if(pair.second->originalTexture && pair.second->image.texture==physical)return pair.second->originalTexture;
        return physical;
    }
    HRESULT Copy(IDirect3DSurface8* source,const RECT* rects,UINT count,IDirect3DSurface8* dest,const POINT* points,bool sceneOpen) {
        if(!frame_.Active() || !source || !dest)return device_->CopyRects(source,rects,count,dest,points);
        bool readMain=source==frame_.LogicalBack(),writeMain=dest==frame_.LogicalBack();
        auto sourceTile=tiles_.find(source),destTile=tiles_.find(dest);
        if(!readMain && !writeMain && destTile==tiles_.end())return device_->CopyRects(source,rects,count,dest,points);
        HRESULT hr=readMain?Capture(sceneOpen):S_OK;
        if(FAILED(hr))return hr;
        hr=device_->CopyRects(source,rects,count,dest,points);
        if(FAILED(hr))return hr; // Preserve validation and failure semantics.
        D3DSURFACE_DESC sd{};source->GetDesc(&sd);
        const Image* image=nullptr;
        if(readMain)image=&nativeSnapshot_;
        else if(sourceTile!=tiles_.end())image=&sourceTile->second->image;
        else { hr=Snapshot(source,upload_);if(FAILED(hr))return hr;image=&upload_; }
        Tile* destination=nullptr;
        if(!writeMain)destination=CreateTile(dest,sceneOpen);
        if(!writeMain && !destination)return S_OK;
        // CreateTile uses upload_ for initialization; reload ordinary sources.
        if(image==&upload_) { hr=Snapshot(source,upload_);if(FAILED(hr))return hr; }
        if(destination && image==&destination->image) {
            hr=Snapshot(destination->image.surface,upload_);
            if(FAILED(hr))return hr;
            image=&upload_; // Never sample the texture being rendered into.
        }
        UINT n=count?count:1;
        for(UINT i=0;i<n && SUCCEEDED(hr);++i) {
            RECT logical=rects && count?rects[i]:RECT{0,0,LONG(sd.Width),LONG(sd.Height)};
            POINT p=points && count?points[i]:POINT{logical.left,logical.top};
            RECT to{p.x,p.y,p.x+logical.right-logical.left,p.y+logical.bottom-logical.top};
            RECT from=readMain?Physical(logical):sourceTile!=tiles_.end()?TileRect(*sourceTile->second,logical):logical;
            hr=Blit(*image,from,writeMain?frame_.Target():destination->image.surface,writeMain?Physical(to):TileRect(*destination,to),sceneOpen);
        }
        if(SUCCEEDED(hr)) {
            if(writeMain) { Dirty();if(++restores_<=3)ScaleLog("native dirty cache: restored logical tile to physical target"); }
            if(readMain && ++captures_<=3)ScaleLog("native dirty cache: synchronized logical capture and retained HD tile");
        }
        return hr;
    }
};
