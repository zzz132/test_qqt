// QQ堂按键三路对照检测：纯计数/稳定窗口/分类模型。
// 不依赖 Win32 或游戏代码，便于独立验证。
#ifndef QQT_KEYDIAG_MODEL_H
#define QQT_KEYDIAG_MODEL_H

#include <cstdint>

namespace keydiag {

constexpr int kKeyCount = 17;
constexpr int kChannelCount = 3;
constexpr int kMaxCases = 100;
constexpr int kMaxRawDevices = 8;
constexpr int kMaxOrder = 8;
constexpr uint64_t kStableMs = 200;

enum KeyIndex : int {
    K_UP = 0,
    K_DOWN,
    K_LEFT,
    K_RIGHT,
    K_W,
    K_A,
    K_S,
    K_D,
    K_Q,
    K_SPACE,
    K_LSHIFT,
    K_RSHIFT,
    K_LCTRL,
    K_RCTRL,
    K_J,
    K_K,
    K_NUM0,
};

inline constexpr uint32_t KeyBit(int key) {
    return (key >= 0 && key < kKeyCount) ? (1u << key) : 0u;
}

constexpr uint32_t kAllKeysMask = (1u << kKeyCount) - 1u;

struct KeyDef {
    const wchar_t* label;
    const wchar_t* token;
};

inline const KeyDef& KeyInfo(int key) {
    static const KeyDef defs[kKeyCount] = {
        {L"↑", L"UP"},          {L"↓", L"DOWN"},        {L"←", L"LEFT"},
        {L"→", L"RIGHT"},       {L"W", L"W"},           {L"A", L"A"},
        {L"S", L"S"},           {L"D", L"D"},           {L"Q", L"Q"},
        {L"Space", L"SPACE"},   {L"LShift", L"LSHIFT"}, {L"RShift", L"RSHIFT"},
        {L"LCtrl", L"LCTRL"},   {L"RCtrl", L"RCTRL"},   {L"J", L"J"},
        {L"K", L"K"},           {L"Num0", L"NUMPAD0"},
    };
    return defs[(key >= 0 && key < kKeyCount) ? key : 0];
}

inline const wchar_t* KeyLabel(int key) { return KeyInfo(key).label; }
inline const wchar_t* KeyToken(int key) { return KeyInfo(key).token; }

struct Scenario {
    const wchar_t* name;
    uint32_t mask;
    int order[kMaxOrder];
    int orderCount;
};

inline int ScenarioCount() { return 21; }

inline const Scenario& ScenarioAt(int index) {
    static const Scenario scenarios[21] = {
        {L"↑ + ← + Space（左上角）", KeyBit(K_UP) | KeyBit(K_LEFT) | KeyBit(K_SPACE),
         {K_UP, K_LEFT, K_SPACE}, 3},
        {L"↑ + → + Space（右上角）", KeyBit(K_UP) | KeyBit(K_RIGHT) | KeyBit(K_SPACE),
         {K_UP, K_RIGHT, K_SPACE}, 3},
        {L"↓ + ← + Space（左下角）", KeyBit(K_DOWN) | KeyBit(K_LEFT) | KeyBit(K_SPACE),
         {K_DOWN, K_LEFT, K_SPACE}, 3},
        {L"↓ + → + Space（右下角）", KeyBit(K_DOWN) | KeyBit(K_RIGHT) | KeyBit(K_SPACE),
         {K_DOWN, K_RIGHT, K_SPACE}, 3},
        {L"↓ + ← + →（顺序 ↓←→）", KeyBit(K_DOWN) | KeyBit(K_LEFT) | KeyBit(K_RIGHT),
         {K_DOWN, K_LEFT, K_RIGHT}, 3},
        {L"↓ + ← + →（顺序 ←↓→）", KeyBit(K_DOWN) | KeyBit(K_LEFT) | KeyBit(K_RIGHT),
         {K_LEFT, K_DOWN, K_RIGHT}, 3},
        {L"↓ + ← + →（顺序 ↓→←）", KeyBit(K_DOWN) | KeyBit(K_LEFT) | KeyBit(K_RIGHT),
         {K_DOWN, K_RIGHT, K_LEFT}, 3},
        {L"↑ + ← + →（顺序 ↑←→）", KeyBit(K_UP) | KeyBit(K_LEFT) | KeyBit(K_RIGHT),
         {K_UP, K_LEFT, K_RIGHT}, 3},
        {L"↑ + ← + →（顺序 ←↑→）", KeyBit(K_UP) | KeyBit(K_LEFT) | KeyBit(K_RIGHT),
         {K_LEFT, K_UP, K_RIGHT}, 3},
        {L"↑ + ← + Q（左上角，空格改 Q 对照）", KeyBit(K_UP) | KeyBit(K_LEFT) | KeyBit(K_Q),
         {K_UP, K_LEFT, K_Q}, 3},
        {L"↑ + → + Q（右上角，空格改 Q 对照）", KeyBit(K_UP) | KeyBit(K_RIGHT) | KeyBit(K_Q),
         {K_UP, K_RIGHT, K_Q}, 3},
        {L"↓ + ← + Q（左下角，空格改 Q 对照）", KeyBit(K_DOWN) | KeyBit(K_LEFT) | KeyBit(K_Q),
         {K_DOWN, K_LEFT, K_Q}, 3},
        {L"↓ + → + Q（右下角，空格改 Q 对照）", KeyBit(K_DOWN) | KeyBit(K_RIGHT) | KeyBit(K_Q),
         {K_DOWN, K_RIGHT, K_Q}, 3},
        {L"↓ + ← + → + Q（4 键可选）",
         KeyBit(K_DOWN) | KeyBit(K_LEFT) | KeyBit(K_RIGHT) | KeyBit(K_Q),
         {K_DOWN, K_LEFT, K_RIGHT, K_Q}, 4},
        {L"W + A + Space（WASD 对照，不强制）", KeyBit(K_W) | KeyBit(K_A) | KeyBit(K_SPACE),
         {K_W, K_A, K_SPACE}, 3},
        {L"↑ + ← + 左Ctrl", KeyBit(K_UP) | KeyBit(K_LEFT) | KeyBit(K_LCTRL),
         {K_UP, K_LEFT, K_LCTRL}, 3},
        {L"↑ + ← + J", KeyBit(K_UP) | KeyBit(K_LEFT) | KeyBit(K_J),
         {K_UP, K_LEFT, K_J}, 3},
        {L"↑ + ← + K", KeyBit(K_UP) | KeyBit(K_LEFT) | KeyBit(K_K),
         {K_UP, K_LEFT, K_K}, 3},
        {L"↑ + ← + 小键盘0", KeyBit(K_UP) | KeyBit(K_LEFT) | KeyBit(K_NUM0),
         {K_UP, K_LEFT, K_NUM0}, 3},
        {L"W + D + Space（WASD 对照，不强制）", KeyBit(K_W) | KeyBit(K_D) | KeyBit(K_SPACE),
         {K_W, K_D, K_SPACE}, 3},
        {L"↑ + → + 小键盘0（方向+小键盘对照）",
         KeyBit(K_UP) | KeyBit(K_RIGHT) | KeyBit(K_NUM0),
         {K_UP, K_RIGHT, K_NUM0}, 3},
    };
    if (index < 0 || index >= 21) return scenarios[0];
    return scenarios[index];
}

enum Channel : int {
    CH_RAW = 0,
    CH_DINPUT = 1,
    CH_ASYNC = 2,
};

inline const wchar_t* ChannelLabel(int channel) {
    switch (channel) {
        case CH_RAW: return L"RawInput";
        case CH_DINPUT: return L"DirectInput";
        case CH_ASYNC: return L"GetAsyncKeyState";
        default: return L"?";
    }
}

enum Classification : int {
    CLASS_INSUFFICIENT = 0,
    CLASS_ALL_OBSERVED = 1,
    CLASS_CHANNELS_DIFFER = 2,
    CLASS_NOT_OBSERVED = 3,
};

inline const wchar_t* ClassificationText(Classification value) {
    switch (value) {
        case CLASS_ALL_OBSERVED: return L"三路均观察到完整组合";
        case CLASS_CHANNELS_DIFFER: return L"通道结果不同，需复查输入路径";
        case CLASS_NOT_OBSERVED:
            return L"未观察到完整组合（仅当确实按住可提示疑似键盘/驱动/拦截）";
        default: return L"信息不足";
    }
}

struct ChannelView {
    bool valid;
    bool unknown;
    const wchar_t* reason;
    uint32_t mask;
};

struct ChannelSnapshot {
    bool valid;
    bool unknown;
    const wchar_t* reason;
    bool complete;
    uint64_t stableMs;
    uint32_t mask;
    uint32_t missingTarget;
    int order[kMaxOrder];
    int orderCount;
};

struct CaseRecord {
    int index;
    int scenarioIndex;
    uint32_t targetMask;
    uint64_t trialElapsedMs;
    ChannelSnapshot channels[kChannelCount];
    Classification classification;
};

class RawDeviceTable {
  public:
    RawDeviceTable() { Clear(); }

    bool Apply(uintptr_t id, int key, bool down) {
        if (key < 0 || key >= kKeyCount) return true;
        int slot = -1;
        for (int i = 0; i < kMaxRawDevices; ++i) {
            if (devices_[i].used && devices_[i].id == id) {
                slot = i;
                break;
            }
        }
        if (slot < 0) {
            for (int i = 0; i < kMaxRawDevices; ++i) {
                if (!devices_[i].used) {
                    slot = i;
                    break;
                }
            }
            if (slot < 0) {
                overflow_ = true;
                return false;
            }
            devices_[slot].used = true;
            devices_[slot].id = id;
            devices_[slot].mask = 0;
        }
        if (down) {
            devices_[slot].mask |= KeyBit(key);
        } else {
            devices_[slot].mask &= ~KeyBit(key);
        }
        return true;
    }

    bool Remove(uintptr_t id) {
        for (int i = 0; i < kMaxRawDevices; ++i) {
            if (devices_[i].used && devices_[i].id == id) {
                devices_[i] = Device{};
                return true;
            }
        }
        return false;
    }

    void Clear() {
        for (int i = 0; i < kMaxRawDevices; ++i) devices_[i] = Device{};
        overflow_ = false;
    }

    uint32_t Mask() const {
        uint32_t mask = 0;
        for (int i = 0; i < kMaxRawDevices; ++i) {
            if (devices_[i].used) mask |= devices_[i].mask;
        }
        return mask;
    }

    int Count() const {
        int count = 0;
        for (int i = 0; i < kMaxRawDevices; ++i) {
            if (devices_[i].used) ++count;
        }
        return count;
    }

    bool Overflowed() const { return overflow_; }

  private:
    struct Device {
        uintptr_t id;
        uint32_t mask;
        bool used;
    };
    Device devices_[kMaxRawDevices];
    bool overflow_;
};

class Model {
  public:
    Model() { Reset(); }

    void Reset() {
        for (int c = 0; c < kChannelCount; ++c) {
            channels_[c] = ChannelState{};
            for (int k = 0; k < kKeyCount; ++k) {
                pressCounts_[c][k] = 0;
                baselineSeen_[c][k] = false;
            }
        }
        rawDevices_.Clear();
        scenarioIndex_ = 0;
        running_ = false;
        paused_ = false;
        awaitingRelease_ = true;
        trialStartMs_ = 0;
        caseCount_ = 0;
        everStarted_ = false;
    }

    void SetBackend(int channel, bool valid, const wchar_t* reason) {
        if (channel < 0 || channel >= kChannelCount) return;
        ChannelState& s = channels_[channel];
        s.valid = valid;
        s.invalidReason = valid ? nullptr : reason;
        if (!valid) {
            s.unknown = true;
            s.unknownReason = reason;
            ClearChannelData(channel);
        }
    }

    bool BeginSession(uint64_t now, bool wholeGroupReleased, const wchar_t** message) {
        if (!wholeGroupReleased) {
            if (message) {
                *message = L"请先松开全部白名单按键，再点“开始/继续”。";
            }
            return false;
        }
        running_ = true;
        paused_ = false;
        awaitingRelease_ = false;
        trialStartMs_ = now;
        rawDevices_.Clear();
        for (int c = 0; c < kChannelCount; ++c) {
            ChannelState& s = channels_[c];
            s.mask = 0;
            s.orderCount = 0;
            for (int k = 0; k < kKeyCount; ++k) s.heldSince[k] = 0;
            if (s.valid) {
                s.unknown = false;
                s.unknownReason = nullptr;
            } else {
                s.unknown = true;
                s.unknownReason = s.invalidReason;
            }
        }
        if (!everStarted_) {
            everStarted_ = true;
            for (int c = 0; c < kChannelCount; ++c) {
                for (int k = 0; k < kKeyCount; ++k) {
                    pressCounts_[c][k] = 0;
                    baselineSeen_[c][k] = false;
                }
            }
        }
        return true;
    }

    void EndSession() {
        running_ = false;
        paused_ = false;
        awaitingRelease_ = true;
        ClearAllChannelData();
    }

    void PauseForFocusLoss(uint64_t now) {
        (void)now;
        if (!running_) return;
        running_ = false;
        paused_ = true;
        awaitingRelease_ = true;
        ClearAllChannelData();
        for (int c = 0; c < kChannelCount; ++c) {
            if (channels_[c].valid) {
                channels_[c].unknown = true;
                channels_[c].unknownReason = L"窗口失焦，状态已清空";
            }
        }
    }

    bool IsRunning() const { return running_; }
    bool IsPaused() const { return paused_; }
    bool IsAwaitingRelease() const { return awaitingRelease_; }
    int ScenarioIndex() const { return scenarioIndex_; }
    uint32_t TargetMask() const { return ScenarioAt(scenarioIndex_).mask; }

    void SelectScenario(int index, uint64_t now) {
        if (index < 0 || index >= ScenarioCount()) return;
        scenarioIndex_ = index;
        if (!running_) return;
        awaitingRelease_ = AnyHeld();
        trialStartMs_ = now;
        for (int c = 0; c < kChannelCount; ++c) {
            ChannelState& s = channels_[c];
            s.orderCount = 0;
            for (int k = 0; k < kKeyCount; ++k) {
                if (s.mask & KeyBit(k)) s.heldSince[k] = now;
            }
        }
    }

    void OnRawEvent(uintptr_t device, int key, bool down, uint64_t now) {
        if (!running_) return;
        if (!rawDevices_.Apply(device, key, down)) {
            rawDevices_.Clear();
            MarkUnknown(CH_RAW, L"原始输入设备数超过上限");
            return;
        }
        if (rawDevices_.Overflowed()) {
            rawDevices_.Clear();
            MarkUnknown(CH_RAW, L"原始输入设备数超过上限");
            return;
        }
        SetMask(CH_RAW, rawDevices_.Mask(), now);
    }

    void OnRawDeviceRemoved(uintptr_t device, uint64_t now) {
        if (!running_) return;
        if (rawDevices_.Remove(device)) SetMask(CH_RAW, rawDevices_.Mask(), now);
    }

    void MarkUnknown(int channel, const wchar_t* reason) {
        if (channel < 0 || channel >= kChannelCount) return;
        ChannelState& s = channels_[channel];
        if (!s.valid) return;
        s.unknown = true;
        s.unknownReason = reason;
        ClearChannelData(channel);
    }

    void SetMask(int channel, uint32_t mask, uint64_t now) {
        if (!running_ || channel < 0 || channel >= kChannelCount) return;
        mask &= kAllKeysMask;
        ChannelState& s = channels_[channel];
        const uint32_t down = mask & ~s.mask;
        const uint32_t up = s.mask & ~mask;
        for (int k = 0; k < kKeyCount; ++k) {
            const uint32_t bit = KeyBit(k);
            if (down & bit) {
                ++pressCounts_[channel][k];
                s.heldSince[k] = now;
                if (!awaitingRelease_ && (TargetMask() & bit) && s.orderCount < kMaxOrder) {
                    s.order[k] = k;
                    ++s.orderCount;
                }
            } else if (up & bit) {
                s.heldSince[k] = 0;
            }
        }
        s.mask = mask;
        if (mask != 0 && (mask & (mask - 1)) == 0) {
            for (int k = 0; k < kKeyCount; ++k) {
                if (mask & KeyBit(k)) {
                    baselineSeen_[channel][k] = true;
                    break;
                }
            }
        }
        if (awaitingRelease_ && ReleaseConfirmed()) {
            awaitingRelease_ = false;
            trialStartMs_ = now;
            for (int c = 0; c < kChannelCount; ++c) {
                for (int k = 0; k < kKeyCount; ++k) {
                    if (channels_[c].mask & KeyBit(k)) channels_[c].heldSince[k] = now;
                }
            }
        }
    }

    uint64_t StableMs(int channel, uint64_t now) const {
        if (!running_ || awaitingRelease_ || channel < 0 || channel >= kChannelCount) {
            return 0;
        }
        const ChannelState& s = channels_[channel];
        if (!s.valid || s.unknown) return 0;
        const uint32_t target = TargetMask();
        if ((s.mask & target) != target) return 0;
        uint64_t start = UINT64_MAX;
        for (int k = 0; k < kKeyCount; ++k) {
            if (target & KeyBit(k)) {
                if (s.heldSince[k] == 0) return 0;
                if (s.heldSince[k] < start) start = s.heldSince[k];
            }
        }
        if (start == UINT64_MAX || now < start) return 0;
        return now - start;
    }

    bool CompleteNow(int channel, uint64_t now) const {
        return StableMs(channel, now) >= kStableMs;
    }

    bool Record(uint64_t now, CaseRecord* out, const wchar_t** message) {
        if (!running_) {
            if (message) {
                *message = paused_ ? L"已暂停：请回到本窗口，松开全部按键后点“开始/继续”。"
                                   : L"请先点“开始测试”。";
            }
            return false;
        }
        if (awaitingRelease_) {
            if (message) *message = L"请先松开全部白名单按键，再按住目标组合。";
            return false;
        }
        if (caseCount_ >= kMaxCases) {
            if (message) *message = L"已达到 100 次记录上限；请先保存摘要或清空记录。";
            return false;
        }
        CaseRecord record{};
        record.index = caseCount_ + 1;
        record.scenarioIndex = scenarioIndex_;
        record.targetMask = TargetMask();
        record.trialElapsedMs = now >= trialStartMs_ ? now - trialStartMs_ : 0;
        int completeCount = 0;
        int unknownCount = 0;
        const uint32_t firstMask = channels_[0].mask;
        bool masksEqual = true;
        for (int c = 0; c < kChannelCount; ++c) {
            const ChannelState& s = channels_[c];
            ChannelSnapshot& snap = record.channels[c];
            snap.valid = s.valid;
            snap.unknown = s.unknown;
            snap.reason = !s.valid ? s.invalidReason : (s.unknown ? s.unknownReason : nullptr);
            snap.complete = CompleteNow(c, now);
            snap.stableMs = StableMs(c, now);
            snap.mask = s.mask;
            snap.missingTarget = record.targetMask & ~s.mask;
            snap.orderCount = s.orderCount;
            for (int i = 0; i < s.orderCount; ++i) snap.order[i] = s.order[i];
            if (!s.valid || s.unknown) {
                ++unknownCount;
            } else if (snap.complete) {
                ++completeCount;
            }
            if (s.mask != firstMask) masksEqual = false;
        }
        if (unknownCount > 0) {
            record.classification = CLASS_INSUFFICIENT;
        } else if (completeCount == kChannelCount) {
            record.classification = CLASS_ALL_OBSERVED;
        } else if (completeCount > 0) {
            record.classification = CLASS_CHANNELS_DIFFER;
        } else if (!masksEqual) {
            record.classification = CLASS_CHANNELS_DIFFER;
        } else {
            record.classification = CLASS_NOT_OBSERVED;
        }
        cases_[caseCount_++] = record;
        if (out) *out = record;
        awaitingRelease_ = true;
        for (int c = 0; c < kChannelCount; ++c) {
            for (int k = 0; k < kKeyCount; ++k) {
                if (channels_[c].mask & KeyBit(k)) channels_[c].heldSince[k] = now;
            }
        }
        if (ReleaseConfirmed()) {
            awaitingRelease_ = false;
            trialStartMs_ = now;
        }
        return true;
    }

    void ClearRecords(uint64_t now) {
        caseCount_ = 0;
        for (int c = 0; c < kChannelCount; ++c) {
            for (int k = 0; k < kKeyCount; ++k) {
                pressCounts_[c][k] = 0;
                baselineSeen_[c][k] = false;
            }
            channels_[c].orderCount = 0;
        }
        trialStartMs_ = now;
        if (running_) awaitingRelease_ = AnyHeld();
    }

    int CaseCount() const { return caseCount_; }
    const CaseRecord& CaseAt(int index) const { return cases_[index]; }

    ChannelView Channel(int channel) const {
        ChannelView view{};
        if (channel < 0 || channel >= kChannelCount) return view;
        const ChannelState& s = channels_[channel];
        view.valid = s.valid;
        view.unknown = s.unknown;
        view.reason = !s.valid ? s.invalidReason : (s.unknown ? s.unknownReason : nullptr);
        view.mask = s.mask;
        return view;
    }

    uint32_t PressCount(int channel, int key) const {
        if (channel < 0 || channel >= kChannelCount || key < 0 || key >= kKeyCount) return 0;
        return pressCounts_[channel][key];
    }

    bool BaselineSeen(int channel, int key) const {
        if (channel < 0 || channel >= kChannelCount || key < 0 || key >= kKeyCount) return false;
        return baselineSeen_[channel][key];
    }

  private:
    struct ChannelState {
        bool valid = true;
        const wchar_t* invalidReason = nullptr;
        bool unknown = false;
        const wchar_t* unknownReason = nullptr;
        uint32_t mask = 0;
        uint64_t heldSince[kKeyCount] = {};
        int order[kMaxOrder] = {};
        int orderCount = 0;
    };

    bool AnyHeld() const {
        for (int c = 0; c < kChannelCount; ++c) {
            if (channels_[c].mask != 0) return true;
        }
        return false;
    }

    bool ReleaseConfirmed() const {
        bool anyKnown = false;
        for (int c = 0; c < kChannelCount; ++c) {
            if (channels_[c].valid && !channels_[c].unknown) {
                anyKnown = true;
                if (channels_[c].mask != 0) return false;
            }
        }
        return anyKnown;
    }

    void ClearChannelData(int channel) {
        ChannelState& s = channels_[channel];
        s.mask = 0;
        s.orderCount = 0;
        for (int k = 0; k < kKeyCount; ++k) s.heldSince[k] = 0;
        if (channel == CH_RAW) rawDevices_.Clear();
    }

    void ClearAllChannelData() {
        for (int c = 0; c < kChannelCount; ++c) ClearChannelData(c);
    }

    ChannelState channels_[kChannelCount];
    RawDeviceTable rawDevices_;
    uint32_t pressCounts_[kChannelCount][kKeyCount];
    bool baselineSeen_[kChannelCount][kKeyCount];
    int scenarioIndex_;
    bool running_;
    bool paused_;
    bool awaitingRelease_;
    uint64_t trialStartMs_;
    CaseRecord cases_[kMaxCases];
    int caseCount_;
    bool everStarted_;
};

}  // namespace keydiag

#endif  // QQT_KEYDIAG_MODEL_H
