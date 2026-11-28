// Owned x86 ABI facade for test-secondary-draw-position-native.py.
// Uses the production guard and pinned retail native entry addresses.
#include "../../native/qqt-features-adapted/turn_draw_position.h"

using NativeDraw = void (__thiscall*)(void*);

extern "C" int __stdcall DllMainCRTStartup(void*, unsigned, void*) { return 1; }

static void rawRestore(void* sprite, int x, int y) {
    *reinterpret_cast<int*>(static_cast<unsigned char*>(sprite) + 0x260) = x;
    *reinterpret_cast<int*>(static_cast<unsigned char*>(sprite) + 0x264) = y;
}

extern "C" __declspec(dllexport) unsigned __cdecl scoped_position_draw(
    void* sprite, int enabled, int originalX, int originalY,
    int drawX, int drawY, unsigned mode) {
    qqt_remote_draw::ScopedPosition guard(sprite,
        reinterpret_cast<qqt_remote_draw::SetPosition>(0x424990),
        enabled != 0, originalX, originalY, drawX, drawY);
    if (mode == 2) {
        rawRestore(sprite, originalX, originalY);
        return 0xabcdef02u;
    }
    reinterpret_cast<NativeDraw>(0x425220)(sprite);
    if (mode == 1) {
        rawRestore(sprite, originalX, originalY);
        return 0xabcdef01u;
    }
    volatile int afterDrawHeader = *reinterpret_cast<int*>(static_cast<unsigned char*>(sprite) + 0x260);
    (void)afterDrawHeader;
    rawRestore(sprite, originalX, originalY);
    return 0xabcdef00u;
}

extern "C" __declspec(dllexport) void __cdecl header_only_draw(
    void* sprite, int drawX, int drawY) {
    int& x = *reinterpret_cast<int*>(static_cast<unsigned char*>(sprite) + 0x260);
    int& y = *reinterpret_cast<int*>(static_cast<unsigned char*>(sprite) + 0x264);
    const int originalX = x, originalY = y;
    x = drawX; y = drawY;
    reinterpret_cast<NativeDraw>(0x425220)(sprite);
    x = originalX; y = originalY;
}
