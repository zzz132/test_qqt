#pragma once
#include <array>
#include <set>
#include "../qqt-features/scene_codec.h"

// A drawing-data observer, not a second game simulator. Project exactly the
// original visible submissions; textures are content-addressed and sent once.
// No framebuffer readback, desktop capture or game-state mutation is used.
class SceneCapture {
    using Digest=std::array<unsigned char,32>;
    using Wanted=int(__cdecl*)();
    using Asset=int(__cdecl*)(const unsigned char*,unsigned,unsigned,const unsigned char*);
    using Submit=void(__cdecl*)(const unsigned char*,unsigned);
    Wanted wanted_=nullptr;Asset asset_=nullptr;Submit submit_=nullptr;
    bool active_=false,failed_=false,complete_=false;
    unsigned count_=0,sequence_=0;
    ScaleArea area_{0,0,800,600};
    std::vector<unsigned char> commands_;
    std::map<IDirect3DBaseTexture8*,Digest> textures_;
    size_t bytes_=0;
#ifdef QQT_SCALE_TEST
    unsigned lastTestStatus_=0;
#endif
    static bool Hash(const std::vector<unsigned char>& bytes,Digest& digest) {
        QqtHD::Hash hash;return hash.Add(bytes.data(),bytes.size()) && hash.Finish(digest);
    }
    bool Main(IDirect3DDevice8* device,NativeFrame& frame) {
        IDirect3DSurface8 *current=nullptr,*back=nullptr;
        if(FAILED(device->GetRenderTarget(&current)))return false;
        bool main=frame.Active()?current==frame.Target():SUCCEEDED(device->GetBackBuffer(0,D3DBACKBUFFER_TYPE_MONO,&back)) && current==back;
        Drop(current);Drop(back);return main;
    }
    bool Texture(IDirect3DDevice8* device,Digest& hash) {
        IDirect3DBaseTexture8* base=nullptr;
        if(FAILED(device->GetTexture(0,&base)))return false;
        hash.fill(0);if(!base)return true;
        auto found=textures_.find(base);
        if(found!=textures_.end()) {hash=found->second;Drop(base);return true;}
        if(base->GetType()!=D3DRTYPE_TEXTURE) {Drop(base);return false;}
        auto* texture=static_cast<IDirect3DTexture8*>(base);
        D3DSURFACE_DESC desc{};D3DLOCKED_RECT bits{};
        bool okay=SUCCEEDED(texture->GetLevelDesc(0,&desc)) && desc.Width && desc.Height && desc.Width<=1024 && desc.Height<=1024;
        okay=okay && (desc.Format==D3DFMT_A8R8G8B8 || desc.Format==D3DFMT_X8R8G8B8 || desc.Format==D3DFMT_R5G6B5 || desc.Format==D3DFMT_A4R4G4B4 || desc.Format==D3DFMT_A1R5G5B5);
        if(!okay || FAILED(texture->LockRect(0,&bits,nullptr,D3DLOCK_READONLY))) {Drop(base);return false;}
        // Canonical RGBA: normalize invisible RGB so undefined transparent
        // atlas padding cannot create a new content ID on every frame.
        std::vector<unsigned char> raw(8+size_t(desc.Width)*desc.Height*4);
        raw[0]=static_cast<unsigned char>(desc.Width);raw[1]=static_cast<unsigned char>(desc.Width>>8);
        raw[2]=static_cast<unsigned char>(desc.Height);raw[3]=static_cast<unsigned char>(desc.Height>>8);
        std::memcpy(raw.data()+4,"RGBA",4);
        for(unsigned y=0;y<desc.Height;++y)for(unsigned x=0;x<desc.Width;++x) {
            const auto* p=static_cast<const unsigned char*>(bits.pBits)+size_t(y)*bits.Pitch;
            uint32_t c=0;
            if(desc.Format==D3DFMT_A8R8G8B8 || desc.Format==D3DFMT_X8R8G8B8) {std::memcpy(&c,p+x*4,4);if(desc.Format==D3DFMT_X8R8G8B8)c|=0xff000000;}
            else {uint16_t v=0;std::memcpy(&v,p+x*2,2);
                if(desc.Format==D3DFMT_R5G6B5)c=0xff000000u|((uint32_t(v>>11)*255/31)<<16)|((uint32_t((v>>5)&63)*255/63)<<8)|(uint32_t(v&31)*255/31);
                else if(desc.Format==D3DFMT_A4R4G4B4)c=((v>>12)*17u<<24)|(((v>>8)&15)*17u<<16)|(((v>>4)&15)*17u<<8)|((v&15)*17u);
                else c=((v&0x8000)?0xff000000u:0u)|(((v>>10)&31)*255u/31<<16)|(((v>>5)&31)*255u/31<<8)|((v&31)*255u/31);
            }
            auto* out=raw.data()+8+(size_t(y)*desc.Width+x)*4;
            out[3]=static_cast<unsigned char>(c>>24);
            if(out[3]) {out[0]=static_cast<unsigned char>(c>>16);out[1]=static_cast<unsigned char>(c>>8);out[2]=static_cast<unsigned char>(c);}
        }
        texture->UnlockRect(0);
        okay=Hash(raw,hash) && asset_(hash.data(),desc.Width,desc.Height,raw.data()+8)!=0;
        if(okay) {textures_.emplace(base,hash);bytes_+=raw.size();okay=bytes_<=32*1024*1024;}
        Drop(base);return okay;
    }
    static DWORD RS(IDirect3DDevice8* d,D3DRENDERSTATETYPE key) {DWORD v=0;d->GetRenderState(key,&v);return v;}
    static DWORD TS(IDirect3DDevice8* d,D3DTEXTURESTAGESTATETYPE key) {DWORD v=0;d->GetTextureStageState(0,key,&v);return v;}
    bool State(IDirect3DDevice8* device,D3DPRIMITIVETYPE type,unsigned vertices,const Digest& texture) {
        D3DVIEWPORT8 v{};if(FAILED(device->GetViewport(&v)))return false;
        unsigned addressU=TS(device,D3DTSS_ADDRESSU),addressV=TS(device,D3DTSS_ADDRESSV),cull=RS(device,D3DRS_CULLMODE);
        if(addressU<1 || addressU>4 || addressV<1 || addressV>4 || cull<1 || cull>3)return false;
        if((addressU==4 || addressV==4) && TS(device,D3DTSS_BORDERCOLOR)!=0)return false;
        const DWORD minFilter=TS(device,D3DTSS_MINFILTER),magFilter=TS(device,D3DTSS_MAGFILTER);
        if(minFilter!=magFilter || (magFilter!=D3DTEXF_POINT && magFilter!=D3DTEXF_LINEAR) || RS(device,D3DRS_LIGHTING) || RS(device,D3DRS_SPECULARENABLE))return false;
        DWORD stage1=0;device->GetTextureStageState(1,D3DTSS_COLOROP,&stage1);if(stage1!=D3DTOP_DISABLE)return false;
        unsigned filter=(TS(device,D3DTSS_MAGFILTER)==D3DTEXF_LINEAR?1:0)|(addressU<<2)|(addressV<<5);
        DWORD alphaFunc=RS(device,D3DRS_ALPHAFUNC),zFunc=RS(device,D3DRS_ZFUNC);
        const DWORD states[]={RS(device,D3DRS_SRCBLEND),RS(device,D3DRS_DESTBLEND),alphaFunc,zFunc,RS(device,D3DRS_ALPHAREF),filter,
            TS(device,D3DTSS_COLOROP),TS(device,D3DTSS_COLORARG1),TS(device,D3DTSS_COLORARG2),TS(device,D3DTSS_ALPHAOP),TS(device,D3DTSS_ALPHAARG1),TS(device,D3DTSS_ALPHAARG2)};
        if(states[0]<1 || states[0]>11 || states[1]<1 || states[1]>11 || alphaFunc<1 || alphaFunc>8 || zFunc<1 || zFunc>8 || states[6]<1 || states[6]>7 || states[9]<1 || states[9]>7)return false;
        for(unsigned i:{7u,8u,10u,11u})if((states[i]&15)>3 || (states[i]&~0x3fu))return false;
        if(TS(device,D3DTSS_COLOROP)==D3DTOP_DISABLE || TS(device,D3DTSS_TEXCOORDINDEX)!=0 || TS(device,D3DTSS_TEXTURETRANSFORMFLAGS)!=D3DTTFF_DISABLE || RS(device,D3DRS_STENCILENABLE) || RS(device,D3DRS_FOGENABLE))return false;
        DWORD shader=0;device->GetPixelShader(&shader);if(shader)return false;
        unsigned flags=(RS(device,D3DRS_ALPHABLENDENABLE)?1:0)|(RS(device,D3DRS_ALPHATESTENABLE)?2:0)|(RS(device,D3DRS_ZENABLE)?4:0)|(RS(device,D3DRS_ZWRITEENABLE)?8:0)|(cull<<4);
        commands_.push_back(1);commands_.push_back(static_cast<unsigned char>(type));QqtSceneCodec::U16(commands_,flags);
        for(DWORD s:states)commands_.push_back(static_cast<unsigned char>(s));
        QqtSceneCodec::U32(commands_,RS(device,D3DRS_TEXTUREFACTOR));
        auto coordinate=[](float x) {return unsigned(std::max(0.0f,std::min(65535.0f,std::round(x))));};
        unsigned x=coordinate((int(v.X)-area_.x)*800.0f/area_.width),y=coordinate((int(v.Y)-area_.y)*600.0f/area_.height);
        unsigned right=coordinate((int(v.X+v.Width)-area_.x)*800.0f/area_.width),bottom=coordinate((int(v.Y+v.Height)-area_.y)*600.0f/area_.height);
        if(x>800 || y>600 || right>x+800 || bottom>y+600 || right<x || bottom<y)return false;
        for(unsigned s:{x,y,right-x,bottom-y})QqtSceneCodec::U16(commands_,s);
        QqtSceneCodec::Float(commands_,1);commands_.insert(commands_.end(),texture.begin(),texture.end());QqtSceneCodec::U16(commands_,vertices);
        return true;
    }
public:
    bool Active() const {return active_ && !failed_;}
    void Reset() {active_=false;failed_=false;complete_=false;commands_.clear();textures_.clear();}
    void Present(NativeFrame& frame) {
#ifdef QQT_SCALE_TEST
        lastTestStatus_=(complete_?1:0)|(failed_?2:0)|(count_<<2);
#endif
        if(active_ && !failed_ && complete_ && count_ && commands_.size()<2*1024*1024 && submit_) {
            std::vector<unsigned char> result{'Q','S','C','2'};QqtSceneCodec::U32(result,++sequence_);
            for(unsigned v:{800u,600u,count_,0u,0u,0u})QqtSceneCodec::U16(result,v);
            result.insert(result.end(),commands_.begin(),commands_.end());submit_(result.data(),static_cast<unsigned>(result.size()));
        }
        commands_.clear();textures_.clear();count_=0;bytes_=0;complete_=false;failed_=false;
        if(!wanted_) {HMODULE m=GetModuleHandleW(L"qqtfeatures.pyd");if(m) {
            wanted_=reinterpret_cast<Wanted>(GetProcAddress(m,"QqtSceneRequest"));asset_=reinterpret_cast<Asset>(GetProcAddress(m,"QqtSceneAsset"));submit_=reinterpret_cast<Submit>(GetProcAddress(m,"QqtSceneSubmit"));
        }}
        active_=wanted_ && asset_ && submit_ && wanted_()!=0;
        area_=frame.Active()?frame.OutputArea():ScaleArea{0,0,800,600};
    }
    void Clear(IDirect3DDevice8* device,NativeFrame& frame,DWORD n,const D3DRECT* rectangles,DWORD flags,D3DCOLOR color,float z) {
        if(!active_ || failed_ || !Main(device,frame) || !(flags&(D3DCLEAR_TARGET|D3DCLEAR_ZBUFFER)))return;
        D3DVIEWPORT8 viewport{};frame.GetViewport(&viewport);
        unsigned total=n?n:1;if(total>1024 || (n && !rectangles)) {failed_=true;return;}
        for(unsigned i=0;i<total;++i) {
            const D3DRECT r=n?rectangles[i]:D3DRECT{LONG(viewport.X),LONG(viewport.Y),LONG(viewport.X+viewport.Width),LONG(viewport.Y+viewport.Height)};
            int l=std::max<int>(r.x1,viewport.X),t=std::max<int>(r.y1,viewport.Y),right=std::min<int>(r.x2,viewport.X+viewport.Width),bottom=std::min<int>(r.y2,viewport.Y+viewport.Height);
            l=std::max(0,l);t=std::max(0,t);right=std::min(800,right);bottom=std::min(600,bottom);
            if(right<=l || bottom<=t)continue;
            if((flags&D3DCLEAR_TARGET) && l==0 && t==0 && right==800 && bottom==600)complete_=true;
            if(++count_>4096) {failed_=true;return;}
            commands_.push_back(0);commands_.push_back(0);QqtSceneCodec::U16(commands_,((flags&D3DCLEAR_TARGET)?16:0)|((flags&D3DCLEAR_ZBUFFER)?32:0));
            commands_.insert(commands_.end(),12,0);QqtSceneCodec::U32(commands_,color);
            for(unsigned v:{unsigned(l),unsigned(t),unsigned(right-l),unsigned(bottom-t)})QqtSceneCodec::U16(commands_,v);
            QqtSceneCodec::Float(commands_,z);commands_.insert(commands_.end(),32,0);QqtSceneCodec::U16(commands_,0);
        }
    }
    void Draw(IDirect3DDevice8* device,NativeFrame& frame,D3DPRIMITIVETYPE type,UINT start,UINT primitiveCount,const void* immediate=nullptr,UINT stride=0,const void* indices=nullptr,D3DFORMAT indexFormat=D3DFMT_INDEX16,UINT vertexCount=0) {
        if(!active_ || failed_ || !Main(device,frame))return;
        if(!primitiveCount)return;
        unsigned count=type==D3DPT_TRIANGLELIST?primitiveCount*3:type==D3DPT_TRIANGLESTRIP || type==D3DPT_TRIANGLEFAN?primitiveCount+2:type==D3DPT_LINELIST?primitiveCount*2:type==D3DPT_LINESTRIP?primitiveCount+1:type==D3DPT_POINTLIST?primitiveCount:0;
        if(!count || count>8192 || ++count_>4096) {failed_=true;return;}
        DWORD fvf=0;device->GetVertexShader(&fvf);
        const bool transformed=(fvf&D3DFVF_POSITION_MASK)==D3DFVF_XYZRHW,diffuse=(fvf&D3DFVF_DIFFUSE)!=0;
        if((fvf&D3DFVF_POSITION_MASK)!=D3DFVF_XYZ && !transformed) {failed_=true;return;}
        if(fvf & ~(D3DFVF_POSITION_MASK|D3DFVF_DIFFUSE|D3DFVF_SPECULAR|D3DFVF_TEX1)) {failed_=true;return;}
        const bool uv=(fvf&D3DFVF_TEXCOUNT_MASK)==D3DFVF_TEX1;
        unsigned offset=transformed?16:12,colorOffset=offset;if(diffuse)offset+=4;if(fvf&D3DFVF_SPECULAR)offset+=4;
        unsigned required=offset+(uv?8:0);
        IDirect3DVertexBuffer8* buffer=nullptr;BYTE* locked=nullptr;
        auto release=[&](){if(buffer){if(locked)buffer->Unlock();buffer->Release();}};
        const unsigned char* data=static_cast<const unsigned char*>(immediate);
        unsigned readCount=indices?vertexCount:count;
        if(!immediate) {
            D3DVERTEXBUFFER_DESC desc{};
            if(FAILED(device->GetStreamSource(0,&buffer,&stride)) || !buffer || FAILED(buffer->GetDesc(&desc)) || !stride || stride>256 || (uint64_t(start)+readCount)*stride>desc.Size || FAILED(buffer->Lock(start*stride,readCount*stride,&locked,(desc.Usage&D3DUSAGE_WRITEONLY)?0:D3DLOCK_READONLY))) {release();failed_=true;return;}
            data=locked;
        }
        if(!data || !stride || stride<required || stride>256 || readCount>8192) {release();failed_=true;return;}
        D3DVIEWPORT8 view{};device->GetViewport(&view);
        D3DMATRIX matrices[3]{};if(!transformed)for(int i=0;i<3;++i)device->GetTransform(i==0?D3DTS_WORLD:i==1?D3DTS_VIEW:D3DTS_PROJECTION,&matrices[i]);
        Digest hash{};if(!Texture(device,hash) || !State(device,type,count,hash)) {release();failed_=true;return;}
        for(unsigned i=0;i<count;++i) {
            unsigned index=i;
            if(indices) {
                if(indexFormat==D3DFMT_INDEX16) {uint16_t value;std::memcpy(&value,static_cast<const unsigned char*>(indices)+i*2,2);index=value;}
                else if(indexFormat==D3DFMT_INDEX32)std::memcpy(&index,static_cast<const unsigned char*>(indices)+i*4,4);
                else {failed_=true;break;}
            }
            if(index>=readCount) {failed_=true;break;}
            const auto* p=data+size_t(index)*stride;float values[6]{};std::memcpy(values,p,transformed?16:12);
            float x=values[0],y=values[1],z=values[2];
            if(!transformed) {
                float point[4]{x,y,z,1};
                for(const auto& matrix:matrices) {float out[4]{};const auto* cells=reinterpret_cast<const float*>(&matrix);for(int c=0;c<4;++c)for(int r=0;r<4;++r)out[c]+=point[r]*cells[r*4+c];std::memcpy(point,out,sizeof(point));}
                if(!std::isfinite(point[3]) || std::fabs(point[3])<1e-6f) {failed_=true;break;}
                x=view.X+(point[0]/point[3]+1)*view.Width*.5f;y=view.Y+(1-point[1]/point[3])*view.Height*.5f;z=view.MinZ+(point[2]/point[3])*(view.MaxZ-view.MinZ);
            }
            // D3D8 raster centers are integral; ES2 raster centers lie at .5.
            // This applies after projection to both XYZ and XYZRHW draws.
            x+=.5f;y+=.5f;
            x=(x-area_.x)*800/area_.width;y=(y-area_.y)*600/area_.height;
            float u=0,v=0;if(uv) {std::memcpy(&u,p+offset,4);std::memcpy(&v,p+offset+4,4);}
            if(!std::isfinite(x)||!std::isfinite(y)||!std::isfinite(z)||!std::isfinite(u)||!std::isfinite(v)||std::fabs(x)>100000||std::fabs(y)>100000||std::fabs(u)>1000||std::fabs(v)>1000) {failed_=true;break;}
            for(float f:{x,y,z,u,v})QqtSceneCodec::Float(commands_,f);
            DWORD color=0xffffffff;if(diffuse)std::memcpy(&color,p+colorOffset,4);QqtSceneCodec::U32(commands_,color);
        }
        release();if(commands_.size()>2*1024*1024)failed_=true;
    }
#ifdef QQT_SCALE_TEST
    unsigned TestStatus() const {return lastTestStatus_;}
    void ArmTest(Asset a,Submit s,ScaleArea area={0,0,800,600}) {active_=true;asset_=a;submit_=s;area_=area;}
#endif
};
