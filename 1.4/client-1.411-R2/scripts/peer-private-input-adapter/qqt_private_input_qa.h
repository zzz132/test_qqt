#ifndef QQT_PRIVATE_INPUT_QA_H
#define QQT_PRIVATE_INPUT_QA_H

// QA-only virtual direction source.
//
// This header is included by the frozen features.cpp only when
// QQT_PRIVATE_INPUT_QA is defined.  Without that macro it is deliberately
// inert: no namespace, no types, no code.  The production build and the
// macro-off rebuild therefore keep the original preprocessor stream.
#ifdef QQT_PRIVATE_INPUT_QA

#include <stdint.h>

namespace qqt_private_input_qa {

// Mask bits follow the native poll / practice input-mask layout:
//   0 left, 1 right, 2 up, 3 down.
// practice_checkpoint_native.h names the same code slots 0x4f..0x52, and the
// frozen native Poll 0x5A4C52 reads direction actions in that order.
enum {
    kDirectionLeft = 1u << 0,
    kDirectionRight = 1u << 1,
    kDirectionUp = 1u << 2,
    kDirectionDown = 1u << 3,
    kDirectionMask = 0x0fu,
    kMinTtlMs = 1u,
    kMaxTtlMs = 2000u
};

// Exact, full, case-insensitive (ASCII only) executable path match.  The path
// is the parent task's host or guest client; no arbitrary prefix/suffix is
// accepted.  Chinese path components are compared as exact UTF-16 code units.
inline bool samePathUnit(wchar_t left, wchar_t right) {
    if (left >= L'A' && left <= L'Z')
        left = static_cast<wchar_t>(left - L'A' + L'a');
    if (right >= L'A' && right <= L'Z')
        right = static_cast<wchar_t>(right - L'A' + L'a');
    return left == right;
}

inline bool samePath(const wchar_t* left, const wchar_t* right) {
    if (!left || !right) return false;
    while (*left && *right) {
        if (!samePathUnit(*left, *right)) return false;
        ++left;
        ++right;
    }
    return *left == 0 && *right == 0;
}

inline bool exactModulePath(const wchar_t* path) {
    const wchar_t host[] =
        L"E:\\QQ\u5802\\\u5DE5\u4F5C\u533A\\\u8F85\u673A\u6301\u7EED\u4F18\u5316"
        L"-20261114\\native-lab\\host\\runtime\\client-patched\\Client.exe";
    const wchar_t guest[] =
        L"E:\\QQ\u5802\\\u5DE5\u4F5C\u533A\\\u8F85\u673A\u6301\u7EED\u4F18\u5316"
        L"-20261114\\native-lab\\guest\\runtime\\client-patched\\Client.exe";
    return samePath(path, host) || samePath(path, guest);
}

enum class Code : int {
    Ok = 0,
    BadMask = 1,
    BadTtl = 2,
    BadActor = 3,
    MacroOff = 4,
    Unsupported = 5,
    Desktop = 6,
    ExecutablePath = 7,
    UiThread = 8,
    Window = 9,
    Scene = 10,
    Map = 11,
    PveRule = 12,
    Authority = 13,
    Practice = 14,
    InputCodes = 15,
    Manager = 16,
    SceneChanged = 17,
    Expired = 18,
    NotInstalled = 19,
    Cancelled = 20,
    SceneGeneration = 21
};

enum class PollAction : int {
    Passthrough = 0,
    VirtualSample = 1,
    ZeroRelease = 2
};

// Supplied by the caller with the results of real Win32/native checks.  The
// state machine never treats an environment variable, a command line or a
// cached handle as proof of identity.
struct Context {
    bool macroEnabled = false;
    bool supported = false;
    bool desktopOwned = false;
    bool executablePath = false;
    bool uiThread = false;
    bool windowClass = false;
    bool sceneRunning = false;
    bool map1800 = false;
    bool pveRule = false;
    bool sceneAuthority = false;
    bool nonPractice = false;
    bool inputCodes = false;
    bool managerIsGame = false;
    uint32_t actorId = 0;
    uint32_t uiThreadId = 0;
    uint32_t inputCodesPacked = 0;
    uint64_t sceneGeneration = 0;
    uint64_t sceneToken = 0;
    uintptr_t manager = 0;
    uint32_t sceneClock = 0;
};

struct Status {
    bool armed = false;
    bool active = false;
    bool releasePending = false;
    bool lastWasVirtual = false;
    bool sameBinding = false;
    uint32_t mask = 0;
    uint32_t ttlMs = 0;
    uint32_t expectedActorId = 0;
    uint32_t actorId = 0;
    uint32_t uiThreadId = 0;
    uint32_t sequence = 0;
    uint32_t remainingMs = 0;
    uint32_t refusals = 0;
    uint32_t releases = 0;
    uint32_t samples = 0;
    uint32_t zeroSamples = 0;
    uint32_t armClock = 0;
    uint32_t lastPollClock = 0;
    uint64_t sceneGeneration = 0;
    Code lastCode = Code::Ok;
    Code contextCode = Code::Ok;
};

class Adapter {
public:
    bool needsContext() const { return armed_ || releasePending_; }
    bool armed() const { return armed_; }
    bool releasePending() const { return releasePending_; }

    void reset() { *this = Adapter(); }

    // A valid request binds the current context.  A malformed or invalid
    // request is fail-closed: it drops the old intent.  A zero-release is
    // requested only when the request's context is still exactly the old
    // binding and that binding had already delivered a virtual sample.
    Code arm(uint32_t mask, uint32_t ttlMs, uint32_t expectedActorId,
             uint32_t nowMs, const Context& context) {
        if (mask & ~static_cast<uint32_t>(kDirectionMask)) return refuse(Code::BadMask, context);
        if (ttlMs < kMinTtlMs || ttlMs > kMaxTtlMs) return refuse(Code::BadTtl, context);
        if (!expectedActorId || expectedActorId > 0xffffu) return refuse(Code::BadActor, context);
        const Code contextCode = validateContext(context, expectedActorId);
        if (contextCode != Code::Ok) return refuse(contextCode, context);

        // Never carry the old binding's held direction into a different
        // binding.  Only an identical live binding may keep the may-hold flag.
        const bool hadBinding = armed_ || releasePending_ || lastPollWasVirtual_;
        const bool sameBinding = hadBinding &&
            bindingCode(context, expectedActorId_) == Code::Ok;
        const bool mayHold = sameBinding && lastPollWasVirtual_;

        if (mask == 0) {
            const bool newlyPending = mayHold && !releasePending_;
            armed_ = false;
            releasePending_ = mayHold;
            lastPollWasVirtual_ = mayHold;
            lastCode_ = Code::Ok;
            if (newlyPending) ++releases_;
            return Code::Ok;
        }

        armed_ = true;
        releasePending_ = false;
        lastPollWasVirtual_ = mayHold;
        mask_ = mask;
        ttlMs_ = ttlMs;
        expectedActorId_ = expectedActorId;
        actorId_ = context.actorId;
        boundUiThreadId_ = context.uiThreadId;
        boundManager_ = context.manager;
        boundSceneGeneration_ = context.sceneGeneration;
        boundSceneToken_ = context.sceneToken;
        boundInputCodes_ = context.inputCodesPacked;
        armClock_ = context.sceneClock;
        deadlineMs_ = nowMs + ttlMs;
        sequence_ = sequence_ == 0xffffffffu ? 1u : sequence_ + 1u;
        lastCode_ = Code::Ok;
        return Code::Ok;
    }

    // Practice/replay takeover: drop the intent without injecting anything.
    // The practice path immediately owns and rewrites the same 256-byte
    // buffer, so no zero sample is needed here.
    void cancel() {
        if (!armed_ && !releasePending_ && !lastPollWasVirtual_) return;
        armed_ = false;
        releasePending_ = false;
        lastPollWasVirtual_ = false;
        lastCode_ = Code::Cancelled;
    }

    PollAction poll(uint32_t nowMs, const Context& context, uint32_t* outMask) {
        if (outMask) *outMask = 0;

        if (releasePending_) {
            // Re-check every bound identity.  A different manager/scene/thread
            // is never written; the pending intent is dropped instead of
            // waiting for an old manager to return across generations.
            const Code binding = bindingCode(context, expectedActorId_);
            if (binding != Code::Ok) {
                drop(binding);
                return PollAction::Passthrough;
            }
            releasePending_ = false;
            lastPollWasVirtual_ = false;
            lastPollClock_ = nowMs;
            ++zeroSamples_;
            lastCode_ = Code::Ok;
            return PollAction::ZeroRelease;
        }

        if (!armed_) return PollAction::Passthrough;

        // Another input manager (a room/lobby screen, for example) also calls
        // the patched Poll.  It must not inherit this intent, and its poll must
        // not cancel the intent that is bound to the in-game manager.
        if (context.manager != boundManager_) return PollAction::Passthrough;

        const Code binding = bindingCode(context, expectedActorId_);
        if (binding != Code::Ok) {
            // Unknown/new scene/thread/actor: drop and pass through.  Never
            // write a zero sample into a context that is not fully proven.
            drop(binding);
            return PollAction::Passthrough;
        }

        if (static_cast<int32_t>(nowMs - deadlineMs_) >= 0) {
            const bool mayHold = lastPollWasVirtual_;
            armed_ = false;
            releasePending_ = false;
            lastPollWasVirtual_ = false;
            lastPollClock_ = nowMs;
            lastCode_ = Code::Expired;
            ++refusals_;
            if (mayHold) {
                ++zeroSamples_;
                return PollAction::ZeroRelease;
            }
            return PollAction::Passthrough;
        }

        lastPollWasVirtual_ = true;
        lastPollClock_ = nowMs;
        ++samples_;
        lastCode_ = Code::Ok;
        if (outMask) *outMask = mask_;
        return PollAction::VirtualSample;
    }

    // Read-only.  It reports the current context and binding verdicts but
    // never changes state.  It exposes no raw manager or scene-token address.
    Status status(uint32_t nowMs, const Context& context) const {
        Status s;
        const bool bound = armed_ || releasePending_;
        const uint32_t expected = bound ? expectedActorId_ : context.actorId;
        const Code contextCode = validateContext(context, expected);
        const Code binding = bound ? bindingCode(context, expectedActorId_) : Code::Ok;
        s.armed = armed_;
        s.releasePending = releasePending_;
        s.lastWasVirtual = lastPollWasVirtual_;
        s.sameBinding = bound && binding == Code::Ok;
        s.mask = armed_ ? mask_ : 0;
        s.ttlMs = armed_ ? ttlMs_ : 0;
        s.expectedActorId = bound ? expectedActorId_ : 0;
        s.actorId = context.actorId;
        s.uiThreadId = context.uiThreadId;
        s.sequence = sequence_;
        s.refusals = refusals_;
        s.releases = releases_;
        s.samples = samples_;
        s.zeroSamples = zeroSamples_;
        s.armClock = bound ? armClock_ : 0;
        s.lastPollClock = lastPollClock_;
        s.sceneGeneration = context.sceneGeneration;
        s.lastCode = lastCode_;
        s.contextCode = contextCode;
        if (armed_) {
            const bool expired = static_cast<int32_t>(nowMs - deadlineMs_) >= 0;
            s.active = s.sameBinding && !expired;
            s.remainingMs = expired ? 0 : static_cast<uint32_t>(deadlineMs_ - nowMs);
        }
        return s;
    }

private:
    Code refuse(Code code, const Context& context) {
        const bool hadBinding = armed_ || releasePending_ || lastPollWasVirtual_;
        const bool sameBinding = hadBinding &&
            bindingCode(context, expectedActorId_) == Code::Ok;
        const bool mayHold = sameBinding && lastPollWasVirtual_;
        armed_ = false;
        releasePending_ = mayHold;
        lastPollWasVirtual_ = mayHold;
        lastCode_ = code;
        ++refusals_;
        return code;
    }

    void drop(Code code) {
        armed_ = false;
        releasePending_ = false;
        lastPollWasVirtual_ = false;
        lastCode_ = code;
        ++refusals_;
    }

    // Full binding check.  Any mismatch means the current poll must not write
    // a zero/direction sample; it drops the intent and passes through.
    Code bindingCode(const Context& context, uint32_t expectedActorId) const {
        const Code code = validateContext(context, expectedActorId);
        if (code != Code::Ok) return code;
        if (context.manager != boundManager_) return Code::Manager;
        if (context.uiThreadId != boundUiThreadId_) return Code::UiThread;
        if (context.sceneGeneration != boundSceneGeneration_) return Code::SceneGeneration;
        if (context.sceneToken != boundSceneToken_) return Code::SceneChanged;
        if (context.actorId != actorId_) return Code::BadActor;
        if (context.inputCodesPacked != boundInputCodes_) return Code::InputCodes;
        // A reset moves the native scene clock backwards.  A forward jump is
        // not by itself evidence of a new scene; wall-clock TTL bounds it.
        if (context.sceneClock < armClock_) return Code::SceneChanged;
        return Code::Ok;
    }

    static Code validateContext(const Context& c, uint32_t expectedActorId) {
        if (!c.macroEnabled) return Code::MacroOff;
        if (!c.supported) return Code::Unsupported;
        if (!c.desktopOwned) return Code::Desktop;
        if (!c.executablePath) return Code::ExecutablePath;
        if (!c.windowClass) return Code::Window;
        if (!c.uiThread) return Code::UiThread;
        if (!c.uiThreadId) return Code::UiThread;
        if (!c.sceneRunning) return Code::Scene;
        if (!c.map1800) return Code::Map;
        if (!c.pveRule) return Code::PveRule;
        if (!c.sceneAuthority) return Code::Authority;
        if (!c.nonPractice) return Code::Practice;
        if (!c.inputCodes || !c.inputCodesPacked) return Code::InputCodes;
        if (!c.manager) return Code::Manager;
        if (!c.managerIsGame) return Code::Manager;
        if (!c.sceneGeneration) return Code::SceneGeneration;
        if (!c.sceneToken) return Code::SceneChanged;
        if (!c.actorId || c.actorId != expectedActorId) return Code::BadActor;
        return Code::Ok;
    }

    bool armed_ = false;
    bool releasePending_ = false;
    bool lastPollWasVirtual_ = false;
    uint32_t mask_ = 0;
    uint32_t ttlMs_ = 0;
    uint32_t expectedActorId_ = 0;
    uint32_t actorId_ = 0;
    uint32_t boundUiThreadId_ = 0;
    uint32_t boundInputCodes_ = 0;
    uint32_t sequence_ = 0;
    uint32_t deadlineMs_ = 0;
    uint32_t armClock_ = 0;
    uint32_t lastPollClock_ = 0;
    uint32_t refusals_ = 0;
    uint32_t releases_ = 0;
    uint32_t samples_ = 0;
    uint32_t zeroSamples_ = 0;
    uintptr_t boundManager_ = 0;
    uint64_t boundSceneGeneration_ = 0;
    uint64_t boundSceneToken_ = 0;
    Code lastCode_ = Code::Ok;
};

} // namespace qqt_private_input_qa

#else
// Marker used by the macro-off check.  The header declares nothing else.
#define QQT_PRIVATE_INPUT_QA_DISABLED 1
#endif

#endif
