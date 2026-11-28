// Owned x86 adapter fixture: real journal capture/walker/replay driver with
// a typed fake native Poll/tick. This is not a live-game acceptance test.
#define main legacyJournalTests
#define QQT_CHECKPOINT_OWNED_FIXTURE_LAYER 0x28006a78u
#define QQT_CHECKPOINT_OWNED_FIXTURE_POLL 0x29004c52u
#include "practice_checkpoint_journal_test.cpp"
#undef main

static std::vector<uint8_t> fixtureGame(0x6000), fixturePlayer(0x1000);
static uint64_t fixtureGeneration = 11;
static uint64_t fixtureHash = 0;
static uint32_t fixtureMask = 0, fixturePresses = 0;
static unsigned fixturePolls = 0, fixtureTicks = 0, fixtureControls = 0;
static bool fixtureModelFlamePolicy = false;
static bool fixtureModelPseudoTiming = false;
static uint64_t fixtureIdentity() { return fixtureGeneration; }
static void* fixtureActiveGame() { return fixtureGame.data(); }
static void fixtureControl(unsigned option, uint32_t value) {
    if (option == 11) {
        assert(value <= 1);
        setLegacyPracticeRules(value != 0);
        ++fixtureControls;
        return;
    }
    if (option == 10) {
        assert(value <= 1);
        setLegacyPseudoTiming(value != 0);
        ++fixtureControls;
        return;
    }
    if (option == 9) {
        assert(value <= 1);
        setLegacyFlameWindow(value != 0);
        ++fixtureControls;
        return; // policy is not an additional runtime-hash field
    }
    fixtureHash = hashValue(hashValue(fixtureHash, option), value);
    ++fixtureControls;
}
static void __fastcall fixturePoll(void*, void*) {
    assert(g_supplyInputValid);
    fixtureMask = g_supplyInputMask;
    fixturePresses = g_supplySpacePresses;
    g_supplyInputValid = false;
    fixtureHash = hashValue(fixtureHash, uint32_t(0x504f4c4c));
    ++fixturePolls;
}
static void fixtureTick(void* game, int elapsed) {
    fixtureHash = hashValue(hashValue(hashValue(fixtureHash, elapsed), fixtureMask), fixturePresses);
    // A deterministic stand-in for the native expiry field affected by the
    // callback. The actual engine/lifetime hooks still need native QA.
    if (fixtureModelFlamePolicy)
        fixtureHash = hashValue(fixtureHash, uint32_t(legacyFlameWindow() ? 520 : 502));
    if (fixtureModelPseudoTiming) {
        fixtureHash = hashValue(fixtureHash, uint32_t(legacyPseudoTiming() ? 520 : 540));
        fixtureHash = hashValue(fixtureHash, uint32_t(legacyPseudoTiming() ? 100 : 65));
    }
    writeU32(fieldPtr(game, kOffClock), readU32(fieldPtr(game, kOffClock)) + elapsed);
    ++fixtureTicks;
}
static void installOwnedFixture() {
    void* mapping = VirtualAlloc(reinterpret_cast<void*>(0x28000000), 0x70000,
        MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE);
    if (!mapping) {
        MEMORY_BASIC_INFORMATION info{};
        VirtualQuery(reinterpret_cast<void*>(0x28000000), &info, sizeof(info));
        std::fprintf(stderr, "owned mapping failure error=%lu base=%p alloc=%p size=%lu state=%lx type=%lx\n",
            GetLastError(), info.BaseAddress, info.AllocationBase, info.RegionSize, info.State, info.Type);
    }
    assert(mapping == reinterpret_cast<void*>(0x28000000));
    assert(VirtualAlloc(reinterpret_cast<void*>(0x29000000), 0x10000,
        MEM_RESERVE | MEM_COMMIT, PAGE_EXECUTE_READWRITE) == reinterpret_cast<void*>(0x29000000));
    uint8_t jump[5] = {0xe9};
    const uint32_t relative = static_cast<uint32_t>(reinterpret_cast<uintptr_t>(&fixturePoll) - kFnInputPoll - 5);
    std::memcpy(jump + 1, &relative, 4);
    std::memcpy(reinterpret_cast<void*>(kFnInputPoll), jump, sizeof(jump));
    void* game = fixtureGame.data();
    std::memcpy(layerBytes() + kOffGame, &game, sizeof(game));
    writeU32(layerBytes() + kOffMode, 1);
    layerBytes()[kOffPractice] = 1;
    writeU32(fieldPtr(game, kOffState), 1);
    void* player = fixturePlayer.data();
    std::memcpy(fieldPtr(game, kOffPlayer), &player, sizeof(player));
    const uint16_t playerId = 1;
    std::memcpy(fieldPtr(player, 0x328), &playerId, sizeof(playerId));
    bindIdentity({&fixtureIdentity, &fixtureActiveGame});
    RuntimeCallbacks callbacks;
    callbacks.control = &fixtureControl;
    callbacks.tick = &fixtureTick;
    bindRuntime(callbacks);
}

static Package captureFixture(unsigned hz, bool controls, bool zeroTail, uint64_t& hash) {
    fixtureModelFlamePolicy = false;
    fixtureModelPseudoTiming = false;
    Package p = validPackage();
    p.entries.clear(); p.savedTick = 1000;
    resetJournal(0, p.seed);
    g_needInitialHash = false;
    fixtureHash = 0x123456789abcdef0ull;
    fixturePolls = fixtureTicks = fixtureControls = 0;
    void* game = fixtureGame.data();
    writeU32(fieldPtr(game, kOffClock), 0);
    for (unsigned i = 0; i < hz + (zeroTail ? 2u : 0u); ++i) {
        const uint32_t tick = readU32(fieldPtr(game, kOffClock));
        const unsigned delta = i < hz ? ((i + 1) * 1000u / hz - i * 1000u / hz) : 0;
        if (controls && i == 64) { recordControl(game, 6, 1); fixtureControl(6, 1); }
        const uint32_t mask = (i * 17u) & 0xffffu;
        const uint32_t presses = i % 13u == 0 ? 2 : (i % 7u == 0 ? 1 : 0);
        fixtureHash = hashValue(fixtureHash, uint32_t(0x504f4c4c));
        noteInputMask(tick, mask, presses);
        beginFrame(game, delta);
        assert(g_inFrame && !g_invalid);
        if (controls && i == 73) { recordControl(game, 7, 1); fixtureControl(7, 1); }
        fixtureMask = mask; fixturePresses = presses;
        fixtureTick(game, delta);
        endFrame(game, delta);
        assert(!g_inFrame && !g_invalid);
    }
    p.entries = g_entries;
    assert(validate(p) == Refusal::Ok);
    assert(validateReplayInputs(p) == Refusal::Ok);
    assert(nativeFrameCount(p) == hz + (zeroTail ? 2u : 0u));
    hash = fixtureHash;
    return p;
}

static void replayFixture(const Package& source, uint64_t expectedHash, unsigned expectedFrames,
                          unsigned expectedControls) {
    std::vector<uint8_t> bytes;
    assert(encode(source, bytes) == Refusal::Ok);
    Package decoded;
    assert(decode(bytes.data(), bytes.size(), decoded) == Refusal::Ok);
    g_package = std::move(decoded);
    writeU32(fieldPtr(fixtureGame.data(), kOffClock), 0);
    fixtureHash = 0x123456789abcdef0ull;
    fixturePolls = fixtureTicks = fixtureControls = 0;
    assert(startReplay(g_package) == Refusal::Ok);
    g_phase = Phase::Replay;
    while (!g_replayDone) assert(replayOneFrame() == Refusal::Ok);
    assert(fixtureHash == expectedHash);
    assert(fixtureTicks == expectedFrames && fixturePolls == expectedFrames);
    assert(fixtureControls == expectedControls);
    assert(g_replayFrames == expectedFrames && g_replayMaxFrames == expectedFrames);
    assert(g_replayClock == source.savedTick);
    g_phase = Phase::Idle;
}

static void testBlockCaptureAndReplay() {
    for (unsigned hz : {64u, 128u, 256u, 1024u}) {
        for (bool tail : {false, true}) {
            uint64_t hash = 0;
            auto p = captureFixture(hz, false, tail, hash);
            if (hz == 1024) {
                const size_t expectedBlocks = tail ? 33 : 32;
                assert(p.entries.size() == expectedBlocks);
                assert(entryBytes(p) < 0.40 * (hz * (12 + 8 + 12)));
            }
            replayFixture(p, hash, hz + (tail ? 2 : 0), 0);
        }
    }
    uint64_t hash = 0;
    auto controls = captureFixture(1024, true, true, hash);
    replayFixture(controls, hash, 1026, 2);
}

static void testBlockNegativeAndLegacy() {
    uint64_t hash = 0;
    auto p = captureFixture(1024, false, false, hash);
    auto broken = p;
    broken.entries[0].schema++;
    assert(validate(broken) != Refusal::Ok);
    broken = p;
    broken.entries[0].payload.pop_back();
    assert(validate(broken) != Refusal::Ok);
    broken = p;
    detail::put32(broken.entries[0].payload.data() + 8, 65);
    assert(validate(broken) != Refusal::Ok);
    broken = p;
    detail::put32(broken.entries[0].payload.data(), 33);
    assert(validate(broken) != Refusal::Ok);
    broken = p;
    broken.entries.insert(broken.entries.begin(), inputEntry(0, 0));
    assert(validateReplayInputs(broken) == Refusal::BadJournal);
    p.formatVersion = kLegacyVersion;
    assert(validate(p) != Refusal::Ok); // old format cannot smuggle a new block

    Package legacy = validPackage();
    legacy.formatVersion = kLegacyVersion;
    std::vector<uint8_t> bytes;
    assert(encode(legacy, bytes) == Refusal::Ok);
    Package decoded;
    assert(decode(bytes.data(), bytes.size(), decoded) == Refusal::Ok);
    assert(decoded.formatVersion == kLegacyVersion);
    assert(decoded.legacyFlameWindow == 1);
    assert(!decoded.monsterFrozen && !decoded.monsterNoSkills && !decoded.legacyCadence);
    decoded.monsterFrozen = 1;
    assert(validate(decoded) == Refusal::BadFlags);
    decoded = legacy;
    decoded.entries[0].kind = Kind::Control;
    decoded.entries[0].schema = 6;
    decoded.entries[0].payload.assign(4, 0);
    assert(validate(decoded) == Refusal::BadPayload);
    legacy = validPackage();
    legacy.monsterFrozen = legacy.monsterNoSkills = legacy.legacyCadence = legacy.bubblePositionCorrection = 1;
    assert(encode(legacy, bytes) == Refusal::Ok);
    assert(decode(bytes.data(), bytes.size(), decoded) == Refusal::Ok);
    assert(decoded.monsterFrozen && decoded.monsterNoSkills && decoded.legacyCadence && decoded.bubblePositionCorrection);
    assert(!decoded.oneCross && !decoded.breakHard);
    decoded = legacy;
    decoded.formatVersion = kLegacyVersion;
    decoded.monsterFrozen = decoded.monsterNoSkills = decoded.legacyCadence = 0;
    assert(validate(decoded) == Refusal::BadFlags); // no correction flag in v14
    decoded = legacy;
    decoded.entries[0].kind = Kind::Control;
    decoded.entries[0].schema = 8;
    decoded.entries[0].payload.assign(4, 0);
    assert(validate(decoded) == Refusal::Ok);
    decoded.entries[0].payload[0] = 2;
    assert(validate(decoded) == Refusal::BadFlags);

    // Run the actual unchanged v14 raw Input/Frame path through the same
    // replay driver, including exact short-press counts and zero tails.
    auto modern = captureFixture(1024, false, true, hash);
    legacy = modern;
    legacy.formatVersion = kLegacyVersion;
    legacy.entries.clear();
    FrameStep step;
    size_t index = 0;
    uint32_t clock = modern.startTick;
    while (index < modern.entries.size()) {
        assert(nextFrame(modern, index, clock, step));
        assert(step.events.empty());
        legacy.entries.push_back(*step.input);
        legacy.entries.push_back(*step.frame);
        clock += step.frame->schema;
    }
    replayFixture(legacy, hash, 1026, 0);
}

static void testLegacyCadenceLifetime() {
    g_package = validPackage(); g_package.formatVersion = kLegacyVersion;
    g_phase = Phase::Replay;
    assert(legacyReplayCadence() && legacyReplayHash());
    continueJournal(g_package);
    g_phase = Phase::Idle;
    assert(legacyReplayCadence() && !legacyReplayHash());
    ++fixtureGeneration;
    assert(!legacyReplayCadence()); // same address, newly constructed scene
    --fixtureGeneration;
    layerBytes()[kOffPractice] = 0;
    assert(!legacyReplayCadence());
    layerBytes()[kOffPractice] = 1;
    resetJournal(0, 1);
    assert(!legacyReplayCadence());
    g_package = validPackage(); g_package.legacyCadence = 1;
    g_phase = Phase::Replay;
    assert(legacyReplayCadence() && !legacyReplayHash());
    g_package = validPackage(); g_package.formatVersion = kBlockVersion;
    assert(!legacyReplayCadence() && !legacyReplayHash()); // v15 is not v14
    g_phase = Phase::Idle;
}

static void fixPackageCrc(std::vector<uint8_t>& bytes) {
    detail::put32(bytes.data() + 0x00c, 0);
    detail::put32(bytes.data() + 0x00c, crc32Of(bytes.data(), static_cast<unsigned>(bytes.size())));
}

static Package captureFlameFixture(bool transitions, uint64_t& hash, bool pseudo = false) {
    Package p = validPackage();
    p.entries.clear(); p.savedTick = 1000; p.legacyFlameWindow = 1;
    p.legacyPseudoTiming = pseudo ? 1 : 0;
    resetJournal(0, p.seed);
    g_needInitialHash = false;
    g_journalGame = fixtureGame.data(); g_journalGeneration = fixtureGeneration;
    g_journalLegacyFlameWindow = true;
    g_journalLegacyPseudoTiming = pseudo;
    setLegacyFlameWindow(true);
    setLegacyPseudoTiming(pseudo);
    fixtureModelFlamePolicy = true;
    fixtureModelPseudoTiming = pseudo;
    fixtureHash = 0x123456789abcdef0ull;
    fixturePolls = fixtureTicks = fixtureControls = 0;
    writeU32(fieldPtr(fixtureGame.data(), kOffClock), 0);
    for (unsigned i = 0; i < 1026; ++i) {
        void* game = fixtureGame.data();
        const uint32_t tick = readU32(fieldPtr(game, kOffClock));
        const unsigned elapsed = i < 1024 ? ((i + 1) * 1000u / 1024u - i * 1000u / 1024u) : 0;
        if (transitions && i == 64) { recordControl(game, 9, 0); fixtureControl(9, 0); }
        if (pseudo && transitions && i == 64) { recordControl(game, 10, 0); fixtureControl(10, 0); }
        const uint32_t mask = i & 15, presses = i % 17 == 0 ? 2 : 0;
        fixtureHash = hashValue(fixtureHash, uint32_t(0x504f4c4c));
        noteInputMask(tick, mask, presses);
        beginFrame(game, elapsed);
        assert(g_inFrame && !g_invalid);
        if (transitions && i == 73) { recordControl(game, 9, 1); fixtureControl(9, 1); }
        fixtureMask = mask; fixturePresses = presses;
        fixtureTick(game, elapsed);
        endFrame(game, elapsed);
        assert(!g_inFrame && !g_invalid);
    }
    if (transitions) { recordControl(fixtureGame.data(), 9, 0); fixtureControl(9, 0); }
    p.entries = g_entries;
    assert(validate(p) == Refusal::Ok && validateReplayInputs(p) == Refusal::Ok);
    hash = fixtureHash;
    return p;
}

static Package rawV14Prefix(const Package& modern) {
    Package legacy = modern;
    legacy.formatVersion = kLegacyVersion;
    legacy.entries.clear();
    FrameStep step;
    size_t index = 0;
    uint32_t clock = modern.startTick;
    while (index < modern.entries.size()) {
        assert(nextFrame(modern, index, clock, step) && step.events.empty());
        legacy.entries.push_back(*step.input);
        legacy.entries.push_back(*step.frame);
        clock += step.frame->schema;
    }
    return legacy;
}

static void testFlameFormatAndControl() {
    Package p = validPackage();
    assert(p.formatVersion == 19 && !initialLegacyFlameWindow(p) && !initialLegacyPseudoTiming(p));
    std::vector<uint8_t> bytes;
    Package decoded;
    for (uint16_t version : {kLegacyVersion, kBlockVersion, kFlamePolicyVersion, kPseudoTimingVersion, kPracticeRulesVersion, kVersion}) {
        p.formatVersion = version;
        p.legacyFlameWindow = 0;
        assert(encode(p, bytes) == Refusal::Ok);
        assert(!(detail::get32(bytes.data()+0x10) & 2048));
        assert(decode(bytes.data(), bytes.size(), decoded) == Refusal::Ok);
        assert(decoded.legacyFlameWindow == (version >= kFlamePolicyVersion ? 0 : 1));
        assert(initialLegacyFlameWindow(decoded) == (version < kFlamePolicyVersion));
        assert(initialLegacyPseudoTiming(decoded) == (version < kPseudoTimingVersion));
        assert(initialLegacyPracticeRules(decoded) == (version < kPracticeRulesVersion));
    }
    p = validPackage(); p.legacyFlameWindow = 1;
    assert(encode(p, bytes) == Refusal::Ok);
    assert(detail::get32(bytes.data()+0x10) & 2048);
    assert(decode(bytes.data(), bytes.size(), decoded) == Refusal::Ok && decoded.legacyFlameWindow == 1);
    p.legacyFlameWindow = 2;
    assert(validate(p) == Refusal::BadFlags);

    auto bad = bytes;
    detail::put32(bad.data()+0x10, detail::get32(bad.data()+0x10) | 32768u);
    fixPackageCrc(bad);
    assert(decode(bad.data(), bad.size(), decoded) == Refusal::BadFlags);
    for (uint16_t version : {kLegacyVersion, kBlockVersion}) {
        bad = bytes;
        detail::put16(bad.data()+4, version); // old versions cannot smuggle 0x800
        fixPackageCrc(bad);
        assert(decode(bad.data(), bad.size(), decoded) == Refusal::BadFlags);
    }
    for (uint16_t version : {uint16_t(13), uint16_t(20)}) {
        bad = bytes; detail::put16(bad.data()+4, version); fixPackageCrc(bad);
        assert(decode(bad.data(), bad.size(), decoded) == Refusal::BadVersion);
    }

    p = validPackage();
    p.entries.insert(p.entries.begin(), Entry{});
    p.entries[0].tick = p.startTick; p.entries[0].kind = Kind::Control;
    p.entries[0].schema = 9; p.entries[0].payload.assign(4, 0);
    assert(validate(p) == Refusal::Ok);
    p.entries[0].payload[0] = 1;
    assert(validate(p) == Refusal::Ok);
    assert(encode(p, bytes) == Refusal::Ok);
    for (uint16_t version : {kLegacyVersion, kBlockVersion}) {
        bad = bytes; detail::put16(bad.data()+4, version); fixPackageCrc(bad);
        assert(decode(bad.data(), bad.size(), decoded) == Refusal::BadPayload);
    }
    p.entries[0].payload[0] = 2;
    assert(validate(p) == Refusal::BadFlags);
    p.entries[0].payload.assign(3, 0);
    assert(validate(p) == Refusal::BadPayload);
    p.entries[0].payload.assign(4, 0); p.entries[0].schema = 12;
    assert(validate(p) == Refusal::BadPayload);

    uint64_t hash;
    const auto transition = captureFlameFixture(true, hash);
    replayFixture(transition, hash, 1026, 3); // before input, after input, saved-clock tail
    assert(!legacyFlameWindow());
    assert(!g_currentLegacyFlameWindow);
    fixtureModelFlamePolicy = false;
}

static void testOldFlamePrefixContinueV16() {
    for (uint16_t version : {kLegacyVersion, kBlockVersion}) {
        uint64_t hash;
        Package old = captureFlameFixture(false, hash);
        if (version == kLegacyVersion) old = rawV14Prefix(old);
        else old.formatVersion = kBlockVersion;
        replayFixture(old, hash, 1026, 0);
        continueJournal(g_package);
        assert(legacyFlameWindow() && g_journalLegacyFlameWindow);
        assert(legacyReplayCadence() == (version == kLegacyVersion));
        // Exact Root afterReplay sequence: change live policy, then retain
        // the transition at the saved tick in the continued original prefix.
        setLegacyFlameWindow(false);
        recordControl(fixtureGame.data(), 9, 0);
        assert(!legacyFlameWindow() && !g_currentLegacyFlameWindow);
        assert(g_entries.back().kind == Kind::Control && g_entries.back().schema == 9);
        assert(g_entries.back().tick == 1000 && detail::get32(g_entries.back().payload.data()) == 0);
        for (unsigned i = 0; i < 20; ++i) {
            const uint32_t tick = readU32(fieldPtr(fixtureGame.data(), kOffClock));
            fixtureHash = hashValue(fixtureHash, uint32_t(0x504f4c4c));
            noteInputMask(tick, i & 3, 0);
            beginFrame(fixtureGame.data(), 1);
            fixtureMask = i & 3; fixturePresses = 0;
            fixtureTick(fixtureGame.data(), 1);
            endFrame(fixtureGame.data(), 1);
            assert(!g_invalid);
        }
        const uint64_t continuedHash = fixtureHash;
        Package continued = old;
        continued.formatVersion = kVersion;
        continued.legacyFlameWindow = g_journalLegacyFlameWindow ? 1 : 0;
        continued.legacyCadence = g_journalLegacyCadence ? 1 : 0;
        continued.savedTick = 1020;
        continued.entries = g_entries;
        replayFixture(continued, continuedHash, 1046, 1);
        assert(!g_currentLegacyFlameWindow);
        continueJournal(g_package);
        assert(!legacyFlameWindow());
    }
    // Neither a new scene at the same address nor a normal session may
    // inherit the old package policy. A new scene reset also clears it.
    setLegacyFlameWindow(true);
    assert(legacyFlameWindow());
    ++fixtureGeneration;
    assert(!legacyFlameWindow());
    --fixtureGeneration;
    layerBytes()[kOffPractice] = 0;
    assert(!legacyFlameWindow());
    leavePracticeSession();
    assert(!g_currentLegacyFlameWindow && !g_journalLegacyFlameWindow);
    layerBytes()[kOffPractice] = 1;
    resetJournal(0, 1);
    assert(!legacyFlameWindow());
    fixtureModelFlamePolicy = false;
}

static void testFlamePreflightRollback() {
    for (bool previous : {false, true}) {
        uint64_t hash;
        Package p = captureFixture(64, false, false, hash);
        p.formatVersion = previous ? kVersion : kBlockVersion;
        p.startWallMs = 0; // this preflight test never installs a virtual IAT
        p.legacyFlameWindow = 0;
        g_journalGame = fixtureGame.data(); g_journalGeneration = fixtureGeneration;
        setLegacyFlameWindow(previous);
        assert(legacyFlameWindow() == previous);
        assert(beginRestore(std::move(p)));
        assert(g_phase == Phase::Rebuild && legacyFlameWindow() == !previous);
        assert(!g_virtualClockInstalled);
        // Refuse before liveStartInterface/native factory by changing only
        // this owned fixture's practice mode, then keep the old scene alive.
        writeU32(layerBytes() + kOffMode, 0);
        assert(stepRestore() == Refusal::NotPractice);
        assert(!g_sceneDestroyed && g_phase == Phase::Idle);
        writeU32(layerBytes() + kOffMode, 1);
        assert(legacyFlameWindow() == previous);
    }
    resetJournal(0, 1);
}

static void testPseudoTimingCompatibility() {
    uint64_t hash = 0;
    Package old = captureFlameFixture(false, hash, true);
    old.formatVersion = kFlamePolicyVersion;
    old.legacyPseudoTiming = 0; // v16 has no flag; its policy is implicit.
    std::vector<uint8_t> bytes;
    Package decoded;
    assert(encode(old, bytes) == Refusal::Ok);
    assert(decode(bytes.data(), bytes.size(), decoded) == Refusal::Ok);
    assert(initialLegacyPseudoTiming(decoded));
    replayFixture(decoded, hash, 1026, 0);
    continueJournal(decoded);
    assert(g_journalLegacyPseudoTiming && legacyPseudoTiming());
    fixtureControl(10, 0); recordControl(fixtureGame.data(), 10, 0);
    assert(!legacyPseudoTiming());
    Package continued = decoded;
    continued.formatVersion = kVersion;
    continued.legacyPseudoTiming = g_journalLegacyPseudoTiming ? 1 : 0;
    continued.entries = g_entries;
    assert(encode(continued, bytes) == Refusal::Ok);
    assert(detail::get32(bytes.data()+0x10) & 4096u);
    assert(decode(bytes.data(), bytes.size(), decoded) == Refusal::Ok);
    replayFixture(decoded, hash, 1026, 1);
    assert(!legacyPseudoTiming());
    auto bad = bytes;
    detail::put16(bad.data()+4, kFlamePolicyVersion); fixPackageCrc(bad);
    assert(decode(bad.data(), bad.size(), decoded) == Refusal::BadFlags);
    continued.legacyPseudoTiming = 0;
    continued.formatVersion = kFlamePolicyVersion;
    assert(validate(continued) == Refusal::BadPayload); // Control10 is v17 only.
    Package transition = captureFlameFixture(true, hash, true);
    assert(encode(transition, bytes) == Refusal::Ok);
    assert(decode(bytes.data(), bytes.size(), decoded) == Refusal::Ok);
    replayFixture(decoded, hash, 1026, 4);
    assert(!legacyPseudoTiming());
    fixtureModelPseudoTiming = false;
    fixtureModelFlamePolicy = false;
    resetJournal(0, 1);
    assert(!legacyPseudoTiming() && !g_journalLegacyPseudoTiming);
}

static void testPracticeRulesCompatibility() {
    uint64_t hash = 0;
    Package old = captureFlameFixture(false, hash, false);
    old.formatVersion = kPseudoTimingVersion;
    std::vector<uint8_t> bytes;
    Package decoded;
    assert(encode(old, bytes) == Refusal::Ok);
    assert(decode(bytes.data(), bytes.size(), decoded) == Refusal::Ok);
    assert(initialLegacyPracticeRules(decoded));
    replayFixture(decoded, hash, 1026, 0);
    assert(legacyPracticeRules());
    continueJournal(decoded);
    assert(g_journalLegacyPracticeRules && legacyPracticeRules());
    fixtureControl(11, 0); recordControl(fixtureGame.data(), 11, 0);
    assert(!legacyPracticeRules());
    Package continued = decoded;
    continued.formatVersion = kVersion;
    continued.legacyPracticeRules = g_journalLegacyPracticeRules ? 1 : 0;
    continued.entries = g_entries;
    assert(encode(continued, bytes) == Refusal::Ok);
    assert(detail::get32(bytes.data()+0x10) & 8192u);
    assert(decode(bytes.data(), bytes.size(), decoded) == Refusal::Ok);
    replayFixture(decoded, hash, 1026, 1);
    assert(!legacyPracticeRules());
    auto bad = bytes;
    detail::put16(bad.data()+4, kPseudoTimingVersion); fixPackageCrc(bad);
    assert(decode(bad.data(), bad.size(), decoded) == Refusal::BadFlags);
    continued.legacyPracticeRules = 0;
    continued.formatVersion = kPseudoTimingVersion;
    assert(validate(continued) == Refusal::BadPayload); // Control11 is v18 only.
    continued.formatVersion = kVersion;
    continued.legacyPracticeRules = 2;
    assert(validate(continued) == Refusal::BadFlags);
    resetJournal(0, 1);
    assert(!legacyPracticeRules() && !g_journalLegacyPracticeRules);
}

static uint64_t elapsedCounter() {
    LARGE_INTEGER value{};
    assert(QueryPerformanceCounter(&value));
    return static_cast<uint64_t>(value.QuadPart);
}

static void testMinuteDecodeCost() {
    Package raw = validPackage(), blocks;
    raw.entries.clear(); raw.savedTick = 60000;
    blocks = raw;
    for (unsigned i = 0; i < 60u * 1024u; ++i) {
        const uint32_t tick = i * 1000u / 1024u;
        const uint32_t delta = (i + 1) * 1000u / 1024u - tick;
        const uint32_t mask = i & 0xffffu, presses = i % 17 ? 0 : 2;
        Entry input = inputEntry(tick, mask);
        input.schema = 1; input.payload.resize(8);
        detail::put32(input.payload.data() + 4, presses);
        raw.entries.push_back(std::move(input));
        raw.entries.push_back(frameEntry(tick, delta));
        if (blocks.entries.empty() ||
            !appendBlockSample(blocks.entries.back(), tick, delta, mask, presses)) {
            Entry block;
            assert(appendBlockSample(block, tick, delta, mask, presses));
            blocks.entries.push_back(std::move(block));
        }
    }
    assert(blocks.entries.size() == 60u * 32u);
    std::vector<uint8_t> rawBytes, blockBytes;
    assert(encode(raw, rawBytes) == Refusal::Ok);
    assert(encode(blocks, blockBytes) == Refusal::Ok);
    assert(nativeFrameCount(raw) == nativeFrameCount(blocks));
    uint64_t timings[2] = {};
    Package decoded;
    for (unsigned run = 0; run < 6; ++run) {
        for (unsigned n = 0; n < 2; ++n) {
            const unsigned which = (run + n) % 2;
            const auto& bytes = which ? blockBytes : rawBytes;
            const uint64_t before = elapsedCounter();
            assert(decode(bytes.data(), bytes.size(), decoded) == Refusal::Ok);
            timings[which] += elapsedCounter() - before;
        }
    }
    LARGE_INTEGER frequency{};
    assert(QueryPerformanceFrequency(&frequency));
    std::printf("MINUTE_DECODE raw_entries=%zu block_entries=%zu native_steps=%u raw_bytes=%zu block_bytes=%zu raw_ms=%.3f block_ms=%.3f runs=6\n",
        raw.entries.size(), blocks.entries.size(), nativeFrameCount(blocks), rawBytes.size(), blockBytes.size(),
        timings[0] * 1000.0 / frequency.QuadPart / 6.0,
        timings[1] * 1000.0 / frequency.QuadPart / 6.0);
}

static void damagePolicyTest() {
    Package p = validPackage();
    assert(!initialLegacyDamageCadence(p));
    for (uint16_t v : {kLegacyVersion,kBlockVersion,kFlamePolicyVersion,kPseudoTimingVersion,kPracticeRulesVersion,kVersion}) {
        p = validPackage(); p.formatVersion=v;
        assert(initialLegacyDamageCadence(p)==(v<kVersion));
        std::vector<uint8_t> bytes; Package decoded;
        assert(encode(p,bytes)==Refusal::Ok);
        assert(decode(bytes.data(),bytes.size(),decoded)==Refusal::Ok);
        assert(initialLegacyDamageCadence(decoded)==(v<kVersion));
    }
    p=validPackage(); p.formatVersion=kPracticeRulesVersion;
    assert(!initialLegacyPracticeRules(p) && initialLegacyDamageCadence(p));
    continueJournal(p); assert(g_journalLegacyDamageCadence);
    Package continued=validPackage(); continued.legacyDamageCadence=g_journalLegacyDamageCadence;
    std::vector<uint8_t> bytes; Package decoded;
    assert(encode(continued,bytes)==Refusal::Ok);
    assert(decode(bytes.data(),bytes.size(),decoded)==Refusal::Ok);
    assert(initialLegacyDamageCadence(decoded) && !initialLegacyPracticeRules(decoded));
    setLegacyDamageCadence(true); assert(g_currentLegacyDamageCadence);
    resetJournal(0,0); assert(!g_currentLegacyDamageCadence);
}
int main() {
    assert(legacyJournalTests() == 0);
    installOwnedFixture();
    damagePolicyTest();
    testBlockCaptureAndReplay();
    testBlockNegativeAndLegacy();
    testLegacyCadenceLifetime();
    testFlameFormatAndControl();
    testOldFlamePrefixContinueV16();
    testFlamePreflightRollback();
    testPseudoTimingCompatibility();
    testPracticeRulesCompatibility();
    testMinuteDecodeCost();
    std::puts("32 Hz storage blocks: exact native substeps/input pulses/control order, zero tails, v14-v19 policy continuation and lifecycle PASS (owned fixture)");
}
