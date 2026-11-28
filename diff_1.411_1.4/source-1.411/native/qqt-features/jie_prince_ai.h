#pragma once
#include <bitset>
#include <climits>
#include <cmath>
#include <queue>
#include "jie_prince_native.h"
#include "golden_prince_native.h"

namespace QqtJiePrinceNative {

constexpr int AiStride = 16, AiCells = AiStride * AiStride, IdleDirection = 9;
constexpr int AiDelta[] = {1, -AiStride, -1, AiStride};
// Native ordinary bubble initialization writes 3000 at +0x30 (0x5df50c).
constexpr int BubbleFuseMS = 3000, NoBlast = INT_MAX;
// Seven native contact pulses, followed by the ordinary 0x0fb3 slide.
constexpr int PushContactMS = 350, PushSlideMS = 200;
constexpr int AttackSteps = 4;
using CellMask = std::bitset<AiCells>;
using BlastTimes = std::array<int, AiCells>;
inline bool pursuitInstalled = false;

inline CellMask nativeBlast(void* grid, const void* bomb, int origin) {
    using Range = unsigned short (__thiscall*)(void*, const void*, int);
    const auto range = reinterpret_cast<Range>(0x5d476f);
    CellMask affected;
    affected.set(origin);
    for (int dir = 0; dir < 4; ++dir) {
        const int distance = range(grid, bomb, dir);
        for (int step = 1; step <= distance; ++step)
            affected.set(origin + step * AiDelta[dir]);
    }
    return affected;
}

struct ArenaRoutes {
    struct Bomb { int cell, fuse; CellMask range; int power = 0, plantedAt = 0; };
    struct Push { int stance = -1, direction = IdleDirection, walk = IdleDirection, time = NoBlast; };
    std::array<uint8_t, AiCells> edges{}, openedEdges{};
    enum Ground : uint8_t { Wall, Floor, Brick, Movable };
    std::array<Ground, AiCells> ground{};
    CellMask occupied, flames, players, trappedPlayers, plantable, items, actors;
    std::array<short, AiCells> playerPower{};
    std::vector<Bomb> bombs;
    void* bombGrid = nullptr;
    float bodyEdge = 0;
    bool hasOwnBomb = false;
    bool desert = false;

    CellMask blast(int origin, int power) const {
        if (bombGrid) {
            // The range query only reads the power and cell of the bubble.
            std::array<unsigned char, 0x2c> prospective{};
            write(prospective.data(), 0x1e, uint16_t(power));
            write(prospective.data(), 0x28, uint16_t(origin / AiStride));
            write(prospective.data(), 0x2a, uint16_t(origin % AiStride));
            return nativeBlast(bombGrid, prospective.data(), origin);
        }
        CellMask area;
        area.set(origin);
        for (int direction = 0; direction < 4; ++direction) {
            int cell = origin;
            for (int step = 0; step < power && (edges[cell] & (1 << direction)); ++step) {
                cell += AiDelta[direction];
                area.set(cell);
            }
        }
        return area;
    }

    // Starting inside a hazard or on a bubble does not block leaving it.
    int route(int start, const CellMask& goals, const CellMask& blocked = {}, uint8_t rejected = 0) const {
        std::array<short, AiCells> pending{};
        std::array<uint8_t, AiCells> firstDirection{};
        CellMask visited;
        int head = 0, tail = 0;
        pending[tail++] = short(start);
        visited.set(start);
        firstDirection[start] = IdleDirection;
        while (head < tail) {
            const int cell = pending[head++];
            if (goals[cell]) return firstDirection[cell];
            const auto directions = cell == start ? edges[cell] & ~rejected : edges[cell];
            for (int dir = 0; dir < 4; ++dir) {
                if (!(directions & (1 << dir))) continue;
                const int next = cell + AiDelta[dir];
                if (blocked[next] || visited[next]) continue;
                visited.set(next);
                pending[tail++] = short(next);
                firstDirection[next] = cell == start ? dir : firstDirection[cell];
            }
        }
        return -1;
    }

    BlastTimes blastTimes() const {
        std::vector<int> fuse;
        fuse.reserve(bombs.size());
        for (const auto& bomb : bombs) fuse.push_back(bomb.fuse);
        bool changed;
        do {
            changed = false;
            for (size_t i = 0; i < bombs.size(); ++i) {
                for (size_t j = 0; j < bombs.size(); ++j) {
                    if (fuse[i] >= fuse[j] || fuse[i] < bombs[j].plantedAt ||
                        !bombs[i].range[bombs[j].cell]) continue;
                    fuse[j] = fuse[i];
                    changed = true;
                }
            }
        } while (changed);
        BlastTimes result;
        result.fill(NoBlast);
        for (size_t i = 0; i < bombs.size(); ++i)
            for (int cell = 0; cell < AiCells; ++cell)
                if (bombs[i].range[cell]) result[cell] = std::min(result[cell], fuse[i]);
        return result;
    }

    CellMask danger(const BlastTimes& times) const {
        CellMask result = flames;
        for (int cell = 0; cell < AiCells; ++cell)
            if (times[cell] != NoBlast) result.set(cell);
        return result;
    }

    int escape(int start, const BlastTimes& times, const CellMask& blocked,
               float x, float y, float speed, uint8_t rejected = 0, int target = -1,
               int initialTime = 0, int* arrivalTime = nullptr,
               const CellMask* goals = nullptr, int maxSteps = AiCells) const {
        if (speed <= 0) return -1;
        // Engine speed is in 40 pixels per second. The first leg begins at
        // the actor's real position. Later legs end at the next cell center.
        const float msPerPixel = 25.0f / speed;
        const int step = int(std::ceil(40 * msPerPixel));
        // Allow for the same footprint the flame-hit check uses.
        const int clearance = int(std::ceil(bodyEdge * msPerPixel));
        std::array<int, AiCells> arrival;
        arrival.fill(NoBlast);
        using Step = std::array<int, 4>; // arrival time, cell, first direction, steps
        std::priority_queue<Step, std::vector<Step>, std::greater<Step>> pending;
        if (initialTime >= times[start]) return -1;
        arrival[start] = initialTime;
        pending.push({initialTime, start, IdleDirection, 0});
        while (!pending.empty()) {
            const auto [time, cell, first, steps] = pending.top();
            pending.pop();
            if (time != arrival[cell]) continue;
            bool arrived = target >= 0 ? cell == target :
                (cell != start || initialTime) && times[cell] == NoBlast;
            if (goals) {
                // A chase goal in a blast needs time to leave after arrival.
                const float tx = cell == start ? x : float(cell % AiStride * 40 + 20);
                const float ty = cell == start ? y : float(cell / AiStride * 40 + 20);
                arrived = (*goals)[cell] && (times[cell] == NoBlast ||
                    escape(cell, times, blocked, tx, ty, speed, cell == start ? rejected : 0,
                        -1, time) >= 0);
            }
            if (arrived) {
                if (arrivalTime) *arrivalTime = time;
                return first;
            }
            if (steps == maxSteps) continue;
            const auto directions = cell == start ? edges[cell] & ~rejected : edges[cell];
            for (int dir = 0; dir < 4; ++dir) {
                if (!(directions & (1 << dir))) continue;
                const int next = cell + AiDelta[dir];
                if (blocked[next]) continue;
                int duration = step;
                if (cell == start) {
                    const float distance = std::fabs(40 * (next % AiStride) + 20 - x) +
                        std::fabs(40 * (next / AiStride) + 20 - y);
                    duration = int(std::ceil(distance * msPerPixel));
                }
                const int reached = time + duration;
                if (reached + clearance >= times[cell] || reached + clearance >= times[next] ||
                    reached >= arrival[next]) continue;
                arrival[next] = reached;
                pending.push({reached, next, cell == start ? dir : first, steps + 1});
            }
        }
        return -1;
    }

    Push pushEscape(int start, float x, float y, float speed, int contactLeft = PushContactMS,
                    int contactCell = -1, int contactDirection = IdleDirection, int initialTime = 0) const {
        Push best;
        if (speed <= 0) return best;
        const CellMask blocked = occupied | flames;
        const auto before = blastTimes();
        const int step = int(std::ceil(1000.0f / speed));
        for (int stance = 0; stance < AiCells; ++stance) {
            if (ground[stance] != Floor || (stance != start && blocked[stance])) continue;
            for (int dir = 0; dir < 4; ++dir) {
                const int box = stance + AiDelta[dir], dest = box + AiDelta[dir];
                if (box < 0 || box >= AiCells || dest < 0 || dest >= AiCells ||
                    ground[box] != Movable || ground[dest] != Floor || blocked[dest] ||
                    items[dest] || actors[dest] || flames[box]) continue;
                int at = 0;
                const int walk = escape(start, before, blocked, x, y, speed, 0, stance, initialTime, &at);
                if (walk < 0) continue;
                const int charge = stance == contactCell && dir == contactDirection ? contactLeft : PushContactMS;
                // The +22 native probe starts just beyond the cell centre.
                const int contact = at + charge + step / 4;
                if (contact + PushSlideMS >= before[stance]) continue;
                ArenaRoutes moved = *this;
                moved.ground[box] = Floor;
                moved.ground[dest] = Movable;
                for (int d = 0; d < 4; ++d) {
                    const int neighbor = box + AiDelta[d];
                    if (neighbor >= 0 && neighbor < AiCells && moved.ground[neighbor] == Floor) {
                        moved.edges[box] |= 1 << d;
                        moved.edges[neighbor] |= 1 << ((d + 2) % 4);
                    }
                    const int adjacent = dest + AiDelta[d];
                    if (adjacent >= 0 && adjacent < AiCells)
                        moved.edges[adjacent] &= ~(1 << ((d + 2) % 4));
                }
                moved.edges[dest] = 0;
                // 311 uses one-cell breakables. The first wall or bubble
                // stops a ray, including when a moved box exposes a chain.
                for (auto& bomb : moved.bombs) {
                    bomb.range.reset();
                    bomb.range.set(bomb.cell);
                    for (int d : AiDelta) for (int i = 1; i <= bomb.power; ++i) {
                        const int cell = bomb.cell + d * i;
                        if (cell < 0 || cell >= AiCells || moved.ground[cell] == Wall) break;
                        bomb.range.set(cell);
                        if (moved.ground[cell] != Floor || occupied[cell]) break;
                    }
                }
                const auto after = moved.blastTimes();
                const int entered = contact + PushSlideMS + step;
                if (entered >= after[stance]) continue;
                int time = 0;
                if (moved.escape(box, after, blocked, float(40 * (box % AiStride) + 20),
                    float(40 * (box / AiStride) + 20), speed, 0, -1, entered, &time) >= 0 &&
                    time < best.time) best = {stance, dir, walk == IdleDirection ? dir : walk, time};
            }
        }
        return best;
    }

    int placementEscape(int start, int power, float x, float y, float speed, bool* needsPush = nullptr,
                        int arrival = 0) {
        const CellMask blocked = occupied | flames;
        bombs.push_back({start, arrival + BubbleFuseMS, blast(start, power), power, arrival});
        if (desert) occupied.set(start);
        auto safe = [&](const CellMask& obstacles, bool* pushRequired) {
            const int direct = escape(start, blastTimes(), obstacles, x, y, speed, 0, -1, arrival);
            if (direct >= 0 || !desert) return direct;
            const auto push = pushEscape(start, x, y, speed, PushContactMS, -1, IdleDirection, arrival);
            if (push.stance < 0) return -1;
            if (pushRequired) *pushRequired = true;
            return push.walk;
        };
        const int direction = safe(blocked, needsPush);
        if (direction < 0) {
            bombs.pop_back();
            if (desert) occupied.reset(start);
            return -1;
        }
        for (int cell = 0; cell < AiCells; ++cell) {
            if (!playerPower[cell] || cell == start) continue;
            bombs.push_back({cell, arrival + BubbleFuseMS, blast(cell, playerPower[cell]), playerPower[cell], arrival});
            CellMask withPlayer = blocked;
            withPlayer.set(cell);
            if (desert) occupied.set(cell);
            const bool survives = safe(withPlayer, nullptr) >= 0;
            bombs.pop_back();
            if (desert) occupied.reset(cell);
            if (!survives) {
                bombs.pop_back();
                if (desert) occupied.reset(start);
                return -1;
            }
        }
        bombs.pop_back();
        if (desert) occupied.reset(start);
        return direction;
    }

    CellMask playerExits() const {
        CellMask targets = players;
        for (int cell = 0; cell < AiCells; ++cell)
            if (players[cell])
                for (int dir = 0; dir < 4; ++dir)
                    if (edges[cell] & (1 << dir)) targets.set(cell + AiDelta[dir]);
        return targets & ~(occupied | flames);
    }

    // Compare reachability with and without a bubble at the player's feet.
    // Keep the approach on this side of a choke the player can close.
    CellMask guardedEntries(int start) const {
        auto reachable = [&](const CellMask& blocked) {
            CellMask seen;
            std::array<short, AiCells> queue;
            int head = 0, tail = 0;
            queue[tail++] = short(start);
            seen.set(start);
            while (head < tail) {
                const int cell = queue[head++];
                for (int dir = 0; dir < 4; ++dir) {
                    if (!(edges[cell] & (1 << dir))) continue;
                    const int next = cell + AiDelta[dir];
                    if (seen[next] || blocked[next]) continue;
                    seen.set(next);
                    queue[tail++] = short(next);
                }
            }
            return seen;
        };
        const CellMask blocked = occupied | flames;
        const auto open = reachable(blocked);
        CellMask guarded;
        for (int cell = 0; cell < AiCells; ++cell) {
            if (!players[cell] || cell == start || !open[cell]) continue;
            CellMask planted = blocked;
            planted.set(cell);
            const auto cut = open & ~reachable(planted);
            const auto exits = edges[cell];
            if (cut.count() > 1 || !(exits & (exits - 1))) guarded |= cut;
        }
        return guarded;
    }

    int attackPosition(int start, const BlastTimes& times, const CellMask& blocked,
                       float x, float y, float speed, int power, uint8_t rejected, int& selected) {
        const auto targets = playerExits();
        auto canAttack = [&](int cell) {
            if (!plantable[cell] || blocked[cell] || !(blast(cell, power) & targets).any()) return -1;
            const float tx = float(40 * (cell % AiStride) + 20), ty = float(40 * (cell / AiStride) + 20);
            int arrival = 0;
            const int walk = escape(start, times, blocked, x, y, speed, rejected,
                cell, 0, &arrival, nullptr, AttackSteps);
            if (walk < 0) return -1;
            if (placementEscape(cell, power, cell == start ? x : tx, cell == start ? y : ty,
                    speed, nullptr, arrival) < 0) return -1;
            return walk;
        };
        const int previous = selected;
        selected = -1;
        if (previous >= 0) {
            const int walk = canAttack(previous);
            if (walk >= 0) {
                selected = previous;
                return walk;
            }
        }
        CellMask seen;
        std::array<short, AiCells> queue;
        int head = 0, tail = 1;
        queue[0] = short(start);
        seen.set(start);
        for (int depth = 0; depth <= AttackSteps && head < tail; ++depth) {
            const int end = tail;
            while (head < end) {
                const int cell = queue[head++];
                const int walk = cell == previous ? -1 : canAttack(cell);
                if (walk >= 0) {
                    selected = cell;
                    return walk;
                }
                if (depth == AttackSteps) continue;
                const auto directions = cell == start ? edges[cell] & ~rejected : edges[cell];
                for (int dir = 0; dir < 4; ++dir) {
                    if (!(directions & (1 << dir))) continue;
                    const int next = cell + AiDelta[dir];
                    if (seen[next] || blocked[next]) continue;
                    seen.set(next);
                    queue[tail++] = short(next);
                }
            }
        }
        return -1;
    }

    // Distance through destructible walls identifies the next brick toward
    // the players. A bomb or fire never creates a new wall-breaking target.
    CellMask breachGoals(const CellMask& blocked) const {
        std::array<short, AiCells> distance, pending{};
        distance.fill(AiCells);
        int head = 0, tail = 0;
        for (int cell = 0; cell < AiCells; ++cell) {
            if (!players[cell]) continue;
            distance[cell] = 0;
            pending[tail++] = short(cell);
        }
        CellMask goals;
        while (head < tail) {
            const int cell = pending[head++];
            for (int dir = 0; dir < 4; ++dir) {
                if (!(openedEdges[cell] & (1 << dir))) continue;
                const int next = cell + AiDelta[dir];
                if (distance[next] == AiCells) {
                    distance[next] = distance[cell] + 1;
                    pending[tail++] = short(next);
                }
                if (!(edges[cell] & (1 << dir)) && distance[next] > distance[cell] &&
                    plantable[next] && !blocked[next]) goals.set(next);
            }
        }
        return goals;
    }

    std::vector<std::array<int, 3>> rankedBreaches(int start, int power) const {
        std::array<int, AiCells> distance;
        distance.fill(NoBlast);
        using Step = std::pair<int, int>;
        std::priority_queue<Step, std::vector<Step>, std::greater<Step>> pending;
        for (int cell = 0; cell < AiCells; ++cell) if (players[cell]) {
            distance[cell] = 0;
            pending.push({0, cell});
        }
        while (!pending.empty()) {
            const auto [cost, cell] = pending.top();
            pending.pop();
            if (cost != distance[cell]) continue;
            // One more brick costs more than any walk on this battlefield.
            const int nextCost = cost + 1 + (ground[cell] == Floor ? 0 : AiCells);
            for (int dir = 0; dir < 4; ++dir) if (openedEdges[cell] & (1 << dir)) {
                const int next = cell + AiDelta[dir];
                if (nextCost >= distance[next]) continue;
                distance[next] = nextCost;
                pending.push({nextCost, next});
            }
        }
        std::vector<std::array<int, 3>> goals;
        for (int cell = 0; cell < AiCells; ++cell) if (plantable[cell] && distance[cell] != NoBlast) {
            int best = NoBlast;
            for (int dir : AiDelta) for (int i = 1; i <= power; ++i) {
                const int next = cell + i * dir;
                if (next < 0 || next >= AiCells || occupied[next] || ground[next] == Wall) break;
                if (ground[next] == Floor) continue;
                // Score the first brick the bubble can actually reach.
                // Multiple planting cells can open the same frontier.
                if (distance[next] < distance[cell]) best = std::min(best, distance[next]);
                break;
            }
            const int walk = std::abs(cell / AiStride - start / AiStride) + std::abs(cell % AiStride - start % AiStride);
            if (best != NoBlast) goals.push_back({best, walk, cell});
        }
        std::sort(goals.begin(), goals.end());
        return goals;
    }
};

using ActorQuery = int (__thiscall*)(void*);
using PowerQuery = short (__thiscall*)(void*);
using CellBombs = void* (__thiscall*)(void*, int, int);
inline const auto cellBombs = reinterpret_cast<CellBombs>(0x5d3bd3);

inline short blastPower(void* actor) {
    void* stats = read<void*>(actor, 0x400);
    return reinterpret_cast<PowerQuery>(read<void**>(stats, 0)[8])(stats);
}

inline float pursuitSpeed(void* actor) {
    // 0x5f386b reads the effective speed level (including slow effects);
    // 0x5f3871 decodes it. The cached +0x3b0 needs an earlier move packet.
    const int level = reinterpret_cast<ActorQuery>(0x87e6ca)(actor);
    return reinterpret_cast<float (__cdecl*)(int)>(0x5c450f)(level);
}

inline ArenaRoutes readArenaRoutes(void* game, void* boss) {
    ArenaRoutes arena;
    auto* world = static_cast<unsigned char*>(game) + 0x1310;
    const int rows = read<int>(world, 0x3b7c), cols = read<int>(world, 0x3b78);
    using Passable = unsigned char (__thiscall*)(void*, int, int, int);
    using Blocked = unsigned char (__thiscall*)(void*, int, int);
    using Destroyable = unsigned char (__thiscall*)(void*);
    const auto passable = reinterpret_cast<Passable>(0x5d8c3c);
    const auto tile = reinterpret_cast<CellBombs>(0x5d865c);
    const auto canPlant = reinterpret_cast<Blocked>(0x5b792d);
    const auto ordinaryPushable = reinterpret_cast<Passable>(0x5d8d25);
    constexpr int dr[] = {0, -1}, dc[] = {1, 0};
    constexpr unsigned layers[] = {0xe78, 0xe2c};
    CellMask bricks[2];
    arena.bombGrid = world + 0xf40;
    arena.bodyEdge = read<float>(reinterpret_cast<void*>(0x7a1b28), 0);
    arena.desert = read<unsigned>(game, 0x18) == 311;
    for (int row = 0; row < rows; ++row) {
        for (int col = 0; col < cols; ++col) {
            const int cell = row * AiStride + col;
            const void* entries = cellBombs(arena.bombGrid, row, col);
            auto** first = read<void**>(entries, 4);
            auto** last = read<void**>(entries, 8);
            // The native occupancy query also flags cells in a future blast.
            // An armed flame path stays traversable until its fuse expires.
            if (first != last) arena.occupied.set(cell);
            for (auto** at = first; at != last; ++at) {
                void* bomb = *at;
                arena.bombs.push_back({cell, std::max(0, read<int>(bomb, 0x30)),
                    nativeBlast(arena.bombGrid, bomb, cell), read<uint16_t>(bomb, 0x1e)});
                if (read<uint16_t>(bomb, 0x1c) == Boss) arena.hasOwnBomb = true;
            }
            if (const void* fire = QqtGoldenPrinceNative::flamesAt(game, row, col))
                if (read<void**>(fire, 4) != read<void**>(fire, 8)) arena.flames.set(cell);
            if (!arena.occupied[cell] && canPlant(world, row, col)) arena.plantable.set(cell);
            for (unsigned i = 0; i < 2; ++i)
                if (void* element = tile(world + layers[i], row, col))
                    if (reinterpret_cast<Destroyable>(read<void**>(element, 0)[0x34 / 4])(element))
                        bricks[i].set(cell);
            if (arena.desert) {
                void* element = tile(world + layers[0], row, col);
                if (element && read<uint32_t>(element, 4) == 1006 && read<uint8_t>(element, 0xc) == 1 &&
                    ordinaryPushable(world + layers[0], row, col, 4)) arena.ground[cell] = ArenaRoutes::Movable;
                else if (bricks[0][cell] || bricks[1][cell]) arena.ground[cell] = ArenaRoutes::Brick;
                else if (!element && !tile(world + layers[1], row, col)) arena.ground[cell] = ArenaRoutes::Floor;
                if (arena.ground[cell] == ArenaRoutes::Floor) {
                    void* contents = reinterpret_cast<CellBombs>(0x5d9b59)(world + 0xf10, row, col);
                    arena.items[cell] = read<void**>(contents, 4) != read<void**>(contents, 8);
                }
            }
        }
    }
    for (int row = 0; row < rows; ++row) {
        for (int col = 0; col < cols; ++col) {
            const int cell = row * AiStride + col;
            for (int dir = 0; dir < 2; ++dir) {
                const int r = row + dr[dir], c = col + dc[dir], back = dir + 2;
                if (r < 0 || c >= cols) continue;
                const int next = r * AiStride + c;
                bool open = true, afterBreak = true;
                for (unsigned i = 0; i < 2; ++i) {
                    const bool from = passable(world + layers[i], row, col, dir);
                    const bool to = passable(world + layers[i], r, c, back);
                    open &= from && to;
                    afterBreak &= (from || bricks[i][cell]) && (to || bricks[i][next]);
                }
                if (open) {
                    arena.edges[cell] |= 1 << dir;
                    arena.edges[next] |= 1 << back;
                }
                if (afterBreak) {
                    arena.openedEdges[cell] |= 1 << dir;
                    arena.openedEdges[next] |= 1 << back;
                }
            }
        }
    }
    // Native chase copies the player vector at world+0x1338.
    const auto end = read<void**>(world, 0x1340);
    for (auto** at = read<void**>(world, 0x133c); at != end; ++at) {
        void* player = *at;
        const auto pos = cellAt(game, read<float>(player, 0x338), read<float>(player, 0x33c));
        if (pos.row < 0) continue;
        const int cell = pos.row * AiStride + pos.col;
        arena.actors.set(cell);
        const int status = actorStatus(player);
        if (player == boss) continue;
        if (status == TrappedStatus) arena.trappedPlayers.set(cell);
        if (status < 2 || status >= TrappedStatus) continue;
        arena.players.set(cell);
        const auto available = reinterpret_cast<ActorQuery>(read<void**>(player, 0)[11]);
        if (available(player) > 0 && arena.plantable[cell])
            arena.playerPower[cell] = std::max(arena.playerPower[cell], blastPower(player));
    }
    return arena;
}

inline void* pursuitGame(void* boss) {
    if (!pursuitInstalled || read<uint16_t>(boss, 0x328) != Boss)
        return nullptr;
    void* game = read<void*>(layer(), 0x7d4);
    if (!game || !owns(game)) return nullptr;
    if (read<uint8_t>(boss, 0x394) == Role && scope(game) && !round.dead) return game;
    if (read<uint8_t>(boss, 0x394) == 202 && QqtGoldenPrinceNative::scope(game) &&
        !QqtGoldenPrinceNative::round.dead) return game;
    return nullptr;
}

inline bool footprintDanger(void* game, void* boss, const CellMask& danger) {
    for (const auto cell : QqtGoldenPrinceNative::flameFootprint(game, boss))
        if (cell.row >= 0 && danger[cell.row * AiStride + cell.col]) return true;
    return false;
}

inline Pursuit& pursuitState(void* game) {
    return QqtPrinceEquipmentNative::goldenMap(read<unsigned>(game, 0x18)) ?
        QqtGoldenPrinceNative::round.pursuit : round.pursuit;
}

inline int plantSafely(void* game, void* boss, ArenaRoutes& arena, int start, bool allowForcedBreach) {
    const auto available = reinterpret_cast<ActorQuery>(read<void**>(boss, 0)[11]);
    if (!arena.plantable[start] || available(boss) <= 0) return -1;
    bool needsPush = false;
    const int escape = arena.placementEscape(start, blastPower(boss), read<float>(boss, 0x338),
        read<float>(boss, 0x33c), pursuitSpeed(boss), &needsPush);
    if (escape < 0 && !allowForcedBreach) return -1;

    // Keep native construction, capacity accounting and the 0x0fa3 send.
    reinterpret_cast<void (__thiscall*)(void*)>(0x5b08e0)(boss);
    const void* entries = cellBombs(static_cast<unsigned char*>(game) + 0x2250, start / AiStride, start % AiStride);
    if (read<void**>(entries, 4) == read<void**>(entries, 8)) return -1;
    auto& chase = pursuitState(game);
    chase.attackCell = -1;
    chase.retreating = true;
    if (arena.desert) {
        chase.retreatThroughBox = needsPush;
        chase.pushed = false;
        chase.contactAt = 0;
    }
    if (escape < 0) {
        void* bubble = read<void**>(entries, 8)[-1];
        if (read<uint16_t>(bubble, 0x1c) == Boss) {
            QqtGoldenPrinceNative::round.breachPlanted = clock(game);
            QqtGoldenPrinceNative::round.breachSerial = read<uint32_t>(bubble, 0x24);
        }
    }
    return escape;
}

inline void __fastcall plantWithEscape(void* boss, void*) {
    // choosePursuit owns both the approach and the placement for these maps.
    if (!pursuitGame(boss))
        reinterpret_cast<void (__thiscall*)(void*)>(0x5b08e0)(boss);
}

inline bool pushBox(void* game, void* boss, int cell, int dir, uint32_t now) {
    auto* grid = static_cast<unsigned char*>(game) + 0x2188;
    const auto tile = reinterpret_cast<CellBombs>(0x5d865c);
    void* box = tile(grid, cell / AiStride, cell % AiStride);
    std::array<unsigned char, 15> request{};
    write(request.data(), 0, Boss);
    write(request.data(), 2, now);
    write(request.data(), 6, read<uint32_t>(box, 4));
    request[10] = uint8_t(cell / AiStride);
    request[11] = uint8_t(cell % AiStride);
    request[12] = uint8_t(dir);
    write(request.data(), 13, uint16_t(reinterpret_cast<ActorQuery>(0x87e6ca)(boss)));
    // The local ordinary-rule request handler checks the destination,
    // sends the native confirmation to peers and applies it here.
    using Router = void* (__thiscall*)(void*);
    reinterpret_cast<Event>(0x87960b)(reinterpret_cast<Router>(0x5c8794)(game), 0xfb2, request.data());
    const int dest = cell + AiDelta[dir];
    return tile(grid, dest / AiStride, dest % AiStride) == box;
}

// AIType 3 slot +4 returns a cardinal direction to the native mover.
inline unsigned char __fastcall choosePursuit(void* controller, void*) {
    void* boss = read<void*>(controller, 4);
    void* game = pursuitGame(boss);
    if (!game)
        return reinterpret_cast<unsigned char (__thiscall*)(void*)>(0x5df058)(controller);
    reinterpret_cast<void (__thiscall*)(void*)>(0x5b0baf)(boss);
    const float x = read<float>(boss, 0x338), y = read<float>(boss, 0x33c);
    const auto pos = cellAt(game, x, y);
    if (pos.row < 0) return IdleDirection;
    const int start = pos.row * AiStride + pos.col;
    const bool inner = QqtPrinceEquipmentNative::goldenMap(read<unsigned>(game, 0x18));
    auto& chase = pursuitState(game);
    const auto now = clock(game);
    auto arena = readArenaRoutes(game, boss);
    const auto times = arena.blastTimes();
    const CellMask danger = arena.danger(times);
    const CellMask obstacles = arena.occupied | arena.flames;
    const CellMask blocked = arena.occupied | danger;
    uint8_t exits = arena.edges[start];
    for (int dir = 0; dir < 4; ++dir)
        if ((exits & (1 << dir)) && obstacles[start + AiDelta[dir]]) exits &= ~(1 << dir);
    if (start != chase.lastCell || exits != chase.exits) {
        chase.rejected = 0;
        chase.exits = exits;
        chase.progressAt = now;
    }
    const float progress = (chase.direction == 0 || chase.direction == 2) ? x : y;
    if (start != chase.lastCell || std::fabs(progress - chase.progress) >= 4) {
        chase.progress = progress;
        chase.progressAt = now;
    }
    // Try a different first step when native movement made no progress.
    // Keep that edge out of the route until the actor or the obstruction moves.
    if (chase.direction < 4 && now - chase.progressAt >= 500)
        chase.rejected |= 1 << chase.direction;
    int direction = IdleDirection;
    const float speed = pursuitSpeed(boss);
    const bool inDanger = footprintDanger(game, boss, danger);
    if (arena.desert && arena.bombs.empty()) {
        chase.retreatThroughBox = chase.pushed = false;
        chase.contactAt = 0;
    }
    if (arena.desert && !chase.pushed && (chase.retreatThroughBox || inDanger) &&
        arena.escape(start, times, obstacles, x, y, speed) < 0) {
        const int left = chase.contactAt ? std::max(0, PushContactMS - int(now - chase.contactAt)) : PushContactMS;
        const auto push = arena.pushEscape(start, x, y, speed, left, chase.pushCell, chase.pushDirection);
        if (push.stance >= 0) {
            const int box = push.stance + AiDelta[push.direction];
            constexpr int dx[] = {22,0,-22,0}, dy[] = {0,-22,0,22};
            const auto contact = cellAt(game, x + dx[push.direction], y + dy[push.direction]);
            if (chase.pushCell != push.stance || chase.pushDirection != push.direction ||
                start != push.stance || contact.row != box / AiStride || contact.col != box % AiStride) {
                chase.contactAt = 0;
            } else if (!chase.contactAt) chase.contactAt = now;
            else if (now - chase.contactAt >= PushContactMS) {
                chase.pushed = pushBox(game, boss, box, push.direction, now);
                chase.retreatThroughBox = !chase.pushed;
                chase.contactAt = 0;
            }
            chase.pushCell = push.stance;
            chase.pushDirection = push.direction;
            return uint8_t(push.walk);
        }
    }
    chase.contactAt = 0;
    if (!inDanger) chase.retreating = false;
    const bool inFire = footprintDanger(game, boss, arena.flames);
    // On 311 a previous bubble can chain through newly opened box lanes.
    // Finish leaving its blast before looking for another planting position.
    if (!inFire && !chase.retreating &&
        (!inDanger || (!arena.desert && danger[start] && arena.trappedPlayers.none()))) {
        const auto guarded = arena.guardedEntries(start);
        const CellMask approach = obstacles | guarded;
        direction = -1;
        if (arena.trappedPlayers.any()) {
            const CellMask goals = arena.trappedPlayers & ~approach;
            direction = arena.escape(start, times, approach, x, y, speed, chase.rejected,
                -1, 0, nullptr, &goals);
        }
        if (direction >= 0) {
            // The native mover resolves the contact with the trapped player.
            chase.attackCell = -1;
        } else {
            const auto available = reinterpret_cast<ActorQuery>(read<void**>(boss, 0)[11]);
            if ((!arena.desert || !inner || !arena.hasOwnBomb) && available(boss) > 0) {
                direction = arena.attackPosition(start, times, approach, x, y, speed, blastPower(boss),
                    chase.rejected, chase.attackCell);
                if (direction == IdleDirection)
                    direction = plantSafely(game, boss, arena, start, false);
            } else {
                chase.attackCell = -1;
            }
            if (direction == IdleDirection && !chase.retreating) direction = -1;
        }
        if (direction < 0) {
            CellMask goals = arena.players & ~approach;
            direction = arena.escape(start, times, approach, x, y, speed, chase.rejected,
                -1, 0, nullptr, &goals);
            // Approach a guarded entrance only if no player is reachable.
            if (direction < 0 && guarded.any()) {
                goals.reset();
                for (int cell = 0; cell < AiCells; ++cell)
                    if (guarded[cell])
                        for (int dir = 0; dir < 4; ++dir)
                            if (arena.edges[cell] & (1 << dir)) goals.set(cell + AiDelta[dir]);
                goals &= ~approach;
                direction = arena.escape(start, times, approach, x, y, speed, chase.rejected,
                    -1, 0, nullptr, &goals);
            }
            if (direction == IdleDirection && inDanger) direction = -1;
        }
    } else {
        direction = -1;
    }
    if (direction < 0 && inDanger) {
        chase.retreating = true;
        if (!danger[start]) {
            // The center entered safety first. Keep the body clear of the
            // blast before turning back toward a player.
            const float dx = pos.col * 40 + 20 - x, dy = pos.row * 40 + 20 - y;
            direction = std::fabs(dx) >= std::fabs(dy) ? (dx > 0 ? 0 : 2) : (dy > 0 ? 3 : 1);
        } else {
            direction = arena.escape(start, times, obstacles, x, y, speed, chase.rejected);
            if (direction < 0)
                direction = arena.route(start, ~blocked, obstacles, chase.rejected);
        }
    } else if (direction < 0) {
        // Only terrain can trigger a breach. If a bubble or fire is the
        // obstacle, stay on the safe side until the path reopens.
        if (arena.players.any() && (!arena.hasOwnBomb || (arena.desert && !inner)) &&
            arena.route(start, arena.players) < 0) {
            if (arena.desert) {
                const auto power = blastPower(boss);
                for (const auto& entry : arena.rankedBreaches(start, power)) {
                    const int cell = entry[2];
                    CellMask goal;
                    goal.set(cell);
                    const int walk = arena.route(start, goal, blocked, chase.rejected);
                    if (walk < 0 || blocked[cell]) continue;
                    if (walk == IdleDirection) {
                        direction = plantSafely(game, boss, arena, start, false);
                    } else if (arena.placementEscape(cell, power, float(cell % AiStride * 40 + 20),
                        float(cell / AiStride * 40 + 20), speed) >= 0) direction = walk;
                    if (direction >= 0) break;
                }
            } else {
                CellMask goals = arena.breachGoals(blocked);
                if (!inner) {
                    const int power = blastPower(boss);
                    for (int cell = 0; cell < AiCells; ++cell) {
                        if (!goals[cell] || cell == start) continue;
                        if (arena.placementEscape(cell, power, cell % AiStride * 40 + 20,
                                cell / AiStride * 40 + 20, speed) < 0) goals.reset(cell);
                    }
                }
                direction = arena.route(start, goals, blocked, chase.rejected);
                // Native AIType 3 can return before its normal planting gate
                // when boxed in. A reached breach target owns its plant attempt.
                if (direction == IdleDirection) {
                    direction = plantSafely(game, boss, arena, start, inner);
                    if (direction < 0 && !inner) {
                        goals.reset(start);
                        direction = arena.route(start, goals, blocked, chase.rejected);
                    }
                }
            }
        }
    }
    if (direction < 0) direction = IdleDirection;
    if (direction != chase.direction) {
        chase.progress = (direction == 0 || direction == 2) ? x : y;
        chase.progressAt = now;
    }
    chase.lastCell = start;
    chase.direction = direction;
    return static_cast<unsigned char>(direction);
}

} // namespace QqtJiePrinceNative
