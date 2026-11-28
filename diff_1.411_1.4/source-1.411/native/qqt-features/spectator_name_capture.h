#pragma once
#include <cmath>
#ifdef _MSC_VER
#include <intrin.h>
#endif
#if defined(QQT_NEWBIE_HEAD_PROBE) || defined(QQT_NEWBIE_HEAD_COLOR)
#include "newbie_head_name_probe.h"
#endif
namespace QqtScreenNameCapture {
using Draw = void (__thiscall*)(void*);
inline Draw original = nullptr;
inline bool VisibleCaller(uintptr_t caller) {
    // Native branches dedicated to unobstructed nameplates.
    return caller==0x5ac789 || caller==0x5aef20 || caller==0x5af29e;
}
inline bool VisibleNameObject(void* object,uintptr_t caller) {
    if(!object)return false;
    if(VisibleCaller(caller))return true;
    // These two return addresses are shared by the +40c name selector and
    // +48c in-house arrow selector. Accept only the exact name object the
    // native renderer selected; never enumerate actors or accept the arrow.
    if(caller!=0x5ac764 && caller!=0x5aeedf)return false;
    void* actor=field<void*>(object,4);
    return actor && field<void*>(actor,0x40c)==object && field<void*>(actor,0x48c)!=object;
}
inline void Collect(void* object,uintptr_t caller) {
    auto& s=QqtScreen::Get();
    if(!s.frameBoundaryAvailable||s.mode!=1||!s.wanted||GetTickCount64()-s.heartbeat.load()>=250)return;
    if(!VisibleNameObject(object,caller))return;
    void* actor=field<void*>(object,4);if(!actor)return;
    unsigned id=field<uint16_t>(actor,0x328);if(!id||id>=20000)return;
    const auto* text=static_cast<const char*>(actor)+0x380;
    size_t len=0;while(len<20&&text[len])++len;if(!len)return;
    const float fx=field<float>(actor,0x338),fy=field<float>(actor,0x33c);
    if(!std::isfinite(fx)||!std::isfinite(fy)||fx<0||fy<0||fx>100000||fy>100000)return;
    // These are the exact camera and anchor used by native 5d305d..5d311c.
    void* layer=native<void* (__cdecl*)()>(0x5a1de1)();if(!layer)return;
    const int x=int(fx)-field<int>(layer,0x56fec)+10-8;
    int y=int(fy)-field<int>(layer,0x56ff0)-71-20;
    if(x<0||x>=600||y < -100||y>=520)return;
    y=std::max(0,y);
    QqtScreenNames::Name name{id,x,y,std::string(text,len)};
    for(auto& old:s.pendingNames)if(old.id==id){old=name;return;}
    if(s.pendingNames.size()<8)s.pendingNames.push_back(name);
}
static void __fastcall Hook(void* object,void*) {
#if defined(QQT_NEWBIE_HEAD_PROBE) || defined(QQT_NEWBIE_HEAD_COLOR)
    // The installed native head renderer draws cached child labels first.
    // Nested name draws must restore the enclosing actor's role colour.
    struct RestoreColor {
        unsigned char flag = QqtNewbieHeadNameProbe::g_override;
        uint32_t color = QqtNewbieHeadNameProbe::g_color;
        ~RestoreColor() {
            QqtNewbieHeadNameProbe::g_override = flag;
            QqtNewbieHeadNameProbe::g_color = color;
        }
    } restoreColor;
#endif
#ifdef _MSC_VER
    const uintptr_t caller=reinterpret_cast<uintptr_t>(_ReturnAddress());
#else
    const uintptr_t caller=reinterpret_cast<uintptr_t>(__builtin_return_address(0));
#endif
    Collect(object,caller);
#if defined(QQT_NEWBIE_HEAD_PROBE) || defined(QQT_NEWBIE_HEAD_COLOR)
#if defined(QQT_NEWBIE_HEAD_PROBE)
    QqtNewbieHeadNameProbe::Observe(object, caller, true);
#else
    QqtNewbieHeadNameProbe::Observe(object, caller, false);
#endif
#endif
    original(object);
}
inline bool Install() {
    if(original)return true;
    // identifyClient() is checked by the caller as well. Do not guess offsets
    // for another binary or replace an unknown third-party hook.
    const unsigned char a[]={0x8b,0x8e,0x0c,0x04,0,0,0x8b,0x01,0xff,0x50,0x0c};
    const unsigned char b[]={0x8b,0x8e,0x0c,0x04,0,0,0x85,0xc9,0x74,0x05,0x8b,0x01,0xff,0x50,0x0c};
    const unsigned char name[]={0x8b,0x45,0xfc,0x8b,0x40,0x04,0x8b,0x88,0xfc,0x03,0,0};
    const unsigned char sharedName[]={0x8b,0x8e,0x0c,0x04,0,0,0xeb,0x52};
    const unsigned char sharedArrow[]={0x8b,0x8e,0x8c,0x04,0,0};
    const unsigned char sharedCall[]={0x8b,0x01,0xff,0x50,0x0c};
    if(memcmp(reinterpret_cast<void*>(0x5ac77e),a,sizeof(a))||
       memcmp(reinterpret_cast<void*>(0x5aef15),a,sizeof(a))||
       memcmp(reinterpret_cast<void*>(0x5af28f),b,sizeof(b))||
       memcmp(reinterpret_cast<void*>(0x5d30b5),name,sizeof(name))||
       memcmp(reinterpret_cast<void*>(0x5ac6fd),sharedName,sizeof(sharedName))||
       memcmp(reinterpret_cast<void*>(0x5aee78),sharedName,sizeof(sharedName))||
       memcmp(reinterpret_cast<void*>(0x5ac751),sharedArrow,sizeof(sharedArrow))||
       memcmp(reinterpret_cast<void*>(0x5aeecc),sharedArrow,sizeof(sharedArrow))||
       memcmp(reinterpret_cast<void*>(0x5ac75f),sharedCall,sizeof(sharedCall))||
       memcmp(reinterpret_cast<void*>(0x5aeeda),sharedCall,sizeof(sharedCall))||
       *reinterpret_cast<uintptr_t*>(0x7a3400)!=0x5d3017)return false;
    original=reinterpret_cast<Draw>(0x5d3017);
    void* hook=reinterpret_cast<void*>(&Hook);
    if(!writeCode(reinterpret_cast<void*>(0x7a3400),&hook,sizeof(hook))){original=nullptr;return false;}
#if defined(QQT_NEWBIE_HEAD_PROBE) || defined(QQT_NEWBIE_HEAD_COLOR)
    QqtNewbieHeadNameProbe::InstallColorPatch();
#endif
    return true;
}
}
