#pragma once

namespace qqt_banana_slide {

constexpr int stopWindowMs = 33;

inline bool validCoordinate(float value) {
    return value >= 0.0f && value < 1600.0f;
}

inline bool progressed(float beforeX, float beforeY, float currentX, float currentY) {
    return validCoordinate(beforeX) && validCoordinate(beforeY) &&
           validCoordinate(currentX) && validCoordinate(currentY) &&
           (beforeX != currentX || beforeY != currentY);
}

// The native setter keeps its last pair of positions even if it isn't called
// again. Sample the current position at effect ticks to detect a real stop.
struct Sample {
    void* status;
    void* actor;
    float x, y;
};

static Sample active[256]; // Maximum actors in a scene.
static unsigned count;

static unsigned find(void* status) {
    for (unsigned i = 0; i < count; ++i)
        if (active[i].status == status) return i;
    return count;
}

static void forget(void* status) {
    const unsigned i = find(status);
    if (i < count) active[i] = active[--count];
}

static void* __fastcall destroy(void* status, void*, unsigned flags) {
    forget(status);
    using Destructor = void* (__thiscall*)(void*, unsigned);
    return native<Destructor>(0x5db504)(status, flags);
}

static void __fastcall update(void* status, void*, int elapsed) {
    void* actor = field<void*>(status, 4);
    if (!actor || field<void*>(actor, 0x3e8) != status) {
        forget(status);
        return;
    }
    const float x = field<float>(actor, 0x338), y = field<float>(actor, 0x33c);
    const unsigned i = find(status);
    if (!validCoordinate(x) || !validCoordinate(y) || (i == count && count == 256)) {
        forget(status);
        if (elapsed > 0) native<OneArg>(0x5db52b)(status, elapsed);
        return;
    }
    int& remaining = field<int>(status, 8);
    if (i == count || active[i].actor != actor) {
        if (i == count) ++count;
        active[i] = {status, actor, x, y};
        remaining = stopWindowMs;
        return;
    }
    auto& sample = active[i];
    if (progressed(sample.x, sample.y, x, y)) {
        sample.x = x;
        sample.y = y;
        remaining = stopWindowMs;
        return;
    }
    if (elapsed <= 0) return;
    if (elapsed < remaining) {
        remaining -= elapsed;
        return;
    }
    // Same owner and release operation as the retail wall-stop branch.
    // This call destroys status, so neither status nor sample is used again.
    using SetEffect = void (__thiscall*)(void*, void*);
    native<SetEffect>(0x5adf32)(actor, nullptr);
}

static bool install() {
    constexpr uintptr_t table = 0x7a3494;
    const auto slot = reinterpret_cast<const uintptr_t*>(table);
    if (!real_turn::readable(0x1137000, 28) ||
        memcmp(reinterpret_cast<const void*>(0x1137000), "QQTFPS04", 8) != 0 ||
        *reinterpret_cast<const unsigned*>(0x1137018) != stopWindowMs ||
        slot[0] != 0x5db504 || slot[1] != 0x5db52b) return false;
    if (!replacePointer(table, 0x5db504, reinterpret_cast<void*>(&destroy))) return false;
    if (replacePointer(table + 4, 0x5db52b, reinterpret_cast<void*>(&update))) return true;
    replacePointer(table, reinterpret_cast<uintptr_t>(&destroy), reinterpret_cast<void*>(0x5db504));
    return false;
}

} // namespace qqt_banana_slide
