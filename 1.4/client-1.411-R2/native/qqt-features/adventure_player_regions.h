#pragma once
#include <windows.h>
#include <array>
#include <cstdint>
#include <cstring>

// BattleFields (player travel) and NPCBounds (monster paths) are independent.
// Change only the rectangle copied at CWorld::playerCellAllowed's callsite;
// never write the manager's rectangle/cursor or any NPC finder polygon.
namespace QqtAdventurePlayerRegions {
struct Rect { int left, top, width, height; };
static_assert(sizeof(Rect) == 16, "native field rectangle");
using Getter = Rect* (__thiscall*)(void*, Rect*);
using Redirect = bool (*)(std::uintptr_t, std::uintptr_t, void*, unsigned char);
inline constexpr std::uintptr_t callsite = 0x5b7c2f;
inline constexpr std::uintptr_t nativeGetter = 0x5e7f92;
inline Getter originalGetter = reinterpret_cast<Getter>(nativeGetter);
inline bool installed = false;

inline bool Readable(const void* p, std::size_t size) {
    const auto first = reinterpret_cast<std::uintptr_t>(p);
    if (!first || !size || size > UINTPTR_MAX - first) return false;
    for (auto at = first; at < first + size;) {
        MEMORY_BASIC_INFORMATION info{};
        if (!VirtualQuery(reinterpret_cast<void*>(at), &info, sizeof(info)) ||
            info.State != MEM_COMMIT || (info.Protect & (PAGE_GUARD | PAGE_NOACCESS))) return false;
        const DWORD access = info.Protect & 0xff;
        if (access != PAGE_READONLY && access != PAGE_READWRITE && access != PAGE_WRITECOPY &&
            access != PAGE_EXECUTE_READ && access != PAGE_EXECUTE_READWRITE &&
            access != PAGE_EXECUTE_WRITECOPY) return false;
        const auto next = reinterpret_cast<std::uintptr_t>(info.BaseAddress) + info.RegionSize;
        if (next <= at) return false;
        at = next;
    }
    return true;
}
template<class T> inline T Read(const void* p, std::size_t offset) {
    T value{}; std::memcpy(&value, static_cast<const unsigned char*>(p) + offset, sizeof(value));
    return value;
}

// A native CGame tick owns its receiver for the duration of the call. Grid
// searches can ask about thousands of cells before that call returns. Share
// the receiver's checked address range only inside that tick and thread.
class MovementTickScope {
    inline static thread_local MovementTickScope* current = nullptr;
    MovementTickScope* previous;
    void* game;
    const std::uint64_t& generation;
    const std::uint64_t enteredGeneration;
    bool gameReadable = false;
public:
    MovementTickScope(void* receiver, const std::uint64_t& sceneGeneration)
        : previous(current), game(receiver), generation(sceneGeneration),
          enteredGeneration(sceneGeneration) { current = this; }
    MovementTickScope(const MovementTickScope&) = delete;
    MovementTickScope& operator=(const MovementTickScope&) = delete;
    ~MovementTickScope() { current = previous; }

    static void* CheckedGame() {
        auto* scope = current;
        if (!scope || !scope->game || !scope->enteredGeneration ||
            scope->generation != scope->enteredGeneration ||
            scope->game != *reinterpret_cast<void**>(0x80724c)) return nullptr;
        if (!scope->gameReadable) scope->gameReadable = Readable(scope->game, 0x4ea8);
        return scope->gameReadable ? scope->game : nullptr;
    }
};

inline bool MultiplayerPlayerRect(void* manager, const Rect& field, Rect& result) {
    void* checkedGame = MovementTickScope::CheckedGame();
    // A solo or invalid start roster can never broaden the native field.
    // Read the live count, including on retries or roster changes in a tick.
    if (checkedGame) {
        const unsigned count = Read<unsigned char>(checkedGame, 0x26);
        if (count < 2 || count > 8) return false;
    }
    if (!Readable(manager, 0x30)) return false;
    void* world = Read<void*>(manager, 0x1c);
    const auto address = reinterpret_cast<std::uintptr_t>(world);
    if (address < 0x1310) return false;
    void* game = reinterpret_cast<void*>(address - 0x1310);
    // The active CGame owns its inline world. No cached decision survives a
    // scene change, restart, same-address reconstruction or player death.
    if (game != *reinterpret_cast<void**>(0x80724c) ||
        (game != checkedGame && !Readable(game, 0x4ea8)) ||
        Read<void*>(world, 0x37f8) != game || Read<void*>(world, 0x3b80) != manager ||
        Read<int>(game, 8) != 1 || !Read<std::uint32_t>(game, 0x14) ||
        !Read<std::uint32_t>(game, 0x18)) return false;
    void* rule = Read<void*>(game, 0x4ea4);
    if (!Readable(rule, 12) || Read<std::uintptr_t>(rule, 0) != 0x7a429c ||
        Read<void*>(rule, 4) != game || Read<int>(rule, 8) != 12) return false;
    // CGame!5C8253 copies the decoded 0x5AE-byte GAME_BEGIN to game+0x14.
    // Its initial PlayerNum is +0x12, not the living actor vector size.
    // A multiplayer match therefore stays multiplayer after other deaths.
    const auto count = Read<unsigned char>(game, 0x26);
    if (count < 2 || count > 8) return false;
    void* player = Read<void*>(world, 0x3828); // native movement/sender actor
    if (!Readable(player, 0x400) || Read<std::uintptr_t>(player, 0) != 0x7a1e60 ||
        Read<void*>(player, 0x3fc) != world) return false;
    const auto id = Read<std::uint16_t>(player, 0x328);
    // Actor IDs are temporary server identities (1..19999), independent of
    // the eight room seats. NPC/virtual actors begin at the 20000 boundary.
    if (!id || id >= 20000) return false;
    std::array<std::uint16_t,8> members{};
    bool found = false;
    for (unsigned i = 0; i < count; ++i) {
        const auto member = Read<std::uint16_t>(game, 0x27 + i * 0x49);
        if (!member || member >= 20000) return false;
        for (unsigned j=0;j<i;++j) if (members[j]==member) return false;
        members[i]=member;
        if (member==id) found=true;
    }
    if (!found) return false;
    const int columns = Read<int>(world, 0x3b78), rows = Read<int>(world, 0x3b7c);
    if (columns < 1 || rows < 1 || columns > 256 || rows > 256 ||
        field.left < 0 || field.top < 0 || field.width < 1 || field.height < 1 ||
        field.left >= columns || field.top >= rows || field.width > columns - field.left ||
        field.height > rows - field.top) return false;
    result = {0, 0, columns, rows};
    return true;
}

inline Rect* __fastcall MovementRect(void* manager, void*, Rect* output) {
    Rect* result = originalGetter(manager, output);
    Rect full{};
    if (result == output && output && MultiplayerPlayerRect(manager, *output, full)) *output = full;
    return result;
}

inline constexpr unsigned char getterSignature[] = {
    0x8b,0x44,0x24,0x04,0x56,0x57,0x8d,0x71,0x20,0x8b,0xf8,
    0xa5,0xa5,0xa5,0xa5,0x5f,0x5e,0xc2,0x04,0x00
};
inline constexpr unsigned char movementPrefix[] = {
    0x55,0x8b,0xec,0x83,0xec,0x24,0x53,0x8b,0xd9,0x56,0x57,
    0x8b,0x8b,0x80,0x3b,0,0,0x85,0xc9,0x74,0x12,0x8d,0x45,0xdc,0x50
};
inline constexpr unsigned char movementSuffix[] = {
    0x8b,0xf0,0x8d,0x7d,0xec,0xa5,0xa5,0xa5,0xa5,
    0x8b,0x83,0xf8,0x37,0,0,0x8b,0x80,0xa4,0x4e,0,0,0x83,0x78,0x08,0x0c,0x74,0x16
};
inline constexpr unsigned char beginCopySignature[] = {
    0x68,0xae,0x05,0,0,0x8d,0x46,0x14,0xff,0x75,0x08,0x50,0xe8,0x4c,0x7e,0x05,0
};
inline bool Equal(std::uintptr_t address, const unsigned char* bytes, std::size_t size) {
    return Readable(reinterpret_cast<void*>(address), size) &&
        std::memcmp(reinterpret_cast<void*>(address), bytes, size) == 0;
}
inline std::uintptr_t Destination() {
    if (!Readable(reinterpret_cast<void*>(callsite), 5) ||
        Read<unsigned char>(reinterpret_cast<void*>(callsite), 0) != 0xe8) return 0;
    return callsite + 5 + Read<std::int32_t>(reinterpret_cast<void*>(callsite), 1);
}
inline bool Install(Redirect redirect) {
    if (installed) return Destination() == reinterpret_cast<std::uintptr_t>(&MovementRect);
    if (!redirect || Destination() != nativeGetter ||
        !Equal(nativeGetter, getterSignature, sizeof(getterSignature)) ||
        !Equal(0x5b7c16, movementPrefix, sizeof(movementPrefix)) ||
        !Equal(callsite + 5, movementSuffix, sizeof(movementSuffix)) ||
        !Equal(0x5c8253, beginCopySignature, sizeof(beginCopySignature)) ||
        !Readable(reinterpret_cast<void*>(0x80724c), sizeof(void*))) return false;
    if (!redirect(callsite, nativeGetter, reinterpret_cast<void*>(&MovementRect), 0xe8)) return false;
    installed = Destination() == reinterpret_cast<std::uintptr_t>(&MovementRect);
    return installed;
}
} // namespace QqtAdventurePlayerRegions
