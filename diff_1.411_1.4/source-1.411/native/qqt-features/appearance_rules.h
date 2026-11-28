#pragma once

namespace qqt_appearance {
constexpr int lastMode = 3;

inline bool hidesPlayer(int mode, bool local) {
    switch (mode) {
    case 1: return local;
    case 2: return true;
    case 3: return !local;
    default: return false;
    }
}

inline int savedMode(unsigned mode) {
    return mode <= static_cast<unsigned>(lastMode) ? static_cast<int>(mode) : 0;
}
}
