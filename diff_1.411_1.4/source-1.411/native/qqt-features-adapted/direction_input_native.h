#pragma once

// The native Poll and the game's window procedure both run on the UI thread.
static bool deliveredGameDirection = false;

static bool playingWithLocalInput() {
    if (!supported || !g_inputPollInstalled || practice_checkpoint::g_watchOnly ||
        practice_checkpoint::phase() != practice_checkpoint::Phase::Idle) return false;
    auto* layer = clientLayer();
    if (field<int>(layer, 0x56ee0) != 1) return false;
    void* game = field<void*>(layer, 0x7d4);
    if (!game || game != localOperationConstructedGame || !field<void*>(game, 0x4b34)) return false;
    const int state = field<int>(game, 8);
    return state == 1 || state == 2;
}

static void releaseDeliveredGameDirections(unsigned char* manager) {
    if (!deliveredGameDirection) return;
    deliveredGameDirection = false;
    // These are the four stock key-up branches of Poll. The priority queue
    // and the separate directional action collection can both outlive a
    // failed DirectInput acquisition or a suspended background frame.
    for (int i = 0; i < 4; ++i) {
        const unsigned char code = manager[practice_checkpoint::kOffInputCodeLeft + i];
        if (code) {
            manager[practice_checkpoint::kOffInputKeyboard + code] &= 0x7f;
            native<OneArg>(0x5a52d7)(manager, code);
        }
        native<OneArg>(0x5cafc2)(manager + 0x184, i + 1);
    }
}

extern "C" __declspec(dllexport) void __cdecl QqtGameDirectionFocusLost() {
    if (!playingWithLocalInput()) return;
    heldGameDirections.focusLost();
    auto* manager = static_cast<unsigned char*>(clientLayer()) + practice_checkpoint::kOffInputManager;
    releaseDeliveredGameDirections(manager);
}

static void filterLiveGameDirections(void* input, unsigned char* keys, bool readOK, uint32_t now) {
    if (!playingWithLocalInput()) return;
    auto* manager = static_cast<unsigned char*>(input);
    const auto* codes = manager + practice_checkpoint::kOffInputCodeLeft;
    DWORD foregroundPid = 0;
    GetWindowThreadProcessId(GetForegroundWindow(), &foregroundPid);
    const bool foreground = foregroundPid == GetCurrentProcessId();
    if (!foreground || !readOK) releaseDeliveredGameDirections(manager);
    heldGameDirections.filter(keys, codes, foreground, readOK, now);
    if (foreground && readOK) {
        deliveredGameDirection = false;
        for (int i = 0; i < 4; ++i)
            if (codes[i] && (keys[codes[i]] & 0x80)) deliveredGameDirection = true;
    }
}
