#pragma once
#include "adapter.h"
#include <cwchar>
#include <atomic>

#include "../qqt-features/memory_patch_observer_win32_v2.h"

namespace QqtAdventureSecurity {
// These stubs operate on complete TDR messages, before original QQTEA frame
// construction. They preserve all native registers/flags and stdcall ABI.
inline void Word(std::vector<unsigned char>& code, uint32_t value) {
    for (unsigned index = 0; index != 4; ++index) code.push_back(static_cast<unsigned char>(value >> (8 * index)));
}
inline void Call(std::vector<unsigned char>& code, uintptr_t address) {
    code.push_back(0xb8); Word(code, static_cast<uint32_t>(address));
    code.insert(code.end(), {0xff, 0xd0});
}
inline void Jump(std::vector<unsigned char>& code, uintptr_t base, uintptr_t target) {
    const auto after = base + code.size() + 5;
    code.push_back(0xe9); Word(code, static_cast<uint32_t>(target - after));
}
inline std::vector<unsigned char> FirstStub(uintptr_t base, uintptr_t callback, uintptr_t target) {
    std::vector<unsigned char> code{0x9c, 0x60, 0xff, 0x74, 0x24, 0x28}; // push original argument
    Call(code, callback);
    code.insert(code.end(), {0x61, 0x9d});
    Jump(code, base, target);
    return code;
}
inline std::vector<unsigned char> NextStub(uintptr_t base, uintptr_t callback, uintptr_t target) {
    std::vector<unsigned char> code{0x9c,0x60,0x8d,0x85,0xa0,0xdc,0xff,0xff,0x50}; // [ebp-2360]
    Call(code, callback);
    code.insert(code.end(), {0x61,0x9d,0x8b,0x46,0x0e,0x8d,0x7e,0x0e});
    Jump(code, base, target);
    return code;
}
inline std::vector<unsigned char> SendStub(uintptr_t base, uintptr_t callback, uintptr_t target, uintptr_t failure) {
    std::vector<unsigned char> code{
        0x9c,0x60,0x0f,0xb7,0x86,0xe4,0x21,0x00,0x00,0x50, // real inner SectionID
        0x8d,0x45,0xec,0x50,                                // length at [ebp-14]
        0x8d,0x85,0x58,0xee,0xff,0xff,0x50};                // TDR bytes [ebp-11a8]
    Call(code, callback);
    code.insert(code.end(), {0x85,0xc0,0x74,0x0f,0x61,0x9d,
        0x8b,0x8e,0xa8,0x20,0x00,0x00,0x8b,0x01});
    Jump(code, base, target);
    code.insert(code.end(), {0x61,0x9d});
    Jump(code, base, failure); // original xor eax,eax + saved-register epilogue
    return code;
}

class NativeHooks {
public:
    Adapter adapter;
    using RoundObserver=void(*)(bool,uint32_t,uint32_t);
    void SetRoundObserver(RoundObserver observer){roundObserver_.store(observer);}
    bool Install(unsigned char* fixtureClient = nullptr) {
        AcquireSRWLockExclusive(&lock_);
        const bool result = InstallLocked(fixtureClient);
        ReleaseSRWLockExclusive(&lock_);
        return result;
    }
    static NativeHooks& Instance() { static NativeHooks hooks; return hooks; }
private:
    SRWLOCK lock_ = SRWLOCK_INIT;
    bool installed_ = false;
    std::atomic<RoundObserver> roundObserver_{nullptr};
    static void __stdcall First(const uint32_t* data) {
        if (data) {
            auto& hooks=Instance();hooks.adapter.BeginFirst(data[0],data[1]);
            if(const auto observer=hooks.roundObserver_.load())observer(true,data[0],data[1]);
        }
    }
    static void __stdcall Next(const uint32_t* data) {
        if (data) {
            auto& hooks=Instance();hooks.adapter.Begin(data[0],data[1]);
            if(const auto observer=hooks.roundObserver_.load())observer(false,data[0],data[1]);
        }
    }
    static BOOL __stdcall Rewrite(unsigned char* payload, uint32_t* length, uint32_t room) {
        return Instance().adapter.Rewrite(payload, length, static_cast<uint16_t>(room)) ? TRUE : FALSE;
    }
    static bool Write(void* address, const unsigned char* bytes, size_t length) {
        QqtMemoryPatchObservationV2::WriteGuard observation(2, address, bytes, length);
        DWORD old = 0;
        if (!VirtualProtect(address, length, PAGE_EXECUTE_READWRITE, &old)) return false;
        std::memcpy(address, bytes, length);
        FlushInstructionCache(GetCurrentProcess(), address, length);
        DWORD unused = 0;
        const BOOL observationRestored = VirtualProtect(address, length, old, &unused);
        observation.Complete(observationRestored != FALSE);
        return true;
    }
    static HMODULE LocalModule(const wchar_t* name) {
        if (const auto loaded = GetModuleHandleW(name)) return loaded;
        // Factory components may not be mapped until after SSO. Prepare them
        // from this executable's absolute directory before accepting login.
        wchar_t path[MAX_PATH]{};
        const DWORD count = GetModuleFileNameW(nullptr, path, MAX_PATH);
        if (!count || count >= MAX_PATH) return nullptr;
        wchar_t* slash = std::wcsrchr(path, L'\\');
        if (!slash || static_cast<size_t>(slash + 1 - path) + std::wcslen(name) >= MAX_PATH) return nullptr;
        if (wcscpy_s(slash + 1, MAX_PATH - static_cast<size_t>(slash + 1 - path), name) != 0) return nullptr;
        return LoadLibraryExW(path, nullptr, LOAD_WITH_ALTERED_SEARCH_PATH);
    }
    static bool HasRange(unsigned char* module, size_t required) {
        if (!module) return false;
        const auto* dos = reinterpret_cast<const IMAGE_DOS_HEADER*>(module);
        if (dos->e_magic != IMAGE_DOS_SIGNATURE || dos->e_lfanew <= 0 || dos->e_lfanew > 4096) return false;
        const auto* nt = reinterpret_cast<const IMAGE_NT_HEADERS32*>(module + dos->e_lfanew);
        return nt->Signature == IMAGE_NT_SIGNATURE && nt->OptionalHeader.Magic == IMAGE_NT_OPTIONAL_HDR32_MAGIC && nt->OptionalHeader.SizeOfImage >= required;
    }
    bool InstallLocked(unsigned char* fixtureClient) {
        if (installed_) return true;
        auto* client = fixtureClient ? fixtureClient : reinterpret_cast<unsigned char*>(GetModuleHandleW(nullptr));
        auto* section = reinterpret_cast<unsigned char*>(LocalModule(L"QQTSection.dll"));
        auto* net = reinterpret_cast<unsigned char*>(LocalModule(L"NetCenter.dll"));
#ifdef QQT_ADVENTURE_SECURITY_TEST
        if (!client || !HasRange(client, 0x1a244d) || !HasRange(section, 0xc0b9) || !HasRange(net, 0x22000)) return false;
#else
        if (reinterpret_cast<uintptr_t>(client) != 0x400000 || !HasRange(section, 0xc0b9) || !HasRange(net, 0x22000)) return false;
#endif
        auto* first = section + 0x15a0;
        auto* next = client + 0x1a2447;
        auto* send = net + 0x1949c;
        constexpr unsigned char nextSignature[]{0x8b,0x46,0x0e,0x8d,0x7e,0x0e};
        constexpr unsigned char sendSignature[]{0x8b,0x8e,0xa8,0x20,0x00,0x00,0x8b,0x01};
        if (first[0] != 0xe9 || first + 5 + *reinterpret_cast<const int32_t*>(first + 1) != section + 0xc0b4 ||
            std::memcmp(next, nextSignature, sizeof(nextSignature)) ||
            std::memcmp(send, sendSignature, sizeof(sendSignature))) return false;
        auto* page = static_cast<unsigned char*>(VirtualAlloc(nullptr, 4096, MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE));
        if (!page) return false;
        QqtMemoryPatchObservationV2::ObserveAllocation(page, 4096);
        const auto firstCode = FirstStub(reinterpret_cast<uintptr_t>(page), reinterpret_cast<uintptr_t>(&First), reinterpret_cast<uintptr_t>(section + 0xc0b4));
        const auto nextCode = NextStub(reinterpret_cast<uintptr_t>(page + 256), reinterpret_cast<uintptr_t>(&Next), reinterpret_cast<uintptr_t>(next + 6));
        const auto sendCode = SendStub(reinterpret_cast<uintptr_t>(page + 512), reinterpret_cast<uintptr_t>(&Rewrite), reinterpret_cast<uintptr_t>(send + 8), reinterpret_cast<uintptr_t>(net + 0x195ee));
        QqtMemoryPatchObservationV2::WriteGuard firstObservation(2, page, firstCode.data(), firstCode.size());
        QqtMemoryPatchObservationV2::WriteGuard nextObservation(2, page + 256, nextCode.data(), nextCode.size());
        QqtMemoryPatchObservationV2::WriteGuard sendObservation(2, page + 512, sendCode.data(), sendCode.size());
        std::memcpy(page, firstCode.data(), firstCode.size());
        std::memcpy(page + 256, nextCode.data(), nextCode.size());
        std::memcpy(page + 512, sendCode.data(), sendCode.size());
        DWORD old = 0;
        if (!VirtualProtect(page, 4096, PAGE_EXECUTE_READ, &old)) { QqtMemoryPatchObservationV2::ObservedVirtualFree(page, 0, MEM_RELEASE); return false; }
        FlushInstructionCache(GetCurrentProcess(), page, 4096);
        firstObservation.Complete(true);
        nextObservation.Complete(true);
        sendObservation.Complete(true);
        unsigned char firstOriginal[5]; std::memcpy(firstOriginal, first, sizeof(firstOriginal));
        auto patch = [](unsigned char* address, unsigned char* stub, size_t length) {
            std::vector<unsigned char> bytes;
            Jump(bytes, reinterpret_cast<uintptr_t>(address), reinterpret_cast<uintptr_t>(stub));
            bytes.resize(length, 0x90);
            return Write(address, bytes.data(), bytes.size());
        };
        if (!patch(first, page, 5)) { QqtMemoryPatchObservationV2::ObservedVirtualFree(page, 0, MEM_RELEASE); return false; }
        if (!patch(next, page + 256, 6)) { Write(first, firstOriginal, 5); QqtMemoryPatchObservationV2::ObservedVirtualFree(page, 0, MEM_RELEASE); return false; }
        if (!patch(send, page + 512, 8)) {
            Write(next, nextSignature, 6); Write(first, firstOriginal, 5);
            QqtMemoryPatchObservationV2::ObservedVirtualFree(page, 0, MEM_RELEASE); return false;
        }
        installed_ = true;
        return true;
    }
};
} // namespace QqtAdventureSecurity
