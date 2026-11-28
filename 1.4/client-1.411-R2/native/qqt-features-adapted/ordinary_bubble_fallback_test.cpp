#define QQT_BUBBLE_FALLBACK_TEST
#include "ordinary_bubble_fallback.h"
static_assert(sizeof(qqt_bubble_fallback::Pending) == 16, "pending x86 layout unchanged");
static_assert(sizeof(qqt_bubble_fallback::Seen) == 12, "private phased seen x86 layout");
static uintptr_t unreadableBegin;
static unsigned unreadableLength;
bool qqtBubbleFallbackReadableFixture(const void* address, unsigned length) {
    const uintptr_t begin = reinterpret_cast<uintptr_t>(address), end = begin+length;
    if (!begin || !length || end < begin) return false;
    if (unreadableLength && begin < unreadableBegin+unreadableLength && unreadableBegin < end) return false;
    // Owned Unicorn fixture heap/stack only. This replaces Win32 page queries,
    // never the original bubble lookup, range calculation or FA4 instructions.
    return (begin >= 0x3000000 && end <= 0x3040000) ||
           (begin >= 0x2000000 && end <= 0x2010000);
}
extern "C" void* memset(void*, int, unsigned);
extern "C" void* memcpy(void*, const void*, unsigned);
#ifdef _MSC_VER
#pragma function(memset, memcpy)
#endif
extern "C" void* memset(void* dst, int ch, unsigned size) {
    volatile unsigned char* p = static_cast<volatile unsigned char*>(dst);
    while (size--) *p++ = static_cast<unsigned char>(ch);
    return dst;
}
extern "C" void* memcpy(void* dst, const void* src, unsigned size) {
    volatile unsigned char* p = static_cast<volatile unsigned char*>(dst);
    const volatile unsigned char* q = static_cast<const volatile unsigned char*>(src);
    while (size--) *p++ = *q++;
    return dst;
}
extern "C" __declspec(dllexport) unsigned __fastcall ReplayFallback(void* r, void* unused, int s, void* d) {
    return qqt_bubble_fallback::fallback(r, unused, s, d);
}
extern "C" __declspec(dllexport) void __fastcall ReplayAuthority(void* r, void*, int s, void* d) {
    qqt_bubble_fallback::authoritative(r, s, d);
}

extern "C" __declspec(dllexport) unsigned* ReplaySeenCount() { return &qqt_bubble_fallback::seenCount; }
extern "C" __declspec(dllexport) unsigned __cdecl ReplayPeerReceived(void* receiver, int schema, void* data, unsigned enabled, unsigned now) {
    return qqt_bubble_fallback::received(receiver, schema, data, enabled != 0, now);
}
extern "C" __declspec(dllexport) void __cdecl ReplayPeerTick(void* game, unsigned enabled, unsigned now) {
    qqt_bubble_fallback::tick(game, enabled != 0, now);
}
extern "C" __declspec(dllexport) unsigned __cdecl ReplayPeerPending() { return qqt_bubble_fallback::pendingCount; }
extern "C" __declspec(dllexport) unsigned* __cdecl ReplayPendingAddress() { return &qqt_bubble_fallback::pendingCount; }
extern "C" __declspec(dllexport) void __cdecl ReplaySceneConstructed(void* game) {
    qqt_bubble_fallback::sceneConstructed(game);
}
extern "C" __declspec(dllexport) void __cdecl ReplayUnreadable(void* address, unsigned length) {
    unreadableBegin = reinterpret_cast<uintptr_t>(address); unreadableLength = length;
}
extern "C" __declspec(dllexport) void __cdecl ReplayRemember(unsigned owner, unsigned time, unsigned row, unsigned column) {
    using namespace qqt_bubble_fallback;
    const Key key{time, static_cast<uint16_t>(owner), static_cast<Byte>(row), static_cast<Byte>(column)};
    if (!known(key) && seenCount < remembered) seen[seenCount++] = {key, SeenPhase::Retired};
}
extern "C" __declspec(dllexport) unsigned __cdecl ReplaySeenPhase(unsigned phase) {
    unsigned count = 0;
    for (unsigned i = 0; i < qqt_bubble_fallback::seenCount; ++i)
        if (static_cast<unsigned>(qqt_bubble_fallback::seen[i].phase) == phase) ++count;
    return count;
}

extern "C" __declspec(dllexport) unsigned char __fastcall ReplayPlacementExists(void* c, void* unused,
    int row, int column, int owner, unsigned time) {
    return qqt_bubble_fallback::placementExists(c, unused, row, column, owner, time);
}
