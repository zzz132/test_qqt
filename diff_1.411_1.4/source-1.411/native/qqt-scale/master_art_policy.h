#pragma once
#include <atomic>

namespace QqtMasterArt {
// The legacy HD index has the same wire format. A fully matched set renders
// directly at its 1200x900 texel grid. Native800 clarity remains independent
// of this texture-selection policy.
inline std::atomic<bool> installed{false};
inline bool Active() { return installed.load(std::memory_order_acquire); }
inline unsigned MasterSize(unsigned logical) { return (logical*3+1)/2; }
inline bool AtMasterSize(int width,int height) {
    return width==1200 && height==900 && Active();
}
}
