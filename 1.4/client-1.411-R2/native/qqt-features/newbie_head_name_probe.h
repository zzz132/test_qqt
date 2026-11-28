#pragma once
// Head-name colour patch plus an optional debug probe for the native renderer.
//
// The colour path is enabled by QQT_NEWBIE_HEAD_COLOR. The dump/sample path is
// enabled separately by QQT_NEWBIE_HEAD_PROBE; probe builds also enable colour.
// This code reads the live actor/name wrapper and player-info table, and writes
// only (a) the already-proven 0x7a3400 hook slot through
// QqtScreenNameCapture::Install and (b) two 5-byte JMP sites in the verified
// client image. It does not replace the renderer and never writes actor data.
#include <windows.h>
#include <array>
#include <atomic>
#include <cmath>
#include <cstdint>
#include <cstdio>
#include <cstring>
#include <string>

namespace QqtNewbieHeadNameProbe {
using GetPlayerInfo = void* (__cdecl*)(void* output, std::uint32_t playerID);

// Native Python registration table: 0x79fd94 "fetch_PlayerInfoInPlayerList"
// -> 0x403ed1 -> 0x54ed80. 0x79fdb8 "request_UserSelGameModeList" etc. are
// adjacent. GetPlayerInfo is registered at 0x79fdf4 -> 0x403f94 -> 0x54ef60;
// its prologue and 0x3b-dword output copy are checked below.
inline GetPlayerInfo lookup = reinterpret_cast<GetPlayerInfo>(0x54ef60);
inline bool signatureChecked = false;
inline bool signaturesValid = false;

constexpr std::size_t InfoSize = 0xEC;
constexpr std::size_t ActorWindowOffset = 0x300;
constexpr std::size_t ActorWindowSize = 0x80;

enum class RoleColor { None, Green, Blue, Purple };

// Use the same captain and weekly role colours as the lobby and room UI.
inline RoleColor RoleColorForIdentity(std::uint32_t identity) {
    if ((identity & 0x100000u) && !(identity & 0x40000u)) return RoleColor::Purple;
    if (identity & (0x10000u | 0x20000u | 0x40000u | 0x80000u)) return RoleColor::None;
    if (identity & 0x800000u) return RoleColor::Purple;
    if (identity & 0x400000u) return RoleColor::Blue;
    if (identity & 0x200000u) return RoleColor::Green;
    return RoleColor::None;
}

// The two native sites 0x5d30e2/0x5d30f8 originally execute PUSH imm32. They
// are replaced by a 5-byte JMP to a cave. The cave preserves EFLAGS with
// PUSHFD/POPFD, emits either the role word or the original green/yellow word,
// and JMPs back to the immediately following instruction. There is no CALL and
// therefore no synthetic return address on the stack.
inline volatile std::uint8_t g_override = 0;
inline volatile std::uint32_t g_color = 0;
constexpr std::uint32_t kGreen = 0xFF32FF6Bu;
constexpr std::uint32_t kBlue = 0xFF3B9BFFu;
constexpr std::uint32_t kPurple = 0xFFB45CFFu;

inline std::uint32_t ValueForRole(RoleColor role) {
    if (role == RoleColor::Green) return kGreen;
    if (role == RoleColor::Blue) return kBlue;
    if (role == RoleColor::Purple) return kPurple;
    return 0;
}

struct ColorSeen {
    std::uintptr_t caller = 0;
    void* actor = nullptr;
    std::uint16_t id = 0;
    std::uint32_t uin = 0;
    std::uint32_t color = 0;
    std::uint8_t override = 0;
    std::uint32_t lastTick = 0;
};
inline ColorSeen colorSeen[64]{};
inline int colorSeenCount = 0;
inline bool colorPatchInstalled = false;
inline unsigned char* colorPage = nullptr;
inline unsigned char* colorGreenStub = nullptr;
inline unsigned char* colorYellowStub = nullptr;

inline bool ColorKeyMatches(const ColorSeen& seen, std::uintptr_t caller, void* actor,
                            std::uint16_t id, std::uint32_t uin) {
    return seen.caller == caller && seen.actor == actor && seen.id == id && seen.uin == uin;
}

inline int FindColorCacheSlot(std::uintptr_t caller, void* actor, std::uint16_t id,
                              std::uint32_t uin, DWORD now, bool& needsRefresh) {
    needsRefresh = false;
    for (int i = 0; i < colorSeenCount; ++i) {
        if (ColorKeyMatches(colorSeen[i], caller, actor, id, uin)) {
            needsRefresh = static_cast<DWORD>(now - colorSeen[i].lastTick) >= 1000;
            return i;
        }
    }
    return -1;
}

inline int AcquireColorCacheSlot(DWORD now) {
    if (colorSeenCount < static_cast<int>(sizeof(colorSeen) / sizeof(colorSeen[0]))) {
        return colorSeenCount++;
    }
    int oldest = 0;
    for (int i = 1; i < colorSeenCount; ++i) {
        if (static_cast<DWORD>(now - colorSeen[i].lastTick) >
            static_cast<DWORD>(now - colorSeen[oldest].lastTick)) {
            oldest = i;
        }
    }
    return oldest;
}

struct Capture {
    std::uint16_t playerID = 0;
    std::uint32_t uin = 0;
    std::array<char, 21> name{};
    std::array<std::uint8_t, InfoSize> info{};
    std::array<std::uint8_t, InfoSize> infoByUin{};
    bool lookupCalled = false;
    bool lookupUinCalled = false;
#ifdef QQT_NEWBIE_HEAD_PROBE
    float x = 0, y = 0;
    void* object = nullptr;
    void* actor = nullptr;
    std::array<std::uint8_t, ActorWindowSize> actorWindow{};
    std::array<std::uint8_t, 0x40> objectWindow{};
#endif
};

inline bool SignatureBytesValid(const unsigned char* code, std::size_t size) {
    static const unsigned char expected[] = {0x55, 0x8b, 0xec, 0x81, 0xec, 0x34, 0x01, 0x00, 0x00, 0x53, 0x56, 0x57};
    return size >= sizeof(expected) && std::memcmp(code, expected, sizeof(expected)) == 0;
}

inline bool OutputSignatureBytesValid(const unsigned char* code, std::size_t size) {
    static const unsigned char expected[] = {0xb9, 0x3b, 0x00, 0x00, 0x00, 0x8d, 0xb5, 0x14, 0xff, 0xff, 0xff};
    return size >= sizeof(expected) && std::memcmp(code, expected, sizeof(expected)) == 0;
}

inline bool SignaturesValid() {
    if (reinterpret_cast<std::uintptr_t>(GetModuleHandleW(nullptr)) != 0x400000) return false;
    const auto* code = reinterpret_cast<const unsigned char*>(0x54ef60);
    const auto* copy = reinterpret_cast<const unsigned char*>(0x54f012);
    return SignatureBytesValid(code, 12) && OutputSignatureBytesValid(copy, 11) && lookup != nullptr;
}

inline bool EnsureSignatures() {
    if (!signatureChecked) {
        signatureChecked = true;
        signaturesValid = SignaturesValid();
    }
    return signaturesValid;
}

inline bool BasicIdentity(void* object, void*& actor, std::uint16_t& playerID) {
    actor = nullptr;
    playerID = 0;
    if (!object) return false;
    auto* objectBytes = static_cast<std::uint8_t*>(object);
    actor = *reinterpret_cast<void**>(objectBytes + 4);
    if (!actor) return false;
    playerID = *reinterpret_cast<std::uint16_t*>(static_cast<std::uint8_t*>(actor) + 0x328);
    return playerID != 0 && playerID < 20000;
}

inline bool ReadCapture(void* object, Capture& out, bool debug) {
    out = Capture{};
    void* actor = nullptr;
    std::uint16_t playerID = 0;
    if (!BasicIdentity(object, actor, playerID)) return false;
    auto* actorBytes = static_cast<std::uint8_t*>(actor);
    out.playerID = playerID;
    // The actor's UIN is the dword immediately before the 20-byte name buffer;
    // 0x328 is the in-game seat/player id used by the renderer.
    out.uin = *reinterpret_cast<std::uint32_t*>(actorBytes + 0x37c);
    const char* name = reinterpret_cast<const char*>(actorBytes + 0x380);
    std::size_t length = 0;
    while (length < 20 && name[length]) ++length;
    if (length == 0) return false;
    std::memcpy(out.name.data(), name, length);
#ifdef QQT_NEWBIE_HEAD_PROBE
    if (debug) {
        out.object = object;
        out.actor = actor;
        out.x = *reinterpret_cast<float*>(actorBytes + 0x338);
        out.y = *reinterpret_cast<float*>(actorBytes + 0x33c);
        if (!std::isfinite(out.x) || !std::isfinite(out.y)) return false;
        // Bounded read of fields already used by the same native draw path.
        std::memcpy(out.actorWindow.data(), actorBytes + ActorWindowOffset, ActorWindowSize);
        std::memcpy(out.objectWindow.data(), object, out.objectWindow.size());
    }
#else
    (void)debug;
#endif
    if (EnsureSignatures()) {
        std::memset(out.info.data(), 0, out.info.size());
        std::memset(out.infoByUin.data(), 0, out.infoByUin.size());
        void* result = lookup(out.info.data(), out.playerID);
        out.lookupCalled = result == out.info.data();
        if (out.uin != 0) {
            void* uinResult = lookup(out.infoByUin.data(), out.uin);
            out.lookupUinCalled = uinResult == out.infoByUin.data();
        }
    }
    return true;
}

#ifdef QQT_NEWBIE_HEAD_PROBE
inline void AppendHex(std::string& line, const std::uint8_t* data, std::size_t size) {
    static const char digits[] = "0123456789abcdef";
    for (std::size_t i = 0; i < size; ++i) {
        line.push_back(digits[data[i] >> 4]);
        line.push_back(digits[data[i] & 0x0f]);
    }
}
#endif

inline bool ColorPatchIsInstalled();

#ifdef QQT_NEWBIE_HEAD_PROBE
// Debug-only, bounded execution evidence. The stub calls this after it has
// pushed the colour and before it jumps back; PUSHAD/PUSHFD around the call in
// the stub preserve the original instruction's registers/flags/stack word.
struct StubSample {
    std::uint32_t color = 0;
    std::uint32_t continuation = 0;
};
inline std::atomic<std::uint64_t> g_stubExecutions{0};
inline std::atomic<std::uint32_t> g_stubLastColor{0};
inline std::atomic<std::uint32_t> g_stubLastContinuation{0};
inline StubSample g_stubSamples[16]{};
inline std::atomic<int> g_stubSampleCount{0};

inline void __cdecl RecordStubExecution(std::uint32_t color, std::uintptr_t continuation) {
    g_stubExecutions.fetch_add(1, std::memory_order_relaxed);
    g_stubLastColor.store(color, std::memory_order_relaxed);
    g_stubLastContinuation.store(static_cast<std::uint32_t>(continuation), std::memory_order_relaxed);
    int index = g_stubSampleCount.load(std::memory_order_relaxed);
    if (index < static_cast<int>(sizeof(g_stubSamples) / sizeof(g_stubSamples[0]))) {
        g_stubSamples[index] = StubSample{color, static_cast<std::uint32_t>(continuation)};
        g_stubSampleCount.fetch_add(1, std::memory_order_relaxed);
    }
}

inline void ResetStubStats() {
    g_stubExecutions.store(0, std::memory_order_relaxed);
    g_stubLastColor.store(0, std::memory_order_relaxed);
    g_stubLastContinuation.store(0, std::memory_order_relaxed);
    g_stubSampleCount.store(0, std::memory_order_relaxed);
}
#endif

inline void Observe(void* object, std::uintptr_t caller = 0, bool logSample = false) {
    // Every draw object starts in the original-colour state. If any identity
    // read fails, the code cave will use the original immutable colour rather
    // than the previous actor's override.
    g_override = 0;
    g_color = 0;
    void* actor = nullptr;
    std::uint16_t playerID = 0;
    if (!BasicIdentity(object, actor, playerID)) return;
    const std::uint32_t uin = *reinterpret_cast<std::uint32_t*>(static_cast<std::uint8_t*>(actor) + 0x37c);

    // A cache key contains the real actor pointer, UIN, player id and caller.
    // This prevents a reused numeric player id in a later scene from inheriting
    // another actor's colour. Refresh at most once per second for role changes;
    // when full, evict the oldest entry instead of permanently refusing new
    // actors.
    const DWORD now = GetTickCount();
    bool needsRefresh = false;
    int colorSlot = FindColorCacheSlot(caller, actor, playerID, uin, now, needsRefresh);
    if (colorSlot >= 0 && !needsRefresh) {
        g_color = colorSeen[colorSlot].color;
        g_override = colorSeen[colorSlot].override;
        return;
    }

    Capture capture;
    if (!ReadCapture(object, capture, logSample)) {
        g_override = 0;
        g_color = 0;
        return;
    }
    std::uint32_t identity = 0;
    if (capture.lookupUinCalled && capture.infoByUin.size() >= 0x20) {
        std::memcpy(&identity, capture.infoByUin.data() + 0x1c, sizeof(identity));
    }
    const RoleColor role = RoleColorForIdentity(identity);
    const std::uint8_t override = role == RoleColor::None ? 0 : 1;
    const std::uint32_t color = override ? ValueForRole(role) : 0;
    if (colorSlot < 0) colorSlot = AcquireColorCacheSlot(now);
    colorSeen[colorSlot] = ColorSeen{caller, actor, playerID, uin, color, override, now};
    g_color = color;
    g_override = override;

#ifdef QQT_NEWBIE_HEAD_PROBE
    struct Logged { std::uintptr_t caller; void* actor; std::uint16_t id; std::uint32_t uin; };
    static Logged logged[64]{};
    static int loggedCount = 0;
    bool alreadyLogged = false;
    for (int i = 0; i < loggedCount; ++i) {
        if (logged[i].caller == caller && logged[i].actor == actor &&
            logged[i].id == playerID && logged[i].uin == uin) {
            alreadyLogged = true;
            break;
        }
    }
    if (logSample && !alreadyLogged && loggedCount < static_cast<int>(sizeof(logged) / sizeof(logged[0]))) {
        logged[loggedCount++] = Logged{caller, actor, playerID, uin};
        wchar_t pathBuffer[32768]{};
        DWORD length = GetEnvironmentVariableW(L"QQT_NEWBIE_HEAD_PROBE_LOG", pathBuffer,
                                               static_cast<DWORD>(sizeof(pathBuffer) / sizeof(pathBuffer[0])));
        if (length != 0 && length < static_cast<DWORD>(sizeof(pathBuffer) / sizeof(pathBuffer[0]))) {
            FILE* file = _wfopen(pathBuffer, L"ab");
            if (file) {
                char callerText[32]{};
                std::snprintf(callerText, sizeof(callerText), "0x%lx", static_cast<unsigned long>(caller));
                std::string line = "id=" + std::to_string(capture.playerID) +
                    " uin=" + std::to_string(capture.uin) +
                    " identity=" + std::to_string(identity) +
                    " override=" + std::to_string(static_cast<unsigned>(override)) +
                    " color=" + std::to_string(color) +
                    " patch=" + (ColorPatchIsInstalled() ? "1" : "0") +
                    " caller=" + callerText + " name=";
                line.append(capture.name.data());
                line += " x=" + std::to_string(static_cast<int>(capture.x)) +
                    " y=" + std::to_string(static_cast<int>(capture.y));
                line += capture.lookupCalled ? " lookup=ok\ninfo=" : " lookup=unavailable\ninfo=";
                AppendHex(line, capture.info.data(), capture.info.size());
                line += capture.lookupUinCalled ? "\nuinlookup=ok\ninfouin=" : "\nuinlookup=unavailable\ninfouin=";
                AppendHex(line, capture.infoByUin.data(), capture.infoByUin.size());
                line += "\nactor300=";
                AppendHex(line, capture.actorWindow.data(), capture.actorWindow.size());
                line += "\nobject0=";
                AppendHex(line, capture.objectWindow.data(), capture.objectWindow.size());
                line += "\n";
                std::fwrite(line.data(), 1, line.size(), file);
                std::fclose(file);
            }
        }
    }
#else
    (void)logSample;
#endif
}

inline bool EmitJmp(unsigned char*& p, std::uintptr_t target) {
    const std::int64_t delta = static_cast<std::int64_t>(target) -
        static_cast<std::int64_t>(reinterpret_cast<std::uintptr_t>(p) + 5);
    if (delta < -2147483648LL || delta > 2147483647LL) return false;
    *p++ = 0xE9;
    const std::int32_t rel = static_cast<std::int32_t>(delta);
    std::memcpy(p, &rel, sizeof(rel));
    p += 4;
    return true;
}

// The exact bytes generated here are executed by the i686 fixture. The cave is
// a strict replacement for PUSH imm32:
//   entry ESP=S, no synthetic return address;
//   PUSHFD (S-4), CMP (FLAGS), JE, POPFD (restores exact saved FLAGS);
//   PUSH [color] or PUSH imm32 (S-4), JMP site+5.
// No general-purpose register is touched; the only stack word is the colour.
inline std::size_t BuildColorStubBytes(unsigned char* stub, std::uintptr_t continuation,
                                       std::uintptr_t overrideAddress, std::uintptr_t colorAddress,
                                       std::uint32_t originalColor, std::uintptr_t recordAddress = 0) {
    unsigned char* p = stub;
    const std::uintptr_t stubAddress = reinterpret_cast<std::uintptr_t>(stub);
    const std::uintptr_t tailAddress = stubAddress + 33;
    const std::uintptr_t branchTarget = recordAddress ? tailAddress : continuation;
    *p++ = 0x9C;  // pushfd
    *p++ = 0x80; *p++ = 0x3D;  // cmp byte ptr [overrideAddress], 0
    const std::uint32_t override32 = static_cast<std::uint32_t>(overrideAddress);
    std::memcpy(p, &override32, 4); p += 4;
    *p++ = 0x00;
    *p++ = 0x74; *p++ = 0x0C;  // je original (21 - 9)
    *p++ = 0x9D;  // popfd
    *p++ = 0xFF; *p++ = 0x35;  // push dword ptr [colorAddress]
    const std::uint32_t color32 = static_cast<std::uint32_t>(colorAddress);
    std::memcpy(p, &color32, 4); p += 4;
    if (!EmitJmp(p, branchTarget)) return 0;
    *p++ = 0x9D;  // original: popfd
    *p++ = 0x68;  // push imm32
    std::memcpy(p, &originalColor, 4); p += 4;
    if (!EmitJmp(p, branchTarget)) return 0;
    if (!recordAddress) return static_cast<std::size_t>(p - stub);

    // Instrumentation tail. Entry: ESP=S-4, [S-4]=actual colour. PUSHAD and
    // PUSHFD save all GPR/EFLAGS; the call arguments are copied from the saved
    // stack/colour slots. POPFD/POPAD restore the caller state; the original
    // colour remains at S-4 and the tail jumps to the original continuation.
    *p++ = 0x60;  // pushad
    *p++ = 0x9C;  // pushfd
    *p++ = 0x68;  // push continuation (cdecl arg2)
    const std::uint32_t continuation32 = static_cast<std::uint32_t>(continuation);
    std::memcpy(p, &continuation32, 4); p += 4;
    *p++ = 0xFF; *p++ = 0x74; *p++ = 0x24; *p++ = 0x28;  // push [esp+0x28] (colour)
    unsigned char* call = p;
    *p++ = 0xE8;
    const std::int64_t callDelta = static_cast<std::int64_t>(recordAddress) -
        static_cast<std::int64_t>(reinterpret_cast<std::uintptr_t>(p) + 4);
    if (callDelta < -2147483648LL || callDelta > 2147483647LL) return 0;
    const std::int32_t callRel = static_cast<std::int32_t>(callDelta);
    std::memcpy(p, &callRel, 4); p += 4;
    (void)call;
    *p++ = 0x83; *p++ = 0xC4; *p++ = 0x08;  // add esp,8
    *p++ = 0x9D;  // popfd
    *p++ = 0x61;  // popad
    if (!EmitJmp(p, continuation)) return 0;
    return static_cast<std::size_t>(p - stub);
}

inline bool BuildColorStub(unsigned char* stub, std::uintptr_t continuation, std::uint32_t originalColor) {
    std::uintptr_t recordAddress = 0;
#ifdef QQT_NEWBIE_HEAD_PROBE
    recordAddress = reinterpret_cast<std::uintptr_t>(&RecordStubExecution);
#endif
    return BuildColorStubBytes(stub, continuation,
                               reinterpret_cast<std::uintptr_t>(&g_override),
                               reinterpret_cast<std::uintptr_t>(&g_color),
                               originalColor, recordAddress) != 0;
}

inline bool WriteColorJump(unsigned char* at, const unsigned char expected[5], unsigned char* stub) {
    if (std::memcmp(at, expected, 5) != 0) return false;
    const std::int64_t delta = static_cast<std::int64_t>(reinterpret_cast<std::uintptr_t>(stub)) -
        static_cast<std::int64_t>(reinterpret_cast<std::uintptr_t>(at) + 5);
    if (delta < -2147483648LL || delta > 2147483647LL) return false;
    DWORD oldProtect = 0;
    if (!VirtualProtect(at, 5, PAGE_EXECUTE_READWRITE, &oldProtect)) return false;
    at[0] = 0xE9;
    const std::int32_t rel = static_cast<std::int32_t>(delta);
    std::memcpy(at + 1, &rel, sizeof(rel));
    FlushInstructionCache(GetCurrentProcess(), at, 5);
    VirtualProtect(at, 5, oldProtect, &oldProtect);
    return true;
}

inline bool RestoreCodeBytes(unsigned char* at, const unsigned char original[5]) {
    DWORD oldProtect = 0;
    if (!VirtualProtect(at, 5, PAGE_EXECUTE_READWRITE, &oldProtect)) return false;
    std::memcpy(at, original, 5);
    FlushInstructionCache(GetCurrentProcess(), at, 5);
    VirtualProtect(at, 5, oldProtect, &oldProtect);
    return true;
}

inline bool IsJumpTo(const unsigned char* at, const unsigned char* stub) {
    if (at[0] != 0xE9) return false;
    std::int32_t rel = 0;
    std::memcpy(&rel, at + 1, sizeof(rel));
    return reinterpret_cast<const unsigned char*>(reinterpret_cast<std::intptr_t>(at) + 5 + rel) == stub;
}

// Transactional two-site install used by the production path and by the
// standalone fixture. It never reports success from a bool alone: both live
// bytes are checked after writing. If the second site fails, the first site is
// restored. cleanRestore is false only when even that rollback failed (the
// caller must then retain the cave memory rather than free live code).
inline bool InstallTwoColorJumps(unsigned char* greenSite, unsigned char* yellowSite,
                                 const unsigned char greenExpected[5],
                                 const unsigned char yellowExpected[5],
                                 unsigned char* greenStub, unsigned char* yellowStub,
                                 bool& cleanRestore) {
    cleanRestore = true;
    if (std::memcmp(greenSite, greenExpected, 5) != 0 ||
        std::memcmp(yellowSite, yellowExpected, 5) != 0) {
        return false;
    }
    if (!WriteColorJump(greenSite, greenExpected, greenStub)) return false;
    if (!WriteColorJump(yellowSite, yellowExpected, yellowStub)) {
        cleanRestore = RestoreCodeBytes(greenSite, greenExpected);
        return false;
    }
    if (!IsJumpTo(greenSite, greenStub) || !IsJumpTo(yellowSite, yellowStub)) {
        const bool restoredGreen = RestoreCodeBytes(greenSite, greenExpected);
        const bool restoredYellow = RestoreCodeBytes(yellowSite, yellowExpected);
        cleanRestore = restoredGreen && restoredYellow;
        return false;
    }
    return true;
}

inline bool ColorPatchIsInstalled() {
    // During installation the flag is deliberately set only after this live
    // byte verification. Requiring it here made every install roll back.
    if (!colorPage || !colorGreenStub || !colorYellowStub) return false;
    return IsJumpTo(reinterpret_cast<const unsigned char*>(0x5d30e2), colorGreenStub) &&
           IsJumpTo(reinterpret_cast<const unsigned char*>(0x5d30f8), colorYellowStub);
}

inline bool InstallColorPatch() {
    if (colorPatchInstalled) return ColorPatchIsInstalled();
    static const unsigned char greenPush[5] = {0x68, 0x00, 0xFF, 0x00, 0xFF};
    static const unsigned char yellowPush[5] = {0x68, 0x00, 0xFF, 0xFF, 0xFF};
    auto* greenSite = reinterpret_cast<unsigned char*>(0x5d30e2);
    auto* yellowSite = reinterpret_cast<unsigned char*>(0x5d30f8);
    if (std::memcmp(greenSite, greenPush, 5) != 0 || std::memcmp(yellowSite, yellowPush, 5) != 0) return false;

    void* page = VirtualAlloc(reinterpret_cast<void*>(0x5D000000), 0x1000,
                              MEM_COMMIT | MEM_RESERVE, PAGE_EXECUTE_READWRITE);
    if (!page) page = VirtualAlloc(nullptr, 0x1000, MEM_COMMIT | MEM_RESERVE, PAGE_EXECUTE_READWRITE);
    if (!page) return false;
    auto* greenStub = static_cast<unsigned char*>(page);
    auto* yellowStub = greenStub + 0x40;
    const std::uintptr_t greenBack = reinterpret_cast<std::uintptr_t>(greenSite) + 5;
    const std::uintptr_t yellowBack = reinterpret_cast<std::uintptr_t>(yellowSite) + 5;
    if (!BuildColorStub(greenStub, greenBack, 0xFF00FF00u) ||
        !BuildColorStub(yellowStub, yellowBack, 0xFFFFFF00u)) {
        VirtualFree(page, 0, MEM_RELEASE);
        return false;
    }
    bool cleanRestore = true;
    if (!InstallTwoColorJumps(greenSite, yellowSite, greenPush, yellowPush, greenStub, yellowStub, cleanRestore)) {
        if (cleanRestore) VirtualFree(page, 0, MEM_RELEASE);
        return false;
    }
    colorPage = static_cast<unsigned char*>(page);
    colorGreenStub = greenStub;
    colorYellowStub = yellowStub;
    if (!ColorPatchIsInstalled()) {
        const bool restoredGreen = RestoreCodeBytes(greenSite, greenPush);
        const bool restoredYellow = RestoreCodeBytes(yellowSite, yellowPush);
        if (restoredGreen && restoredYellow) VirtualFree(page, 0, MEM_RELEASE);
        colorPage = nullptr;
        colorGreenStub = nullptr;
        colorYellowStub = nullptr;
        return false;
    }
    colorPatchInstalled = true;
    return true;
}
#ifdef QQT_NEWBIE_HEAD_PROBE
inline std::string StubStatsJSON() {
    char buffer[768]{};
    const unsigned long long executions = g_stubExecutions.load(std::memory_order_relaxed);
    const int samples = g_stubSampleCount.load(std::memory_order_relaxed);
    std::snprintf(buffer, sizeof(buffer),
        "{\"patchInstalled\":%s,\"executions\":%llu,\"lastColor\":\"%08x\",\"lastContinuation\":\"%08x\",\"samples\":[",
        ColorPatchIsInstalled() ? "true" : "false", executions,
        g_stubLastColor.load(std::memory_order_relaxed),
        g_stubLastContinuation.load(std::memory_order_relaxed));
    std::string out(buffer);
    for (int i = 0; i < samples && i < static_cast<int>(sizeof(g_stubSamples) / sizeof(g_stubSamples[0])); ++i) {
        char item[64]{};
        std::snprintf(item, sizeof(item), "%s{\"color\":\"%08x\",\"continuation\":\"%08x\"}",
                      i ? "," : "", g_stubSamples[i].color, g_stubSamples[i].continuation);
        out += item;
    }
    out += "],\"actors\":[";
    for (int i = 0; i < colorSeenCount; ++i) {
        char item[160]{};
        std::snprintf(item, sizeof(item), "%s{\"id\":%u,\"uin\":%u,\"caller\":\"%08x\",\"color\":\"%08x\",\"override\":%u}",
            i ? "," : "", colorSeen[i].id, colorSeen[i].uin,
            static_cast<unsigned>(colorSeen[i].caller), colorSeen[i].color, colorSeen[i].override);
        out += item;
    }
    out += "]}";
    return out;
}
#endif
}  // namespace QqtNewbieHeadNameProbe
