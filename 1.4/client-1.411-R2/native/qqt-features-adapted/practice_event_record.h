#pragma once
#include <cstddef>
#include <cstdint>
#include <cstring>

// Native recorder append with the PROVEN source-packet layout.
//
// Root independently disassembled the deep-copy constructor 0x5f2de2; the real
// instructions are (audited Client.exe, base 0x400000):
//   8b 07        mov eax,[edi]        ; src+0x000 tick      -> slot+0x04
//   89 46 04     mov [esi+4],eax
//   8b 47 04     mov eax,[edi+4]      ; src+0x004 schema    -> slot+0x08
//   89 46 08     mov [esi+8],eax
//   66 8b 47 08  mov ax,[edi+8]       ; src+0x008 length(u16)-> slot+0x0c
//                ... malloc(length) -> slot+0x10, memcpy(dst, src+0xe, length)
//                src+0x00a sequence  -> slot+0x14
//                src+0x32e tail0     -> slot+0x18
//                src+0x332 tail1     -> slot+0x1c
//
// So the append entry point 0x5c54f4(container, sourcePacket*) takes a 0x336
// byte SOURCE PACKET, not a 20-byte entry. Passing a short buffer would read
// past it (src+0x32e / src+0x332). The ring slot (0x20 bytes) is the internal
// destination and is managed entirely by the constructor: it frees the old
// pointer, allocates `length` and deep-copies the payload. Callers must not
// supply or free the slot.
//
// This module therefore builds the source packet explicitly and refuses any
// packet whose declared length does not match what is stored.
namespace QqtPracticeEventRecord {

inline constexpr uintptr_t AppendVa = 0x5c54f4;      // __thiscall(container, packet*)
inline constexpr uintptr_t CopyPacketVa = 0x5f2de2;  // __thiscall(slot, packet*)
inline constexpr size_t OffContainer = 0x44e2c;      // recorder container on clientLayer
inline constexpr size_t OffCount = 0xa08c;
inline constexpr size_t OffRing = 0xa090;
inline constexpr size_t OffContainerState = 0x12090;
inline constexpr uint32_t RingCapacity = 0x400;

// Source packet layout, byte for byte from the constructor above.
inline constexpr size_t PacketBytes = 0x336;
inline constexpr size_t OffPacketTick = 0x000;      // u32
inline constexpr size_t OffPacketSchema = 0x004;    // u32
inline constexpr size_t OffPacketLength = 0x008;    // u16
inline constexpr size_t OffPacketSequence = 0x00a;  // u32
inline constexpr size_t OffPacketPayload = 0x00e;   // up to 0x320 bytes
inline constexpr size_t OffPacketTail0 = 0x32e;     // u32
inline constexpr size_t OffPacketTail1 = 0x332;     // u32
inline constexpr size_t MaxPacketPayload = 0x320;

inline constexpr size_t AppendWindowBytes = 0x2e;
inline constexpr unsigned char AppendImage[AppendWindowBytes] = {
    0x55, 0x8b, 0xec, 0x51, 0x83, 0x7d, 0x08, 0x00, 0x56, 0x57, 0x8b, 0xf1, 0x74, 0x75, 0x8b,
    0x86, 0x90, 0x20, 0x01, 0x00, 0x83, 0xf8, 0x02, 0x74, 0x6a, 0x83, 0xf8, 0x03, 0x74, 0x65,
    0x6a, 0x00, 0xff, 0xb6, 0x94, 0x20, 0x01, 0x00, 0xff, 0x15, 0xfc, 0x1e, 0x86, 0x00, 0x8b,
    0x3d};

inline constexpr size_t CopyWindowBytes = 0x2e;
inline constexpr unsigned char CopyImage[CopyWindowBytes] = {
    0x56, 0x57, 0x8b, 0x7c, 0x24, 0x0c, 0x8b, 0xf1, 0x85, 0xff, 0x74, 0x60, 0x8b, 0x46, 0x10,
    0x85, 0xc0, 0x74, 0x0b, 0x50, 0xe8, 0x84, 0xd0, 0x02, 0x00, 0x83, 0x66, 0x10, 0x00, 0x59,
    0x8b, 0x07, 0x89, 0x46, 0x04, 0x8b, 0x47, 0x04, 0x89, 0x46, 0x08, 0x66, 0x8b, 0x47, 0x08,
    0x66};

inline bool MatchesAppendWindow(const unsigned char* image, size_t size, uint32_t baseVa) {
    if (!image || AppendVa < baseVa) return false;
    const size_t offset = AppendVa - baseVa;
    if (offset + AppendWindowBytes > size) return false;
    return std::memcmp(image + offset, AppendImage, AppendWindowBytes) == 0;
}
inline bool MatchesCopyWindow(const unsigned char* image, size_t size, uint32_t baseVa) {
    if (!image || CopyPacketVa < baseVa) return false;
    const size_t offset = CopyPacketVa - baseVa;
    if (offset + CopyWindowBytes > size) return false;
    return std::memcmp(image + offset, CopyImage, CopyWindowBytes) == 0;
}

// Storage for one source packet. Zero-initialised so unused payload bytes and
// both tail words are deterministic rather than leftover stack data.
struct Packet {
    unsigned char bytes[PacketBytes] = {};

    void SetTick(uint32_t tick) { std::memcpy(bytes + OffPacketTick, &tick, 4); }
    void SetSchema(uint32_t schema) { std::memcpy(bytes + OffPacketSchema, &schema, 4); }
    void SetSequence(uint32_t sequence) { std::memcpy(bytes + OffPacketSequence, &sequence, 4); }
    void SetTail(uint32_t tail0, uint32_t tail1) {
        std::memcpy(bytes + OffPacketTail0, &tail0, 4);
        std::memcpy(bytes + OffPacketTail1, &tail1, 4);
    }
    // Writes the u16 length field and copies at most MaxPacketPayload bytes.
    // Returns false when the payload does not fit; the packet is then cleared.
    bool SetPayload(const void* payload, size_t length) {
        if (length > MaxPacketPayload || (!payload && length)) {
            std::memset(bytes, 0, sizeof(bytes));
            return false;
        }
        const uint16_t stored = static_cast<uint16_t>(length);
        std::memcpy(bytes + OffPacketLength, &stored, 2);
        std::memset(bytes + OffPacketPayload, 0, MaxPacketPayload);
        if (length) std::memcpy(bytes + OffPacketPayload, payload, length);
        return true;
    }
    uint32_t Tick() const { uint32_t v = 0; std::memcpy(&v, bytes + OffPacketTick, 4); return v; }
    uint32_t Schema() const { uint32_t v = 0; std::memcpy(&v, bytes + OffPacketSchema, 4); return v; }
    uint32_t Sequence() const { uint32_t v = 0; std::memcpy(&v, bytes + OffPacketSequence, 4); return v; }
    uint16_t Length() const { uint16_t v = 0; std::memcpy(&v, bytes + OffPacketLength, 2); return v; }
    bool Valid() const { return Length() <= MaxPacketPayload; }
};

struct Snapshot {
    uint32_t count = 0;
    uint32_t containerState = 0;
};
inline Snapshot Read(const void* layer) {
    Snapshot s;
    if (!layer) return s;
    const auto* p = static_cast<const unsigned char*>(layer);
    std::memcpy(&s.count, p + OffContainer + OffCount, sizeof(s.count));
    std::memcpy(&s.containerState, p + OffContainer + OffContainerState, sizeof(s.containerState));
    return s;
}

// The real implementation must call 0x5c54f4 with __thiscall(container in ecx,
// packet pointer on the stack); tests inject an emulator of 0x5f2de2.
using AppendInvoke = void (*)(void* container, void* packet, void* context);

enum class Result {
    Appended = 0,
    InvalidLayer,
    InvalidPacket,     // declared length out of range or packet not 0x336 bytes
    ContainerStopped,  // 0x12090 == 2 or 3
    ContainerFull,
    NotApplied,        // count did not advance
};
inline const char* ResultName(Result r) {
    switch (r) {
        case Result::Appended: return "appended";
        case Result::InvalidLayer: return "invalid-layer";
        case Result::InvalidPacket: return "invalid-packet";
        case Result::ContainerStopped: return "container-stopped";
        case Result::ContainerFull: return "container-full";
        case Result::NotApplied: return "not-applied";
    }
    return "unknown";
}

inline Result Append(void* layer, const Packet& packet, AppendInvoke invoke, void* context,
                     Snapshot& after) {
    after = Snapshot{};
    if (!layer || !invoke) return Result::InvalidLayer;
    if (!packet.Valid()) return Result::InvalidPacket;
    const Snapshot before = Read(layer);
    after = before;
    if (before.containerState == 2 || before.containerState == 3) return Result::ContainerStopped;
    if (before.count >= RingCapacity) return Result::ContainerFull;
    auto* container = static_cast<unsigned char*>(layer) + OffContainer;
    try {
        invoke(container, const_cast<unsigned char*>(packet.bytes), context);
    } catch (...) {
        after = Read(layer);
        return Result::NotApplied;
    }
    after = Read(layer);
    if (after.count != before.count + 1) return Result::NotApplied;
    return Result::Appended;
}
}  // namespace QqtPracticeEventRecord
