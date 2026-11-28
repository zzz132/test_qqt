// Root-only owned fixture DLL. It writes only its own non-executable data page.
// Build this same source twice with S03_OBSERVER_WRITER_ID=701 and 702.
#if !defined(_WIN32) || (!defined(_M_IX86) && !defined(__i386__))
#error This fixture requires actual Windows x86.
#endif
#ifndef S03_OBSERVER_WRITER_ID
#error Supply the explicitly reviewed fixture writer ID (701 or 702).
#endif
#if S03_OBSERVER_WRITER_ID != 701 && S03_OBSERVER_WRITER_ID != 702
#error Unsupported fixture writer ID.
#endif
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <array>
#include <cstring>
#include <new>
#include "memory_patch_observer_win32_v2.h"

namespace {
namespace Native=QqtMemoryPatchObservationV2;
namespace Core=QqtMemoryPatchObserverV2;
constexpr uint32_t writerID=S03_OBSERVER_WRITER_ID;
// Explicit synthetic review labels, never a production catalog approval.
constexpr const char* coverage=S03_OBSERVER_WRITER_ID==701
    ? "1111111111111111111111111111111111111111111111111111111111111111"
    : "2222222222222222222222222222222222222222222222222222222222222222";
std::array<unsigned char,8> intent{};
unsigned char* page=nullptr;
Native::WriteGuard* pending=nullptr;
bool Begin(uint32_t selected,unsigned char value) {
    if(!page||pending)return false;
    intent.fill(value);
    pending=new(std::nothrow) Native::WriteGuard(selected,page+64,intent.data(),intent.size());
    return pending!=nullptr;
}
bool Finish() {
    if(!page||!pending)return false;
    DWORD old=0;
    const BOOL writable=VirtualProtect(page+64,intent.size(),PAGE_READWRITE,&old);
    BOOL restored=FALSE;
    if(writable){
        std::memcpy(page+64,intent.data(),intent.size());
        DWORD ignored=0;
        restored=VirtualProtect(page+64,intent.size(),old,&ignored);
    }
    pending->Complete(writable!=FALSE&&restored!=FALSE);
    delete pending;pending=nullptr;
    return writable!=FALSE&&restored!=FALSE;
}
}

extern "C" __declspec(dllexport) const Core::Api* __cdecl QQT_MemoryPatchObserverV2() noexcept {
    static constexpr std::array<uint32_t,1> writers{{writerID}};
    static const auto api=Native::MakeApi(coverage,writers.data(),writers.size());
    return &api;
}
extern "C" __declspec(dllexport) int __cdecl S03FixtureAllocate() noexcept {
    if(page||pending)return 0;
    page=static_cast<unsigned char*>(VirtualAlloc(nullptr,4096,MEM_COMMIT|MEM_RESERVE,PAGE_READWRITE));
    if(!page)return 0;
    Native::ObserveAllocation(page,4096);return 1;
}
extern "C" __declspec(dllexport) int __cdecl S03FixtureBegin(unsigned value) noexcept {
    return value<=255&&Begin(writerID,static_cast<unsigned char>(value));
}
extern "C" __declspec(dllexport) int __cdecl S03FixtureFinish() noexcept {return Finish();}
extern "C" __declspec(dllexport) int __cdecl S03FixtureReadByte() noexcept {
    return page?static_cast<int>(page[64]):-1;
}
extern "C" __declspec(dllexport) int __cdecl S03FixtureWriteUnknown(unsigned value) noexcept {
    // The observer intentionally receives an undeclared writer. This only
    // mutates fixture-owned data and must be rejected by the aggregate reader.
    return value<=255&&Begin(writerID+1000,static_cast<unsigned char>(value))&&Finish();
}
extern "C" __declspec(dllexport) int __cdecl S03FixtureRelease() noexcept {
    if(!page||pending)return 0;
    const BOOL released=Native::ObservedVirtualFree(page,0,MEM_RELEASE);
    if(released)page=nullptr;
    return released!=FALSE;
}
