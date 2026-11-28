#pragma once
#include <array>
#include <cstdint>
#include <cstring>
#include <utility>
#include <vector>
#include "memory_patch_observer_win32_v2.h"
#include "scene_replay_inflate.h"

namespace QqtReplay {
using Bytes = std::vector<unsigned char>;
constexpr unsigned PlayerCount = 8;
constexpr unsigned PlayerSchema = 0x042a;
constexpr unsigned InlineCapacity = 4096;
constexpr unsigned PlayerOffset = 0x202c;
constexpr unsigned PlayerStride = 0x100c;
constexpr unsigned EventCapacity = (0x3b3890 - 0xa090) / 0x20;
constexpr unsigned EventPayload = 0x320;
// PLAYER_INFO_IN_ROOM_OLD descriptor in QQTMsgData (offset 0x19934) declares
// 0x23d4; Client 0x5a3be5 reserves exactly that much stack for the consumer.
constexpr unsigned DecodedPlayerSize = 0x23d4;
// Larger scratch capacity only. The native codec has no capacity argument and
// this is not the registered schema size.
constexpr unsigned PlayerScratchSize = 0x2d4c;
constexpr unsigned PlayerCodecSize = PlayerScratchSize; // old name, keep callers
// native+0x51 is the item count (<=500); native+0x237f is KinNameLen (<=17),
// not a pet count. Nick starts at native+4 and must be NUL terminated.
constexpr unsigned ItemCountOffset = 0x51;
constexpr unsigned ItemCountLimit = 500;
constexpr unsigned KinNameLengthOffset = 0x237f;
constexpr unsigned KinNameLengthLimit = 17;
constexpr unsigned NickOffset = 4;
constexpr unsigned NickLimit = 20;
constexpr unsigned PlayerWireLimit = 16384;
constexpr unsigned RawLimit = EventCapacity * (EventPayload + 20) +
    PlayerCount * (PlayerWireLimit + 8) + 2 * (InlineCapacity + 8) + 28;
constexpr unsigned DiskLimit = RawLimit + RawLimit / 100 + 4096; // zlib framing overhead

struct Block {
    uint32_t vtable, schema, length;
};
static_assert(sizeof(Block) + InlineCapacity == PlayerStride);

struct PlayerBlock {
    Block header{};
    std::array<unsigned char, PlayerWireLimit> wire{};
};
static_assert(offsetof(PlayerBlock, wire) == sizeof(Block));

template<class T>
inline T Read(const void* base, size_t offset = 0) {
    T value;
    std::memcpy(&value, static_cast<const unsigned char*>(base) + offset, sizeof(value));
    return value;
}

using PlayerBlocks = std::array<Bytes, PlayerCount>;
inline PlayerBlocks pendingPlayers, replayPlayers, recordedPlayers;
inline void* replayOwner = nullptr;
inline void* recorderOwner = nullptr;
inline bool openFailed = false;
inline bool installed = false;

using SeekFn = int (__cdecl*)(void*, long, int);
using TellFn = long (__cdecl*)(void*);
using ReadFn = size_t (__cdecl*)(void*, size_t, size_t, void*);
using WriteFn = size_t (__cdecl*)(const void*, size_t, size_t, void*);
using EncodeFn = unsigned char (__thiscall*)(Block*, unsigned, const void*);
using DecodeFn = unsigned char (__thiscall*)(const Block*, unsigned, void*);
// Client 0x5a1de1 returns the layer whose +0x7cc holds the encoder interface.
using LayerFn = void* (__cdecl*)();
// QQTEncoder interface vtable+0x14. COM stdcall: encoderThis is the first
// explicit stack argument, six arguments, callee pops 0x18. Only 0 succeeds.
using StrictDecodeFn = int (__stdcall*)(void*, unsigned, void*, const void*, unsigned, unsigned);
using WriteBlockFn = unsigned char (__thiscall*)(const Block*, void*);
using LoadFn = unsigned char (__thiscall*)(void*, void*);
using OpenFn = unsigned char (__thiscall*)(void*, const char*);
using DestroyFn = void (__thiscall*)(void*);
using LocalNpcFn = unsigned char (__thiscall*)(const void*, unsigned);

inline bool ConsumeOpenFailure() {
    return std::exchange(openFailed, false);
}

inline Bytes* OwnedBlock(PlayerBlocks& blocks, const void* owner, const Block* block) {
    if (!owner) return nullptr;
    const auto distance = reinterpret_cast<uintptr_t>(block) - reinterpret_cast<uintptr_t>(owner) - PlayerOffset;
    if (distance >= PlayerCount * PlayerStride || distance % PlayerStride) return nullptr;
    return &blocks[distance / PlayerStride];
}

inline bool StrictDecode(const Block* block, void* output) {
    if (!block || block->schema != PlayerSchema || !output) return false;
    const auto layer = reinterpret_cast<LayerFn>(0x5a1de1)();
    if (!layer) return false;
    void* encoder = Read<void*>(layer, 0x7cc);
    if (!encoder) return false;
    const auto vtable = Read<void*>(encoder);
    if (!vtable) return false;
    const auto decode = Read<StrictDecodeFn>(vtable, 0x14);
    if (!decode) return false;
    const auto* wire = reinterpret_cast<const unsigned char*>(block) + sizeof(Block);
    // 0x5f30e4..e6 is test eax,eax / setge al, so the encoder error status +1
    // reaches the caller as true. Require the status itself to be 0.
    return decode(encoder, block->schema, output, wire, block->length, 1) == 0;
}

inline bool ValidDecodedPlayer(const void* decoded) {
    return Read<uint16_t>(decoded, ItemCountOffset) <= ItemCountLimit &&
        Read<uint16_t>(decoded, KinNameLengthOffset) <= KinNameLengthLimit &&
        std::memchr(static_cast<const unsigned char*>(decoded) + NickOffset, 0, NickLimit);
}

inline bool Decode(const Block* block, void* output) {
    // Decode into scratch, then copy back only the layout the replay consumes.
    // A null output stays a validation-only call, as the callers expect.
    std::array<unsigned char, PlayerScratchSize> decoded{};
    if (!StrictDecode(block, decoded.data()) || !ValidDecodedPlayer(decoded.data())) return false;
    if (output) std::memcpy(output, decoded.data(), DecodedPlayerSize);
    return true;
}

struct WireBlock {
    const unsigned char* data = nullptr;
    unsigned schema = 0, size = 0;
};

inline unsigned ItemCount(const unsigned char* wire) {
    return unsigned(wire[81]) * 256 + wire[82];
}

inline bool PreparePlayer(const WireBlock& block, const WireBlock& next, Bytes& extended) {
    // 0x042A begins with 83 bytes, then 18 bytes per item and a variable
    // kin/pet tail. The native codec checks the tail before scene creation.
    constexpr unsigned ItemOffset = 83, ItemSize = 18, EmptyTail = 52;
    constexpr unsigned CompleteInlineItems = (InlineCapacity - ItemOffset) / ItemSize;
    if (block.size < ItemOffset + EmptyTail) return false;
    const unsigned count = ItemCount(block.data);
    if (count > 500 || block.size < ItemOffset + ItemSize * count + EmptyTail) return false;

    PlayerBlock player;
    player.header.schema = PlayerSchema;
    player.header.length = block.size;
    std::memcpy(player.wire.data(), block.data, block.size);

    // Old encoders kept writing into the next inline slot. Its header and
    // payload were then serialized as the tail of the preceding player.
    constexpr unsigned OverwriteData = InlineCapacity + sizeof(Block);
    if (count > CompleteInlineItems && block.size > OverwriteData &&
        next.schema == PlayerSchema && block.size - OverwriteData <= next.size &&
        Read<uint32_t>(block.data, InlineCapacity + 4) == next.schema &&
        Read<uint32_t>(block.data, InlineCapacity + 8) == next.size &&
        std::memcmp(block.data + OverwriteData, next.data, block.size - OverwriteData) == 0) {
        const unsigned prefix = ItemOffset + ItemSize * CompleteInlineItems;
        player.wire[81] = CompleteInlineItems / 256;
        player.wire[82] = CompleteInlineItems % 256;
        std::memset(player.wire.data() + prefix, 0, EmptyTail);
        player.header.length = prefix + EmptyTail;
        OutputDebugStringA("QQT QBV: recovered player prefix from a legacy slot overwrite\n");
    }
    if (!Decode(&player.header, nullptr)) return false;
    if (block.size > InlineCapacity)
        extended.assign(player.wire.data(), player.wire.data() + player.header.length);
    return true;
}

inline bool Prepare(const Bytes& raw, void* temporary) {
    constexpr unsigned HeaderSize = 24;
    if (raw.size() < HeaderSize || Read<uint32_t>(raw.data()) != 0x71716176 ||
        Read<uint32_t>(raw.data(), 4) != 1) return false;
    const auto count = Read<uint32_t>(raw.data(), 20);
    if (!count || count > PlayerCount) return false;
    std::array<WireBlock, PlayerCount + 3> blocks{};
    size_t offset = HeaderSize;
    for (unsigned i = 0; i < count + 2; ++i) {
        if (raw.size() - offset < 8) return false;
        const auto size = Read<uint32_t>(raw.data(), offset);
        const auto schema = Read<uint32_t>(raw.data(), offset + 4);
        const unsigned expected = i == 0 ? 0xfa1 : (i == 1 ? 0xfbb : PlayerSchema);
        offset += 8;
        if (schema != expected || !size || size > (i < 2 ? InlineCapacity : PlayerWireLimit) ||
            size > raw.size() - offset) return false;
        blocks[i] = {raw.data() + offset, schema, size};
        offset += size;
    }
    const auto eventsAt = offset;
    if (raw.size() - offset < 4) return false;
    const auto events = Read<uint32_t>(raw.data(), offset);
    if (!events || events > EventCapacity) return false;
    offset += 4;
    for (unsigned i = 0; i < events; ++i) {
        if (raw.size() - offset < 20) return false;
        const auto size = Read<uint16_t>(raw.data(), offset + 6);
        if (size > EventPayload || size > raw.size() - offset - 20) return false;
        offset += size + 20;
    }
    if (offset != raw.size()) return false;
    for (unsigned i = 0; i < count; ++i)
        if (!PreparePlayer(blocks[i + 2], blocks[i + 3], pendingPlayers[i])) return false;

    // The engine still parses its own replay and constructs its event list.
    // A zero-length placeholder keeps extended player data out of its inline
    // slot. DecodePlayer supplies the owned data to the same native codec.
    const auto write = Read<WriteFn>(reinterpret_cast<void*>(0x862244));
    if (write(raw.data(), 1, HeaderSize, temporary) != HeaderSize) return false;
    for (unsigned i = 0; i < count + 2; ++i) {
        const auto& block = blocks[i];
        const uint32_t length = block.size <= InlineCapacity ? block.size : 0;
        const uint32_t header[] = {length, block.schema};
        if (write(header, sizeof(header), 1, temporary) != 1 ||
            (length && write(block.data, 1, length, temporary) != length)) return false;
    }
    return write(raw.data() + eventsAt, 1, raw.size() - eventsAt, temporary) == raw.size() - eventsAt;
}

inline int __cdecl InflateFile(void* source, void* temporary) {
    if (!source || !temporary) return -1;
    const auto seek = Read<SeekFn>(reinterpret_cast<void*>(0x862238));
    const auto tell = Read<TellFn>(reinterpret_cast<void*>(0x862278));
    const auto read = Read<ReadFn>(reinterpret_cast<void*>(0x862240));
    if (seek(source, 0, SEEK_END)) return -1;
    const long length = tell(source);
    if (length <= 0 || static_cast<unsigned long>(length) > DiskLimit || seek(source, 0, SEEK_SET)) return -1;
    try {
        Bytes encoded(length), raw;
        if (read(encoded.data(), 1, encoded.size(), source) == encoded.size() &&
            QqtSceneCodec::InflateBounded(encoded, RawLimit, raw) && Prepare(raw, temporary)) return 0;
    } catch (const std::bad_alloc&) {
        // Treat a file that cannot fit in this x86 process as an open failure.
    }
    return -1;
}

inline unsigned char __fastcall Open(void* owner, void*, const char* path) {
    pendingPlayers = {};
    const auto result = reinterpret_cast<OpenFn>(0x5cac31)(owner, path);
    if (result) {
        replayOwner = owner;
        replayPlayers = std::move(pendingPlayers);
    }
    pendingPlayers = {};
    openFailed = !result;
    return result;
}

inline void __fastcall Destroy(void* owner, void*) {
    if (owner == replayOwner) {
        replayOwner = nullptr;
        replayPlayers = {};
    }
    reinterpret_cast<DestroyFn>(0x5caa4c)(owner);
}

inline unsigned char __fastcall DecodePlayer(const Block* block, void*, unsigned schema, void* output) {
    const auto* extended = OwnedBlock(replayPlayers, replayOwner, block);
    if (!extended || !output || schema != PlayerSchema)
        return reinterpret_cast<DecodeFn>(0x5f30b0)(block, schema, output);
    if (extended->empty()) return Decode(block, output);
    PlayerBlock player;
    player.header = {block->vtable, schema, static_cast<unsigned>(extended->size())};
    std::memcpy(player.wire.data(), extended->data(), extended->size());
    return Decode(&player.header, output);
}

inline void BeginRecording(void* owner) {
    recorderOwner = owner;
    recordedPlayers = {};
}

inline unsigned char __fastcall EncodePlayer(Block* block, void*, unsigned schema, const void* input) {
    block->length = 0;
    auto* extended = OwnedBlock(recordedPlayers, recorderOwner, block);
    if (!extended || schema != PlayerSchema || !input ||
        Read<uint16_t>(input, ItemCountOffset) > ItemCountLimit ||
        Read<uint16_t>(input, KinNameLengthOffset) > KinNameLengthLimit) return 0;
    extended->clear();
    PlayerBlock player;
    const auto encode = reinterpret_cast<EncodeFn>(0x5f3070);
    if (!encode(&player.header, schema, input) || !player.header.length ||
        player.header.length > player.wire.size()) return 0;
    if (player.header.length > InlineCapacity) {
        try {
            extended->assign(player.wire.data(), player.wire.data() + player.header.length);
        } catch (const std::bad_alloc&) {
            return 0;
        }
    } else {
        std::memcpy(block + 1, player.wire.data(), player.header.length);
        block->length = player.header.length;
    }
    block->schema = schema;
    return 1;
}

inline unsigned char __fastcall WritePlayer(const Block* block, void*, void* file) {
    const auto* extended = OwnedBlock(recordedPlayers, recorderOwner, block);
    if (!extended) return 0;
    const auto write = reinterpret_cast<WriteBlockFn>(0x5f301d);
    if (extended->empty()) return block->length && write(block, file);
    PlayerBlock player;
    player.header = {block->vtable, PlayerSchema, static_cast<unsigned>(extended->size())};
    std::memcpy(player.wire.data(), extended->data(), extended->size());
    return write(&player.header, file);
}

inline unsigned char __fastcall SkipLocalNpc(const void* inner, const void* actor, unsigned id) {
    const auto native = reinterpret_cast<LocalNpcFn>(0x40a66e);
    if (!native(inner, id)) return 0;
    const auto* layer = reinterpret_cast<const unsigned char*>(0x806a78);
    if (!replayOwner || Read<unsigned>(layer, 0x56ee0) != 3 ||
        Read<void*>(layer, 0x56ed8) != replayOwner ||
        reinterpret_cast<uintptr_t>(inner) != Read<uintptr_t>(layer, 0x7d4) + 0x1310 ||
        Read<uintptr_t>(actor) != 0x7a1d2c) return 1;
    // Recorded remote steps arrive in the same controller queue as on a
    // multiplayer guest. Let the engine advance that queue for the replay.
    const auto* controller = Read<void*>(actor, 0x47c);
    return !controller || (!Read<unsigned>(controller, 0x14) && !Read<unsigned>(controller, 0x1c));
}

inline bool Install() {
    if (installed) return true;
    struct Site {
        uintptr_t address, stock, hook;
        DWORD protection = 0;
    };
    Site sites[] = {
        {0x5abf93, 0x40a66e, 0},
        {0x5a3736, 0x5cac31, reinterpret_cast<uintptr_t>(&Open)},
        {0x5cac62, 0x5f32a5, reinterpret_cast<uintptr_t>(&InflateFile)},
        {0x5caa33, 0x5caa4c, reinterpret_cast<uintptr_t>(&Destroy)},
        {0x5c5159, 0x5f30b0, reinterpret_cast<uintptr_t>(&DecodePlayer)},
        {0x5c5123, 0x5f3070, reinterpret_cast<uintptr_t>(&EncodePlayer)},
        {0x5c56a1, 0x5f301d, reinterpret_cast<uintptr_t>(&WritePlayer)},
    };
    constexpr unsigned char actorSetup[] = {0x66, 0x8b, 0x86, 0x28, 0x03, 0x00, 0x00, 0x50};
    if (std::memcmp(reinterpret_cast<const void*>(sites[0].address - sizeof(actorSetup)),
                    actorSetup, sizeof(actorSetup))) return false;
    for (const auto& site : sites) {
        const auto* code = reinterpret_cast<const unsigned char*>(site.address);
        if (*code != 0xe8 || site.address + 5 + Read<uint32_t>(code, 1) != site.stock) return false;
    }

    using namespace QqtMemoryPatchObservationV2;
    unsigned char bridgeCode[] = {0x8b, 0xd6, 0xe9, 0, 0, 0, 0}; // mov edx, esi; jmp
    auto* bridge = VirtualAlloc(nullptr, sizeof(bridgeCode), MEM_COMMIT | MEM_RESERVE, PAGE_READWRITE);
    if (!bridge) return false;
    ObserveAllocation(bridge, sizeof(bridgeCode));
    const auto jump = reinterpret_cast<uintptr_t>(&SkipLocalNpc) - reinterpret_cast<uintptr_t>(bridge) - sizeof(bridgeCode);
    std::memcpy(bridgeCode + 3, &jump, sizeof(uint32_t));
    DWORD old = 0;
    {
        WriteGuard observation(1, bridge, bridgeCode, sizeof(bridgeCode));
        std::memcpy(bridge, bridgeCode, sizeof(bridgeCode));
        if (!VirtualProtect(bridge, sizeof(bridgeCode), PAGE_EXECUTE_READ, &old)) {
            ObservedVirtualFree(bridge, 0, MEM_RELEASE);
            return false;
        }
        FlushInstructionCache(GetCurrentProcess(), bridge, sizeof(bridgeCode));
        observation.Complete(true);
    }
    sites[0].hook = reinterpret_cast<uintptr_t>(bridge);
    for (auto& site : sites) {
        if (!VirtualProtect(reinterpret_cast<void*>(site.address), 5, PAGE_EXECUTE_READWRITE, &site.protection)) break;
    }
    installed = sites[std::size(sites) - 1].protection != 0;
    WriteGuard observations[std::size(sites)];
    if (installed) {
        for (const auto& site : sites) {
            unsigned char call[] = {0xe8, 0, 0, 0, 0};
            const auto relative = site.hook - site.address - sizeof(call);
            std::memcpy(call + 1, &relative, sizeof(uint32_t));
            auto* code = reinterpret_cast<void*>(site.address);
            observations[&site - sites].Begin(1, code, call, sizeof(call));
            std::memcpy(code, call, sizeof(call));
            FlushInstructionCache(GetCurrentProcess(), code, sizeof(call));
        }
    }
    bool restored = true;
    for (size_t i = std::size(sites); i != 0; --i) {
        const auto& site = sites[i - 1];
        if (site.protection)
            restored = (VirtualProtect(reinterpret_cast<void*>(site.address), 5, site.protection, &old) != FALSE) && restored;
    }
    if (installed) for (auto& observation : observations) observation.Complete(restored);
    else ObservedVirtualFree(bridge, 0, MEM_RELEASE);
    return installed;
}
}
