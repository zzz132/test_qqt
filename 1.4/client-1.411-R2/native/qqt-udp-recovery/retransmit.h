#pragma once
#include "retry_policy.h"
#include "../qqt-adventure-security/hooks.h"

#include "../qqt-features/memory_patch_observer_win32_v2.h"

namespace QqtUDPRecovery {
// Hash-pinned QQTPPP 5.2 pending-send loop, RVA 0x5407. Only its retry
// comparison is replaced; the original queue, ACK, indices, payload and
// outgoing batch builder still run. Install before native SSO success.
class Retransmit {
  public:
    static Retransmit& Instance() { static Retransmit value; return value; }
    void Observe(bool adventure, uintptr_t scene, uint32_t epoch, uint32_t now) {
        AcquireSRWLockExclusive(&lock_);
        policy_.Observe(adventure, scene, epoch, now);
        ReleaseSRWLockExclusive(&lock_);
    }
    static int __cdecl Due(uintptr_t entry, uint32_t elapsed, uint32_t now) {
        auto& self = Instance();
        AcquireSRWLockExclusive(&self.lock_);
        const bool due = self.policy_.Due(entry, elapsed, now);
        ReleaseSRWLockExclusive(&self.lock_);
        return due ? 1 : 0;
    }
    static std::vector<unsigned char> Stub(uintptr_t base, uintptr_t callback, uintptr_t resume, uintptr_t skip) {
        // Preserve all native registers/flags. Arguments are the exact native
        // clock at [ebp-1c], ECX elapsed time, and EDI pending entry.
        std::vector<unsigned char> code{0x9c,0x60,0xff,0x75,0xe4,
            0xff,0x74,0x24,0x1c,0xff,0x74,0x24,0x08};
        QqtAdventureSecurity::Call(code, callback);
        code.insert(code.end(), {0x83,0xc4,0x0c,0x85,0xc0,0x74,0x07,0x61,0x9d});
        QqtAdventureSecurity::Jump(code, base, resume);
        code.insert(code.end(), {0x61,0x9d});
        QqtAdventureSecurity::Jump(code, base, skip);
        return code;
    }
    bool Install() {
        AcquireSRWLockExclusive(&lock_);
        const bool result = installed_ || InstallLocked();
        ReleaseSRWLockExclusive(&lock_);
        return result;
    }
    bool Installed() const { return installed_; }
#ifdef QQT_UDP_RETRANSMIT_TEST
    void FailProtection(unsigned stage) { failureStage_ = stage; }
#endif
  private:
    bool Protect(void* address, size_t size, DWORD desired, DWORD* previous, unsigned stage) {
#ifdef QQT_UDP_RETRANSMIT_TEST
        if (failureStage_ == stage) return false;
#else
        (void)stage;
#endif
        return VirtualProtect(address, size, desired, previous) != FALSE;
    }
    static bool PinnedFile(const wchar_t* path) {
        // Do not infer compatibility from a few coincidentally matching bytes.
        HANDLE file = CreateFileW(path, GENERIC_READ, FILE_SHARE_READ | FILE_SHARE_DELETE, nullptr, OPEN_EXISTING, 0, nullptr);
        if (file == INVALID_HANDLE_VALUE) return false;
        BCRYPT_ALG_HANDLE alg = nullptr;
        BCRYPT_HASH_HANDLE hash = nullptr;
        unsigned char digest[32]{}, buffer[4096];
        bool ok = BCryptOpenAlgorithmProvider(&alg, BCRYPT_SHA256_ALGORITHM, nullptr, 0) >= 0 &&
            BCryptCreateHash(alg, &hash, nullptr, 0, nullptr, 0, 0) >= 0;
        DWORD read = 0;
        while (ok) {
            if (!ReadFile(file, buffer, sizeof(buffer), &read, nullptr)) { ok = false; break; }
            if (!read) break;
            ok = BCryptHashData(hash, buffer, read, 0) >= 0;
        }
        if (ok) ok = BCryptFinishHash(hash, digest, sizeof(digest), 0) >= 0;
        if (hash) BCryptDestroyHash(hash);
        if (alg) BCryptCloseAlgorithmProvider(alg, 0);
        CloseHandle(file);
        static constexpr unsigned char expected[] = {
            0x62,0xda,0xf8,0x34,0x0b,0x35,0xd3,0x09,0x46,0x71,0x49,0x60,0xcd,0xdf,0xde,0x3e,
            0x12,0xc5,0x1c,0x2e,0x5a,0xb8,0x73,0x66,0x75,0x39,0xc6,0x2e,0x13,0xc3,0x00,0x5a};
        return ok && std::memcmp(digest, expected, sizeof(digest)) == 0;
    }
    bool InstallLocked() {
        HMODULE module = GetModuleHandleW(L"QQTPPP.dll");
        wchar_t path[MAX_PATH]{};
        const DWORD count = GetModuleFileNameW(module, path, MAX_PATH);
        if (!count || count >= MAX_PATH) return false;
        if (!module) {
            auto* slash = std::wcsrchr(path, L'\\');
            if (!slash || wcscpy_s(slash + 1, MAX_PATH - static_cast<size_t>(slash + 1 - path), L"QQTPPP.dll"))
                return false;
        }
        if (!PinnedFile(path)) return false;
        if (!module) module = LoadLibraryExW(path, nullptr, LOAD_WITH_ALTERED_SEARCH_PATH);
        if (!module) return false;
        auto* base = reinterpret_cast<unsigned char*>(module);
        auto* site = base + 0x547d;
        static constexpr unsigned char original[] = {0x81,0xf9,0xb8,0x0b,0,0,0x0f,0x82,0xaf,0,0,0};
        if (std::memcmp(site, original, sizeof(original))) return false;
        auto* stub = static_cast<unsigned char*>(VirtualAlloc(nullptr, 4096, MEM_COMMIT | MEM_RESERVE, PAGE_READWRITE));
        if (!stub) return false;
        QqtMemoryPatchObservationV2::ObserveAllocation(stub, 4096);
        const auto bytes = Stub(reinterpret_cast<uintptr_t>(stub), reinterpret_cast<uintptr_t>(&Due),
            reinterpret_cast<uintptr_t>(base + 0x5489), reinterpret_cast<uintptr_t>(base + 0x5538));
        QqtMemoryPatchObservationV2::WriteGuard stubObservation(19, stub, bytes.data(), bytes.size());
        std::memcpy(stub, bytes.data(), bytes.size());
        DWORD previous = 0;
        if (!Protect(stub, 4096, PAGE_EXECUTE_READ, &previous, 1)) {
            QqtMemoryPatchObservationV2::ObservedVirtualFree(stub, 0, MEM_RELEASE); return false;
        }
        FlushInstructionCache(GetCurrentProcess(), stub, bytes.size());
        stubObservation.Complete(true);
        std::vector<unsigned char> patch;
        QqtAdventureSecurity::Jump(patch, reinterpret_cast<uintptr_t>(site), reinterpret_cast<uintptr_t>(stub));
        patch.resize(sizeof(original), 0x90);
        QqtMemoryPatchObservationV2::WriteGuard observation(19, site, patch.data(), patch.size());
        if (!Protect(site, sizeof(original), PAGE_EXECUTE_READWRITE, &previous, 2)) {
            QqtMemoryPatchObservationV2::ObservedVirtualFree(stub, 0, MEM_RELEASE); return false;
        }
        std::memcpy(site, patch.data(), patch.size());
        FlushInstructionCache(GetCurrentProcess(), site, patch.size());
        DWORD unused = 0;
        if (!Protect(site, sizeof(original), previous, &unused, 3)) {
            std::memcpy(site, original, sizeof(original));
            FlushInstructionCache(GetCurrentProcess(), site, sizeof(original));
            VirtualProtect(site, sizeof(original), previous, &unused);
            QqtMemoryPatchObservationV2::ObservedVirtualFree(stub, 0, MEM_RELEASE); return false;
        }
        observation.Complete(true);
        installed_ = true;
        return true;
    }
    SRWLOCK lock_ = SRWLOCK_INIT;
    RetryPolicy policy_;
    bool installed_ = false;
#ifdef QQT_UDP_RETRANSMIT_TEST
    unsigned failureStage_ = 0;
#endif
};
}
