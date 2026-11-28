// Offline tests for the practice checkpoint foundation. No game process, no
// client memory and no account data are touched: the adapter below is a fake
// model, so passing tests prove encoding/validation/transaction logic only.
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>

#include <cassert>
#include <cstdio>
#include <cwchar>

#include "practice_checkpoint.h"

using namespace qqt_practice_checkpoint;

namespace {

Record sample() {
    Record record;
    record.anchor.mapId = 101;
    record.anchor.level = 20;
    record.anchor.rule = 1;
    record.anchor.sessionId = makeSessionId(0x1234abcd, 7, 900);
    record.anchor.epoch = 7;
    record.anchor.gameTick = 250000;
    record.anchor.playerHandle = 0x0a1b2c3d;
    record.anchor.savedAtUnix = 1'700'000'000;
    record.player.id = 101;
    record.player.hitPoints = 180;
    record.player.maxHitPoints = 200;
    record.player.alive = 1;
    record.player.team = 1;
    record.player.x = 640.5f;
    record.player.y = 480.25f;
    record.player.vx = 1.5f;
    record.player.vy = -2.0f;
    return record;
}

bool reEncode(const Record& record, unsigned char (&bytes)[kFileBytes]) {
    std::memset(bytes, 0, kFileBytes);
    return encode(record, bytes) == Refusal::Ok;
}

void expectDecode(const unsigned char* bytes, unsigned size, Refusal expected) {
    Record record;
    const Refusal actual = decode(bytes, size, record);
    if (actual != expected) {
        std::printf("decode mismatch: expected %s got %s\n", describe(expected), describe(actual));
        assert(false);
    }
}

void testRoundTrip() {
    static_assert(sizeof(void*) == 4, "verify the x86 client bridge");
    static_assert(kFileBytes == 128, "the v1 record is a fixed 128 bytes");
    assert(sizeof(Record) <= 64);
    const Record record = sample();
    unsigned char bytes[kFileBytes];
    assert(reEncode(record, bytes));
    assert(bytes[0] == 'P' && bytes[1] == 'Q' && bytes[2] == 'C' && bytes[3] == 'P');
    Record decoded;
    assert(decode(bytes, kFileBytes, decoded) == Refusal::Ok);
    assert(decoded.anchor.mapId == 101 && decoded.anchor.level == 20 && decoded.anchor.rule == 1);
    assert(decoded.anchor.sessionId == record.anchor.sessionId);
    assert(decoded.anchor.playerHandle == record.anchor.playerHandle);
    assert(decoded.anchor.savedAtUnix == record.anchor.savedAtUnix);
    assert(decoded.player.id == 101 && decoded.player.hitPoints == 180);
    assert(decoded.player.x == 640.5f && decoded.player.vy == -2.0f);
    unsigned char again[kFileBytes];
    assert(reEncode(record, again));
    assert(!std::memcmp(bytes, again, kFileBytes));
}

void testDecodeFailures() {
    const Record record = sample();
    unsigned char bytes[kFileBytes], copy[kFileBytes];
    assert(reEncode(record, bytes));
    expectDecode(bytes, 0, Refusal::BadSize);
    expectDecode(bytes, 3, Refusal::BadSize);
    expectDecode(bytes, kFileBytes - 1, Refusal::BadSize);
    expectDecode(bytes, kFileBytes + 1, Refusal::BadSize);
    std::memcpy(copy, bytes, kFileBytes);
    copy[0] = 'X';
    expectDecode(copy, kFileBytes, Refusal::BadMagic);
    std::memcpy(copy, bytes, kFileBytes);
    copy[4] = 2;
    expectDecode(copy, kFileBytes, Refusal::BadVersion);
    std::memcpy(copy, bytes, kFileBytes);
    copy[6] = 64;
    expectDecode(copy, kFileBytes, Refusal::BadSize);
    std::memcpy(copy, bytes, kFileBytes);
    copy[100] = 1;
    expectDecode(copy, kFileBytes, Refusal::BadPadding);
    std::memcpy(copy, bytes, kFileBytes);
    copy[56] ^= 0x01;
    expectDecode(copy, kFileBytes, Refusal::BadCrc);
    Record bad = record;
    bad.player.hitPoints = 300;
    std::memset(copy, 0, kFileBytes);
    assert(encode(bad, copy) == Refusal::BadRecord);
    bad = record;
    bad.player.alive = 0;
    assert(encode(bad, copy) == Refusal::BadRecord);
    bad = record;
    bad.player.id = 20000;
    assert(encode(bad, copy) == Refusal::BadRecord);
    bad = record;
    bad.anchor.level = 0;
    assert(encode(bad, copy) == Refusal::BadRecord);
    bad = record;
    bad.anchor.rule = 9;
    assert(encode(bad, copy) == Refusal::BadRecord);
    bad = record;
    bad.anchor.mapId = 0;
    assert(encode(bad, copy) == Refusal::BadRecord);
    bad = record;
    bad.anchor.sessionId = 0;
    assert(encode(bad, copy) == Refusal::BadRecord);
    bad = record;
    bad.player.x = 1e30f;
    assert(encode(bad, copy) == Refusal::BadRecord);
    bad = record;
    bad.player.vx = 1e9f;
    assert(encode(bad, copy) == Refusal::BadRecord);
    bad = record;
    bad.player.x = 0.0f / 0.0f;
    assert(encode(bad, copy) == Refusal::BadRecord);
    bad = record;
    bad.player.team = 5;
    assert(encode(bad, copy) == Refusal::BadRecord);
    for (unsigned size = 0; size < kFileBytes; ++size) {
        Record ignored;
        assert(decode(bytes, size, ignored) != Refusal::Ok);
    }
}

void testIdentity() {
    const RestorePolicy policy;
    const uint32_t now = 1'700'000'100;
    const Record saved = sample();
    Record live = saved;
    live.player.hitPoints = 40;
    assert(checkIdentity(saved, live, policy, now) == Refusal::Ok);
    struct Case { Refusal expected; void (*mutate)(Record&); };
    const Case cases[] = {
        {Refusal::ForeignSession, [](Record& r) { r.anchor.sessionId ^= 1; }},
        {Refusal::ForeignEpoch, [](Record& r) { r.anchor.epoch += 1; }},
        {Refusal::PlayerChanged, [](Record& r) { r.anchor.playerHandle += 4; }},
        {Refusal::PlayerIdChanged, [](Record& r) { r.player.id += 1; }},
        {Refusal::ForeignMap, [](Record& r) { r.anchor.mapId += 1; }},
        {Refusal::ForeignLevel, [](Record& r) { r.anchor.level += 1; }},
        {Refusal::ForeignRule, [](Record& r) { r.anchor.rule = (r.anchor.rule == 1) ? 3 : 1; }},
    };
    for (const auto& item : cases) {
        Record mutated = saved;
        item.mutate(mutated);
        assert(checkIdentity(mutated, live, policy, now) == item.expected);
    }
    Record stale = saved;
    stale.anchor.gameTick += 10;
    assert(checkIdentity(stale, live, policy, now) == Refusal::StaleTick);
    Record old = saved;
    old.anchor.gameTick = 1000;
    Record liveOld = live;
    liveOld.anchor.gameTick = 1000 + policy.maxTickAge + 1;
    assert(checkIdentity(old, liveOld, policy, now) == Refusal::Expired);
    Record expired = saved;
    expired.anchor.savedAtUnix = now - policy.maxAgeSeconds - 1;
    assert(checkIdentity(expired, live, policy, now) == Refusal::Expired);
    Record future = saved;
    future.anchor.savedAtUnix = now + 61;
    assert(checkIdentity(future, live, policy, now) == Refusal::ClockSkew);
    Record deadSaved = saved;
    deadSaved.player.alive = 0;
    deadSaved.player.hitPoints = 0;
    assert(checkIdentity(deadSaved, live, policy, now) == Refusal::UnsupportedState);
    Record deadLive = live;
    deadLive.player.alive = 0;
    assert(checkIdentity(saved, deadLive, policy, now) == Refusal::PlayerDead);
}

// The fake can fail in ways a real engine adapter is allowed to fail: after a
// partial write, without writing, after claiming success, or with a read that
// stops working. It exists so the transaction rules are exercised, not to
// model the real client.
struct Fake {
    Record live;
    unsigned captures = 0, applies = 0, validates = 0;
    bool captureOk = true, validateOk = true;
    int failCaptureAt = -1;     // capture call index that fails
    int failAt = -1;            // apply call index that refuses without writing
    int writeThenFailAt = -1;   // apply call index that writes, then refuses
    int noOpAt = -1;            // apply call index that claims success, no write
    int corruptAt = -1;         // apply call index that lands a wrong value
    int corruptRollbackAt = -1; // apply call index that lands a partial value
};

bool fakeCapture(void* context, Record& out) {
    auto& fake = *static_cast<Fake*>(context);
    const unsigned index = fake.captures++;
    if (!fake.captureOk || static_cast<int>(index) == fake.failCaptureAt) return false;
    out = fake.live;
    return true;
}

bool fakeValidate(void* context, const Record& saved) {
    auto& fake = *static_cast<Fake*>(context);
    ++fake.validates;
    return fake.validateOk && saved.anchor.playerHandle == fake.live.anchor.playerHandle;
}

bool fakeApply(void* context, const PlayerState& player) {
    auto& fake = *static_cast<Fake*>(context);
    const unsigned index = fake.applies++;
    fake.live.anchor.playerHandle = fake.live.anchor.playerHandle;
    if (static_cast<int>(index) == fake.failAt) return false;
    if (static_cast<int>(index) == fake.noOpAt) return true;
    if (static_cast<int>(index) == fake.writeThenFailAt) {
        fake.live.player = player;
        fake.live.player.hitPoints = 1;  // a half-applied write
        return false;
    }
    fake.live.player = player;
    if (static_cast<int>(index) == fake.corruptAt) fake.live.player.x += 1.0f;
    if (static_cast<int>(index) == fake.corruptRollbackAt) fake.live.player.hitPoints ^= 1;
    return true;
}

Adapter fakeAdapter(Fake& fake) {
    Adapter adapter;
    adapter.context = &fake;
    adapter.capture = &fakeCapture;
    adapter.validate = &fakeValidate;
    adapter.applyPlayer = &fakeApply;
    return adapter;
}

void testRestore() {
    const RestorePolicy policy;
    const uint32_t now = 1'700'000'100;
    const Record saved = sample();
    {
        Fake unchanged;
        unchanged.live = saved;
        unchanged.live.anchor.gameTick += 1;
        RestoreReport report;
        assert(restore(saved, fakeAdapter(unchanged), policy, now, report) == Refusal::Ok);
        assert(report.verified && !report.applied && !report.stateMayBeDirty);
        assert(unchanged.applies == 1);
    }
    {
        Fake fake;
        fake.live = saved;
        fake.live.player.hitPoints = 12;
        fake.live.player.x = 0;
        Adapter adapter = fakeAdapter(fake);
        RestoreReport report;
        assert(restore(saved, adapter, policy, now, report) == Refusal::Ok);
        assert(report.applied && report.confirmed && report.verified && !report.stateMayBeDirty);
        assert(fake.live.player.hitPoints == 180 && fake.live.player.x == 640.5f);
        assert(fake.captures == 2 && fake.applies == 1 && fake.validates == 1);
    }
    {
        // Preflight refusal writes nothing and does not even try.
        Fake fake;
        fake.live = saved;
        fake.validateOk = false;
        Adapter adapter = fakeAdapter(fake);
        RestoreReport report;
        const PlayerState before = fake.live.player;
        assert(restore(saved, adapter, policy, now, report) == Refusal::TargetRejected);
        assert(fake.applies == 0 && fake.captures == 1);
        assert(!std::memcmp(&before, &fake.live.player, sizeof(before)));
    }
    {
        // Foreign scene never reaches the write path.
        Fake fake;
        fake.live = saved;
        fake.live.anchor.sessionId ^= 1;
        Adapter adapter = fakeAdapter(fake);
        RestoreReport report;
        assert(restore(saved, adapter, policy, now, report) == Refusal::ForeignSession);
        assert(fake.applies == 0 && fake.validates == 0);
    }
    {
        // A refusal that did not write anything is clean and not rolled back.
        Fake fake;
        fake.live = saved;
        fake.live.player.hitPoints = 55;
        fake.failAt = 0;
        Adapter adapter = fakeAdapter(fake);
        RestoreReport report;
        assert(restore(saved, adapter, policy, now, report) == Refusal::ApplyRefused);
        assert(!report.applied && !report.rolledBack && !report.stateMayBeDirty);
        assert(fake.live.player.hitPoints == 55 && fake.applies == 1);
    }
    {
        // The adapter writes half the values and then refuses: the partial write
        // must be detected, rolled back and the rollback verified.
        Fake fake;
        fake.live = saved;
        fake.live.player.hitPoints = 55;
        fake.live.player.y = 12.0f;
        const PlayerState before = fake.live.player;
        fake.writeThenFailAt = 0;
        Adapter adapter = fakeAdapter(fake);
        RestoreReport report;
        assert(restore(saved, adapter, policy, now, report) == Refusal::ApplyRefused);
        assert(report.applied && report.confirmed && report.rolledBack);
        assert(!report.verified && !report.stateMayBeDirty);
        assert(fake.applies == 2);
        assert(!std::memcmp(&before, &fake.live.player, sizeof(before)));
    }
    {
        // Success reported, wrong value landed: rollback and report mismatch.
        Fake fake;
        fake.live = saved;
        fake.live.player.hitPoints = 33;
        fake.live.player.y = 90.0f;
        const PlayerState before = fake.live.player;
        fake.corruptAt = 0;
        Adapter adapter = fakeAdapter(fake);
        RestoreReport report;
        assert(restore(saved, adapter, policy, now, report) == Refusal::VerifyMismatch);
        assert(report.applied && report.rolledBack && !report.stateMayBeDirty);
        assert(!std::memcmp(&before, &fake.live.player, sizeof(before)));
    }
    {
        // Cannot read the object after writing: still attempt rollback, and say
        // the state is confirmed restored but the outcome was never readable.
        Fake fake;
        fake.live = saved;
        fake.live.player.hitPoints = 33;
        const PlayerState before = fake.live.player;
        fake.failCaptureAt = 1;
        Adapter adapter = fakeAdapter(fake);
        RestoreReport report;
        assert(restore(saved, adapter, policy, now, report) == Refusal::StateUnconfirmed);
        assert(report.applied && !report.confirmed && report.rolledBack && !report.stateMayBeDirty);
        assert(fake.applies == 2);
        assert(!std::memcmp(&before, &fake.live.player, sizeof(before)));
    }
    {
        // Apply claims success without writing: not a restore, and nothing to
        // roll back because the object is unchanged.
        Fake fake;
        fake.live = saved;
        fake.live.player.hitPoints = 33;
        fake.noOpAt = 0;
        Adapter adapter = fakeAdapter(fake);
        RestoreReport report;
        assert(restore(saved, adapter, policy, now, report) == Refusal::VerifyMismatch);
        assert(!report.applied && !report.rolledBack && fake.live.player.hitPoints == 33);
    }
    {
        // The rollback itself lands a wrong value: a true return is not proof.
        Fake fake;
        fake.live = saved;
        fake.live.player.y = 90.0f;
        fake.corruptAt = 0;
        fake.corruptRollbackAt = 1;
        Adapter adapter = fakeAdapter(fake);
        RestoreReport report;
        assert(restore(saved, adapter, policy, now, report) == Refusal::RollbackFailed);
        assert(report.applied && !report.rolledBack && report.stateMayBeDirty);
    }
    {
        Adapter adapter;
        RestoreReport report;
        assert(restore(saved, adapter, policy, now, report) == Refusal::AdapterIncomplete);
    }
}

void testConfig() {
    Config config;
    assert(config.saveVk == 0x74 && config.restoreVk == 0x78);
    assert(!config.autoSelfTest && !config.probe && config.enabled && config.slot == 1);
    assert(validateConfig(config) == Refusal::Ok);
    uint32_t vk = 0;
    assert(parseHotkey("F5", vk) && vk == 0x74);
    assert(parseHotkey("f9", vk) && vk == 0x78);
    assert(parseHotkey("0x78", vk) && vk == 0x78);
    assert(parseHotkey("SPACE", vk) && vk == 0x20);
    assert(parseHotkey("A", vk) && vk == 'A');
    assert(!parseHotkey("F25", vk));
    assert(!parseHotkey("F0", vk));
    assert(!parseHotkey("", vk));
    assert(!parseHotkey(nullptr, vk));
    assert(!parseHotkey("Ctrl+F9", vk));
    assert(!parseHotkey("0x0", vk));
    Config clash = config;
    clash.restoreVk = clash.saveVk;
    assert(validateConfig(clash) == Refusal::HotkeyConflict);
    Config off = config;
    off.enabled = false;
    assert(validateConfig(off) == Refusal::ConfigDisabled);
    Config slot = config;
    slot.slot = 0;
    assert(validateConfig(slot) == Refusal::SlotInvalid);
    slot.slot = 10;
    assert(validateConfig(slot) == Refusal::SlotInvalid);
    wchar_t name[32];
    assert(composeSlotName(3, name) && !std::wcscmp(name, L"practice-slot3.qcpt"));
    assert(!composeSlotName(0, name) && !composeSlotName(10, name));
}

void testPathPolicy() {
    wchar_t root[kMaxPath], resolved[kMaxPath], candidate[kMaxPath];
    const DWORD length = GetModuleFileNameW(nullptr, root, kMaxPath);
    assert(length && length < kMaxPath);
    wchar_t* slash = std::wcsrchr(root, L'\\');
    assert(slash && slash > root);
    *slash = 0;
    assert(resolveSaveRoot(root, resolved));
    // A fresh subdirectory under the confirmed root is allowed and created.
    assert(std::swprintf(candidate, kMaxPath, L"%ls\\practice-saves", root) > 0);
    assert(resolveSaveRoot(candidate, resolved));
    // Escaping the root or pointing at a volume root is refused.
    assert(std::swprintf(candidate, kMaxPath, L"%ls\\..\\escape", root) > 0);
    assert(!resolveSaveRoot(candidate, resolved));
    assert(!resolveSaveRoot(L"relative\\dir", resolved));
    assert(!resolveSaveRoot(L"", resolved));
    assert(!resolveSaveRoot(nullptr, resolved));
    assert(!resolveSaveRoot(L"C:\\", resolved));
}

struct TestOps {
    FileOps ops;
    unsigned creates = 0, writes = 0, flushes = 0, closes = 0, replaces = 0, deletes = 0;
    bool failCreate = false, failWrite = false, failFlush = false, failClose = false, failReplace = false;
    wchar_t lastCreated[kMaxPath] = {};
    wchar_t lastDeleted[kMaxPath] = {};
};

void testOps(TestOps& state) {
    state.ops.context = &state;
    state.ops.createExclusive = [](void* context, const wchar_t* path) -> void* {
        auto& self = *static_cast<TestOps*>(context);
        ++self.creates;
        std::wcsncpy(self.lastCreated, path, kMaxPath - 1);
        if (self.failCreate) return nullptr;
        HANDLE file = CreateFileW(path, GENERIC_WRITE, 0, nullptr, CREATE_NEW,
                                  FILE_ATTRIBUTE_NORMAL, nullptr);
        return file == INVALID_HANDLE_VALUE ? nullptr : file;
    };
    state.ops.writeAll = [](void* context, void* handle, const void* data, unsigned size) {
        auto& self = *static_cast<TestOps*>(context);
        ++self.writes;
        if (self.failWrite) return false;
        FileOps real;
        assert(defaultFileOps(real));
        return real.writeAll(nullptr, handle, data, size);
    };
    state.ops.flush = [](void* context, void* handle) {
        auto& self = *static_cast<TestOps*>(context);
        ++self.flushes;
        if (self.failFlush) return false;
        FileOps real;
        assert(defaultFileOps(real));
        return real.flush(nullptr, handle);
    };
    state.ops.close = [](void* context, void* handle) {
        auto& self = *static_cast<TestOps*>(context);
        ++self.closes;
        FileOps real;
        assert(defaultFileOps(real));
        const bool closed = real.close(nullptr, handle);
        return self.failClose ? false : closed;
    };
    state.ops.replaceFile = [](void* context, const wchar_t* source, const wchar_t* target) {
        auto& self = *static_cast<TestOps*>(context);
        ++self.replaces;
        if (self.failReplace) return false;
        FileOps real;
        assert(defaultFileOps(real));
        return real.replaceFile(nullptr, source, target);
    };
    state.ops.deleteFile = [](void* context, const wchar_t* path) {
        auto& self = *static_cast<TestOps*>(context);
        ++self.deletes;
        std::wcsncpy(self.lastDeleted, path, kMaxPath - 1);
        return DeleteFileW(path) != FALSE;
    };
    FileOps real;
    assert(defaultFileOps(real));
    state.ops.readFile = real.readFile;
}

bool fileExists(const wchar_t* path) {
    return GetFileAttributesW(path) != INVALID_FILE_ATTRIBUTES;
}

void testStore() {
    wchar_t root[kMaxPath];
    DWORD length = GetModuleFileNameW(nullptr, root, kMaxPath);
    assert(length && length < kMaxPath);
    wchar_t* slash = std::wcsrchr(root, L'\\');
    assert(slash);
    *slash = 0;
    wchar_t directory[kMaxPath], target[kMaxPath];
    assert(std::swprintf(directory, kMaxPath, L"%ls\\checkpoint-store-test", root) > 0);
    assert(std::swprintf(target, kMaxPath, L"%ls\\practice-slot1.qcpt", directory) > 0);
    DeleteFileW(target);
    RemoveDirectoryW(directory);
    FileOps ops;
    assert(defaultFileOps(ops));

    const Record first = sample();
    assert(store(ops, directory, L"practice-slot1.qcpt", first) == Refusal::Ok);
    assert(fileExists(target));
    Record loaded;
    assert(load(ops, directory, L"practice-slot1.qcpt", loaded) == Refusal::Ok);
    assert(loaded.player.hitPoints == first.player.hitPoints);
    assert(loaded.anchor.sessionId == first.anchor.sessionId);

    // Every store uses its own temporary name: two saves of one slot cannot
    // share a file, and no temporary file is left behind.
    TestOps a, b;
    testOps(a);
    testOps(b);
    Record second = first;
    second.player.hitPoints = 77;
    assert(store(a.ops, directory, L"practice-slot1.qcpt", first) == Refusal::Ok);
    assert(store(b.ops, directory, L"practice-slot1.qcpt", second) == Refusal::Ok);
    assert(std::wcscmp(a.lastCreated, b.lastCreated) != 0);
    assert(!std::wcsstr(a.lastCreated, L"practice-slot1.qcpt.0."));
    assert(load(ops, directory, L"practice-slot1.qcpt", loaded) == Refusal::Ok);
    assert(loaded.player.hitPoints == 77);
    const wchar_t* tail = std::wcsrchr(a.lastCreated, L'\\');
    assert(tail && !fileExists(a.lastCreated));

    // Each failure stage keeps the slot and removes only this call's temporary.
    for (int stage = 0; stage < 4; ++stage) {
        TestOps failing;
        testOps(failing);
        if (stage == 0) failing.failWrite = true;
        if (stage == 1) failing.failFlush = true;
        if (stage == 2) failing.failClose = true;
        if (stage == 3) failing.failReplace = true;
        Record third = second;
        third.player.hitPoints = 5;
        assert(store(failing.ops, directory, L"practice-slot1.qcpt", third) == Refusal::IoError);
        assert(!fileExists(failing.lastCreated));
        assert(load(ops, directory, L"practice-slot1.qcpt", loaded) == Refusal::Ok);
        assert(loaded.player.hitPoints == 77);
    }

    // A temporary file this call did not create must never be deleted.
    wchar_t foreign[kMaxPath];
    assert(std::swprintf(foreign, kMaxPath, L"%ls\\practice-slot1.qcpt.99999.1.tmp", directory) > 0);
    HANDLE file = CreateFileW(foreign, GENERIC_WRITE, 0, nullptr, CREATE_ALWAYS,
                              FILE_ATTRIBUTE_NORMAL, nullptr);
    assert(file != INVALID_HANDLE_VALUE);
    CloseHandle(file);
    TestOps failing;
    testOps(failing);
    failing.failWrite = true;
    Record third = second;
    third.player.hitPoints = 6;
    assert(store(failing.ops, directory, L"practice-slot1.qcpt", third) == Refusal::IoError);
    assert(fileExists(foreign));
    DeleteFileW(foreign);

    // A create failure is reported without touching anything.
    TestOps blocked;
    testOps(blocked);
    blocked.failCreate = true;
    assert(store(blocked.ops, directory, L"practice-slot1.qcpt", third) == Refusal::IoError);
    assert(blocked.deletes == 0);

    // Name and root policy rejections never touch the file system.
    assert(store(ops, directory, L"practice-slot1.sav", first) == Refusal::BadName);
    assert(store(ops, directory, L"../practice-slot1.qcpt", first) == Refusal::BadName);
    assert(store(ops, directory, L"practice-slot1.qcpt\\x", first) == Refusal::BadName);
    assert(store(ops, directory, L"", first) == Refusal::BadName);
    assert(store(ops, L"relative", L"practice-slot1.qcpt", first) == Refusal::PathRefused);
    assert(store(ops, L"C:\\", L"practice-slot1.qcpt", first) == Refusal::PathRefused);

    // Missing and truncated files fail closed.
    Record missing;
    assert(load(ops, directory, L"practice-slot2.qcpt", missing) == Refusal::IoError);
    const wchar_t brokenPath[] = L"practice-slot4.qcpt";
    wchar_t broken[kMaxPath];
    assert(std::swprintf(broken, kMaxPath, L"%ls\\%ls", directory, brokenPath) > 0);
    file = CreateFileW(broken, GENERIC_WRITE, 0, nullptr, CREATE_ALWAYS,
                       FILE_ATTRIBUTE_NORMAL, nullptr);
    assert(file != INVALID_HANDLE_VALUE);
    unsigned char full[kFileBytes];
    assert(reEncode(first, full));
    DWORD written = 0;
    assert(WriteFile(file, full, 64, &written, nullptr) && written == 64);
    CloseHandle(file);
    assert(load(ops, directory, brokenPath, missing) == Refusal::BadSize);
    unsigned char wrong[64] = {};
    assert(storeBytes(ops, directory, L"practice-slot5.qcpt", wrong, sizeof(wrong)) == Refusal::BadSize);

    DeleteFileW(target);
    DeleteFileW(broken);
    RemoveDirectoryW(directory);
}

}  // namespace

int wmain() {
    testRoundTrip();
    testDecodeFailures();
    testIdentity();
    testRestore();
    testConfig();
    testPathPolicy();
    testStore();
    std::printf("practice checkpoint tests passed\n");
    return 0;
}
