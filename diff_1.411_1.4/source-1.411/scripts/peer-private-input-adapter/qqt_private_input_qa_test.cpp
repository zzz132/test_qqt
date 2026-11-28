// Offline fixture for qqt_private_input_qa.h.
//
// This is a pure state-machine/clock/path test.  It makes no Win32 call,
// starts no Client/server/helper, and is not game acceptance.  The same header
// is used by the guarded features.cpp patch; features.cpp itself is not built.
#include "qqt_private_input_qa.h"

#include <cstdio>
#include <cstdlib>

using namespace qqt_private_input_qa;

static int failures = 0;

static void check(bool ok, const char* name) {
    if (!ok) {
        ++failures;
        std::printf("FAIL %s\n", name);
    }
}

static void checkCode(const char* name, Code actual, Code expected) {
    if (actual != expected) {
        ++failures;
        std::printf("FAIL %s (got %d expected %d)\n", name,
                    static_cast<int>(actual), static_cast<int>(expected));
    }
}

static const wchar_t* hostPath() {
    return L"E:\\QQ\u5802\\\u5DE5\u4F5C\u533A\\\u8F85\u673A\u6301\u7EED"
           L"\u4F18\u5316-20261114\\native-lab\\host\\runtime\\client-patched"
           L"\\Client.exe";
}

static const wchar_t* guestPath() {
    return L"E:\\QQ\u5802\\\u5DE5\u4F5C\u533A\\\u8F85\u673A\u6301\u7EED"
           L"\u4F18\u5316-20261114\\native-lab\\guest\\runtime\\client-patched"
           L"\\Client.exe";
}

static Context base() {
    Context c;
    c.macroEnabled = true;
    c.supported = true;
    c.desktopOwned = true;
    c.executablePath = true;
    c.uiThread = true;
    c.windowClass = true;
    c.sceneRunning = true;
    c.map1800 = true;
    c.pveRule = true;
    c.sceneAuthority = true;
    c.nonPractice = true;
    c.inputCodes = true;
    c.managerIsGame = true;
    c.actorId = 7001;
    c.uiThreadId = 4242;
    c.inputCodesPacked = 0xD0C8CDCB;
    c.sceneGeneration = 0x12345678u;
    c.sceneToken = 0x123456789abcdef0ull;
    c.manager = static_cast<uintptr_t>(0x806a78u + 0x5c8u);
    c.sceneClock = 1000;
    return c;
}


int main() {
    // Exact full path matching, ASCII-case-insensitive, no arbitrary prefix.
    {
        check(exactModulePath(hostPath()), "exact host path");
        check(exactModulePath(guestPath()), "exact guest path");
        check(exactModulePath(
                  L"e:\\qq\u5802\\\u5DE5\u4F5C\u533A\\\u8F85\u673A\u6301"
                  L"\u7EED\u4F18\u5316-20261114\\NATIVE-LAB\\HOST\\RUNTIME"
                  L"\\CLIENT-PATCHED\\CLIENT.EXE"),
              "case-insensitive path");
        check(!exactModulePath(nullptr), "null path");
        check(!exactModulePath(L""), "empty path");
        check(!exactModulePath(
                  L"D:\\QQ\u5802\\\u5DE5\u4F5C\u533A\\\u8F85\u673A\u6301"
                  L"\u7EED\u4F18\u5316-20261114\\native-lab\\host\\runtime"
                  L"\\client-patched\\Client.exe"),
              "wrong drive");
        check(!exactModulePath(
                  L"C:\\E:\\QQ\u5802\\\u5DE5\u4F5C\u533A\\\u8F85\u673A\u6301"
                  L"\u7EED\u4F18\u5316-20261114\\native-lab\\host\\runtime"
                  L"\\client-patched\\Client.exe"),
              "arbitrary prefix");
        check(!exactModulePath(
                  L"native-lab\\host\\runtime\\client-patched\\Client.exe"),
              "suffix only");
        check(!exactModulePath(
                  L"E:\\QQ\u5802\\\u5DE5\u4F5C\u533A\\\u8F85\u673A\u6301"
                  L"\u7EED\u4F18\u5316-20261114\\native-lab\\host\\runtime"
                  L"\\client-patched\\Client.exe.bak"),
              "extra suffix");
        check(!exactModulePath(
                  L"E:\\QQ\u5802\\\u5DE5\u4F5C\u533A\\\u8F85\u673A\u6301"
                  L"\u7EED\u4F18\u5316-20261114\\native-lab\\host\\runtime"
                  L"\\client-patched\\Client.exe\\"),
              "trailing separator");
        check(!exactModulePath(
                  L"E:\\QQ\u5802\\\u5DE5\u4F5C\u533A\\\u8F85\u673A\u6301"
                  L"\u7EED\u4F18\u5316-20261114\\native-lab\\host\\runtime"
                  L"\\client-patched\\Client.exe "),
              "trailing space");
        check(!exactModulePath(
                  L"E:\\QQ\u5802\\\u5DE5\u4F5C\u533A\\\u8F85\u673A\u6301"
                  L"\u7EED\u4F18\u5316-20261114\\native-lab\\host/runtime"
                  L"/client-patched/Client.exe"),
              "forward slashes");
        check(!exactModulePath(
                  L"E:\\QQ\u5802\\\u5DE5\u4F5C\u533A\\\u8F85\u673A\u6301"
                  L"\u7EED\u4F18\u5316-20261114\\native-lab\\host\\runtime"
                  L"\\client-patched\\Other.exe"),
              "wrong executable");
    }

    {
        Adapter a;
        Context c = base();
        checkCode("valid arm", a.arm(kDirectionLeft, 800, 7001, 1000, c), Code::Ok);
        check(a.needsContext(), "needsContext after arm");
        Status s = a.status(1000, c);
        check(s.armed && s.active && s.sameBinding && s.sequence == 1 &&
                  s.remainingMs == 800 && s.sceneGeneration == c.sceneGeneration &&
                  s.contextCode == Code::Ok,
              "status after arm");
        uint32_t mask = 0;
        check(a.poll(1000, c, &mask) == PollAction::VirtualSample &&
                  mask == kDirectionLeft,
              "virtual left");
        check(a.status(1001, c).samples == 1, "sample count");
        check(a.poll(1001, c, &mask) == PollAction::VirtualSample &&
                  mask == kDirectionLeft,
              "held direction repeats");
        check(a.status(1002, c).samples == 2, "sample count repeats");
    }

    {
        Adapter a;
        Context c = base();
        checkCode("mask 15 arm", a.arm(15, 100, 7001, 2000, c), Code::Ok);
        uint32_t mask = 0;
        check(a.poll(2001, c, &mask) == PollAction::VirtualSample && mask == 15,
              "all four directions");
    }

    {
        Adapter a;
        Context c = base();
        checkCode("arm for release", a.arm(kDirectionLeft, 100, 7001, 0, c), Code::Ok);
        uint32_t mask = 0;
        check(a.poll(1, c, &mask) == PollAction::VirtualSample, "virtual before release");
        checkCode("mask zero releases", a.arm(0, 1, 7001, 2, c), Code::Ok);
        Status s = a.status(2, c);
        check(!s.armed && s.releasePending && s.sameBinding && s.releases == 1,
              "release pending");
        check(a.poll(3, c, &mask) == PollAction::ZeroRelease && mask == 0,
              "zero release sample");
        check(a.poll(4, c, &mask) == PollAction::Passthrough, "passthrough after release");
        checkCode("repeated release", a.arm(0, 1, 7001, 5, c), Code::Ok);
        check(a.status(5, c).releases == 1, "repeated release is idempotent");
        check(a.poll(6, c, &mask) == PollAction::Passthrough, "no extra zero sample");
    }

    {
        Adapter a;
        Context c = base();
        uint32_t mask = 0;
        checkCode("pending release arm", a.arm(kDirectionLeft, 100, 7001, 0, c), Code::Ok);
        check(a.poll(1, c, &mask) == PollAction::VirtualSample, "pending virtual");
        checkCode("pending release zero", a.arm(0, 1, 7001, 2, c), Code::Ok);
        checkCode("pending repeated release", a.arm(0, 1, 7001, 3, c), Code::Ok);
        check(a.status(4, c).releasePending, "repeated release keeps pending");
        check(a.poll(5, c, &mask) == PollAction::ZeroRelease,
              "repeated release still sends one zero");
    }

    {
        Adapter a;
        Context c = base();
        uint32_t mask = 0;
        checkCode("invalid after release arm", a.arm(kDirectionRight, 100, 7001, 0, c), Code::Ok);
        check(a.poll(1, c, &mask) == PollAction::VirtualSample, "invalid after release virtual");
        checkCode("pending then bad mask", a.arm(0, 1, 7001, 2, c), Code::Ok);
        checkCode("bad arm keeps pending", a.arm(16, 10, 7001, 3, c), Code::BadMask);
        check(a.status(4, c).releasePending, "bad arm does not drop pending");
        check(a.poll(5, c, &mask) == PollAction::ZeroRelease,
              "bad arm still releases the old direction");
    }

    {
        Adapter a;
        Context c = base();
        checkCode("ttl 1 arm", a.arm(kDirectionUp, 1, 7001, 0, c), Code::Ok);
        uint32_t mask = 0;
        check(a.poll(0, c, &mask) == PollAction::VirtualSample && mask == kDirectionUp,
              "ttl first poll");
        check(a.poll(1, c, &mask) == PollAction::ZeroRelease && mask == 0,
              "ttl expires at deadline");
        check(a.poll(2, c, &mask) == PollAction::Passthrough, "ttl expired passthrough");
        check(a.status(3, c).lastCode == Code::Expired, "expired code");
    }

    {
        Adapter a;
        Context c = base();
        checkCode("expiry before first poll", a.arm(kDirectionDown, 10, 7001, 0, c), Code::Ok);
        uint32_t mask = 0;
        check(a.poll(20, c, &mask) == PollAction::Passthrough,
              "no zero sample when nothing was delivered");
        check(a.status(21, c).lastCode == Code::Expired, "expiry without sample code");
    }

    {
        Adapter a;
        Context c = base();
        checkCode("mask 16", a.arm(16, 10, 7001, 0, c), Code::BadMask);
        checkCode("ttl 0", a.arm(1, 0, 7001, 0, c), Code::BadTtl);
        checkCode("ttl 2001", a.arm(1, 2001, 7001, 0, c), Code::BadTtl);
        checkCode("actor zero", a.arm(1, 10, 0, 0, c), Code::BadActor);
        checkCode("actor too large", a.arm(1, 10, 70000, 0, c), Code::BadActor);
        checkCode("actor mismatch", a.arm(1, 10, 7002, 0, c), Code::BadActor);
        check(a.status(1, c).refusals == 6, "refusal count");
    }

#define CHECK_CONTEXT_REFUSAL(field, code, label)                              \
    do {                                                                       \
        Adapter a;                                                             \
        Context c = base();                                                    \
        c.field = false;                                                       \
        checkCode(label, a.arm(1, 10, 7001, 0, c), code);                      \
    } while (0)

    {
        Adapter a;
        Context c = base();
        c.desktopOwned = false;
        check(a.status(0, c).contextCode == Code::Desktop,
              "status reports the current context refusal");
    }

    CHECK_CONTEXT_REFUSAL(macroEnabled, Code::MacroOff, "macro off context");
    CHECK_CONTEXT_REFUSAL(supported, Code::Unsupported, "unsupported client");
    CHECK_CONTEXT_REFUSAL(desktopOwned, Code::Desktop, "default or unknown desktop");
    CHECK_CONTEXT_REFUSAL(executablePath, Code::ExecutablePath, "wrong executable path");
    CHECK_CONTEXT_REFUSAL(uiThread, Code::UiThread, "wrong UI thread");
    CHECK_CONTEXT_REFUSAL(windowClass, Code::Window, "wrong window class or proc");
    CHECK_CONTEXT_REFUSAL(sceneRunning, Code::Scene, "scene not running");
    CHECK_CONTEXT_REFUSAL(map1800, Code::Map, "not map 1800");
    CHECK_CONTEXT_REFUSAL(pveRule, Code::PveRule, "not the PVE rule");
    CHECK_CONTEXT_REFUSAL(sceneAuthority, Code::Authority, "authority identity changed");
    CHECK_CONTEXT_REFUSAL(nonPractice, Code::Practice, "practice or replay");
    CHECK_CONTEXT_REFUSAL(inputCodes, Code::InputCodes, "invalid input codes");
    CHECK_CONTEXT_REFUSAL(managerIsGame, Code::Manager, "manager is not the game manager");

    {
        Adapter a;
        Context c = base();
        c.manager = 0;
        checkCode("zero manager", a.arm(1, 10, 7001, 0, c), Code::Manager);
        c = base();
        c.sceneToken = 0;
        checkCode("zero scene token", a.arm(1, 10, 7001, 0, c), Code::SceneChanged);
        c = base();
        c.sceneGeneration = 0;
        checkCode("zero scene generation", a.arm(1, 10, 7001, 0, c), Code::SceneGeneration);
        c = base();
        c.inputCodesPacked = 0;
        checkCode("zero input codes", a.arm(1, 10, 7001, 0, c), Code::InputCodes);
        c = base();
        c.actorId = 0;
        checkCode("zero current actor", a.arm(1, 10, 7001, 0, c), Code::BadActor);
    }

    // Invalid contexts after a virtual sample must pass through, not write a
    // zero into the new/unknown scene, thread or actor.
    {
        Adapter a;
        Context c = base();
        uint32_t mask = 0;
        checkCode("scene arm", a.arm(kDirectionLeft, 500, 7001, 0, c), Code::Ok);
        check(a.poll(1, c, &mask) == PollAction::VirtualSample, "scene virtual");
        c.sceneToken ^= 0x100;
        check(a.poll(2, c, &mask) == PollAction::Passthrough,
              "scene change passthrough without zero");
        check(a.status(3, c).lastCode == Code::SceneChanged, "scene change code");
        check(a.poll(4, c, &mask) == PollAction::Passthrough, "scene change no intent");
    }

    {
        Adapter a;
        Context c = base();
        uint32_t mask = 0;
        checkCode("actor arm", a.arm(kDirectionRight, 500, 7001, 0, c), Code::Ok);
        check(a.poll(1, c, &mask) == PollAction::VirtualSample, "actor virtual");
        c.actorId = 7002;
        check(a.poll(2, c, &mask) == PollAction::Passthrough,
              "actor change passthrough without zero");
        check(a.status(3, c).lastCode == Code::BadActor, "actor change code");
    }

    {
        Adapter a;
        Context c = base();
        uint32_t mask = 0;
        checkCode("ui thread arm", a.arm(kDirectionLeft, 500, 7001, 0, c), Code::Ok);
        check(a.poll(1, c, &mask) == PollAction::VirtualSample, "ui thread virtual");
        c.uiThreadId += 1;
        check(a.poll(2, c, &mask) == PollAction::Passthrough,
              "ui thread change passthrough without zero");
        check(a.status(3, c).lastCode == Code::UiThread, "ui thread change code");
    }

    {
        Adapter a;
        Context c = base();
        uint32_t mask = 0;
        checkCode("desktop arm", a.arm(kDirectionUp, 500, 7001, 0, c), Code::Ok);
        check(a.poll(1, c, &mask) == PollAction::VirtualSample, "desktop virtual");
        c.desktopOwned = false;
        check(a.poll(2, c, &mask) == PollAction::Passthrough,
              "desktop change passthrough without zero");
        check(a.status(3, c).lastCode == Code::Desktop, "desktop change code");
    }

    {
        Adapter a;
        Context c = base();
        uint32_t mask = 0;
        checkCode("clock arm", a.arm(kDirectionLeft, 500, 7001, 0, c), Code::Ok);
        check(a.poll(1, c, &mask) == PollAction::VirtualSample, "clock virtual");
        c.sceneClock = 999;
        check(a.poll(2, c, &mask) == PollAction::Passthrough,
              "scene clock reset passthrough without zero");
        check(a.status(3, c).lastCode == Code::SceneChanged, "clock reset code");
    }

    {
        Adapter a;
        Context c = base();
        uint32_t mask = 0;
        checkCode("generation arm", a.arm(kDirectionLeft, 500, 7001, 0, c), Code::Ok);
        check(a.poll(1, c, &mask) == PollAction::VirtualSample, "generation virtual");
        c.sceneGeneration += 1;
        check(a.poll(2, c, &mask) == PollAction::Passthrough,
              "generation change passthrough without zero");
        check(a.status(3, c).lastCode == Code::SceneGeneration, "generation change code");
    }

    {
        Adapter a;
        Context c = base();
        uint32_t mask = 0;
        checkCode("codes arm", a.arm(kDirectionLeft, 500, 7001, 0, c), Code::Ok);
        check(a.poll(1, c, &mask) == PollAction::VirtualSample, "codes virtual");
        c.inputCodesPacked = 0xD0C8CDCC;
        check(a.poll(2, c, &mask) == PollAction::Passthrough,
              "codes remap passthrough without zero");
        check(a.status(3, c).lastCode == Code::InputCodes, "codes remap code");
    }

    {
        Adapter a;
        Context c = base();
        uint32_t mask = 0;
        checkCode("expiry changed context arm", a.arm(kDirectionLeft, 10, 7001, 0, c), Code::Ok);
        check(a.poll(1, c, &mask) == PollAction::VirtualSample,
              "expiry changed context virtual");
        c.sceneToken ^= 1;
        check(a.poll(20, c, &mask) == PollAction::Passthrough,
              "expiry with changed context does not write zero");
        check(a.status(21, c).lastCode == Code::SceneChanged,
              "expiry changed context keeps identity code");
    }

    {
        Adapter a;
        Context c = base();
        uint32_t mask = 0;
        checkCode("manager arm", a.arm(kDirectionDown, 500, 7001, 0, c), Code::Ok);
        check(a.poll(1, c, &mask) == PollAction::VirtualSample, "manager virtual");
        const Context bound = c;
        c.manager += 0x1000;
        c.managerIsGame = false;
        check(a.poll(2, c, &mask) == PollAction::Passthrough,
              "manager change does not write the new manager");
        check(a.status(3, c).armed,
              "unrelated manager poll keeps the bound intent");
        check(!a.status(3, c).sameBinding, "unrelated manager is not the binding");
        c = bound;
        check(a.poll(4, c, &mask) == PollAction::VirtualSample &&
                  mask == kDirectionDown,
              "bound manager still receives the intent");
    }

    {
        Adapter a;
        Context c = base();
        uint32_t mask = 0;
        checkCode("manager scene arm", a.arm(kDirectionLeft, 500, 7001, 0, c), Code::Ok);
        check(a.poll(1, c, &mask) == PollAction::VirtualSample, "manager scene virtual");
        const Context bound = c;
        c.manager += 0x1000;
        c.managerIsGame = false;
        c.sceneToken ^= 1;
        check(a.poll(2, c, &mask) == PollAction::Passthrough,
              "new manager never receives a scene-changed intent");
        check(a.status(3, c).armed, "scene change on another manager stays bound");
        c = bound;
        c.sceneToken ^= 1;
        check(a.poll(4, c, &mask) == PollAction::Passthrough,
              "bound manager drops a changed scene without zero");
        check(a.status(5, c).lastCode == Code::SceneChanged, "manager scene code");
    }

    {
        Adapter a;
        Context c = base();
        uint32_t mask = 0;
        checkCode("pending manager arm", a.arm(kDirectionLeft, 500, 7001, 0, c), Code::Ok);
        check(a.poll(1, c, &mask) == PollAction::VirtualSample, "pending manager virtual");
        checkCode("pending manager release", a.arm(0, 1, 7001, 2, c), Code::Ok);
        c.manager += 0x1000;
        c.managerIsGame = false;
        check(a.poll(3, c, &mask) == PollAction::Passthrough,
              "pending release does not wait for an old manager");
        check(!a.status(4, c).releasePending, "pending release dropped on manager change");
        c = base();
        check(a.poll(5, c, &mask) == PollAction::Passthrough,
              "dropped pending release never writes later");
    }

    {
        Adapter a;
        Context c = base();
        uint32_t mask = 0;
        checkCode("pending scene arm", a.arm(kDirectionLeft, 500, 7001, 0, c), Code::Ok);
        check(a.poll(1, c, &mask) == PollAction::VirtualSample, "pending scene virtual");
        checkCode("pending scene release", a.arm(0, 1, 7001, 2, c), Code::Ok);
        c.sceneToken ^= 1;
        check(a.poll(3, c, &mask) == PollAction::Passthrough,
              "pending release drops on scene change");
        c = base();
        check(a.poll(4, c, &mask) == PollAction::Passthrough,
              "dropped pending scene release never writes later");
    }

    {
        Adapter a;
        Context c = base();
        uint32_t mask = 0;
        checkCode("sequence arm 1", a.arm(kDirectionLeft, 500, 7001, 0, c), Code::Ok);
        checkCode("sequence arm 2", a.arm(kDirectionRight, 500, 7001, 1, c), Code::Ok);
        const Status s = a.status(2, c);
        check(s.sequence == 2 && s.armed && s.sameBinding &&
                  s.mask == kDirectionRight,
              "sequence increments and re-arms");
        check(a.poll(2, c, &mask) == PollAction::VirtualSample &&
                  mask == kDirectionRight,
              "re-armed direction wins");
    }

    {
        Adapter a;
        Context c = base();
        uint32_t mask = 0;
        checkCode("rearm over pending arm", a.arm(kDirectionLeft, 100, 7001, 0, c), Code::Ok);
        check(a.poll(1, c, &mask) == PollAction::VirtualSample, "rearm over pending virtual");
        checkCode("rearm over pending release", a.arm(0, 1, 7001, 2, c), Code::Ok);
        checkCode("rearm over pending new direction",
                  a.arm(kDirectionRight, 100, 7001, 3, c), Code::Ok);
        check(a.poll(200, c, &mask) == PollAction::ZeroRelease,
              "expired same-binding superseding intent releases old direction");
        check(a.status(201, c).lastCode == Code::Expired,
              "superseding intent expiry code");
    }

    {
        Adapter a;
        Context c = base();
        uint32_t mask = 0;
        checkCode("rearm different binding arm", a.arm(kDirectionLeft, 100, 7001, 0, c), Code::Ok);
        check(a.poll(1, c, &mask) == PollAction::VirtualSample,
              "rearm different binding virtual");
        checkCode("rearm different binding release", a.arm(0, 1, 7001, 2, c), Code::Ok);
        c.sceneGeneration += 1;
        checkCode("rearm different generation",
                  a.arm(kDirectionRight, 100, 7001, 3, c), Code::Ok);
        check(!a.status(4, c).releasePending,
              "new binding does not inherit release pending");
        check(a.poll(200, c, &mask) == PollAction::Passthrough,
              "new binding expiry does not write old zero");
        check(a.status(201, c).lastCode == Code::Expired,
              "new binding expiry code");
    }

    {
        Adapter a;
        Context c = base();
        uint32_t mask = 0;
        checkCode("release different binding arm", a.arm(kDirectionLeft, 100, 7001, 0, c), Code::Ok);
        check(a.poll(1, c, &mask) == PollAction::VirtualSample,
              "release different binding virtual");
        c.sceneGeneration += 1;
        checkCode("release different binding", a.arm(0, 1, 7001, 2, c), Code::Ok);
        check(!a.status(3, c).releasePending,
              "explicit release does not migrate to new binding");
        check(a.poll(4, c, &mask) == PollAction::Passthrough,
              "explicit release new binding never writes old zero");
    }

    {
        Adapter a;
        Context c = base();
        uint32_t mask = 0;
        checkCode("invalid different binding arm", a.arm(kDirectionLeft, 100, 7001, 0, c), Code::Ok);
        check(a.poll(1, c, &mask) == PollAction::VirtualSample,
              "invalid different binding virtual");
        c.sceneGeneration += 1;
        checkCode("invalid different binding", a.arm(16, 10, 7001, 2, c), Code::BadMask);
        check(!a.status(3, c).releasePending,
              "invalid arm does not migrate pending to new binding");
        check(a.poll(4, c, &mask) == PollAction::Passthrough,
              "invalid arm new binding never writes old zero");
    }

    {
        Adapter a;
        Context c = base();
        uint32_t mask = 0;
        checkCode("status arm", a.arm(kDirectionLeft, 500, 7001, 0, c), Code::Ok);
        check(a.poll(1, c, &mask) == PollAction::VirtualSample, "status virtual");
        const Status before = a.status(2, c);
        const Status again = a.status(3, c);
        check(before.samples == 1 && again.samples == 1 && again.active &&
                  again.sameBinding,
              "status is read-only");
        check(a.poll(4, c, &mask) == PollAction::VirtualSample,
              "poll still virtual after status");
        c.sceneGeneration += 1;
        const Status changed = a.status(5, c);
        check(changed.armed && !changed.sameBinding && !changed.active,
              "status reports lost binding without writing");
    }

    {
        Adapter a;
        Context c = base();
        uint32_t mask = 0;
        checkCode("cancel arm", a.arm(kDirectionLeft, 500, 7001, 0, c), Code::Ok);
        check(a.poll(1, c, &mask) == PollAction::VirtualSample, "cancel virtual");
        a.cancel();
        const Status s = a.status(2, c);
        check(!s.armed && !s.releasePending && !s.lastWasVirtual,
              "cancel clears without release");
        check(s.lastCode == Code::Cancelled, "cancel code");
        check(a.poll(3, c, &mask) == PollAction::Passthrough,
              "cancel does not inject a zero sample");
    }

    {
        Adapter a;
        Context c = base();
        check(!a.needsContext(), "new adapter needs no context");
        checkCode("needs arm", a.arm(kDirectionLeft, 10, 7001, 0, c), Code::Ok);
        check(a.needsContext(), "armed needs context");
        uint32_t mask = 0;
        check(a.poll(1, c, &mask) == PollAction::VirtualSample, "needs virtual");
        checkCode("needs release", a.arm(0, 1, 7001, 2, c), Code::Ok);
        check(a.needsContext(), "release pending needs context");
        check(a.poll(3, c, &mask) == PollAction::ZeroRelease, "needs release zero");
        check(!a.needsContext(), "released adapter needs no context");
    }

    {
        Context c = base();
        for (uint32_t mask = 1; mask <= 15; ++mask) {
            Adapter a;
            checkCode("direction edge arm", a.arm(mask, 100, 7001, 0, c), Code::Ok);
            uint32_t out = 0;
            check(a.poll(10, c, &out) == PollAction::VirtualSample && out == mask,
                  "direction edge sample");
        }
    }

    {
        Adapter a;
        Context c = base();
        checkCode("release when idle", a.arm(0, 1, 7001, 0, c), Code::Ok);
        check(a.status(1, c).releases == 0, "idle release does not count");
        uint32_t mask = 0;
        check(a.poll(2, c, &mask) == PollAction::Passthrough, "idle release passthrough");
    }

    {
        Adapter a;
        Context c = base();
        checkCode("invalid before first sample", a.arm(kDirectionLeft, 500, 7001, 0, c), Code::Ok);
        c.desktopOwned = false;
        uint32_t mask = 0;
        check(a.poll(1, c, &mask) == PollAction::Passthrough,
              "nothing delivered, nothing to release");
        check(a.status(2, c).lastCode == Code::Desktop, "invalid before sample code");
    }

    if (failures) {
        std::printf("FAILED %d fixture case(s)\n", failures);
        return 1;
    }
    std::printf("PASS qqt_private_input_qa fixture (synthetic; no Win32, no game)\n");
    return 0;
}
