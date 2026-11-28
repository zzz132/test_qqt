#pragma once
#include "font_sampling.h"
// Preserve the shipped glyph shapes/advances. Only the pinned GFX font cache
// receives coverage filtering at fractional output scales; sprite art is untouched.
#include "../qqt-features/memory_patch_observer_win32_v2.h"

namespace QqtText {
static const GUID cacheTag={0x418dd1ea,0x0297,0x4a47,{0x8c,0x86,0x26,0xa3,0xba,0x2b,0xe0,0x16}};
using Draw=DWORD(__thiscall*)(void*,float,float,const char*,DWORD,float,float);
using Entry=void*(__thiscall*)(void*,DWORD);
static Draw originalDraw=nullptr;
static unsigned char* gfxBase=nullptr;
static bool (*fractionalScale)(IDirect3DDevice8*)=nullptr;

static void MarkCache(void* object) {
    const auto* font=static_cast<const unsigned char*>(object);
    auto* renderer=*reinterpret_cast<unsigned char* const*>(font+0x460);
    const DWORD image=*reinterpret_cast<const DWORD*>(font+0x45c);
    if(!renderer || !image)return;
    const auto* pool=renderer+0x60054;
    const auto* first=*reinterpret_cast<unsigned char* const*>(pool+4);
    const auto* end=*reinterpret_cast<unsigned char* const*>(pool+8);
    const size_t slot=image&0xffffu;
    if(!first || end<first || slot>=size_t(end-first)/0x20)return;
    const auto* surface=first+slot*0x20;
    const auto* handles=*reinterpret_cast<const DWORD* const*>(surface+0x14);
    if(!handles || surface[0xc]!=1 || surface[0xd]!=1)return;
    auto lookup=reinterpret_cast<Entry>(gfxBase+0x8e74);
    const auto* entry=static_cast<const unsigned char*>(lookup(gfxBase+0x4e128,handles[0]));
    if(!entry)return;
    auto* texture=*reinterpret_cast<IDirect3DTexture8* const*>(entry+4);
    if(!texture)return;
    DWORD tag=0,size=sizeof(tag);
    if(SUCCEEDED(texture->GetPrivateData(cacheTag,&tag,&size)) && tag==1)return;
    tag=1;texture->SetPrivateData(cacheTag,&tag,sizeof(tag),0);
}
static DWORD __fastcall DrawText(void* font,void*,float x,float y,const char* text,DWORD color,float scale,float depth) {
    MarkCache(font);
    const auto* data=static_cast<const unsigned char*>(font);
    auto* renderer=*reinterpret_cast<unsigned char* const*>(data+0x460);
    auto* device=renderer?*reinterpret_cast<IDirect3DDevice8**>(renderer+0x20):nullptr;
    if(!device)return originalDraw(font,x,y,text,color,scale,depth);
    const bool fractional=fractionalScale && fractionalScale(device);
    if(*reinterpret_cast<const int*>(data+4)<0 || *reinterpret_cast<const int*>(data+0x450)<=0)return 1;
    // Keep the engine's GBK decoder, fixed advances, size and baseline logic.
    // Its cache cells touch one another. Sampling their outer edges linearly
    // bleeds the next glyph, so each quad addresses its own texel centers.
    using Layout=void(__thiscall*)(void*,float,float,const char*,float);
    using Quad=DWORD(__thiscall*)(void*,float*,DWORD,DWORD,DWORD);
    reinterpret_cast<Layout>(gfxBase+0xdeb6)(font,x,y,text,scale);
    const int count=*reinterpret_cast<const int*>(gfxBase+0x4e1b0);
    if(count<0 || count>256)return 1;
    const DWORD image=*reinterpret_cast<const DWORD*>(data+0x45c);
    for(int i=0;i<count;++i) {
        float vertices[20];std::memcpy(vertices,gfxBase+0x4e1b8+i*80,sizeof(vertices));
        if(!fractional)QqtFont::BiasPointSample(vertices);
        else for(int axis=3;axis<=4;++axis) {
            float low=vertices[axis],high=low;
            for(int n=1;n<4;++n){low=std::min(low,vertices[n*5+axis]);high=std::max(high,vertices[n*5+axis]);}
            if(high-low>=1)for(int n=0;n<4;++n)vertices[n*5+axis]=std::clamp(vertices[n*5+axis],low+0.5f,high-0.5f);
        }
        reinterpret_cast<Quad>(gfxBase+0x5c51)(renderer,vertices,image,color,0);
    }
    return 0;
}
static bool TryInstallConfigured() {
    if(originalDraw)return true;
    wchar_t path[32768]{};
    DWORD length=GetModuleFileNameW(nullptr,path,32768);
    if(!length || length>=32768)return false;
    std::wstring config(path,length);
    const size_t slash=config.find_last_of(L"\\/");if(slash==std::wstring::npos)return false;
    config.resize(slash);config+=L"\\config\\HDUI.ini";
    if(GetPrivateProfileIntW(L"Text",L"smooth",0,config.c_str())!=1)return false;
    HMODULE module=GetModuleHandleW(L"GFX.dll");if(!module)return false;
    length=GetModuleFileNameW(module,path,32768);
    std::vector<unsigned char> bytes;QqtHD::Digest hash{};
    if(!length || length>=32768 || !QqtHD::ReadFile(std::wstring(path,length),bytes,8*1024*1024) ||
       !QqtHD::FileHash(bytes,hash) || QqtHD::Hex(hash)!=L"a05e88b2c814287fd16f6965e885841acd4f469d81e60e7b0f6d4d67569ef386")return false;
    auto* base=reinterpret_cast<unsigned char*>(module);
    auto** draw=reinterpret_cast<void**>(base+0x3f3e8);
    if(*draw!=base+0x1505)return false;
    void* observedReplacement = reinterpret_cast<void*>(&DrawText);
    QqtMemoryPatchObservationV2::WriteGuard observation(23, draw, &observedReplacement, sizeof(observedReplacement));
    DWORD protection=0;if(!VirtualProtect(draw,sizeof(*draw),PAGE_READWRITE,&protection))return false;
    gfxBase=base;originalDraw=reinterpret_cast<Draw>(*draw);*draw=reinterpret_cast<void*>(&DrawText);
    DWORD ignored=0;const BOOL observationRestored = VirtualProtect(draw,sizeof(*draw),protection,&ignored);
    observation.Complete(observationRestored != FALSE);
    ScaleLog("original GBK12 text: coverage filtering at fractional output scales");
    return true;
}
static bool InstallConfigured() {
    try{return TryInstallConfigured();}
    catch(const std::bad_alloc&){ScaleLog("text filtering unavailable; original text retained");return false;}
}
class Sampling {
    IDirect3DDevice8* device_=nullptr;
    DWORD mag_=0,min_=0,colorOp_=0,colorArg_=0;
public:
    Sampling(IDirect3DDevice8* device,bool fractional) {
        if(!originalDraw || !fractional)return;
        IDirect3DBaseTexture8* texture=nullptr;
        if(FAILED(device->GetTexture(0,&texture)) || !texture)return;
        DWORD tag=0,size=sizeof(tag);
        const bool font=SUCCEEDED(texture->GetPrivateData(cacheTag,&tag,&size)) && tag==1;
        texture->Release();if(!font)return;
        if(FAILED(device->GetTextureStageState(0,D3DTSS_MAGFILTER,&mag_)) ||
           FAILED(device->GetTextureStageState(0,D3DTSS_MINFILTER,&min_)) ||
           FAILED(device->GetTextureStageState(0,D3DTSS_COLOROP,&colorOp_)) ||
           FAILED(device->GetTextureStageState(0,D3DTSS_COLORARG1,&colorArg_)))return;
        device_=device;
        device_->SetTextureStageState(0,D3DTSS_MAGFILTER,D3DTEXF_LINEAR);
        device_->SetTextureStageState(0,D3DTSS_MINFILTER,D3DTEXF_LINEAR);
        // The legacy cache is white ink on transparent black. Filtering both
        // RGB and alpha would apply coverage twice and create dark fringes.
        device_->SetTextureStageState(0,D3DTSS_COLOROP,D3DTOP_SELECTARG1);
        device_->SetTextureStageState(0,D3DTSS_COLORARG1,D3DTA_TFACTOR);
    }
    ~Sampling(){if(device_){
        device_->SetTextureStageState(0,D3DTSS_MAGFILTER,mag_);device_->SetTextureStageState(0,D3DTSS_MINFILTER,min_);
        device_->SetTextureStageState(0,D3DTSS_COLOROP,colorOp_);device_->SetTextureStageState(0,D3DTSS_COLORARG1,colorArg_);
    }}
};
}
