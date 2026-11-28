#pragma once
#include <windows.h>
#include <bcrypt.h>
#include <cstdint>
#include <cstring>

// Install only during Python/UI initialization, before practice can run. A
// complete preflight and writable-page acquisition precede the first change.
// Preserve cave entrypoints/sender ABI, trap receivers and secondary routes.
#include "../qqt-features/memory_patch_observer_win32_v2.h"

namespace qqt_practice_latency {
constexpr uintptr_t imageBase = 0x400000;
struct Image {
    unsigned char* base;
    size_t size;
    unsigned char* at(uintptr_t va, size_t bytes) const {
        if (va < imageBase || va - imageBase > size || bytes > size - (va - imageBase))
            return nullptr;
        auto* begin = base + va - imageBase;
        auto* end = begin + bytes;
        for (auto* cursor = begin; cursor < end;) {
            MEMORY_BASIC_INFORMATION info{};
            if (!VirtualQuery(cursor, &info, sizeof(info)) || info.State != MEM_COMMIT ||
                (info.Protect & (PAGE_NOACCESS | PAGE_GUARD))) return nullptr;
            auto* next = static_cast<unsigned char*>(info.BaseAddress) + info.RegionSize;
            if (next <= cursor) return nullptr;
            cursor = next;
        }
        return begin;
    }
    bool branch(uintptr_t va, uintptr_t destination, unsigned char opcode) const {
        const auto* code = at(va, 5);
        if (!code || code[0] != opcode) return false;
        int32_t delta = 0;
        std::memcpy(&delta, code + 1, sizeof(delta));
        return static_cast<uint32_t>(va + 5 + delta) == destination;
    }
};

class Transaction {
    struct Change {
        uintptr_t va = 0;
        size_t size = 0;
        unsigned char before[5] = {}, after[5] = {};
    } changes[128];
    struct Page { void* address = nullptr; DWORD previous = 0; } pages[128];
    const Image& image;
    size_t count = 0;
    size_t pageCount = 0;
    bool valid = true;
    bool observationProtectionRestored = true;
#ifdef QQT_PRACTICE_LATENCY_INSTALL_TEST
    size_t protectedPageCount = 0;
#endif

    bool add(uintptr_t va, const void* expected, const void* replacement, size_t bytes) {
        auto* code = image.at(va, bytes);
        if (!valid || !code || !bytes || bytes > sizeof(changes[0].before) ||
            count == 128 || std::memcmp(code, expected, bytes)) return valid = false;
        for (size_t i = 0; i < count; ++i)
            if (va < changes[i].va + changes[i].size && changes[i].va < va + bytes)
                return valid = false;
        auto& change = changes[count++];
        change.va = va; change.size = bytes;
        std::memcpy(change.before, expected, bytes);
        std::memcpy(change.after, replacement, bytes);
        return true;
    }
    void restorePages() {
        while (pageCount) {
            auto& page = pages[--pageCount];
            DWORD unused = 0;
            const BOOL observationRestored = VirtualProtect(page.address, 4096, page.previous, &unused);
            observationProtectionRestored = observationRestored != FALSE && observationProtectionRestored;
        }
    }
    void rollback(size_t written) {
        while (written) {
            const auto& change = changes[--written];
            std::memcpy(image.at(change.va, change.size), change.before, change.size);
        }
        FlushInstructionCache(GetCurrentProcess(), nullptr, 0);
    }
public:
    explicit Transaction(const Image& target) : image(target) {}
    Transaction(const Transaction&) = delete;
    Transaction& operator=(const Transaction&) = delete;
    ~Transaction() { restorePages(); }
    size_t size() const { return count; }
#ifdef QQT_PRACTICE_LATENCY_INSTALL_TEST
    size_t protectedPagesForTest() const { return protectedPageCount; }
#endif
    bool bytes(uintptr_t va, const void* expected, const void* replacement, size_t size) {
        return add(va, expected, replacement, size);
    }
    bool pointer(uintptr_t va, uint32_t expected, uintptr_t replacement) {
        const uint32_t target = static_cast<uint32_t>(replacement);
        return add(va, &expected, &target, sizeof(target));
    }
    bool branch(uintptr_t va, uintptr_t expected, uintptr_t replacement,
                unsigned char opcode = 0xe8) {
        unsigned char before[5] = {opcode}, after[5] = {opcode};
        const uint32_t oldDelta = static_cast<uint32_t>(expected - va - 5);
        const uint32_t newDelta = static_cast<uint32_t>(replacement - va - 5);
        std::memcpy(before + 1, &oldDelta, 4);
        std::memcpy(after + 1, &newDelta, 4);
        return add(va, before, after, sizeof(before));
    }
    bool commit(
#ifdef QQT_PRACTICE_LATENCY_INSTALL_TEST
        int failBeforeWrite = -1, int failBeforeProtect = -1
#endif
    ) {
        if (!valid || !count || pageCount) return false;
        // The reviewed client is x86 Windows; refuse a different page size.
        SYSTEM_INFO info{}; GetSystemInfo(&info);
        if (info.dwPageSize != 4096) return false;
        QqtMemoryPatchObservationV2::WriteGuard observations[128];
        observationProtectionRestored = true;
        for (size_t i = 0; i < count; ++i) {
            const auto& change = changes[i];
            observations[i].Begin(17, image.base + (change.va - imageBase), change.after, change.size);
        }
        for (size_t i = 0; i < count; ++i) {
            auto* data = image.at(changes[i].va, changes[i].size);
            if (!data || std::memcmp(data, changes[i].before, changes[i].size)) {
                restorePages(); return false;
            }
            const uintptr_t last = reinterpret_cast<uintptr_t>(data) + changes[i].size - 1;
            for (uintptr_t page = reinterpret_cast<uintptr_t>(data) & ~uintptr_t(4095);
                 page <= (last & ~uintptr_t(4095)); page += 4096) {
                bool exists = false;
                for (size_t n = 0; n < pageCount; ++n)
                    if (pages[n].address == reinterpret_cast<void*>(page)) exists = true;
                if (exists) continue;
                bool permitted = pageCount != 128;
#ifdef QQT_PRACTICE_LATENCY_INSTALL_TEST
                permitted = permitted && static_cast<int>(pageCount) != failBeforeProtect;
#endif
                if (!permitted || !VirtualProtect(reinterpret_cast<void*>(page), 4096,
                        PAGE_EXECUTE_READWRITE, &pages[pageCount].previous)) {
                    restorePages(); return false;
                }
                pages[pageCount++].address = reinterpret_cast<void*>(page);
            }
        }
#ifdef QQT_PRACTICE_LATENCY_INSTALL_TEST
        protectedPageCount = pageCount;
#endif
        // Protect against any change made while the plan was being prepared.
        for (size_t i = 0; i < count; ++i) {
            const auto& change = changes[i];
            if (std::memcmp(image.at(change.va, change.size), change.before, change.size)) {
                restorePages(); return false;
            }
        }
        for (size_t i = 0; i < count; ++i) {
#ifdef QQT_PRACTICE_LATENCY_INSTALL_TEST
            if (static_cast<int>(i) == failBeforeWrite) {
                rollback(i); restorePages(); return false;
            }
#endif
            const auto& change = changes[i];
            std::memcpy(image.at(change.va, change.size), change.after, change.size);
        }
        if (!FlushInstructionCache(GetCurrentProcess(), nullptr, 0)) {
            rollback(count); restorePages(); return false;
        }
        restorePages();
        for (size_t i = 0; i < count; ++i) observations[i].Complete(observationProtectionRestored);
        return true;
    }
};

enum class BubbleLayout { Native, LegacyFourSlot, Current32Slot, Keyboard32Slot, SceneGuardKeyboard32Slot };
struct SendSites {
    uintptr_t ordinary = 0x5b0a7e;
    uintptr_t alternate = 0x5cdd87;
    unsigned char ordinaryOpcode = 0xe8;
    unsigned char alternateOpcode = 0xe8;
    BubbleLayout layout = BubbleLayout::Native;
};
inline bool caveHash(const Image& image, const char* expected) {
    auto* cave = image.at(0x622900, 0x800);
    if (!cave) return false;
    BCRYPT_ALG_HANDLE algorithm = nullptr;
    BCRYPT_HASH_HANDLE hash = nullptr;
    if (BCryptOpenAlgorithmProvider(&algorithm, BCRYPT_SHA256_ALGORITHM, nullptr, 0) < 0)
        return false;
    unsigned char digest[32] = {};
    bool ok = BCryptCreateHash(algorithm, &hash, nullptr, 0, nullptr, 0, 0) >= 0 &&
        BCryptHashData(hash, cave, 0x800, 0) >= 0 &&
        BCryptFinishHash(hash, digest, sizeof(digest), 0) >= 0;
    if (hash) BCryptDestroyHash(hash);
    BCryptCloseAlgorithmProvider(algorithm, 0);
    constexpr char hex[] = "0123456789abcdef";
    for (unsigned i = 0; ok && i < sizeof(digest); ++i)
        ok = expected[2*i] == hex[digest[i] >> 4] && expected[2*i+1] == hex[digest[i] & 15];
    return ok;
}
inline bool sendSites(const Image& image, SendSites& sites) {
    const bool ordinaryNative = image.branch(0x5b0a7e, 0x5a2f4c, 0xe8);
    if (ordinaryNative && image.branch(0x5cdd87, 0x87960b, 0xe8)) return true;
    // Keep the legacy caller's ESI/EDI and stack contract. Its helper has
    // already created/tracked the local bubble, so intercept only the final
    // tail jump to the original sender, after POPAD restored those registers.
    if (!image.branch(0x5cdd87, 0x622a25, 0xe8) ||
        !image.branch(0x43e461, 0x622900, 0xe8) ||
        !image.branch(0x606f28, 0x622afb, 0xe9) ||
        !image.branch(0x622af5, 0x87960b, 0xe9)) return false;
    const unsigned char keyboardNative[] = {0x66,0x81,0xbf,0x28,0x03,0x00,0x00,0x20,0x4e};
    const auto* keyboard = image.at(0x610d89, sizeof(keyboardNative));
    if (!keyboard) return false;
    const bool unhookedKeyboard = !std::memcmp(keyboard, keyboardNative, sizeof(keyboardNative));
    const bool hookedKeyboard = image.branch(0x610d89, 0x622e00, 0xe8) &&
        keyboard[5] == 0x90 && keyboard[6] == 0x90 && keyboard[7] == 0x90 && keyboard[8] == 0x90;
    if (ordinaryNative && unhookedKeyboard && caveHash(image,
            "c2c3db9852555c9b65bd063659fd48f89135db0e7fb957cdcc9b70f7c75e9620")) {
        sites.layout = BubbleLayout::LegacyFourSlot;
    } else if (image.branch(0x5b0a7e, 0x622d00, 0xe8) &&
        image.branch(0x622dc6, 0x5a2f4c, 0xe9)) {
        // The keyboard timer adds code at 0x622e00, changing the complete
        // cave hash. Accept that exact layout without weakening ownership
        // checks or replacing the new keyboard entry/body during installation.
        if (unhookedKeyboard && caveHash(image,
                "1433533355ef4856ca21678a8c1e3f6779a19882f16562dc13ba62a7ebea21d1"))
            sites.layout = BubbleLayout::Current32Slot;
        else if (hookedKeyboard && caveHash(image,
                "93ae647ef06fe26146c3d05fd3099f67d6ade2051ae731dd3f6070a92491c0ad"))
            sites.layout = BubbleLayout::Keyboard32Slot;
        else if (hookedKeyboard && (caveHash(image,
                "1e44b8f474281421b1f87d5160bf650df18fe7e4e85c9e1687034994ea8d48d4") ||
                caveHash(image,
                "406fb64232317ae987ea4119afad688fe493154d4275da1a94906849d59b7419")))
            // Exact ordinary scene-lifetime guard; keep the complete hash
            // and all existing native/keyboard ownership checks.
            sites.layout = BubbleLayout::SceneGuardKeyboard32Slot;
        else return false;
        sites.ordinary = 0x622dc6;
        sites.ordinaryOpcode = 0xe9;
    } else return false;
    sites.alternate = 0x622af5;
    sites.alternateOpcode = 0xe9;
    return true;
}
struct Targets {
    uintptr_t explosion, explosionHit, place, ordinary, alternate;
    uintptr_t singleController, allController, monsterAt, monsterBlocked, renderAt;
    uintptr_t ordinaryFallback, retiredPlacementExists;
};
inline bool plan(const Image& image, const Targets& targets, Transaction& tx, SendSites& sends) {
    if (!sendSites(image, sends) ||
        !tx.pointer(0x7a41f8, 0x606f28, targets.explosion) ||
        !tx.pointer(0x7a41e8, 0x606df8, targets.explosionHit)) return false;
    if (sends.layout != BubbleLayout::Native) {
        // The complete cave SHA above owns this exact ABI. The helper must
        // report pending/success instead of unconditionally retiring a slot
        // when its bounded, read-only collection cannot finish this frame.
        const unsigned char oldTail[] = {0, 0, 0}, newTail[] = {0x90, 0x90, 0x90};
        if (!targets.ordinaryFallback || !targets.retiredPlacementExists ||
            !tx.branch(0x608519, 0x5d3d74, targets.retiredPlacementExists) ||
            !tx.branch(0x6229fb, 0x606f28, targets.ordinaryFallback) ||
            !tx.pointer(0x622a0a, 0x020045c7, 0x90004589) ||
            !tx.bytes(0x622a0e, oldTail, newTail, sizeof(oldTail))) return false;
    }
    const uintptr_t placementCalls[] = {
        0x5b09b4,0x5c679f,0x5c7300,0x5d3cb2,0x5fde36,
        0x5fdff9,0x5fe935,0x6001fd,0x6008b1,0x60197f,
        0x601a1b,0x601ac1,0x601b4c,0x6085d3,0x610d32
    };
    for (uintptr_t call : placementCalls)
        if (!tx.branch(call, 0x5df590, targets.place)) return false;
    if (!tx.branch(sends.ordinary, 0x5a2f4c, targets.ordinary, sends.ordinaryOpcode) ||
        !tx.branch(sends.alternate, 0x87960b, targets.alternate, sends.alternateOpcode) ||
        !tx.branch(0x5c8b02, 0x5f3810, targets.singleController) ||
        !tx.branch(0x5c8b8e, 0x5f3d0a, targets.allController)) return false;
    const uintptr_t lookupCalls[] = {
        0x5ac411,0x5b2701,0x5b4349,0x5b43aa,0x5b4537,0x5b479a,
        0x5b7975,0x5b7e44,0x5b7e66,0x5b7e86,0x5b7f7a,0x5b8651,
        0x5b87c1,0x5b8a0e,0x5b8e56,0x5b8e8f,0x5bb87a,0x5c68e0,
        0x5cf039,0x5d3e7b,0x5d407d,0x5dfa71,0x5dfa93,0x5dfab3,
        0x5e0952,0x5e5066,0x5e6c76,0x5efec7,0x5effb5,0x5f108f,
        0x5f6c6a,0x5f8f53,0x5f8f79,0x5fd30a,0x5febee,0x5ff903,
        0x5ff96b,0x5ffc6e,0x5ffd5c,0x5ffe0c,0x60411f,0x604470,
        0x606ff8,0x607f57,0x60cdd5,0x60d07e,0x60d0a8,0x60f9b6,
        0x6107d8,0x610878,0x610898,0x614b65,0x616b2f,0x61934d,
        0x61942e
    };
    for (uintptr_t call : lookupCalls)
        if (!tx.branch(call, 0x5d3bd3, targets.monsterAt)) return false;
    const uintptr_t blockedCalls[] = {
        0x5b2143,0x5b26ec,0x5b29c9,0x5b29f9,0x5b3bee,0x5b3d3b,
        0x5dfdef,0x5dfe07,0x5dfe20,0x6115f9,0x611673,0x6116ee,0x611769
    };
    for (uintptr_t call : blockedCalls)
        if (!tx.branch(call, 0x5d37c4, targets.monsterBlocked)) return false;
    return tx.branch(0x60f6eb, 0x5d3bd3, targets.renderAt);
}
}
