#pragma once
#if defined(QQT_SECURITY_EFFECT_TEST)
#include "tab_sample_test.h"
#include "tab_dinput_test.h"
#include "feature_commands.h"
#include <cmath>
#include <cstdio>

namespace QqtTabSampleTestNative {
template<class T> inline bool Read(uintptr_t p,T& out) {
    SIZE_T n=0;return ReadProcessMemory(GetCurrentProcess(),reinterpret_cast<void*>(p),&out,sizeof(out),&n) && n==sizeof(out);
}
template<class Reader> inline bool VersionWith(Reader read,uintptr_t base) {
    if(base!=0x400000) return false;
    IMAGE_DOS_HEADER dos{};if(!read(base,dos)||dos.e_magic!=IMAGE_DOS_SIGNATURE||dos.e_lfanew<0||dos.e_lfanew>4096)return false;
    IMAGE_NT_HEADERS32 nt{};if(!read(base+dos.e_lfanew,nt)||nt.Signature!=IMAGE_NT_SIGNATURE||
        nt.FileHeader.TimeDateStamp!=1423136074||nt.OptionalHeader.SizeOfImage!=14041088)return false;
    std::array<uint8_t,8> a{},b{},c{},e{};std::array<uint8_t,5> d{};
    // The predictor legitimately relocates the CALL at 5B7E44. Fingerprint
    // the adjacent instructions, never its address-dependent displacement.
    return read(0x610c3d,a)&&read(0x610d7b,b)&&read(0x5b7e1d,c)&&read(0x5b7e49,d)&&read(0x5b7e50,e)&&
        a==std::array<uint8_t,8>{0,0xe8,0xb4,0x3f,0xf9,0xff,0x84,0xc0}&&
        b==std::array<uint8_t,8>{0xe8,0x0a,0x2b,0xfc,0xff,0x8b,7,0x6a}&&
        c==std::array<uint8_t,8>{0x75,0x0a,0xc7,7,2,0,0,0}&&
        d==std::array<uint8_t,5>{0x8b,0x48,4,0x85,0xc9}&&
        e==std::array<uint8_t,8>{0x8b,0x40,8,0x2b,0xc1,0xa9,0xfc,0xff};
}
struct LocalReader {
    template<class T> bool operator()(uintptr_t p,T& out)const {return Read(p,out);}
};
inline bool Version() {
    return VersionWith(LocalReader{},reinterpret_cast<uintptr_t>(GetModuleHandleW(nullptr)));
}
inline QqtTabSampleTest::Detector detector;
inline uint32_t readyStage=0, lastReady=0;
inline bool attemptedReady=false;
inline uint32_t lastDinputScan=0;
inline bool attemptedDinputScan=false;
inline void Sample(void* layer,void* scene,bool supported) {
    if(!supported||!layer||!scene) return;
    static const bool version=Version();
    if(!version)return;
    const auto l=reinterpret_cast<uintptr_t>(layer), g=reinterpret_cast<uintptr_t>(scene);
    uintptr_t current=0,p=0;unsigned char watching=0;uint32_t stage=0,tick=0;uint16_t player=0;float x=0,y=0;
    if(!Read(l+0x7d4,current)||current!=g||!Read(l+0x56f04,watching)||watching||
        !Read(g+0x4b38,p)||!p||!Read(g+0x14,stage)||!Read(g+0x4b48,tick)||
        !Read(p+0x328,player)||!player||player>=20000||!Read(p+0x338,x)||!Read(p+0x33c,y)||
        !std::isfinite(x)||!std::isfinite(y)||x<0||y<0||x>=4096||y>=4096) {detector={};return;}
    const auto now=GetTickCount();char command[192];
    if(readyStage!=stage && (!attemptedReady || now-lastReady>=10000)) {
        attemptedReady=true;lastReady=now;
        std::snprintf(command,sizeof(command),"/qqt effect-test ready %u %u",stage,unsigned(player));
        if(QqtFeatureCommands::Send(1,command)) readyStage=stage;
    }
    QqtTabSampleTest::Bytes bytes;
    if(!Read(0x610c45,bytes.shoot)||!Read(0x610d83,bytes.gate)||!Read(0x5b7e25,bytes.wall)||!Read(0x5b7e4e,bytes.branch))return;
    // These hooks persist while the supplied DLL's option is enabled. Four
    // checks per second avoid per-frame hashing and do not depend on the
    // short-lived writes performed inside the game's update function.
    if(!attemptedDinputScan || now-lastDinputScan>=250) {
        attemptedDinputScan=true;lastDinputScan=now;
        bytes.knownDinputWall=QqtTabDinputTest::InstalledWith(LocalReader{});
    }
    const unsigned hit=detector.Observe(bytes,stage,player,now,true);
    if(!hit)return;
    const char* signature=hit==3?"tab-dinput":(hit==1?"tab-a":"tab-b");
    std::snprintf(command,sizeof(command),"/qqt effect-test report %s %u %u %u %u %u",
        signature,stage,unsigned(player),tick,unsigned(x),unsigned(y));
    QqtFeatureCommands::Send(1,command);
}
}
#else
namespace QqtTabSampleTestNative {inline void Sample(void*,void*,bool) {}}
#endif
