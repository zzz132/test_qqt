#ifdef QQT_PRIVATE_INPUT_QA
// QA-only virtual direction source.  This block only exists in the
// QQT_PRIVATE_INPUT_QA build; it reuses the already-frozen
// practiceInputFillBuffer device-buffer boundary and installs no new hook.
namespace qqt_private_input_qa_native {

using qqt_private_input_qa::Code;
using qqt_private_input_qa::Context;
using qqt_private_input_qa::PollAction;

// The frozen native Poll reads direction actions from these four code slots,
// and practiceInputApply maps mask bit N to codes[N].  The QA mask is therefore
// the low four bits of the same practice input mask: left, right, up, down.
static_assert(qqt_private_input_qa::kDirectionLeft == (1u << 0), "left mask bit");
static_assert(qqt_private_input_qa::kDirectionRight == (1u << 1), "right mask bit");
static_assert(qqt_private_input_qa::kDirectionUp == (1u << 2), "up mask bit");
static_assert(qqt_private_input_qa::kDirectionDown == (1u << 3), "down mask bit");
static_assert(qqt_private_input_qa::kDirectionMask == 15u, "direction mask range");
static_assert(practice_checkpoint::kOffInputCodeLeft == 0x4f, "left code slot");
static_assert(practice_checkpoint::kOffInputCodeRight == 0x50, "right code slot");
static_assert(practice_checkpoint::kOffInputCodeUp == 0x51, "up code slot");
static_assert(practice_checkpoint::kOffInputCodeDown == 0x52, "down code slot");
static_assert(practice_checkpoint::kOffInputManager == 0x5c8, "input manager slot");

static qqt_private_input_qa::Adapter adapter;
static HWND cachedWindow = nullptr;
static DWORD cachedWindowThread = 0;

static bool pointerOk(const void* pointer) {
    return pointer && reinterpret_cast<uintptr_t>(pointer) >= 0x10000u;
}

static bool desktopName(HANDLE object, wchar_t* out, DWORD chars) {
    if (!object || !out || chars < 2) return false;
    DWORD needed = 0;
    if (!GetUserObjectInformationW(object, 2 /* UOI_NAME */, out,
                                   chars * static_cast<DWORD>(sizeof(wchar_t)),
                                   &needed)) return false;
    out[chars - 1] = 0;
    return out[0] != 0;
}

static bool currentDesktopOwned() {
    HDESK threadDesktop = GetThreadDesktop(GetCurrentThreadId());
    HWINSTA station = GetProcessWindowStation();
    HDESK input = OpenInputDesktop(0, FALSE, 0x0001 /* DESKTOP_READOBJECTS */);
    wchar_t current[128] = {};
    wchar_t stationName[64] = {};
    wchar_t inputName[128] = {};
    const bool currentOk = desktopName(threadDesktop, current, 128);
    const bool stationOk = desktopName(station, stationName, 64);
    const bool inputOk = desktopName(input, inputName, 128);
    if (input) CloseDesktop(input);
    if (!currentOk || !stationOk || !inputOk) return false;
    if (lstrcmpiW(stationName, L"WinSta0") != 0) return false;
    constexpr wchar_t prefix[] = L"QQT.PeerLab.20261114.";
    const int prefixLength = lstrlenW(prefix);
    if (lstrlenW(current) <= prefixLength) return false;
    wchar_t head[32] = {};
    for (int index = 0; index < prefixLength; ++index) head[index] = current[index];
    if (lstrcmpiW(head, prefix) != 0) return false;
    return lstrcmpiW(current, inputName) != 0;
}

static bool modulePathOwned() {
    wchar_t path[MAX_PATH] = {};
    const DWORD length = GetModuleFileNameW(nullptr, path, MAX_PATH);
    if (!length || length >= MAX_PATH) return false;
    return qqt_private_input_qa::exactModulePath(path);
}

struct WindowSearch {
    DWORD pid = 0;
    DWORD currentThread = 0;
    HWND best = nullptr;
    LONG bestArea = -1;
    unsigned foreignThreadMatches = 0;
};

static BOOL CALLBACK windowSearchProc(HWND window, LPARAM parameter) {
    auto* search = reinterpret_cast<WindowSearch*>(parameter);
    DWORD pid = 0;
    const DWORD thread = GetWindowThreadProcessId(window, &pid);
    if (pid != search->pid) return TRUE;
    char name[64] = {};
    if (!GetClassNameA(window, name, static_cast<int>(sizeof(name)))) return TRUE;
    if (lstrcmpA(name, "QQTangWinClass") != 0) return TRUE;
    if (static_cast<uintptr_t>(GetClassLongPtrA(window, -24 /* GCLP_WNDPROC */)) !=
        0x623800u) return TRUE;
    RECT rectangle = {};
    if (!GetWindowRect(window, &rectangle)) return TRUE;
    const LONG area = (rectangle.right - rectangle.left) *
                      (rectangle.bottom - rectangle.top);
    if (area < 640 * 480) return TRUE;
    if (thread != search->currentThread) ++search->foreignThreadMatches;
    if (area > search->bestArea) {
        search->bestArea = area;
        search->best = window;
    }
    return TRUE;
}

static bool cachedWindowOk(HWND window, DWORD thread) {
    if (!window || !thread || !IsWindow(window)) return false;
    if (thread != GetCurrentThreadId()) return false;
    DWORD pid = 0;
    if (GetWindowThreadProcessId(window, &pid) != thread ||
        pid != GetCurrentProcessId()) return false;
    char name[64] = {};
    if (!GetClassNameA(window, name, static_cast<int>(sizeof(name)))) return false;
    if (lstrcmpA(name, "QQTangWinClass") != 0) return false;
    return static_cast<uintptr_t>(GetClassLongPtrA(window, -24 /* GCLP_WNDPROC */)) ==
        0x623800u;
}

static bool windowKnown() { return cachedWindow != nullptr; }

static bool findClientWindow() {
    WindowSearch search;
    search.pid = GetCurrentProcessId();
    search.currentThread = GetCurrentThreadId();
    EnumWindows(&windowSearchProc, reinterpret_cast<LPARAM>(&search));
    if (!search.best || search.foreignThreadMatches) return false;
    if (!cachedWindowOk(search.best, search.currentThread)) return false;
    cachedWindow = search.best;
    cachedWindowThread = search.currentThread;
    return true;
}

static bool inputCodesOk(const uint8_t codes[32]) {
    for (int index = 0; index < 5; ++index)
        if (!codes[index] || codes[index] > 0xdd) return false;
    for (int first = 0; first < 4; ++first) {
        for (int second = first + 1; second < 4; ++second)
            if (codes[first] == codes[second]) return false;
        // A direction code that is also a bound item/action key would make the
        // native Poll execute that other action from the same held byte.
        for (int other = 4; other < 32; ++other)
            if (codes[other] && codes[other] == codes[first]) return false;
    }
    return true;
}

static uint32_t packedCodes(const uint8_t codes[32]) {
    return static_cast<uint32_t>(codes[0]) |
           (static_cast<uint32_t>(codes[1]) << 8) |
           (static_cast<uint32_t>(codes[2]) << 16) |
           (static_cast<uint32_t>(codes[3]) << 24);
}

static uint64_t sceneToken(const void* game, uint32_t gameId, uint32_t mapId,
                           const void* local, uint16_t hostId,
                           const void* arbitrator) {
    uint64_t value = 14695981039346656037ull;
    auto mix = [&value](uint64_t part) {
        value ^= part;
        value *= 1099511628211ull;
    };
    mix(reinterpret_cast<uintptr_t>(game));
    mix(gameId);
    mix(mapId);
    mix(reinterpret_cast<uintptr_t>(local));
    mix(hostId);
    mix(reinterpret_cast<uintptr_t>(arbitrator));
    return value;
}

static Context buildContext(void* manager, bool useCachedWindow,
                            const uint8_t codes[32], bool codesValid) {
    Context context;
    context.macroEnabled = true;
    context.supported = supported;
    context.desktopOwned = currentDesktopOwned();
    context.executablePath = modulePathOwned();
    if (useCachedWindow) {
        context.windowClass = cachedWindowOk(cachedWindow, cachedWindowThread);
        context.uiThread = context.windowClass && cachedWindowThread == GetCurrentThreadId();
    } else {
        context.windowClass = findClientWindow();
        context.uiThread = context.windowClass && cachedWindowThread == GetCurrentThreadId();
    }
    context.uiThreadId = context.uiThread ? static_cast<uint32_t>(cachedWindowThread) : 0;
    context.manager = reinterpret_cast<uintptr_t>(manager);
    context.managerIsGame = manager == reinterpret_cast<void*>(
        practice_checkpoint::kLayer + practice_checkpoint::kOffInputManager);
    const bool codesOk = codesValid && inputCodesOk(codes);
    context.inputCodes = codesOk;
    context.inputCodesPacked = codesOk ? packedCodes(codes) : 0;

    void* layer = clientLayer();
    void* game = layer ? field<void*>(layer, practice_checkpoint::kOffGame) : nullptr;
    if (!pointerOk(game)) return context;
    const uint32_t gameId = field<uint32_t>(game, 0x14);
    const uint32_t mapId = field<uint32_t>(game, practice_checkpoint::kOffMap);
    void* local = field<void*>(game, practice_checkpoint::kOffPlayer);
    void* arbitrator = field<void*>(game, 0x4b40);
    const uint16_t hostId = field<uint16_t>(game, 0x4b3c);
    const uint16_t localId = pointerOk(local) ? field<uint16_t>(local, 0x328) : 0;
    const uint16_t arbitratorId =
        pointerOk(arbitrator) ? field<uint16_t>(arbitrator, 0x328) : 0;
    void* rule = field<void*>(game, practice_checkpoint::kOffRule);
    context.sceneRunning =
        field<int>(game, practice_checkpoint::kOffState) == 1 && gameId != 0;
    context.map1800 = mapId == 1800;
    context.pveRule = pointerOk(rule) && field<uint32_t>(rule, 8) == 12;
    context.sceneAuthority =
        pointerOk(arbitrator) && hostId != 0 && arbitratorId == hostId;
    context.nonPractice = !inPractice() && practice_checkpoint::sceneMode() == 1;
    context.actorId = localId;
    context.sceneToken = sceneToken(game, gameId, mapId, local, hostId, arbitrator);
    // The existing sceneConstructed callback updates this real context
    // revision after the native rule factory succeeds in both the practice and
    // non-practice branches.  It is not a pointer hash and not a hand-filled
    // epoch; a detected context change also increments it, which is
    // conservatively treated as a lost binding.
    context.sceneGeneration = qqt_bubble_fallback::contextRevision;
    context.sceneClock = field<uint32_t>(game, practice_checkpoint::kOffClock);
    return context;
}

static PollAction poll(void* manager, unsigned char* keys,
                       const uint8_t codes[32], bool codesValid) {
    if (!adapter.needsContext()) return PollAction::Passthrough;
    const Context context = buildContext(manager, true, codes, codesValid);
    uint32_t mask = 0;
    const PollAction action = adapter.poll(GetTickCount(), context, &mask);
    if (action == PollAction::VirtualSample)
        practiceInputApply(keys, codes, mask);
    else if (action == PollAction::ZeroRelease)
        std::memset(keys, 0, 256);
    return action;
}

static void cancel() { adapter.cancel(); }

} // namespace qqt_private_input_qa_native
#endif
