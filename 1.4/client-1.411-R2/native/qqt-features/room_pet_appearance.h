#pragma once
#include <windows.h>
#include <cstdint>
#include <cstring>

namespace QqtRoomPetAppearance {
template<class T> inline T Read(void* object, size_t offset) {
    T value{}; std::memcpy(&value, static_cast<unsigned char*>(object)+offset, sizeof(value)); return value;
}
using Add = void (__thiscall*)(void*, unsigned, void*, unsigned, unsigned short);
using Remove = void (__thiscall*)(void*, unsigned);
using ModelLookup = int32_t (__stdcall*)(void*,unsigned,unsigned short,unsigned*);

inline bool ResolveModel(void* pet,unsigned type,unsigned short level,unsigned& model) {
    // CPet::SetType uses this resource interface to resolve the visual model.
    // Its +8/+0xc fields remain zero in the supported retail client; comparing
    // them with the requested type/level reloads the pet on every UI tick.
    void* resources=Read<void*>(pet,0x18);
    if (!resources) return false;
    void* vtable=Read<void*>(resources,0);
    if (!vtable) return false;
    auto lookup=Read<ModelLookup>(vtable,0x3c);
    if (!lookup) return false;
    unsigned rawModel=0;
    model=0;
    if (lookup(resources,type,level,&rawModel)<0 || !rawModel) return false;
    // SetType packs (category=0x24, raw index, variant=1) through 0x425400
    // before storing +0x10. Compare the same representation; raw 108 and
    // stored 0x24006c01 are the SAME model, not a reason to reload it.
    model=0x24000001u | ((rawModel & 0xffffu)<<8);
    return true;
}

// CRoomDemoNew owns CPetsManager at +4 and eight actor wrappers at +0x230.
// CPet stores its owner/model at +0x1c/+0x10. The retail constructor and
// SetOwner both write +0x1c; SetType stores the resolved model at +0x10.
// Reloading an unchanged pet resets its position, movement queue and timers
// before SetType checks whether its model is already loaded. Use those methods
// only when owner/model changes (or a failed initial load needs retrying);
// do not create peers, change seats, or replace the waiting-room actor.
inline bool Apply(void* room, unsigned seat, unsigned type, unsigned level, Add add, Remove remove) {
    if (!room || seat>=8 || type>0x7fffffff || level>0xffff || bool(type)!=bool(level) || !add || !remove) return false;
    auto* manager=static_cast<unsigned char*>(room)+4;
    void* wrapper=Read<void*>(room,0x230+seat*sizeof(uint32_t));
    if (!wrapper) return false;
    void* owner=Read<void*>(wrapper,4);
    if (!owner) return false;
    void* pet=Read<void*>(manager,4+seat*sizeof(uint32_t));
    if (!type) {
        if (pet && Read<void*>(pet,0x1c)) remove(manager,seat);
    } else if (!pet || Read<void*>(pet,0x1c)!=owner || !Read<void*>(pet,0x20)) {
        add(manager,seat,owner,type,static_cast<unsigned short>(level));
    } else {
        unsigned model=0;
        if (!ResolveModel(pet,type,static_cast<unsigned short>(level),model)) return false;
        if (Read<unsigned>(pet,0x10)!=model)
            add(manager,seat,owner,type,static_cast<unsigned short>(level));
    }
    return true;
}

inline bool Ready() {
    auto* base=reinterpret_cast<unsigned char*>(GetModuleHandleW(nullptr));
    if (reinterpret_cast<uintptr_t>(base)!=0x400000) return false;
    // Fingerprint the original room getter and both CPetsManager methods.
    constexpr unsigned char getter[]={0x55,0x8b,0xec,0x83,0xec,0x44,0x53,0x56,0x57,0x6a,0x00,0x68,0xc0,0xb2,0x7d,0};
    constexpr unsigned char add[]={0x55,0x8b,0xec,0x6a,0xff,0x68,0xfb,0x5b,0x64,0};
    constexpr unsigned char remove[]={0x55,0x8b,0xec,0x83,0xec,0x44,0x53,0x56,0x57};
    constexpr unsigned char resolve[]={0x8d,0x4d,0xe4,0x51,0x66,0x8b,0x55,0x0c,0x52,
        0x8b,0x45,0x08,0x50,0x8b,0x4d,0xf0,0x8b,0x51,0x18,0x8b,0x45,0xf0,0x8b,
        0x48,0x18,0x8b,0x01,0x52,0xff,0x50,0x3c,0x89,0x45,0xec};
    constexpr unsigned char modelStore[]={0x8b,0x45,0xf0,0x8b,0x4d,0xe0,0x89,0x48,0x10};
    constexpr unsigned char packCall[]={0x6a,0x01,0x8b,0x45,0xe4,0x50,0x6a,0x24,
        0xe8,0x4a,0x2b,0xfc,0xff,0x83,0xc4,0x0c,0x89,0x45,0xe0};
    constexpr unsigned char packThunk[]={0xe9,0x68,0x19,0x01,0x00};
    constexpr unsigned char packModel[]={
        0x55,0x8b,0xec,0x83,0xec,0x40,0x53,0x56,0x57,0x8b,0x45,0x08,
        0x25,0xff,0,0,0,0xc1,0xe0,0x18,0x8b,0x4d,0x0c,0x81,0xe1,0xff,0xff,0,0,
        0xc1,0xe1,0x08,0x0b,0xc1,0x8b,0x55,0x10,0x83,0xe2,0x7f,0x0b,0xc2,
        0x5f,0x5e,0x5b,0x8b,0xe5,0x5d,0xc3};
    return !std::memcmp(base+0x59360,getter,sizeof(getter)) &&
        !std::memcmp(base+0x52df0,add,sizeof(add)) && !std::memcmp(base+0x52f70,remove,sizeof(remove)) &&
        !std::memcmp(base+0x50ed3,resolve,sizeof(resolve)) &&
        !std::memcmp(base+0x50ff8,modelStore,sizeof(modelStore)) &&
        !std::memcmp(base+0x50f3c,packCall,sizeof(packCall)) &&
        !std::memcmp(base+0x13a93,packThunk,sizeof(packThunk)) &&
        !std::memcmp(base+0x25400,packModel,sizeof(packModel));
}
inline bool Refresh(unsigned seat,unsigned type,unsigned level) {
    if (!Ready()) return false;
    // Same RTTI-checked lookup as retail room_changePlayer (0x459360).
    // It returns null outside the waiting room, including an active match.
    using Singleton=void* (__cdecl*)();
    using Getter=void* (__thiscall*)(void*);
    using Cast=void* (__cdecl*)(void*,int,void*,void*,int);
    void* host=reinterpret_cast<Singleton>(0x427670)();
    if (!host) return false;
    void* screenHost=reinterpret_cast<Getter>(0x45c1b0)(host);
    if (!screenHost) return false;
    void* screen=reinterpret_cast<Getter>(0x459740)(screenHost);
    if (!screen) return false;
    void* room=reinterpret_cast<Cast>(0x6201f4)(screen,0,reinterpret_cast<void*>(0x7d9f80),reinterpret_cast<void*>(0x7db2c0),0);
    return Apply(room,seat,type,level,reinterpret_cast<Add>(0x452df0),reinterpret_cast<Remove>(0x452f70));
}
}
