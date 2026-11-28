#pragma once

// The pinned GFX font cache submits integer texel edges with POINT sampling.
// At an even output scale those edges meet physical pixel centres. Different
// triangle interpolators can then select opposite sides of the same edge,
// cutting the first row/column or leaving holes in one-pixel strokes.
// Bias ONLY cached glyph UVs into that texel. Font pixels, layout, advances,
// colour, shadows and geometry remain native. No font substitution is used.
#include "../qqt-features/memory_patch_observer_win32_v2.h"

namespace QqtFont {
using Draw=DWORD(__thiscall*)(void*,float,float,const char*,DWORD,float,float);
using Generate=void(__thiscall*)(void*,float,float,const char*,float);
using Quad=DWORD(__thiscall*)(void*,float*,DWORD,DWORD,DWORD);
static Draw original=nullptr;
static Generate generate=nullptr;
static Quad quad=nullptr;
static unsigned char* engine=nullptr;
static std::mutex installMutex;
static constexpr float texelBias=1.0f/4096.0f;

// Shared with the optional coverage-filtering renderer. Do not install two
// hooks on the same native cached-font method.
inline void BiasPointSample(float* vertices) {
    for(int corner=0;corner<4;++corner) {
        vertices[corner*5+3]+=texelBias;
        vertices[corner*5+4]+=texelBias;
    }
}

static DWORD __fastcall DrawGlyphs(void* font,void*,float x,float y,const char* text,
                                   DWORD color,float size,float spacing) {
    auto* fields=static_cast<unsigned char*>(font);
    if(*reinterpret_cast<int*>(fields+4)<0 || *reinterpret_cast<int*>(fields+0x450)<=0)
        return original(font,x,y,text,color,size,spacing);
    generate(font,x,y,text,size);
    const int count=*reinterpret_cast<int*>(engine+0x4e1b0);
    // The original parser/vertex plane has 256 cached-glyph entries.
    if(count<0 || count>256)return original(font,x,y,text,color,size,spacing);
    auto* vertices=reinterpret_cast<const float*>(engine+0x4e1b8);
    void* api=*reinterpret_cast<void**>(fields+0x460);
    const DWORD image=*reinterpret_cast<DWORD*>(fields+0x45c);
    for(int glyph=0;glyph<count;++glyph) {
        float mapped[20];std::memcpy(mapped,vertices+glyph*20,sizeof(mapped));
        BiasPointSample(mapped);
        quad(api,mapped,image,color,0);
    }
    return 0; // Native cached-font draw returns success HRESULT, including empty text.
}

[[maybe_unused]] static bool Install() {
    std::lock_guard<std::mutex> lock(installMutex);
    if(original)return true;
    HMODULE module=GetModuleHandleW(L"GFX.dll");if(!module)return false;
    wchar_t path[32768]{};const DWORD length=GetModuleFileNameW(module,path,32768);
    std::vector<unsigned char> bytes;QqtHD::Digest signature{};
    if(!length || length>=32768 || !QqtHD::ReadFile(std::wstring(path,length),bytes,8*1024*1024) ||
       !QqtHD::FileHash(bytes,signature) ||
       QqtHD::Hex(signature)!=L"a05e88b2c814287fd16f6965e885841acd4f469d81e60e7b0f6d4d67569ef386")return false;
    auto* base=reinterpret_cast<unsigned char*>(module);
    auto** table=reinterpret_cast<void**>(base+0x3f3e4);
    if(table[1]!=base+0x1505)return false;
    void* observedReplacement = reinterpret_cast<void*>(&DrawGlyphs);
    QqtMemoryPatchObservationV2::WriteGuard observation(21, table + 1, &observedReplacement, sizeof(observedReplacement));
    DWORD protection=0;
    if(!VirtualProtect(table+1,sizeof(void*),PAGE_READWRITE,&protection))return false;
    engine=base;original=reinterpret_cast<Draw>(table[1]);
    generate=reinterpret_cast<Generate>(base+0xdeb6);
    quad=reinterpret_cast<Quad>(base+0x5c51);
    table[1]=reinterpret_cast<void*>(&DrawGlyphs);
    DWORD ignored=0;const BOOL observationRestored = VirtualProtect(table+1,sizeof(void*),protection,&ignored);
    observation.Complete(observationRestored != FALSE);
    ScaleLog("native font sampling: original GBK12; glyph texel-edge ties resolved");
    return true;
}
} // namespace QqtFont
