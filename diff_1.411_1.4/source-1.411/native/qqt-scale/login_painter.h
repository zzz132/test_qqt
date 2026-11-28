#pragma once
#include <fstream>
#include <vector>
#include "login_notice_text.h"

static LONG loginFrameActive=0;
// Fresh-install fallback is 128 (index 1); saved preferences override it.
static LONG loginControlState=1;
static DWORD loginNoticeStartedAt=0;
static UINT LoginNoticeRowHeight(UINT width,UINT height) {
    if(width==1536 && height && height%36==0)return 36;
    if(width==2048 && height && height%48==0)return 48;
    return 0;
}
static constexpr float loginBrandX=480.0f,loginBrandY=45.2f,loginBrandWidth=270.0f,loginBrandHeight=201.6f;
static constexpr const char* backgroundFile="object/ui/login/qqt_background_hd.bgra";
static constexpr const char* brandFile="object/ui/login/qqt_brand_hd.bgra";
static constexpr const char* panelFile="object/ui/login/qqt_panel_hd.bgra";
static constexpr const char* noticeFile="object/ui/login/qqt_notice_hd.bgra";
extern "C" __declspec(dllexport) int __cdecl QqtNativeLoginPanelReady() {
    return GetFileAttributesA(panelFile)!=INVALID_FILE_ATTRIBUTES;
}
extern "C" __declspec(dllexport) int __cdecl QqtNativeLoginReady() {
    return GetFileAttributesA(backgroundFile)!=INVALID_FILE_ATTRIBUTES &&
           GetFileAttributesA(brandFile)!=INVALID_FILE_ATTRIBUTES;
}
extern "C" __declspec(dllexport) int __cdecl QqtMarkLoginFrame() {
    if(!QqtNativeLoginReady())return 0;
    if(!InterlockedExchange(&loginFrameActive,1))loginNoticeStartedAt=GetTickCount();
    LoginNotice::state.Activate(true);
    return 1;
}
extern "C" __declspec(dllexport) int __cdecl QqtStopLoginFrame() {
    InterlockedExchange(&loginFrameActive,0);LoginNotice::state.Activate(false);return 1;
}
extern "C" __declspec(dllexport) int __cdecl QqtSetLoginOptions(int fps,int show,int remember,int thousand,int hd) {
    const int rates[]={64,128,256};
    for(int index=0;index<3;++index)if(fps==rates[index]) {
        InterlockedExchange(&loginControlState,index|(show?4:0)|(remember?8:0)|(thousand?16:0)|(hd?32:0));
        return 1;
    }
    return 0;
}
extern "C" __declspec(dllexport) int __cdecl QqtSetLoginControlsEx(int fps,int show,int remember,int thousand) {
    return QqtSetLoginOptions(fps,show,remember,thousand,0);
}
extern "C" __declspec(dllexport) int __cdecl QqtSetLoginControls(int fps,int show,int remember) {
    return QqtSetLoginOptions(fps,show,remember,0,0);
}

class LoginPainter {
    struct Art {
        IDirect3DTexture8* texture=nullptr;
        UINT width=0,height=0,tw=0,th=0;
        UINT stripeSpan=0,rowHeight=0;
        void Clear() { Drop(texture); }
        HRESULT Load(IDirect3DDevice8* device,const char* filename,UINT stripeHeight=0) {
            if(texture) return S_OK;
            std::ifstream f(filename,std::ios::binary);
            char signature[8];f.read(signature,8);f.read(reinterpret_cast<char*>(&width),4);f.read(reinterpret_cast<char*>(&height),4);
            if(!f || std::memcmp(signature,"QQTBGRA1",8) || !width || !height || width>2048 || height>2048) return E_FAIL;
            std::vector<unsigned char> pixels(size_t(width)*height*4);
            f.read(reinterpret_cast<char*>(pixels.data()),pixels.size());if(!f) return E_FAIL;
            if(stripeHeight) {
                rowHeight=LoginNoticeRowHeight(width,height);
                if(!rowHeight)return E_FAIL;
                stripeHeight=rowHeight;
                if(height%stripeHeight)return E_FAIL;
                stripeSpan=0;
                for(UINT y=0;y<height;++y)for(UINT x=0;x<width;++x)
                    if(pixels[(size_t(y)*width+x)*4+3])stripeSpan=std::max(stripeSpan,(y/stripeHeight)*width+x+1);
            }
            tw=th=1;while(tw<width)tw*=2;while(th<height)th*=2;
            HRESULT hr=device->CreateTexture(tw,th,1,0,D3DFMT_A8R8G8B8,D3DPOOL_MANAGED,&texture);
            if(FAILED(hr)) return hr;
            D3DLOCKED_RECT bits{};hr=texture->LockRect(0,&bits,nullptr,0);
            if(FAILED(hr)) { Clear();return hr; }
            // Extend edge texels into padding so linear sampling cannot bleed.
            for(UINT y=0;y<th;++y) {
                auto* row=static_cast<unsigned char*>(bits.pBits)+size_t(y)*bits.Pitch;
                auto* source=pixels.data()+size_t(std::min(y,height-1))*width*4;
                std::memcpy(row,source,width*4);
                for(UINT x=width;x<tw;++x)std::memcpy(row+x*4,source+(width-1)*4,4);
            }
            hr=texture->UnlockRect(0);if(FAILED(hr)) Clear();return hr;
        }
        HRESULT Upload(IDirect3DDevice8* device,UINT w,UINT h,const std::vector<unsigned char>& pixels) {
            Clear();width=w;height=h;tw=th=1;while(tw<w)tw*=2;while(th<h)th*=2;
            HRESULT hr=device->CreateTexture(tw,th,1,0,D3DFMT_A8R8G8B8,D3DPOOL_MANAGED,&texture);if(FAILED(hr))return hr;
            D3DLOCKED_RECT bits{};hr=texture->LockRect(0,&bits,nullptr,0);if(FAILED(hr)){Clear();return hr;}
            for(UINT row=0;row<th;++row){auto* out=static_cast<unsigned char*>(bits.pBits)+size_t(row)*bits.Pitch;std::memset(out,0,tw*4);if(row<h)std::memcpy(out,pixels.data()+size_t(row)*w*4,w*4);}
            hr=texture->UnlockRect(0);if(FAILED(hr))Clear();return hr;
        }
    } background_,brand_,panel_,notice_,updatePanel_,updateThumb_,updateText_,updateButton_;
    unsigned updateRevision_=~0u;
    int updateScroll_=-1;
    int updateButtonOpen_=-1;
public:
    ~LoginPainter() { Reset(); }
    void Reset() { background_.Clear();brand_.Clear();panel_.Clear();notice_.Clear();updatePanel_.Clear();updateThumb_.Clear();updateText_.Clear();updateButton_.Clear();LoginNotice::state.dirty=true; }
    void EndFrame() {}
    HRESULT Paint(IDirect3DDevice8* device,const ScaleArea& area,const D3DRECT& clip) {
        if(!InterlockedCompareExchange(&loginFrameActive,0,0))return S_OK;
        HRESULT hr=background_.Load(device,backgroundFile);
        if(SUCCEEDED(hr))hr=brand_.Load(device,brandFile);
        const bool withPanel=QqtNativeLoginPanelReady()!=0;
        if(SUCCEEDED(hr) && withPanel)hr=panel_.Load(device,panelFile);
        const bool withNotice=withPanel && GetFileAttributesA(noticeFile)!=INVALID_FILE_ATTRIBUTES;
        if(SUCCEEDED(hr) && withNotice)hr=notice_.Load(device,noticeFile,1);
        if(FAILED(hr))return hr;
        DWORD state=0;hr=device->CreateStateBlock(D3DSBT_ALL,&state);if(FAILED(hr))return hr;
        D3DVIEWPORT8 full{UINT(area.x),UINT(area.y),UINT(area.width),UINT(area.height),0,1};
        hr=device->SetViewport(&full);
        auto rs=[&](D3DRENDERSTATETYPE k,DWORD v){if(SUCCEEDED(hr))hr=device->SetRenderState(k,v);};
        auto ts=[&](DWORD stage,D3DTEXTURESTAGESTATETYPE k,DWORD v){if(SUCCEEDED(hr))hr=device->SetTextureStageState(stage,k,v);};
        if(SUCCEEDED(hr))hr=device->SetVertexShader(D3DFVF_XYZRHW|D3DFVF_TEX1);
        if(SUCCEEDED(hr))hr=device->SetPixelShader(0);
        rs(D3DRS_ZENABLE,FALSE);rs(D3DRS_ZWRITEENABLE,FALSE);rs(D3DRS_STENCILENABLE,FALSE);
        rs(D3DRS_ALPHATESTENABLE,FALSE);rs(D3DRS_ALPHABLENDENABLE,TRUE);
        rs(D3DRS_SRCBLEND,D3DBLEND_SRCALPHA);rs(D3DRS_DESTBLEND,D3DBLEND_INVSRCALPHA);
        rs(D3DRS_BLENDOP,D3DBLENDOP_ADD);rs(D3DRS_LIGHTING,FALSE);rs(D3DRS_FOGENABLE,FALSE);
        rs(D3DRS_CULLMODE,D3DCULL_NONE);rs(D3DRS_COLORWRITEENABLE,15);rs(D3DRS_FILLMODE,D3DFILL_SOLID);
        rs(D3DRS_CLIPPING,FALSE);rs(D3DRS_CLIPPLANEENABLE,0);
        ts(0,D3DTSS_COLOROP,D3DTOP_SELECTARG1);ts(0,D3DTSS_COLORARG1,D3DTA_TEXTURE);
        ts(0,D3DTSS_ALPHAOP,D3DTOP_SELECTARG1);ts(0,D3DTSS_ALPHAARG1,D3DTA_TEXTURE);
        ts(0,D3DTSS_ADDRESSU,D3DTADDRESS_CLAMP);ts(0,D3DTSS_ADDRESSV,D3DTADDRESS_CLAMP);
        ts(0,D3DTSS_MAGFILTER,D3DTEXF_LINEAR);ts(0,D3DTSS_MINFILTER,D3DTEXF_LINEAR);ts(0,D3DTSS_MIPFILTER,D3DTEXF_NONE);
        ts(0,D3DTSS_TEXCOORDINDEX,0);ts(0,D3DTSS_TEXTURETRANSFORMFLAGS,D3DTTFF_DISABLE);
        ts(1,D3DTSS_COLOROP,D3DTOP_DISABLE);
        auto draw=[&](Art& art,float x,float y,float w,float h,float sourceY=0.0f,float sourceH=0.0f,float sourceX=0.0f,float sourceW=0.0f) {
            struct Vertex { float x,y,z,rhw,u,v; };
            float l=area.x+x*area.width/800-0.5f,t=area.y+y*area.height/600-0.5f;
            float r=area.x+(x+w)*area.width/800-0.5f,b=area.y+(y+h)*area.height/600-0.5f;
            float cl=std::max(l,float(clip.x1)-0.5f),ct=std::max(t,float(clip.y1)-0.5f);
            float cr=std::min(r,float(clip.x2)-0.5f),cb=std::min(b,float(clip.y2)-0.5f);
            if(cr<=cl || cb<=ct)return;
            if(sourceW==0)sourceW=float(art.width);
            float u0=(sourceX+(cl-l)/(r-l)*sourceW)/art.tw,u1=(sourceX+(cr-l)/(r-l)*sourceW)/art.tw;
            if(sourceH==0)sourceH=float(art.height);
            float v0=(sourceY+(ct-t)/(b-t)*sourceH)/art.th,v1=(sourceY+(cb-t)/(b-t)*sourceH)/art.th;
            Vertex quad[]={{cl,ct,0,1,u0,v0},{cr,ct,0,1,u1,v0},{cl,cb,0,1,u0,v1},{cr,cb,0,1,u1,v1}};
            if(SUCCEEDED(hr))hr=device->SetTexture(0,art.texture);
            if(SUCCEEDED(hr))hr=device->DrawPrimitiveUP(D3DPT_TRIANGLESTRIP,2,quad,sizeof(Vertex));
        };
        LoginNotice::state.Refresh();
        auto& update=LoginNotice::state;
        bool showUpdate=update.Visible();
        if(showUpdate && (FAILED(updatePanel_.Load(device,"object/ui/login/qqt_login_notice_panel.bgra")) || FAILED(updateThumb_.Load(device,"object/ui/login/qqt_login_notice_thumb.bgra"))))showUpdate=false;
        draw(background_,0,0,800,600);
        if(showUpdate)draw(brand_,335,25,145,108);else draw(brand_,loginBrandX,loginBrandY,loginBrandWidth,loginBrandHeight);
        if(withPanel)draw(panel_,0,0,800,600);
        if(showUpdate) {
            using namespace LoginNotice;
            // Preserve header/footer proportions; only the blank middle stretches.
            const float head=350.0f*W/1024,foot=146.0f*W/1024;
            const float sy=float(updatePanel_.height)/1536;
            draw(updatePanel_,X,Y,W,head,0,350*sy);
            draw(updatePanel_,X,Y+head,W,H-head-foot,350*sy,1040*sy);
            draw(updatePanel_,X,Y+H-foot,W,foot,1390*sy,146*sy);
            // The bottom arrow belongs to the compressed middle; cover that
            // slice at its original aspect ratio so its hit area stays legible.
            const float sx=float(updatePanel_.width)/1024;
            draw(updatePanel_,X+242,Y+198,23,22,1285*sy,78*sy,860*sx,82*sx);
            if(updateRevision_!=update.revision || updateScroll_!=update.scroll || !updateText_.texture) {
                std::vector<unsigned char> pixels;
                if(LoginNoticeRaster(pixels)) {
                    updateText_.Clear();updateText_.width=TextW*2;updateText_.height=TextH*2;updateText_.tw=512;updateText_.th=512;
                    hr=device->CreateTexture(512,512,1,0,D3DFMT_A8R8G8B8,D3DPOOL_MANAGED,&updateText_.texture);
                    if(SUCCEEDED(hr)) {D3DLOCKED_RECT bits{};hr=updateText_.texture->LockRect(0,&bits,nullptr,0);if(SUCCEEDED(hr)){for(int row=0;row<512;++row){auto* out=static_cast<unsigned char*>(bits.pBits)+size_t(row)*bits.Pitch;std::memset(out,0,512*4);if(row<TextH*2)std::memcpy(out,pixels.data()+size_t(row)*TextW*8,TextW*8);}hr=updateText_.texture->UnlockRect(0);}if(SUCCEEDED(hr)){updateRevision_=update.revision;updateScroll_=update.scroll;}}
                }
            }
            if(updateText_.texture)draw(updateText_,TextX,TextY,TextW,TextH);
            draw(updateThumb_,ThumbX,float(update.ThumbY()),25,22);
        }
        if(update.EntryVisible()) {
            if(!updateButton_.texture || updateButtonOpen_!=int(update.expanded)) {
                std::vector<unsigned char> pixels;int width=0,height=0;
                if(LoginNoticeButtonRaster(pixels,width,height)) {
                    hr=updateButton_.Upload(device,UINT(width),UINT(height),pixels);
                    if(SUCCEEDED(hr))updateButtonOpen_=int(update.expanded);
                }
            }
            if(updateButton_.texture){auto button=update.ButtonRect();draw(updateButton_,float(button.left),float(button.top),float(button.right-button.left),float(button.bottom-button.top));}
        }
        if(withNotice && notice_.stripeSpan && SUCCEEDED(hr)) {
            // Both verified 1.5x/36px and 2x/48px atlases store a continuous
            // reading line. Source slices stay inside the bottom viewport;
            // neither glyph movement nor a cursor repaint can touch a hero.
            const float texelScale=notice_.rowHeight/24.0f;
            const UINT period=notice_.stripeSpan+notice_.rowHeight*4;
            const DWORD elapsed=GetTickCount()-loginNoticeStartedAt;
            UINT source=UINT((uint64_t(elapsed)*28*notice_.rowHeight/24000)%period),remaining=714*notice_.rowHeight/24;
            float destination=54.0f;
            while(remaining && SUCCEEDED(hr)) {
                if(source>=notice_.stripeSpan) {
                    UINT gap=std::min(remaining,period-source);
                    remaining-=gap;destination+=gap/texelScale;source=(source+gap)%period;
                    continue;
                }
                UINT tile=source/notice_.width,column=source%notice_.width;
                UINT count=std::min({remaining,notice_.stripeSpan-source,notice_.width-column});
                float left=area.x+destination*area.width/800-0.5f;
                float top=area.y+574.0f*area.height/600-0.5f;
                float right=area.x+(destination+count/texelScale)*area.width/800-0.5f;
                float bottom=area.y+598.0f*area.height/600-0.5f;
                float cl=std::max(left,float(clip.x1)-0.5f),ct=std::max(top,float(clip.y1)-0.5f);
                float cr=std::min(right,std::min(float(clip.x2)-0.5f,area.x+768.0f*area.width/800-0.5f));
                float cb=std::min(bottom,std::min(float(clip.y2)-0.5f,area.y+596.0f*area.height/600-0.5f));
                if(cr>cl && cb>ct) {
                    float u0=(column+(cl-left)/(right-left)*count)/notice_.tw;
                    float u1=(column+(cr-left)/(right-left)*count)/notice_.tw;
                    float v0=(tile*notice_.rowHeight+(ct-top)/(bottom-top)*notice_.rowHeight)/notice_.th;
                    float v1=(tile*notice_.rowHeight+(cb-top)/(bottom-top)*notice_.rowHeight)/notice_.th;
                    struct Vertex {float x,y,z,rhw,u,v;};
                    Vertex quad[]={{cl,ct,0,1,u0,v0},{cr,ct,0,1,u1,v0},{cl,cb,0,1,u0,v1},{cr,cb,0,1,u1,v1}};
                    hr=device->SetTexture(0,notice_.texture);
                    if(SUCCEEDED(hr))hr=device->DrawPrimitiveUP(D3DPT_TRIANGLESTRIP,2,quad,sizeof(Vertex));
                }
                remaining-=count;destination+=count/texelScale;source=(source+count)%period;
            }
        }
        if(withPanel && SUCCEEDED(hr)) {
            const LONG controls=InterlockedCompareExchange(&loginControlState,0,0);
            hr=device->SetTexture(0,nullptr);
            if(SUCCEEDED(hr))hr=device->SetVertexShader(D3DFVF_XYZRHW|D3DFVF_DIFFUSE);
            ts(0,D3DTSS_COLOROP,D3DTOP_SELECTARG1);
            ts(0,D3DTSS_COLORARG1,D3DTA_DIFFUSE);
            ts(0,D3DTSS_ALPHAOP,D3DTOP_SELECTARG1);
            ts(0,D3DTSS_ALPHAARG1,D3DTA_DIFFUSE);
            auto solid=[&](float x,float y,float w,float h,DWORD color) {
                if(FAILED(hr))return;
                struct Vertex { float x,y,z,rhw;DWORD color; };
                float l=area.x+x*area.width/800-0.5f,t=area.y+y*area.height/600-0.5f;
                float r=area.x+(x+w)*area.width/800-0.5f,b=area.y+(y+h)*area.height/600-0.5f;
                l=std::max(l,float(clip.x1)-0.5f);t=std::max(t,float(clip.y1)-0.5f);
                r=std::min(r,float(clip.x2)-0.5f);b=std::min(b,float(clip.y2)-0.5f);
                if(r<=l || b<=t)return;
                Vertex quad[]={{l,t,0,1,color},{r,t,0,1,color},{l,b,0,1,color},{r,b,0,1,color}};
                hr=device->DrawPrimitiveUP(D3DPT_TRIANGLESTRIP,2,quad,sizeof(Vertex));
            };
            const DWORD blue=0xff247da6;
            for(int flag=0;flag<2;++flag)if(controls&(4<<flag)) {
                int x=flag?627:479;
                for(int step=0;step<4;++step)solid(float(x+2+step),float(419+step),2,2,blue);
                for(int step=0;step<7;++step)solid(float(x+5+step),float(422-step),2,2,blue);
            }
            const int selected=controls&3;
            solid(float(515+selected*66),521,45,3,0xffe7ad3b);
            if(controls&16)solid(606,560,61,3,0xffe7ad3b);
            if(controls&32)solid(696,560,61,3,0xffe7ad3b);
        }
        HRESULT restored=device->ApplyStateBlock(state);device->DeleteStateBlock(state);
        // A cursor tile may rasterize the new text but paints only that tile.
        // Keep the presentation dirty until the entire announcement was drawn.
        if(SUCCEEDED(hr) && clip.x1<=area.x+LoginNotice::X*area.width/800 && clip.y1<=area.y+LoginNotice::Y*area.height/600 &&
           clip.x2>=area.x+(LoginNotice::X+LoginNotice::W)*area.width/800 && clip.y2>=area.y+(LoginNotice::Y+LoginNotice::H)*area.height/600)update.dirty=false;
        if(FAILED(restored))return restored;
        return hr;
    }
};
