#pragma once

namespace qqt_football {
constexpr unsigned bossRoundDurationMS = 270000U;

inline bool isFootballMap(unsigned mapID, int rule) {
    return rule == 2 && (mapID == 701 || mapID == 702);
}

inline unsigned roundLimit(unsigned original, unsigned mapID, int rule, unsigned gameTime) {
    // GAME_BEGIN is copied for every match. Only the paired server's active
    // soccer-Boss marker opts in; ordinary soccer and all other rules keep
    // their original vtable duration. Never cache this by room or game pointer.
    return isFootballMap(mapID, rule) && gameTime == bossRoundDurationMS
        ? bossRoundDurationMS : original;
}

inline int dispatchSpeed(unsigned mapID, int rule, int bombType, int speed) {
    // Only the three invisible type-12 cells attached to a dispatched type-11
    // large bubble. Their legacy 10 px/s trip can take 56 seconds, during
    // which FUN_005df7d0 refuses detonation despite the expired 3s fuse.
    // Map 01 deliberately retains this secondary phase. Map 02 must land
    // those cells at the normal 400 px/s before the shared fuse expires.
    return isFootballMap(mapID, rule) && mapID == 702 && bombType == 12 && speed == 10 ? 400 : speed;
}
}
