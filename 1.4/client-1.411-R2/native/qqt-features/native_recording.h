#pragma once
#include <windows.h>
#include <array>
#include <cstddef>
#include <cstdint>
#include <cstdio>
#include <cstring>
#include <mutex>
#include "memory_patch_observer_win32_v2.h"
#include "native_replay.h"

namespace QqtRecording {
inline constexpr uintptr_t AppendAddress = 0x5c54f4;
inline constexpr uintptr_t CopyAddress = 0x5f2de2;
inline constexpr uintptr_t WriteAddress = 0x5f2f2b;
inline constexpr uintptr_t BeginAddress = 0x5c5461;
inline constexpr uintptr_t SerializeAddress = 0x5c55f6;
inline constexpr unsigned PayloadCapacity = 0x320;
inline constexpr unsigned SlotCount = 0x400;
inline constexpr unsigned CountOffset = 0xa08c;
inline constexpr unsigned RingOffset = 0xa090;

struct Event {
    uint32_t typeInfo, tick, schema;
    uint16_t length, padding;
    const unsigned char* payload;
    uint32_t sequence, tail0, tail1;
};
static_assert(sizeof(Event) == 0x20 && offsetof(Event, length) == 0x0c &&
              offsetof(Event, payload) == 0x10);

struct RecordedSlot {
    uint32_t eventIndex = UINT32_MAX;
    uint16_t length;
    const unsigned char* payload;
};

inline std::mutex mutex;
inline void* roundOwner = nullptr;
inline std::array<RecordedSlot, SlotCount> recordedSlots{};
inline uint32_t nextEvent = 0;
inline bool failed = false;
inline bool saveNotice = false;
inline bool installed = false;
using AppendFn = void (__thiscall*)(void*, const unsigned char*);
using CopyFn = void (__thiscall*)(Event*, const unsigned char*);
using WriteFn = void (__thiscall*)(const Event*, void*);
using BeginFn = void (__thiscall*)(void*);
using SerializeFn = unsigned char (__thiscall*)(void*, void*);
inline AppendFn originalAppend = nullptr;
inline CopyFn originalCopy = reinterpret_cast<CopyFn>(CopyAddress);
inline WriteFn originalWrite = reinterpret_cast<WriteFn>(WriteAddress);
inline BeginFn originalBegin = reinterpret_cast<BeginFn>(BeginAddress);
inline SerializeFn originalSerialize = reinterpret_cast<SerializeFn>(SerializeAddress);

inline uint16_t DeclaredLength(const unsigned char* packet) {
    uint16_t length = 0;
    std::memcpy(&length, packet + 8, sizeof(length));
    return length;
}

// Caller holds mutex. Only the first cause is reported for this recorder run.
inline void Fail(const char* stage, unsigned length) {
    if (failed) return;
    failed = true;
    char message[128];
    std::snprintf(message, sizeof(message), "QQT QBV: recording rejected at %s (length=%u)\n", stage, length);
    OutputDebugStringA(message);
}

inline bool ConsumeSaveNotice() {
    std::lock_guard<std::mutex> lock(mutex);
    const bool pending = saveNotice;
    saveNotice = false;
    return pending;
}

inline void __fastcall Begin(void* owner, void*) {
    // Native Begin synchronizes with the previous writer before replacing its
    // backing file. Never hold our lock while waiting for the writer.
    originalBegin(owner);
    std::lock_guard<std::mutex> lock(mutex);
    roundOwner = owner;
    QqtReplay::BeginRecording(owner);
    recordedSlots.fill({});
    nextEvent = 0;
    failed = false;
    saveNotice = false;
}

inline void (*observeEvent)(uint32_t, const unsigned char*, size_t) = nullptr;

inline void __fastcall Append(void* owner, void*, const unsigned char* packet) {
    if (packet) {
        const auto length = DeclaredLength(packet);
        if (observeEvent && (length == 30 || length == 14)) {
            uint32_t schema = 0;
            std::memcpy(&schema, packet + 4, sizeof(schema));
            if ((schema == 0xfb0 && length == 30) ||
                ((schema == 0xfac || schema == 0xfad) && length == 14))
                observeEvent(schema, packet + 14, length);
        }
        std::lock_guard<std::mutex> lock(mutex);
        if (length > PayloadCapacity) {
            if (owner == roundOwner) Fail("append", length);
            return;
        }
        if (owner == roundOwner && failed) return;
    }
    // Native code owns the count and semaphore. In particular, a rejected
    // input must never reach the increment or wake a consumer.
    originalAppend(owner, packet);
}

// Both call sites supply the recorder in ESI. The bridge copies it to EDX,
// the second fastcall argument, without disturbing ECX or the native stack.
inline void __fastcall Copy(Event* slot, void* owner, const unsigned char* packet) {
    std::lock_guard<std::mutex> lock(mutex);
    originalCopy(slot, packet);
    if (owner != roundOwner) return;
    const auto* recorder = static_cast<const unsigned char*>(owner);
    uint32_t index;
    std::memcpy(&index, recorder + CountOffset, sizeof(index));
    const unsigned char* payload;
    std::memcpy(&payload, reinterpret_cast<const unsigned char*>(slot) + offsetof(Event, payload), sizeof(payload));
    recordedSlots[index % SlotCount] = {index, DeclaredLength(packet), payload};
}

inline void __fastcall Write(const Event* slot, void* owner, void* file) {
    Event entry;
    unsigned char payload[PayloadCapacity];
    {
        std::lock_guard<std::mutex> lock(mutex);
        if (owner != roundOwner || failed) return;
        const auto ring = reinterpret_cast<uintptr_t>(owner) + RingOffset;
        const auto position = nextEvent % SlotCount;
        const auto expected = recordedSlots[position];
        if (reinterpret_cast<uintptr_t>(slot) != ring + position * sizeof(Event) ||
            expected.eventIndex != nextEvent) {
            Fail("queue position", 0);
            return;
        }
        std::memcpy(&entry, slot, sizeof(entry));
        if (entry.length > PayloadCapacity || entry.length != expected.length ||
            (entry.length && (!entry.payload || entry.payload != expected.payload))) {
            Fail("write", entry.length);
            return;
        }
        if (entry.length) {
            SIZE_T read = 0;
            if (!ReadProcessMemory(GetCurrentProcess(), entry.payload, payload, entry.length, &read) ||
                read != entry.length) {
                Fail("payload read", entry.length);
                return;
            }
        }
        ++nextEvent;
    }
    // Snapshot under the same lock as the native deep copy. Let the worker
    // perform file I/O without keeping the producer (the game thread) waiting.
    entry.payload = payload;
    originalWrite(&entry, file);
}

inline unsigned char __fastcall Serialize(void* owner, void*, void* temporary) {
    // The stock serializer drains/joins the worker and finalizes its temporary
    // stream. Returning false afterward makes the outer saver close that file
    // before it opens the destination .qbv.
    const auto result = originalSerialize(owner, temporary);
    std::lock_guard<std::mutex> lock(mutex);
    if (owner != roundOwner || (result && !failed)) return result;
    saveNotice = true;
    return 0;
}

inline bool Install() {
    if (installed) return true;
    static constexpr unsigned char appendPrologue[] = {0x55, 0x8b, 0xec, 0x51, 0x83, 0x7d, 0x08, 0x00};
    // Validate the ESI/ECX setup as well as the rel32 call before using the bridges.
    static constexpr unsigned char copySetup[] = {0x8d, 0x8c, 0x32, 0x90, 0xa0, 0x00, 0x00};
    static constexpr unsigned char writeSetup[] = {0x8d, 0x8c, 0x30, 0x90, 0xa0, 0x00, 0x00};
    if (std::memcmp(reinterpret_cast<void*>(AppendAddress), appendPrologue, sizeof(appendPrologue)) ||
        std::memcmp(reinterpret_cast<void*>(0x5c5560 - sizeof(copySetup)), copySetup, sizeof(copySetup)) ||
        std::memcmp(reinterpret_cast<void*>(0x5c51b1 - sizeof(writeSetup)), writeSetup, sizeof(writeSetup))) return false;

    struct Site {
        uintptr_t address, stock, hook;
        size_t length = 5;
        DWORD protection = 0;
    };
    Site sites[] = {
        {AppendAddress, 0, reinterpret_cast<uintptr_t>(&Append), sizeof(appendPrologue)},
        {0x5a353a, BeginAddress, reinterpret_cast<uintptr_t>(&Begin)},
        {0x5c5560, CopyAddress, 0},
        {0x5c51b1, WriteAddress, 0},
        {0x5c5599, SerializeAddress, reinterpret_cast<uintptr_t>(&Serialize)},
    };
    for (const auto& site : sites) {
        if (!site.stock) continue;
        const auto* code = reinterpret_cast<const unsigned char*>(site.address);
        uint32_t relative;
        std::memcpy(&relative, code + 1, sizeof(relative));
        if (code[0] != 0xe8 || site.address + 5 + relative != site.stock) return false;
    }

    using namespace QqtMemoryPatchObservationV2;
    constexpr size_t bridgeSize = 32;
    auto* bridges = static_cast<unsigned char*>(VirtualAlloc(nullptr, bridgeSize,
        MEM_COMMIT | MEM_RESERVE, PAGE_READWRITE));
    if (!bridges) return false;
    ObserveAllocation(bridges, bridgeSize);
    unsigned char expected[bridgeSize]{};
    const auto bind = [&](unsigned offset, unsigned char opcode, uintptr_t function) {
        expected[offset] = opcode;
        const auto relative = static_cast<uint32_t>(function -
            reinterpret_cast<uintptr_t>(bridges + offset) - 5);
        std::memcpy(expected + offset + 1, &relative, sizeof(relative));
    };
    std::memcpy(expected, appendPrologue, sizeof(appendPrologue));
    bind(sizeof(appendPrologue), 0xe9, AppendAddress + sizeof(appendPrologue));
    expected[16] = expected[24] = 0x8b; // mov edx, esi
    expected[17] = expected[25] = 0xd6;
    bind(18, 0xe9, reinterpret_cast<uintptr_t>(&Copy));
    bind(26, 0xe9, reinterpret_cast<uintptr_t>(&Write));
    DWORD old = 0;
    {
        WriteGuard observed(1, bridges, expected, bridgeSize);
        std::memcpy(bridges, expected, bridgeSize);
        if (!VirtualProtect(bridges, bridgeSize, PAGE_EXECUTE_READ, &old)) {
            ObservedVirtualFree(bridges, 0, MEM_RELEASE);
            return false;
        }
        FlushInstructionCache(GetCurrentProcess(), bridges, bridgeSize);
        observed.Complete(true);
    }
    sites[2].hook = reinterpret_cast<uintptr_t>(bridges + 16);
    sites[3].hook = reinterpret_cast<uintptr_t>(bridges + 24);
    // Acquire every patch region before writing any site. A failed install
    // must not leave a writer active without its producer/lifecycle checks.
    for (auto& site : sites) {
        if (!VirtualProtect(reinterpret_cast<void*>(site.address), site.length,
                            PAGE_EXECUTE_READWRITE, &site.protection)) break;
    }
    installed = sites[std::size(sites) - 1].protection != 0;
    WriteGuard observations[std::size(sites)];
    if (installed) {
        originalAppend = reinterpret_cast<AppendFn>(bridges);
        for (const auto& site : sites) {
            unsigned char patch[sizeof(appendPrologue)];
            std::memset(patch, 0x90, sizeof(patch));
            patch[0] = site.stock ? 0xe8 : 0xe9;
            const auto relative = static_cast<uint32_t>(site.hook - site.address - 5);
            std::memcpy(patch + 1, &relative, sizeof(relative));
            auto* code = reinterpret_cast<unsigned char*>(site.address);
            observations[&site - sites].Begin(1, code, patch, site.length);
            std::memcpy(code, patch, site.length);
            FlushInstructionCache(GetCurrentProcess(), code, site.length);
        }
    }
    bool restored = true;
    for (auto index = std::size(sites); index != 0; --index) {
        const auto& site = sites[index - 1];
        if (site.protection)
            restored = (VirtualProtect(reinterpret_cast<void*>(site.address), site.length, site.protection, &old) != FALSE) && restored;
    }
    if (installed) for (auto& observation : observations) observation.Complete(restored);
    if (!installed) ObservedVirtualFree(bridges, 0, MEM_RELEASE);
    return installed;
}
}
