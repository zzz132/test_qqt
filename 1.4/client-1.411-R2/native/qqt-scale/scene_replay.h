#pragma once
#include "spectator_viewport.h"
#include <map>
#include <set>
#include "../common/scene_data.h"

// Rebuild the archived visible drawing submissions on Present's thread.
// Network workers own compressed bytes; all texture and device operations
// remain here. No game simulation, account or participant is created.
class SceneReplay {
    using Bytes=QqtSceneData::Bytes;using Digest=QqtSceneData::Digest;
    using Read=unsigned(__cdecl*)(unsigned char*,unsigned,unsigned*);
    using Asset=unsigned(__cdecl*)(const unsigned char*,unsigned char*,unsigned);
    std::map<Digest,IDirect3DTexture8*> textures_;
    IDirect3DTexture8* canvas_=nullptr;
    IDirect3DSurface8 *surface_=nullptr,*depth_=nullptr;
    unsigned version_=0;
    static void Base(IDirect3DDevice8* device){
        device->SetPixelShader(0);device->SetVertexShader(D3DFVF_XYZRHW|D3DFVF_DIFFUSE|D3DFVF_TEX1);
        device->SetRenderState(D3DRS_STENCILENABLE,FALSE);device->SetRenderState(D3DRS_FOGENABLE,FALSE);
        device->SetRenderState(D3DRS_LIGHTING,FALSE);device->SetRenderState(D3DRS_SPECULARENABLE,FALSE);
        device->SetRenderState(D3DRS_COLORWRITEENABLE,15);device->SetRenderState(D3DRS_BLENDOP,D3DBLENDOP_ADD);
        device->SetRenderState(D3DRS_ZBIAS,0);device->SetTextureStageState(1,D3DTSS_COLOROP,D3DTOP_DISABLE);
        device->SetTextureStageState(0,D3DTSS_TEXCOORDINDEX,0);device->SetTextureStageState(0,D3DTSS_TEXTURETRANSFORMFLAGS,D3DTTFF_DISABLE);
        device->SetTextureStageState(0,D3DTSS_MIPFILTER,D3DTEXF_NONE);device->SetTextureStageState(0,D3DTSS_BORDERCOLOR,0);
    }
    bool Texture(IDirect3DDevice8* device,const Digest& key,Asset asset){
        if(textures_.count(key))return true;
        Bytes raw;unsigned width=1,height=1;
        if(key!=Digest{}){
            const unsigned size=asset(key.data(),nullptr,0);if(size<44||size>QqtSceneData::MaxAsset)return false;
            raw.resize(size);if(asset(key.data(),raw.data(),size)!=size)return false;
            Digest actual{};if(!QqtSceneData::Asset(raw,actual,width,height)||actual!=key)return false;
        }
        IDirect3DTexture8* texture=nullptr;
        if(FAILED(device->CreateTexture(width,height,1,0,D3DFMT_A8R8G8B8,D3DPOOL_MANAGED,&texture)))return false;
        D3DLOCKED_RECT bits{};if(FAILED(texture->LockRect(0,&bits,nullptr,0))){Drop(texture);return false;}
        for(unsigned y=0;y<height;++y)for(unsigned x=0;x<width;++x){
            DWORD color=0xffffffff;
            if(!raw.empty()){const auto* p=raw.data()+44+(size_t(y)*width+x)*4;color=(DWORD(p[3])<<24)|(DWORD(p[0])<<16)|(DWORD(p[1])<<8)|p[2];}
            std::memcpy(static_cast<unsigned char*>(bits.pBits)+size_t(y)*bits.Pitch+x*4,&color,4);
        }
        texture->UnlockRect(0);textures_.emplace(key,texture);return true;
    }
    bool Canvas(IDirect3DDevice8* device){
        if(canvas_)return true;
        if(FAILED(device->CreateTexture(1024,1024,1,D3DUSAGE_RENDERTARGET,D3DFMT_A8R8G8B8,D3DPOOL_DEFAULT,&canvas_))||
           FAILED(canvas_->GetSurfaceLevel(0,&surface_))||
           FAILED(device->CreateDepthStencilSurface(1024,1024,D3DFMT_D16,D3DMULTISAMPLE_NONE,&depth_))){Reset();return false;}
        return true;
    }
    bool Render(IDirect3DDevice8* device,const Bytes& raw,const QqtSceneData::Frame& frame,Asset asset){
        if(!Canvas(device))return false;
        std::set<Digest> keep(frame.references.begin(),frame.references.end());keep.insert(Digest{});
        for(auto it=textures_.begin();it!=textures_.end();){if(!keep.count(it->first)){Drop(it->second);it=textures_.erase(it);}else ++it;}
        for(const auto& key:keep)if(!Texture(device,key,asset))return false;
        if(FAILED(device->SetRenderTarget(surface_,depth_)))return false;
        Base(device);if(FAILED(device->BeginScene()))return false;
        bool okay=true;
        struct Vertex{float x,y,z,rhw;DWORD color;float u,v;};
        std::vector<Vertex> vertices;
        for(const auto& command:frame.commands){
            const auto* p=raw.data()+command.offset;
            unsigned x=QqtSceneData::U16(p+20),y=QqtSceneData::U16(p+22),width=QqtSceneData::U16(p+24),height=QqtSceneData::U16(p+26);
            if(command.kind==0){
                D3DVIEWPORT8 viewport{0,0,800,600,0,1};device->SetViewport(&viewport);
                D3DRECT rectangle{LONG(x),LONG(y),LONG(x+width),LONG(y+height)};
                DWORD flags=((command.flags&16)?D3DCLEAR_TARGET:0)|((command.flags&32)?D3DCLEAR_ZBUFFER:0);
                if(FAILED(device->Clear(1,&rectangle,flags,QqtSceneData::U32(p+16),QqtSceneData::Float(p+28),0))){okay=false;break;}
                continue;
            }
            if(!width||!height){okay=false;break;}
            D3DVIEWPORT8 viewport{x,y,width,height,0,1};if(FAILED(device->SetViewport(&viewport))){okay=false;break;}
            const unsigned flags=command.flags;
            device->SetRenderState(D3DRS_ALPHABLENDENABLE,flags&1?TRUE:FALSE);device->SetRenderState(D3DRS_ALPHATESTENABLE,flags&2?TRUE:FALSE);
            device->SetRenderState(D3DRS_ZENABLE,flags&4?D3DZB_TRUE:D3DZB_FALSE);device->SetRenderState(D3DRS_ZWRITEENABLE,flags&8?TRUE:FALSE);
            device->SetRenderState(D3DRS_CULLMODE,flags>>4);device->SetRenderState(D3DRS_SRCBLEND,p[4]);device->SetRenderState(D3DRS_DESTBLEND,p[5]);
            device->SetRenderState(D3DRS_ALPHAFUNC,p[6]);device->SetRenderState(D3DRS_ZFUNC,p[7]);device->SetRenderState(D3DRS_ALPHAREF,p[8]);
            device->SetRenderState(D3DRS_TEXTUREFACTOR,QqtSceneData::U32(p+16));
            const D3DTEXTURESTAGESTATETYPE states[]{D3DTSS_COLOROP,D3DTSS_COLORARG1,D3DTSS_COLORARG2,D3DTSS_ALPHAOP,D3DTSS_ALPHAARG1,D3DTSS_ALPHAARG2};
            for(unsigned i=0;i<6;++i)device->SetTextureStageState(0,states[i],p[10+i]);
            device->SetTextureStageState(0,D3DTSS_MINFILTER,p[9]&1?D3DTEXF_LINEAR:D3DTEXF_POINT);device->SetTextureStageState(0,D3DTSS_MAGFILTER,p[9]&1?D3DTEXF_LINEAR:D3DTEXF_POINT);
            device->SetTextureStageState(0,D3DTSS_ADDRESSU,(p[9]>>2)&7);device->SetTextureStageState(0,D3DTSS_ADDRESSV,p[9]>>5);
            Digest key{};std::memcpy(key.data(),p+32,32);device->SetTexture(0,textures_.at(key));
            vertices.resize(command.vertices);
            for(unsigned i=0;i<command.vertices;++i){const auto* v=p+66+i*24;vertices[i]={QqtSceneData::Float(v)-.5f,QqtSceneData::Float(v+4)-.5f,QqtSceneData::Float(v+8),1,QqtSceneData::U32(v+20),QqtSceneData::Float(v+12),QqtSceneData::Float(v+16)};}
            const unsigned n=command.vertices;
            unsigned primitives=command.primitive==1?n:command.primitive==2?n/2:command.primitive==3?n-1:command.primitive==4?n/3:n-2;
            if(FAILED(device->DrawPrimitiveUP(static_cast<D3DPRIMITIVETYPE>(command.primitive),primitives,vertices.data(),sizeof(Vertex)))){okay=false;break;}
        }
        if(FAILED(device->EndScene()))okay=false;return okay;
    }
    bool Blit(IDirect3DDevice8* device,const ScaleArea& area){
        Base(device);D3DVIEWPORT8 viewport{0,0,0,0,0,1};
        IDirect3DSurface8* target=nullptr;if(FAILED(device->GetRenderTarget(&target)))return false;
        D3DSURFACE_DESC desc{};HRESULT result=target->GetDesc(&desc);Drop(target);if(FAILED(result))return false;
        viewport.Width=desc.Width;viewport.Height=desc.Height;device->SetViewport(&viewport);
        device->SetRenderState(D3DRS_ZENABLE,FALSE);device->SetRenderState(D3DRS_ZWRITEENABLE,FALSE);
        device->SetRenderState(D3DRS_ALPHABLENDENABLE,FALSE);device->SetRenderState(D3DRS_ALPHATESTENABLE,FALSE);device->SetRenderState(D3DRS_CULLMODE,D3DCULL_NONE);
        device->SetTexture(0,canvas_);device->SetTextureStageState(0,D3DTSS_COLOROP,D3DTOP_SELECTARG1);device->SetTextureStageState(0,D3DTSS_COLORARG1,D3DTA_TEXTURE);device->SetTextureStageState(0,D3DTSS_ALPHAOP,D3DTOP_DISABLE);
        device->SetTextureStageState(0,D3DTSS_MINFILTER,D3DTEXF_POINT);device->SetTextureStageState(0,D3DTSS_MAGFILTER,D3DTEXF_POINT);device->SetTextureStageState(0,D3DTSS_ADDRESSU,D3DTADDRESS_CLAMP);device->SetTextureStageState(0,D3DTSS_ADDRESSV,D3DTADDRESS_CLAMP);
        const auto px=[&](float x){return area.x+x*area.width/800.f-.5f;};const auto py=[&](float y){return area.y+y*area.height/600.f-.5f;};
        D3DRECT bars{LONG(std::round(px(8)+.5f)),LONG(std::round(py(34)+.5f)),LONG(std::round(px(792)+.5f)),LONG(std::round(py(578)+.5f))};
        if(FAILED(device->Clear(1,&bars,D3DCLEAR_TARGET,0xff000000,1,0)))return false;
        // Display-only fitting: replay parsing, timing and rendering stay unchanged.
        const auto view = QqtSpectatorViewport::Fit(area.x, area.y, area.width, area.height, 800, 600);
        struct Vertex{float x,y,z,rhw;DWORD color;float u,v;};
        const float left=view.left-.5f,top=view.top-.5f,right=view.right-.5f,bottom=view.bottom-.5f;
        Vertex vertices[]{{left,top,0,1,0xffffffff,0,0},{right,top,0,1,0xffffffff,800/1024.f,0},{left,bottom,0,1,0xffffffff,0,600/1024.f},{right,bottom,0,1,0xffffffff,800/1024.f,600/1024.f}};
        if(FAILED(device->BeginScene()))return false;result=device->DrawPrimitiveUP(D3DPT_TRIANGLESTRIP,2,vertices,sizeof(Vertex));device->EndScene();return SUCCEEDED(result);
    }
public:
    ~SceneReplay(){Reset();}
    void Reset(){for(auto& texture:textures_)Drop(texture.second);textures_.clear();Drop(depth_);Drop(surface_);Drop(canvas_);version_=0;}
    bool Present(IDirect3DDevice8* device,const ScaleArea& area){
        HMODULE module=GetModuleHandleW(L"qqtfeatures.pyd");
        auto read=module?reinterpret_cast<Read>(GetProcAddress(module,"QqtSceneReplayRead")):nullptr;
        auto asset=module?reinterpret_cast<Asset>(GetProcAddress(module,"QqtSceneReplayAsset")):nullptr;
        unsigned observed=0;const unsigned size=read?read(nullptr,0,&observed):0;
        if(!size||!asset){Reset();return false;}
        if(size>QqtSceneData::MaxFrame)return true;
        DWORD block=0;IDirect3DSurface8 *savedTarget=nullptr,*savedDepth=nullptr;D3DVIEWPORT8 viewport{};
        if(FAILED(device->GetRenderTarget(&savedTarget)))return true;
        device->GetDepthStencilSurface(&savedDepth);device->GetViewport(&viewport);
        if(FAILED(device->CreateStateBlock(D3DSBT_ALL,&block))){Drop(savedTarget);Drop(savedDepth);return true;}
        bool okay=true;
        if(observed!=version_||!canvas_){
            Bytes raw(size);unsigned actual=observed;QqtSceneData::Frame frame;
            okay=read(raw.data(),size,&actual)==size&&actual==observed&&QqtSceneData::Parse(raw,frame)&&Render(device,raw,frame,asset);
            if(okay)version_=observed;
        }
        const HRESULT restored=device->SetRenderTarget(savedTarget,savedDepth);
        if(okay&&SUCCEEDED(restored))okay=Blit(device,area);
        device->SetRenderTarget(savedTarget,savedDepth);device->ApplyStateBlock(block);device->SetViewport(&viewport);device->DeleteStateBlock(block);Drop(savedTarget);Drop(savedDepth);
        if(!okay)Reset();return true;
    }
#ifdef QQT_SCALE_TEST
    bool TestRender(IDirect3DDevice8* device,const Bytes& raw,Asset asset){QqtSceneData::Frame frame;return QqtSceneData::Parse(raw,frame)&&Render(device,raw,frame,asset);}
    IDirect3DSurface8* TestSurface(){return surface_;}
#endif
};
