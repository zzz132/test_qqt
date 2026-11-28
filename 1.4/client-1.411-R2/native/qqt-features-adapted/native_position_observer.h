#pragma once
#include <cstdint>

// Optional read-only observation point at the native position setter detour.
// Production default is null. A non-null observer runs before the existing
// freeze gate and must never block, retarget or delay the position call.
// It receives the setter's own actor, requested coordinates and the actual
// return address of the native caller.
namespace QqtNativePositionObserver {
using PositionObserver = void (*)(void* actor, float x, float y, std::uintptr_t caller);
inline PositionObserver positionObserver = nullptr;
} // namespace QqtNativePositionObserver
