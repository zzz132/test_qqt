#pragma once
#include <algorithm>
#include <array>
#include <cstdint>
#include <cstring>
#include <string>
#include "prince_equipment_native.h"
#include "scene_landing.h"

namespace QqtJiePrinceNative {
constexpr uint16_t Boss = 30001;
constexpr unsigned Map = 217, Role = 203;
constexpr uint16_t Ready = 0x4a00, HitBase = 0x4a00;
constexpr uint16_t Trapped = 0x4a05, Released = 0x4a06;
constexpr uint16_t HitLootBase = 0x4a20, VictoryLoot = 0x4a11;
constexpr uint16_t RewardBase = 0x4a28, RewardCount = 5;
constexpr uint16_t Glue = 0x4a12, Dart = 0x4a13, Reverse = 0x4a14,
    Smoke = 0x4a15, GlueLock = 0x4a16, BubbleLock = 0x4a17;
constexpr uint16_t EarlyForks = 0x4a18;
constexpr uint16_t PlacementBase = 0x4a30, PlacedBase = 0x4a34, PlacementCount = 4;
constexpr uint32_t GuardMS = 5000;
constexpr int SmokeSide = 10;
constexpr int TrappedStatus = 5;

using Event = void (__thiscall*)(void*, int, void*);
inline bool installed = false;

template<class T> inline T read(const void* object, unsigned offset) {
    T value{};
    std::memcpy(&value, static_cast<const unsigned char*>(object) + offset, sizeof(value));
    return value;
}
template<class T> inline void write(void* object, unsigned offset, T value) {
    std::memcpy(static_cast<unsigned char*>(object) + offset, &value, sizeof(value));
}

struct SkillWarnings {
    static constexpr unsigned Warn = 0x4c10, Cancel = 0x4c20, Inner = 6;
    struct Warning { uint32_t castTick = 0, displayUntil = 0; };
    std::array<Warning, 6> pending{};

    static bool accepts(unsigned skill, unsigned offset) {
        return (skill > Warn + offset && skill < Warn + offset + 6) ||
               (skill > Cancel + offset && skill < Cancel + offset + 6);
    }

    void receive(unsigned skill, uint32_t time, unsigned offset, uint32_t now) {
        // Keep the server tick for cancellation, and animate against this
        // scene's clock so a clock offset cannot eat the last visible second.
        if (skill < Cancel) pending[skill - Warn - offset] = {time, now + 3000};
        else {
            auto& warning = pending[skill - Cancel - offset];
            if (warning.castTick == time) warning = {};
        }
    }

    std::string view(uint32_t now, unsigned offset) const {
        std::string rows;
        for (unsigned i = 1; i < pending.size(); ++i) {
            const auto remaining = int32_t(pending[i].displayUntil - now);
            if (!pending[i].castTick || remaining <= 0) continue;
            if (!rows.empty()) rows += '|';
            rows += std::to_string(offset + i) + "," + std::to_string((remaining + 999) / 1000);
        }
        return rows;
    }
};

struct SceneItem {
    uint32_t id;
    uint8_t row, col;
};
struct Cell {
    short row = -1, col = -1;
};
struct Pursuit {
    int lastCell = -1, direction = 9;
    uint8_t exits = 0, rejected = 0;
    float progress = 0;
    uint32_t progressAt = 0;
    bool retreatThroughBox = false, pushed = false;
    int attackCell = -1;
    bool retreating = false;
    int pushCell = -1, pushDirection = 9;
    uint32_t contactAt = 0;
};
struct Batch {
    static constexpr unsigned Capacity = 8 * 3 + 2;
    unsigned count = 0;
    std::array<SceneItem, Capacity> items{};
};
struct RewardOffer {
    uint32_t tick = 0, nextAttempt = 0;
    Batch items{};
    bool sent = false;
};
struct SmokeArea {
    Cell anchor{};
    uint32_t time = 0;
};
enum class LockOutcome { Unavailable, Applied, Protected };
struct SkillNotice {
    uint16_t skill = 0, target = 0;
    uint32_t received = 0;
    LockOutcome outcome = LockOutcome::Applied;
    void append(std::string& notices, uint32_t now) const {
        const auto age = uint32_t(now - received);
        if (!skill || age >= 1800) return;
        if (!notices.empty()) notices += '|';
        notices += std::to_string(skill) + "," + std::to_string(target) + "," +
            std::to_string(static_cast<int>(outcome)) + "," + std::to_string(age);
    }
};
struct LockMark {
    uint16_t player = 0;
    void* slowEffect = nullptr;
    bool bubble = false;
};
struct Round {
    void* game = nullptr;
    uint32_t id = 0;
    uint32_t hitGuard = 0, cycleGuard = 0;
    uint32_t lastHit = 0;
    uint32_t lastLoot = 0;
    bool sawHit = false, sawLoot = false, clockReady = false;
    uint32_t lastReady = 0;
    bool dead = false, victoryPlaced = false;
    bool localTrapped = false, reverseTrapped = false;
    bool earlyForksPlaced = false;
    uint32_t reverseUntil = 0;
    std::array<uint32_t, 6> castTimes{};
    SkillWarnings warnings{};
    std::array<uint16_t, 5> claimedOrders{};
    SmokeArea smoke{};
    Batch pendingVictory{};
    std::array<RewardOffer, RewardCount> rewards{};
    Cell deathCell{};
    std::array<SkillNotice, 6> notices{};
    std::array<LockMark, 8> lockMarks{};
    Pursuit pursuit{};
};
inline Round round{};

#ifdef QQT_GAMEPLAY_TEST
inline void* testLayer = nullptr;
#endif
inline void* layer() {
#ifdef QQT_GAMEPLAY_TEST
    if (testLayer) return testLayer;
#endif
    return reinterpret_cast<void*>(0x806a78);
}
inline void* prince(void* game);
inline bool scope(void* game) {
    if (!installed || !game || read<void*>(layer(), 0x7d4) != game || read<int>(game, 8) != 1) return false;
    const auto map = read<unsigned>(game, 0x18);
    if (!QqtPrinceEquipmentNative::darkMap(map)) return false;
    const auto id = read<uint32_t>(game, 0x14);
    if (round.game != game || round.id != id) {
        // The desert also hosts ordinary PvP. Keep the established round
        // after its actor dies so the native victory pickup hooks still run.
        if (map != Map && !prince(game)) return false;
        round = {};
        round.game = game;
        round.id = id;
    }
    return true;
}
inline void* actor(void* game, uint16_t id) {
    using Lookup = void* (__thiscall*)(void*, uint16_t);
    return reinterpret_cast<Lookup>(0x5a287f)(static_cast<unsigned char*>(game) + 0x1310, id);
}
inline void* prince(void* game) {
    void* boss = actor(game, Boss);
    return boss && read<uint16_t>(boss, 0x328) == Boss && read<uint8_t>(boss, 0x394) == Role ? boss : nullptr;
}
inline short hp(void* boss) {
    void* stats = boss ? read<void*>(boss, 0x400) : nullptr;
    // Same accessor used by the native rule-1 BOSS hit/death branch.
    using ReadHealth = short (__thiscall*)(void*);
    return stats ? reinterpret_cast<ReadHealth>(0x5aa8e8)(stats) : -1;
}
inline bool owns(void* game) {
    void* local = read<void*>(game, 0x4b34);
    return local && local == read<void*>(game, 0x4b40);
}
inline uint32_t clock(void* game) { return read<uint32_t>(game, 0x4b48); }
inline bool before(uint32_t tick, uint32_t end) { return end && int32_t(tick - end) < 0; }

inline void showGuard(void* game) {
    void* boss = prince(game);
    if (!boss || !read<void*>(boss, 0x31c)) return;
    const auto now = clock(game);
    uint32_t remaining = before(now, round.hitGuard) ? round.hitGuard - now : 0;
    if (before(now, round.cycleGuard)) remaining = std::max(remaining, round.cycleGuard - now);
    if (!remaining) return;
    // Same sprite shield initializer as the retail Boss hit handler. It
    // loads effect\\flash2.eff and lets native ticking/drawing expire the glow.
    using Shield = bool (__thiscall*)(void*, int);
    reinterpret_cast<Shield>(0x5b5202)(static_cast<unsigned char*>(boss) + 0x318, int(remaining));
}

inline int actorStatus(void* player) {
    void* control = player ? read<void*>(player, 0x36c) : nullptr;
    void* state = control ? read<void*>(control, 4) : nullptr;
    if (!state) return -1;
    return reinterpret_cast<int (__thiscall*)(void*)>(read<void**>(state, 0)[13])(state);
}

inline void trackReverseRescue(int status) {
    if (round.reverseTrapped && status != TrappedStatus) round.reverseUntil = 0;
    round.reverseTrapped = status == TrappedStatus;
}

inline int __fastcall moveDirection(void* receiver, void*, uint8_t key, void* input) {
    using Resolve = int (__thiscall*)(void*, uint8_t, void*);
    const int direction = reinterpret_cast<Resolve>(0x61151d)(receiver, key, input);
    void* game = read<void*>(receiver, 4);
    if (direction < 0 || direction > 3 || !scope(game) || round.dead ||
        !before(clock(game), round.reverseUntil)) return direction;
    const int status = actorStatus(read<void*>(game, 0x4b34));
    trackReverseRescue(status);
    // Rule 1 queues raw scancodes and resolves them after the keyboard poll.
    return round.reverseUntil && status >= 2 && status <= 4 ? (direction + 2) % 4 : direction;
}

inline bool send(uint16_t skill, uint32_t tick, uint16_t actorID = Boss,
                 const SceneItem* items = nullptr, unsigned count = 0) {
    constexpr unsigned char signature[] = {0x51,0x9c,0x89,0xac,0x24,0x04,0,0,0,0x9d};
    if (std::memcmp(reinterpret_cast<void*>(0x886494), signature, sizeof(signature))) return false;
    std::array<unsigned char, 13 + 6 * Batch::Capacity> body{};
    write(body.data(), 0, actorID);
    write(body.data(), 2, tick);
    write(body.data(), 6, uint16_t(round.id));
    write(body.data(), 8, uint16_t(round.id >> 16));
    write(body.data(), 10, skill);
    body[12] = uint8_t(count);
    for (unsigned i = 0; i < count; ++i) {
        const unsigned offset = 13 + 6 * i;
        write(body.data(), offset, items[i].id);
        body[offset + 4] = items[i].row;
        body[offset + 5] = items[i].col;
    }
    reinterpret_cast<Event>(0x886494)(layer(), 0x1169, body.data());
    return true;
}

inline void __fastcall harm(void* receiver, void*, int schema, void* body) {
    auto original = reinterpret_cast<Event>(0x601fec);
    void* game = receiver ? read<void*>(receiver, 4) : nullptr;
    if (schema != 0x10f4 || !body || read<uint16_t>(body, 0) != Boss || !scope(game)) {
        original(receiver, schema, body);
        return;
    }
    void* boss = prince(game);
    if (!boss) {
        original(receiver, schema, body);
        return;
    }
    const auto tick = read<uint32_t>(body, 2);
    const auto current = clock(game);
    // Peers mirror the owner-confirmed result, independently of cross-
    // transport ordering between a raw harm packet and a periodic cast.
    if (!owns(game) || round.dead || before(current, round.cycleGuard) || before(current, round.hitGuard) ||
        (round.sawHit && int32_t(tick - round.lastHit) < int32_t(GuardMS))) return;
    const short old = hp(boss);
    original(receiver, schema, body);
    const short next = hp(prince(game));
    if (old < 2 || old > 5 || next != old - 1) return;
    round.sawHit = true;
    round.lastHit = tick;
    round.hitGuard = current + GuardMS;
    showGuard(game);
    send(uint16_t(HitBase + next), tick);
}

inline void* itemFactory() {
    return reinterpret_cast<void* (__cdecl*)()>(0x5cb087)();
}

inline void* createItem(uint32_t id) {
    using Create = void* (__thiscall*)(void*, uint32_t, int);
    return reinterpret_cast<Create>(0x5cb79a)(itemFactory(), id, 0);
}

inline Cell cellAt(void* game, float x, float y) {
    const auto* manager = static_cast<const unsigned char*>(game) + 0x2220;
    if (!(x >= 0 && x < 40 * read<int>(manager, 0x14) &&
          y >= 0 && y < 40 * read<int>(manager, 0x18))) return {};
    return {short(y / 40), short(x / 40)};
}

inline bool place(void* game, SceneItem item, Cell origin, QqtSceneLanding::Flight route = nullptr) {
    if(QqtPrinceEquipmentNative::allowed(read<unsigned>(game,0x18),item.id))
        return QqtPrinceEquipmentNative::stage(game,item.id,origin.row,origin.col);
    void* manager = static_cast<unsigned char*>(game) + 0x2220;
    if (item.row >= read<int>(manager, 0x18) || item.col >= read<int>(manager, 0x14)) return false;
    void* object = createItem(item.id);
    if (!object) return false;
    if (origin.row < 0 || origin.col < 0) origin = {item.row, item.col};
    // The retail NPC skill registers the item at the caster before flying it to the landing cell.
    reinterpret_cast<void (__thiscall*)(void*, short, short)>(0x5cce0a)(object, origin.row, origin.col);
    reinterpret_cast<void (__thiscall*)(void*, void*)>(0x5d9a79)(manager, object);
    if (route) route(game, object, item.row, item.col, 400, 0);
    else reinterpret_cast<void (__thiscall*)(void*, void*, short, short, int, int)>(0x5d9bbf)(
            manager, object, item.row, item.col, 400, 0);
    return true;
}

inline LockOutcome applyLock(void* game, uint16_t target, bool trap) {
    void* player = actor(game, target);
    const int status = actorStatus(player);
    if (status < 2 || status > 4) return LockOutcome::Unavailable;
    void* effect = nullptr;
    if (trap) {
        // The native 0x0FA5 path uses this same trap state transition. The
        // original trapped timer and the fork release path remain active.
        reinterpret_cast<void (__thiscall*)(void*, int)>(0x5c08da)(read<void*>(player, 0x36c), 0);
        if (actorStatus(player) != TrappedStatus) return LockOutcome::Protected;
    } else {
        // The native glue pickup installs this effect, then removes its own
        // scene object. A lock has no scene object to remove.
        using CreateSlow = void* (__cdecl*)(void*, int);
        using ApplySlow = void (__thiscall*)(void*, void*);
        effect = reinterpret_cast<CreateSlow>(0x5db31d)(player, 1);
        if (!effect) return LockOutcome::Unavailable;
        reinterpret_cast<ApplySlow>(0x5adf32)(player, effect);
    }
    auto slot = std::find_if(round.lockMarks.begin(), round.lockMarks.end(),
        [target](const LockMark& mark) { return mark.player == target; });
    if (slot == round.lockMarks.end())
        slot = std::find_if(round.lockMarks.begin(), round.lockMarks.end(),
            [](const LockMark& mark) { return mark.player == 0; });
    if (slot != round.lockMarks.end()) {
        slot->player = target;
        if (trap) slot->bubble = true;
        else slot->slowEffect = effect;
    }
    return LockOutcome::Applied;
}

inline void throwDarts(void* game, uint32_t time, void* boss) {
    if (!boss) return;
    auto* world = static_cast<unsigned char*>(game) + 0x1310;
    const int rows = read<int>(world, 0x3b7c), cols = read<int>(world, 0x3b78);
    const float bx = read<float>(boss, 0x338), by = read<float>(boss, 0x33c);
    if (rows <= 0 || cols <= 0 || rows > 16 || cols > 16 ||
        !(bx >= 0 && bx < 40 * cols && by >= 0 && by < 40 * rows)) return;
    const short row = short(by / 40), col = short(bx / 40);
    auto* manager = static_cast<unsigned char*>(game) + 0x2220;
    using Passable = unsigned char (__thiscall*)(void*, int, int, int);
    using CellBombs = void* (__thiscall*)(void*, int, int);
    using SetCell = void (__thiscall*)(void*, short, short);
    using Aim = void (__thiscall*)(void*, short, short, uint32_t, int16_t, uint32_t);
    using Register = void (__thiscall*)(void*, void*);
    using Fly = void (__thiscall*)(void*, void*, short, short, int, int);
    using Interpolate = void (__thiscall*)(void*, int, int, int, int, int, int);
    auto passable = reinterpret_cast<Passable>(0x5d8c3c);
    auto cellBombs = reinterpret_cast<CellBombs>(0x5d3bd3);
    constexpr int dr[] = {0, -1, 0, 1}, dc[] = {1, 0, -1, 0};
    for (int dir = 0; dir < 4; ++dir) {
        short r = row, c = col;
        void* target = nullptr;
        for (;;) {
            const int nextRow = r + dr[dir], nextCol = c + dc[dir];
            if (nextRow < 0 || nextCol < 0 || nextRow >= rows || nextCol >= cols) break;
            const int back = (dir + 2) % 4;
            if (!passable(world+0xe78, r, c, dir) || !passable(world+0xe2c, r, c, dir) ||
                !passable(world+0xe78, nextRow, nextCol, back) ||
                !passable(world+0xe2c, nextRow, nextCol, back)) break;
            r = nextRow;
            c = nextCol;
            void* cell = cellBombs(world+0xf40, r, c);
            if (!cell) continue;
            auto** first = read<void**>(cell, 4);
            auto** last = read<void**>(cell, 8);
            if (first && last && last > first && last - first <= 64) {
                if (*first && !read<uint8_t>(*first, 0x38)) target = *first;
                break;
            }
        }
        void* dart = createItem(44);
        if (!dart) continue;
        reinterpret_cast<SetCell>(0x5cce0a)(dart, row, col);
        write(dart, 0x14, time);
        const bool blocked = r == row && c == col;
        const auto owner = target ? read<uint32_t>(target, 4) : 0;
        const auto targetID = target ? read<int16_t>(target, 0x1c) : int16_t(-1);
        const auto serial = target ? read<uint32_t>(target, 0x24) : 0;
        // The native dart chooses its sprite from the aim direction and
        // resolves hits using only the destination bubble's identity.
        reinterpret_cast<Aim>(0x5f6d75)(
            dart, short(blocked ? r + dr[dir] : r), short(blocked ? c + dc[dir] : c), owner, targetID, serial);
        if (blocked) {
            write(dart, 0x34, r);
            write(dart, 0x36, c);
        }
        reinterpret_cast<Register>(0x5d9a79)(manager, dart);
        constexpr int dartSpeed = 500;
        reinterpret_cast<Fly>(0x5d9bbf)(manager, dart, r, c, dartSpeed, 0);
        if (blocked) {
            // Emit into an adjacent wall without entering its cell or
            // attaching a target. Keep the entire flight on this side.
            void* motion = read<void*>(dart, 0x28);
            const int x = 40 * col + 20, y = 40 * row + 20;
            if (motion) reinterpret_cast<Interpolate>(0x5a45ce)(
                motion, x, y, x + 18 * dc[dir], y + 18 * dr[dir], dartSpeed, 0);
        }
    }
}

inline void throwDarts(void* game, uint32_t time) {
    throwDarts(game, time, prince(game));
}

inline void placeVictory(void* game) {
    if (!round.dead || round.victoryPlaced || !round.pendingVictory.count) return;
    round.victoryPlaced = true;
    for (unsigned i = 0; i < round.pendingVictory.count; ++i)
        place(game, round.pendingVictory.items[i], round.deathCell);
    round.pendingVictory = {};
}

inline void afterDeath(void* game, uint16_t id) {
    if (id != Boss || !scope(game)) return;
    round.dead = true;
    placeVictory(game);
}

inline bool blocksOrder(void* game, uint16_t player, uint32_t item) {
    if (item != 991 || !scope(game)) return false;
    return !round.victoryPlaced || std::find(round.claimedOrders.begin(), round.claimedOrders.end(), player) != round.claimedOrders.end();
}

inline void* orderOnGround(void* game, short row, short col) {
    if (!scope(game) || !round.victoryPlaced) return nullptr;
    auto* manager = static_cast<unsigned char*>(game) + 0x2220;
    if (row < 0 || col < 0 || row >= read<int>(manager, 0x18) || col >= read<int>(manager, 0x14)) return nullptr;
    using Lookup = void* (__thiscall*)(void*, short, short);
    auto* cell = reinterpret_cast<Lookup>(0x5d9b59)(manager, row, col);
    if (!cell) return nullptr;
    auto** first = read<void**>(cell, 4);
    auto** last = read<void**>(cell, 8);
    if (!first || !last || last < first || last - first > 64) return nullptr;
    for (auto** p = first; p != last; ++p)
        if (*p && read<uint32_t>(*p, 0xc) == 991 && read<uint8_t>(*p, 0x18) == 1) return *p;
    return nullptr;
}

inline void claimOrder(uint16_t player) {
    auto it = std::find(round.claimedOrders.begin(), round.claimedOrders.end(), uint16_t(0));
    if (it != round.claimedOrders.end() && player) *it = player;
}

inline void tick(void* game) {
    if (!scope(game) || round.dead) return;
    const auto now = clock(game);
    if (owns(game) && !round.clockReady && now >= 2000 && hp(prince(game)) > 0 &&
        (!round.lastReady || uint32_t(now - round.lastReady) >= 1000) && send(Ready, now))
        round.lastReady = now;
    if (!round.clockReady) return;
    void* local = read<void*>(game, 0x4b34);
    const int status = actorStatus(local);
    trackReverseRescue(status);
    if (status < 2 || status > TrappedStatus) return;
    const bool trapped = status == TrappedStatus;
    if (trapped != round.localTrapped && send(trapped ? Trapped : Released, now, read<uint16_t>(local, 0x328)))
        round.localTrapped = trapped;
}

inline void drawHeadMarker(void*& image, const char* path, void* boss, int cameraX, int cameraY) {
    using Load = void* (__cdecl*)(const char*, int, int);
    if (!image) image = reinterpret_cast<Load>(0x4047e1)(path, -1, -1);
    if (!image) return;
    const int x = int(read<float>(boss, 0x338)) - cameraX + 8;
    const int bossY = int(read<float>(boss, 0x33c)) - cameraY;
    // Allow the marker to shrink into the space above the HP bar at the top edge.
    const int size = std::clamp(bossY - 52, 8, 24);
    const int y = std::max((size + 1) / 2 + 1, bossY - 72);
    QqtPrinceEquipmentNative::paintCellIcon(image, x, y, float(size));
}

inline void draw(void* game) {
    if (!scope(game) || round.dead) return;
    const auto now = clock(game);
    const int cameraX = read<int>(layer(), 0x56fec), cameraY = read<int>(layer(), 0x56ff0);
    using Load = void* (__cdecl*)(const char*, int, int);
    using Draw = void (__thiscall*)(void*, int, int, int, int, int, int);
    auto load = reinterpret_cast<Load>(0x4047e1);
    auto drawImage = reinterpret_cast<Draw>(0x4020ea);
    if (round.smoke.anchor.row >= 0 && before(now, round.smoke.time + GuardMS)) {
        static void* smoke = load("object\\misc\\jie_prince_smoke.img", -1, -1);
        if (smoke) {
            const auto remaining = std::min(GuardMS, round.smoke.time + GuardMS - now);
            const int opacity = static_cast<int>(255 * remaining / GuardMS);
            // Seven frames adapted from the original adventure poison cloud, magic0044.
            constexpr int smokeFrames = 7;
            const int frame = int(smokeFrames * (GuardMS - remaining) / GuardMS);
            const auto anchor = round.smoke.anchor;
            for (int row = anchor.row; row < anchor.row + SmokeSide; ++row) {
                for (int col = anchor.col; col < anchor.col + SmokeSide; ++col) {
                    drawImage(smoke, 0, frame, 40 * col - cameraX - 4,
                              40 * row - cameraY - 20, 0, opacity);
                }
            }
        }
    }
    if (before(now, round.cycleGuard)) {
        void* boss = prince(game);
        if (!boss) return;
        static void* flame = nullptr;
        drawHeadMarker(flame, "object\\misc\\jie_prince_flame.img", boss, cameraX, cameraY);
    }
}

struct Presentation {
    std::string labels, notices;
};
inline Presentation presentation(void* game) {
    Presentation view;
    if (!scope(game) || round.dead) return view;
    const auto now = clock(game);
    auto label = [&](void* player, unsigned kind, unsigned seconds) {
        void* sprite = player ? read<void*>(player, 0x31c) : nullptr;
        if (!sprite) return;
        if (!view.labels.empty()) view.labels += '|';
        view.labels += std::to_string(read<uint16_t>(player, 0x328)) + "," +
            std::to_string(kind) + "," + std::to_string(seconds) + "," +
            std::to_string(read<int>(sprite, 0x260)) + "," +
            std::to_string(read<int>(sprite, 0x264));
    };
    const bool cycle = before(now, round.cycleGuard), hit = before(now, round.hitGuard);
    if (cycle || hit) {
        uint32_t remaining = cycle ? round.cycleGuard - now : 0;
        if (hit) remaining = std::max(remaining, round.hitGuard - now);
        label(prince(game), cycle ? 1 : 2, (remaining + 999) / 1000);
    }
    void* local = read<void*>(game, 0x4b34);
    const int localStatus = actorStatus(local);
    if (before(now, round.reverseUntil) && localStatus >= 2 && localStatus <= TrappedStatus)
        label(local, 3, (round.reverseUntil - now + 999) / 1000);
    for (auto& mark : round.lockMarks) {
        if (!mark.player) continue;
        void* player = actor(game, mark.player);
        const int status = actorStatus(player);
        if (status < 2 || status > TrappedStatus) { mark = {}; continue; }
        void* effect = read<void*>(player, 0x3e8);
        if (mark.slowEffect && effect == mark.slowEffect && read<uintptr_t>(effect, 0) == 0x7a347c) {
            const int remaining = read<int>(effect, 0xc);
            if (remaining > 0) label(player, 4, unsigned(remaining + 999) / 1000);
        } else {
            mark.slowEffect = nullptr;
        }
        if (mark.bubble && status == TrappedStatus) label(player, 5, 0);
        else mark.bubble = false;
        if (!mark.slowEffect && !mark.bubble) mark = {};
    }
    for (const auto& notice : round.notices) notice.append(view.notices, now);
    return view;
}

inline bool skill(void* receiver, int schema, void* body) {
    if (schema != 0x1169 || !body) return false;
    const auto kind = read<uint16_t>(body, 10);
    const bool hitLoot = kind > HitLootBase && kind <= HitLootBase + 4;
    const bool warning = SkillWarnings::accepts(kind, 0);
    if (!warning && !hitLoot && (kind < Ready || kind > EarlyForks)) return false;
    void* game = receiver ? read<void*>(receiver, 4) : nullptr;
    if (!scope(game)) return true;
    const auto gameID = uint32_t(read<uint16_t>(body, 6)) | (uint32_t(read<uint16_t>(body, 8)) << 16);
    if (gameID != round.id) return true;
    const auto count = read<uint8_t>(body, 12);
    const auto time = read<uint32_t>(body, 2);
    const auto target = read<uint16_t>(body, 0);
    if (warning) {
        if (!round.dead && !count && target == Boss) round.warnings.receive(kind, time, 0, clock(game));
        return true;
    }
    if (kind == Ready) {
        if (!count && target == Boss) round.clockReady = true;
        return true;
    }
    if (kind >= Glue && kind <= BubbleLock) {
        auto& last = round.castTimes[kind - Glue];
        if (round.dead || (last && int32_t(time - last) <= 0)) return true;
        last = time;
        round.warnings.pending[kind - Glue] = {};
    }
    if (kind == Dart) {
        if (!count && target == Boss) {
            const auto received = clock(game);
            round.cycleGuard = received + GuardMS;
            showGuard(game);
            throwDarts(game, received);
            round.notices[Dart - Glue] = {Dart, Boss, received};
        }
        return true;
    }
    if (kind == Reverse) {
        if (!count && target == Boss) {
            const auto received = clock(game);
            round.reverseUntil = received + GuardMS;
            round.reverseTrapped = actorStatus(read<void*>(game, 0x4b34)) == TrappedStatus;
            round.notices[Reverse - Glue] = {Reverse, Boss, received};
        }
        return true;
    }
    if (kind == Smoke) {
        if (target != Boss || count != 1 || read<uint32_t>(body, 13) != 1) return true;
        const auto* manager = static_cast<const unsigned char*>(game) + 0x2220;
        const short top = read<uint8_t>(body, 17), left = read<uint8_t>(body, 18);
        if (top + SmokeSide <= read<int>(manager, 0x18) && left + SmokeSide <= read<int>(manager, 0x14))
            round.smoke = {{top, left}, clock(game)};
        return true;
    }
    const bool lock = kind == GlueLock || kind == BubbleLock;
    const bool earlyForks = kind == EarlyForks;
    if (!hitLoot && kind != VictoryLoot && kind != Glue && !lock && !earlyForks) return true;
    if ((!count && !lock) || count > Batch::Capacity || (lock ? !target || target > Boss : target != Boss)) return true;
    if ((kind == Glue || kind == GlueLock) && count && count != 5) return true;
    if (kind == BubbleLock && count > 1) return true;
    if (earlyForks && (count != 2 || round.earlyForksPlaced)) return true;
    if (hitLoot && count != 2) return true;
    Batch batch{};
    batch.count = count;
    for (unsigned i = 0; i < count; ++i) {
        const unsigned offset = 13 + 6 * i;
        auto& item = batch.items[i];
        item = {read<uint32_t>(body, offset), read<uint8_t>(body, offset+4), read<uint8_t>(body, offset+5)};
        const uint32_t expected = kind == Glue ? 43 : kind == GlueLock ? 42 :
            (kind == BubbleLock || earlyForks) ? 24 : 0;
        if (expected ? item.id != expected :
            (item.id != 82 && item.id != 87 &&
             (kind != VictoryLoot || (item.id != 991 && !QqtPrinceEquipmentNative::allowed(Map,item.id))))) return true;
    }
    if (kind == VictoryLoot || hitLoot) {
        auto& offer = round.rewards[kind == VictoryLoot ? 0 : kind - HitLootBase];
        if (offer.tick == time) offer = {};
    }
    if (kind == VictoryLoot) {
        if (!round.victoryPlaced && !round.pendingVictory.count) round.pendingVictory = batch;
        placeVictory(game);
    } else if (!round.dead && (!hitLoot || !round.sawLoot || int32_t(time - round.lastLoot) > 0)) {
        if (earlyForks) round.earlyForksPlaced = true;
        void* boss = prince(game);
        const Cell origin = boss ? cellAt(game, read<float>(boss, 0x338), read<float>(boss, 0x33c)) : Cell{};
        if (hitLoot) {
            const short remaining = short(kind - HitLootBase);
            if (hp(boss) == remaining + 1)
                reinterpret_cast<void (__thiscall*)(void*, int)>(0x5acb1e)(boss, 0);
            if (!round.sawHit || int32_t(time - round.lastHit) > 0) {
                round.sawHit = true;
                round.lastHit = time;
                round.hitGuard = clock(game) + GuardMS;
            }
            showGuard(game);
            round.sawLoot = true;
            round.lastLoot = time;
        }
        if (lock && target != Boss) {
            const auto outcome = applyLock(game, target, kind == BubbleLock);
            round.notices[kind - Glue] = {kind, target, clock(game), outcome};
        }
        for (unsigned i = 0; i < count; ++i) place(game, batch.items[i], origin);
    }
    return true;
}
} // namespace QqtJiePrinceNative
