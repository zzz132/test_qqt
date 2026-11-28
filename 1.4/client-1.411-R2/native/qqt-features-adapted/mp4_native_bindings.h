#pragma once
#include <shellapi.h>
// Root Python 2.3 UI binding. Pixel capture and Media Foundation stay in the
// paired renderer/recorder; no screen or desktop API is exposed to Python.
static bool practiceMp4InstallRoot(wchar_t* out, size_t count) {
    if (!out || count < MAX_PATH || !GetModuleFileNameW(nullptr,out,static_cast<DWORD>(count))) return false;
    wchar_t* slash = wcsrchr(out,L'\\');
    if (!slash) return false;
    *slash = 0;
    slash = wcsrchr(out,L'\\');
    if (slash && !_wcsicmp(slash+1,L"client-patched")) {
        *slash = 0;
        wchar_t* parent = wcsrchr(out,L'\\');
        if (parent && !_wcsicmp(parent+1,L"runtime")) *parent = 0;
        else *slash = L'\\';
    }
    return *out != 0;
}
// One shared accept path for the UI button and the digit hotkey, so the
// hotkey cannot start a recording that the button would have refused.
static bool practiceMp4StartNative() {
    if (!supported || !practiceInstalled || !inPractice() || !practiceAdventure ||
        practice_checkpoint::g_watchOnly || !practice_checkpoint::validGameForRecord(currentGame())) return false;
    const auto phase = practice_checkpoint::phase();
    if (phase != practice_checkpoint::Phase::Idle && phase != practice_checkpoint::Phase::Failed) return false;
    wchar_t root[MAX_PATH]{};
    return practiceMp4InstallRoot(root,MAX_PATH) ? QqtPracticeMp4Start(root) != 0 : false;
}
static int practiceMp4State() {
    QqtPracticeMp4Status value{};
    QqtPracticeMp4GetStatus(&value);
    return value.state;
}
// Digit hotkey state. The lease is refreshed by the Python 50 ms UI tick via
// practice_mp4_keys_permit(); F5/F9 never read it.
static qqt_practice_record_keys::Lease practiceRecordKeyLease;
static qqt_practice_record_keys::Press practiceRecordKeyPress;
// Same-version retail Win_IsEditFocus(), registered by gameUI at RVA 1BD4E.
// Its no-argument cdecl bool ABI is verified from the retail wrapper at 1BEEE:
// manager 4992C -> focus getter 30347 -> widget type 6. This runs on the same
// native UI thread and closes the first-character race of the 50 ms UI lease.
static bool practiceMp4EditFocusNative() {
    auto* module=reinterpret_cast<unsigned char*>(GetModuleHandleW(L"gameUI.dll"));
    if (!module) return true;
    const auto* code=module+0x1beee;
    const uintptr_t expectedManager=reinterpret_cast<uintptr_t>(module)+0x4992c;
    const uintptr_t expectedFocus=reinterpret_cast<uintptr_t>(module)+0x30347;
    uint32_t manager=0; int32_t delta=0;
    std::memcpy(&manager,code+2,4); std::memcpy(&delta,code+7,4);
    if (code[0]!=0x8b || code[1]!=0x0d || manager!=expectedManager || code[6]!=0xe8 ||
        reinterpret_cast<uintptr_t>(code+11)+delta!=expectedFocus ||
        std::memcmp(code+11,"\x85\xc0\x74\x0c",4)!=0) return true;
    using Query=bool(__cdecl*)();
    return reinterpret_cast<Query>(const_cast<unsigned char*>(code))();
}
static void practiceMp4Hotkeys(void* game, unsigned now) {
    if (!supported || !practiceInstalled || !game || !inPractice() || !practiceAdventure) return;
    // Same foreground rule as the F5/F9 router: only this process, only while
    // the user is actually looking at the practice window.
    const unsigned down = ((GetAsyncKeyState('1') & 0x8000) ? 1u : 0u) |
                          ((GetAsyncKeyState('2') & 0x8000) ? 2u : 0u);
    // Keep every key sample, including releases while focus is elsewhere.
    // No new edge can start/stop recording, so it needs no window/UI query.
    if (!(down & ~practiceRecordKeyPress.previous)) {
        practiceRecordKeyPress.previous = down;
        return;
    }
    DWORD foregroundPid = 0;
    GetWindowThreadProcessId(GetForegroundWindow(), &foregroundPid);
    if (foregroundPid != GetCurrentProcessId() || practiceMp4EditFocusNative()) {
        practiceRecordKeyPress.previous=down;
        return;
    }
    using Action = qqt_practice_record_keys::Action;
    const Action action = qqt_practice_record_keys::decide(practiceRecordKeyLease, practiceRecordKeyPress, now, down);
    if (action == Action::Start) {
        const int state = practiceMp4State();
        if (state == QQT_MP4_RECORDING || state == QQT_MP4_STARTING || state == QQT_MP4_FINALIZING) return;
        if (!practiceMp4StartNative()) ++practiceRecordKeyPress.failed;
        return;
    }
    if (action == Action::Stop) {
        const int state = practiceMp4State();
        if (state != QQT_MP4_RECORDING && state != QQT_MP4_STARTING) return;
        QqtPracticeMp4Stop();
    }
}
static PyObject* practiceMp4StartPy(PyObject*,PyObject*) {
    return integer(practiceMp4StartNative() ? 1 : 0);
}
static PyObject* practiceMp4StopPy(PyObject*,PyObject*) {
    QqtPracticeMp4Stop();
    return integer(1);
}
static PyObject* practiceMp4StatusPy(PyObject*,PyObject*) {
    QqtPracticeMp4Status value{};
    QqtPracticeMp4GetStatus(&value);
    return buildValue("(iiiiiiiKKus)",value.state,value.frames_submitted,value.frames_encoded,
        value.frames_dropped,value.anchors,value.rewinds,value.keyframes,
        value.elapsed_ms,value.bytes,value.last_path,value.error);
}
static PyObject* practiceMp4OpenDirPy(PyObject*,PyObject*) {
    if (!supported) return integer(0);
    wchar_t root[MAX_PATH]{};
    if (!practiceMp4InstallRoot(root,MAX_PATH)) return integer(0);
    const std::wstring folder=std::wstring(root)+L"\\practice-videos";
    if (!CreateDirectoryW(folder.c_str(),nullptr) && GetLastError()!=ERROR_ALREADY_EXISTS) return integer(0);
    const DWORD attributes=GetFileAttributesW(folder.c_str());
    if (attributes==INVALID_FILE_ATTRIBUTES || !(attributes&FILE_ATTRIBUTE_DIRECTORY)) return integer(0);
    const auto result=ShellExecuteW(nullptr,L"open",folder.c_str(),nullptr,nullptr,SW_SHOWNORMAL);
    return integer(reinterpret_cast<INT_PTR>(result)>32 ? 1 : 0);
}
static PyObject* practiceMp4KeysPermitPy(PyObject*,PyObject* args) {
    int allowed = 0;
    if (!parse(args,"i",&allowed)) return nullptr;
    qqt_practice_record_keys::permit(practiceRecordKeyLease, GetTickCount(), allowed != 0);
    return integer(1);
}
static PyObject* practiceMp4KeysStatusPy(PyObject*,PyObject*) {
    const unsigned now = GetTickCount();
    const bool fresh = qqt_practice_record_keys::fresh(practiceRecordKeyLease, now);
    const unsigned age = practiceRecordKeyLease.allowed && fresh ?
        now - practiceRecordKeyLease.refresh : 0;
    return buildValue("(iiiiiii)",fresh?1:0,
        static_cast<int>(practiceRecordKeyPress.presses),
        static_cast<int>(practiceRecordKeyPress.starts),
        static_cast<int>(practiceRecordKeyPress.stops),
        static_cast<int>(practiceRecordKeyPress.blocked),
        static_cast<int>(practiceRecordKeyPress.failed),
        static_cast<int>(age));
}
