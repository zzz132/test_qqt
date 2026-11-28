#pragma once
#include <cstdint>
#include <cstring>

namespace qqt_practice {
// In-memory GAME_BEGIN_DATA, after TDR decoding. These are fixed arrays;
// the variable-length network packet must never be passed to these helpers.
constexpr unsigned beginSize = 0x5ae;
constexpr unsigned playerCount = 0x12, players = 0x13, playerSize = 0x49;
constexpr unsigned sceneCount = 0x33d, scenes = 0x33e;

inline bool playableCharacter(int role) {
    static constexpr uint8_t roles[] = {1,2,3,4,5,6,7,8,9,13,14,15,16,18,19,20,21,22};
    for (uint8_t value : roles) if (role == value) return true;
    return false;
}

inline bool singlePlayer(const void* data) {
    return data && static_cast<const uint8_t*>(data)[playerCount] == 1;
}
inline bool selectCharacter(void* begin, int role) {
    if (!singlePlayer(begin) || !playableCharacter(role)) return false;
    static_cast<uint8_t*>(begin)[players + 2] = static_cast<uint8_t>(role);
    return true;
}
inline bool teamRule(int rule) {
    return rule == 3 || rule == 6 || rule == 7 || rule == 8 || rule == 13;
}
inline void assignSoloTeam(void* data, int rule) {
    if (!teamRule(rule) || !singlePlayer(data)) return;
    static_cast<uint8_t*>(data)[players + 3] = 1;
}
inline void objectiveTeams(const void* source, uint8_t (&copy)[beginSize]) {
    std::memcpy(copy, source, beginSize);
    if (!singlePlayer(copy)) return;
    // Only the base constructors receive this copy. No fictitious player is
    // constructed or registered with the room/network/player HUD.
    copy[playerCount] = 2;
    copy[players + 3] = 1;
    std::memset(copy + players + playerSize, 0, playerSize);
    copy[players + playerSize + 3] = 2;
}
constexpr unsigned recipeHeaderSize = 152, recipeMaxSize = recipeHeaderSize + 600 + 32 + 6 + 192;
struct Recipe {
    uint32_t map = 0, rule = 0, seed = 0;
    char hash[32] = {}, file[64] = {};
    uint8_t rulesDigest[32] = {};
    uint16_t count = 0, objectiveCount = 0;
    uint8_t items[600] = {};
    uint16_t objectives[16] = {};
    uint16_t pendingCount = 0;
    uint8_t pending[192] = {};
};
inline uint32_t read32(const void* source) {
    uint32_t value; std::memcpy(&value, source, sizeof(value)); return value;
}
inline uint16_t read16(const void* source) {
    uint16_t value; std::memcpy(&value, source, sizeof(value)); return value;
}
inline bool specialItem(uint32_t id) { return id >= 150 && id < 166; }
inline bool parseRecipe(const uint8_t* data, unsigned size, uint32_t map, Recipe& result) {
    if (!data || size < recipeHeaderSize || std::memcmp(data, "QPR1", 4) || read32(data + 4) != 1)
        return false;
    Recipe next;
    next.map = read32(data + 8); next.rule = read32(data + 12); next.seed = read32(data + 16);
    if (next.map != map || next.seed == 0 || !((next.rule >= 1 && next.rule <= 8) || next.rule == 13))
        return false;
    next.count = read16(data + 148); next.objectiveCount = read16(data + 150);
    const unsigned baseSize=recipeHeaderSize + next.count * 6U + next.objectiveCount * 4U;
    if (next.count > 100 || next.objectiveCount > 8 || size < baseSize) return false;
    // A matched brawl/treasure helper must explicitly supply even an empty reserve.
    // Reject an old helper or a recipe truncated exactly at the former end.
    if ((next.rule==4 || next.rule==5) && size==baseSize) return false;
    if (size != baseSize) {
        if ((next.rule!=4 && next.rule!=5) || size<baseSize+6 || std::memcmp(data+baseSize,"QPD1",4)) return false;
        next.pendingCount=read16(data+baseSize+4);
        if (next.pendingCount>32 || size!=baseSize+6+next.pendingCount*6U) return false;
        unsigned total=0;
        uint32_t previous=0;
        for(unsigned i=0;i<next.pendingCount;++i) {
            const auto* item=data+baseSize+6+i*6;
            const auto id=read32(item);const auto quantity=read16(item+4);
            if (!id || id>=150 || id<=previous || !quantity || quantity>(next.rule==4?128U:64U)) return false;
            total+=quantity;previous=id;
        }
        if(total>(next.rule==4?128U:64U)) return false;
        std::memcpy(next.pending,data+baseSize+6,next.pendingCount*6);
    }
    std::memcpy(next.hash, data + 20, 32);
    for (char value : next.hash)
        if (!((value >= '0' && value <= '9') || (value >= 'A' && value <= 'F'))) return false;
    std::memcpy(next.rulesDigest, data + 52, 32);
    std::memcpy(next.file, data + 84, 64);
    unsigned length = 0;
    while (length < 64 && next.file[length]) {
        const char value = next.file[length++];
        if (!((value >= 'a' && value <= 'z') || (value >= 'A' && value <= 'Z') ||
              (value >= '0' && value <= '9') || value == '_' || value == '-' || value == '.')) return false;
    }
    if (length < 5 || length == 64 || std::strcmp(next.file + length - 4, ".map") ||
        std::strstr(next.file, "..")) return false;
    bool special = false;
    for (unsigned i = 0; i < next.count; ++i) {
        const auto* item = data + recipeHeaderSize + i * 6;
        const uint32_t id = read32(item);
        if (!id || read16(item + 4) == 0 || read16(item + 4) > 32767) return false;
        if (specialItem(id)) special = true;
        else if (special) return false;
        for (unsigned j = 0; j < i; ++j)
            if (read32(data + recipeHeaderSize + j * 6) == id) return false;
    }
    if ((next.rule == 3 || next.rule == 6 || next.rule == 13) && next.objectiveCount != 2) return false;
    if (next.rule==8) {
        if (next.count!=6 || next.objectiveCount) return false;
        unsigned total=0;
        for(unsigned i=0;i<next.count;++i) {
            const auto* item=data+recipeHeaderSize+i*6;const uint32_t id=read32(item);
            if(id!=1 && id!=2 && id!=23 && id!=25 && id!=27 && id!=115) return false;
            total+=read16(item+4);
        }
        if(total<8 || total>14) return false;
    }
    std::memcpy(next.items, data + recipeHeaderSize, next.count * 6);
    std::memcpy(next.objectives, data + recipeHeaderSize + next.count * 6, next.objectiveCount * 4);
    for (unsigned i = 0; i < next.objectiveCount * 2U; ++i)
        if (next.objectives[i] > 255) return false;
    result = next;
    return true;
}
inline bool applyRecipe(void* begin, const Recipe& recipe) {
    auto* data = static_cast<uint8_t*>(begin);
    if (!singlePlayer(data) || read32(data + 4) != recipe.map || (recipe.rule==8 && recipe.count!=6) || recipe.pendingCount>32) return false;
    std::memcpy(data + 12, &recipe.seed, 4);
    data[sceneCount] = static_cast<uint8_t>(recipe.count);
    std::memset(data + scenes, 0, 600);
    std::memcpy(data + scenes, recipe.items, recipe.count * 6);
    if (recipe.rule==4 || recipe.rule==5) {
        data[0x25b]=static_cast<uint8_t>(recipe.pendingCount);
        std::memset(data+0x25c,0,32*6);
        std::memcpy(data+0x25c,recipe.pending,recipe.pendingCount*6);
    }
    if (recipe.rule==8) {
        // Box resources 801/802 are rendered by scenes 1/2 under rule 8.
        // Preserve native terrain and pass the six quotas to the timed queue.
        data[sceneCount]=0;std::memset(data+scenes,0,600);
        data[0x25b]=static_cast<uint8_t>(recipe.count);
        std::memset(data+0x25c,0,32*6);
        std::memcpy(data+0x25c,recipe.items,recipe.count*6);
    }
    assignSoloTeam(data, static_cast<int>(recipe.rule));
    return true;
}
// The original generator treats a split index of zero as "no objectives".
// A temporary zero-quantity prefix fixes that sentinel without creating loot
// or altering GAME_BEGIN. Normal pools take the unchanged native path.
inline const void* generationItems(int& count, const void* source, uint8_t (&scratch)[606]) {
    if (count <= 0 || count > 100 || !source || !specialItem(read32(source))) return source;
    const uint32_t prefix = 1;
    std::memcpy(scratch, &prefix, 4);
    std::memset(scratch + 4, 0, 2);
    std::memcpy(scratch + 6, source, static_cast<unsigned>(count) * 6);
    ++count;
    return scratch;
}
} // namespace qqt_practice
