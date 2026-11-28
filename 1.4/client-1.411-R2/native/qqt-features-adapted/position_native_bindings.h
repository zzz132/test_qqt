#pragma once
// Root integration for the reviewed position-only module. No new binary hook
// or online state writer: all writes use the existing retail actor methods.
static bool practicePositionInstalled = false;
static uint32_t practicePositionSession = 0;
static unsigned long long practicePositionElapsedUs = 0;
static void* practicePositionParticipants[257] = {};
static unsigned practicePositionParticipantCount = 0;

static qqt_practice_position_restore::Refusal practicePositionGuard() {
    using Code = qqt_practice_position_restore::Refusal;
    if (!supported || !practiceInstalled || !inPractice() || !practiceAdventure)
        return Code::NotPractice;
    if (practice_checkpoint::g_watchOnly || practice_checkpoint::sceneMode() != 1)
        return Code::OnlineOrReplay;
    const auto phase = practice_checkpoint::phase();
    if (phase != practice_checkpoint::Phase::Idle && phase != practice_checkpoint::Phase::Failed)
        return Code::FullCheckpointBusy;
    if (!practice_checkpoint::validGameForRecord(currentGame()) ||
        currentGame() != activeConstructedGame) return Code::NotPractice;
    return Code::Ok;
}
static void* practicePositionPlayer(void* game) {
    return game ? field<void*>(game, 0x4b34) : nullptr;
}
static uint32_t practicePositionGeneration() {
    return static_cast<uint32_t>(practiceSceneGeneration);
}
static uint32_t practicePositionSessionId() { return practicePositionSession; }
static uint32_t practicePositionMap(void* game) {
    return game ? field<uint32_t>(game, 0x18) : 0;
}
static bool practicePositionRead(void* actor, float* first, float* second) {
    if (!actor || !first || !second) return false;
    *first = field<float>(actor, 0x338);
    *second = field<float>(actor, 0x33c);
    return std::isfinite(*first) && std::isfinite(*second) && *first >= 0 && *second >= 0;
}
static uint32_t practicePositionActorId(void* actor) {
    return actor ? field<uint16_t>(actor, 0x328) : 0;
}
static unsigned practicePositionActors(void* game, void** out, unsigned cap) {
    if (!game || !out) return 257;
    auto** begin = field<void**>(game, 0x264c);
    auto** end = field<void**>(game, 0x2650);
    const uintptr_t first = reinterpret_cast<uintptr_t>(begin);
    const uintptr_t last = reinterpret_cast<uintptr_t>(end);
    if (!first && !last) return 0;
    if (!first || last < first || (last-first)%sizeof(void*) || (last-first)/sizeof(void*) > 256)
        return 257;
    const unsigned count = static_cast<unsigned>((last-first)/sizeof(void*));
    for (unsigned i=0; i<std::min(count,cap); ++i) out[i]=begin[i];
    return count;
}
static void* practicePositionFind(void* game, uint32_t id) {
    void* actors[256] = {};
    const unsigned count = practicePositionActors(game, actors, 256);
    if (count > 256) return nullptr;
    void* result = nullptr;
    for (unsigned i=0; i<count; ++i) {
        if (practicePositionActorId(actors[i]) != id) continue;
        if (result) return nullptr; // ambiguous/recycled identity
        result = actors[i];
    }
    return result;
}
static int practicePositionActorKind(void* actor) {
    void* game = currentGame();
    if (!actor || !game || field<void*>(actor,0x3fc) != static_cast<unsigned char*>(game)+0x1310)
        return 0;
    if (actor == practicePositionPlayer(game)) return 1;
    return practicePositionActorId(actor) >= 20000 ? 2 : 0;
}
static bool practicePositionAlive(void* actor) {
    if (!practicePositionActorKind(actor) || practice_checkpoint::hpOf(actor) <= 0) return false;
    // Scene+0x1348 includes the three observed living NPCs; the membership
    // lookup at 0x534AD0 is not a death predicate. Use current native HP and
    // the same active death-state discriminator used by the full checkpoint.
    void* state = field<void*>(actor,0x36c);
    void* active = state ? field<void*>(state,4) : nullptr;
    return !active || field<uintptr_t>(active,0) != practice_checkpoint::kDeathStateVtable;
}
static bool practicePositionParticipant(void* actor) {
    for (unsigned i=0; i<practicePositionParticipantCount; ++i)
        if (practicePositionParticipants[i] == actor) return true;
    return false;
}
static int practicePositionCell(void* game, int row, int col, void* ignoreActor) {
    if (!game || game != currentGame()) return -1;
    auto* scene = static_cast<unsigned char*>(game)+0x1310;
    const int rows = field<int>(scene,0x3b7c), cols = field<int>(scene,0x3b78);
    if (rows<=0 || cols<=0 || rows>256 || cols>256) return -1;
    if (row<0 || col<0 || row>=rows || col>=cols) return 2;
    using Cell = void*(__thiscall*)(void*,int,int);
    for (unsigned offset : {0xe2cu,0xe78u}) {
        void* brick = native<Cell>(0x5d865c)(scene+offset,row,col);
        if (brick) return 1;
    }
    void* cell = native<Cell>(0x5d3bd3)(scene+0xf40,row,col);
    if (cell) {
        auto** begin = field<void**>(cell,4);
        auto** end = field<void**>(cell,8);
        if ((begin || end) && (!begin || !end || end<begin || end-begin>64)) return -1;
        if (begin && end>begin) return 1;
    }
    void* actors[256] = {};
    const unsigned count = practicePositionActors(game,actors,256);
    if (count>256) return -1;
    for (unsigned i=0; i<count; ++i) {
        void* actor = actors[i];
        if (!actor || actor==ignoreActor || practicePositionParticipant(actor) || !practicePositionAlive(actor)) continue;
        const float x=field<float>(actor,0x338), y=field<float>(actor,0x33c);
        if (std::isfinite(x) && std::isfinite(y) && int(y/40)==row && int(x/40)==col) return 1;
    }
    return 0;
}
static void practicePositionSetCell(void* actor, short row, short col) {
    using Set = void(__thiscall*)(void*,short,short);
    native<Set>(0x5ad5e1)(actor,row,col);
}
static void practicePositionSetWorld(void* actor, float first, float second) {
    using Set = void(__thiscall*)(void*,float,float);
    native<Set>(0x5ad322)(actor,first,second);
}
static void practicePositionInit() {
    if (practicePositionInstalled) return;
    qqt_practice_position_restore::Callbacks cb{};
    cb.game = &currentGame;
    cb.localPlayer = &practicePositionPlayer;
    cb.sceneGeneration = &practicePositionGeneration;
    cb.sessionGeneration = &practicePositionSessionId;
    cb.mapId = &practicePositionMap;
    cb.guard = &practicePositionGuard;
    cb.readPosition = &practicePositionRead;
    cb.actorAlive = &practicePositionAlive;
    cb.actorId = &practicePositionActorId;
    cb.actorById = &practicePositionFind;
    cb.actorKind = &practicePositionActorKind;
    cb.cellState = &practicePositionCell;
    cb.setCell = &practicePositionSetCell;
    cb.setPosition = &practicePositionSetWorld;
    cb.listActors = &practicePositionActors;
    cb.trace = &practiceTraceText;
    practicePositionInstalled = qqt_practice_position_restore::install(cb);
}
static void practicePositionNewSetup() {
    practicePositionInit();
    practiceRestoreModeState=qqt_practice_restore_mode::State{};
    practiceRestoreModeState.current=practicePositionMode?1:0;
    ++practicePositionSession;
    if (!practicePositionSession) ++practicePositionSession;
    qqt_practice_position_restore::clear("new practice setup");
}
static void practicePositionSceneConstructed() {
    practicePositionInit();
    if (practice_checkpoint::g_restoringRebuild) return;
    qqt_practice_position_restore::noteSceneRebuilt(practicePositionGeneration(),practicePositionSession);
}
static void practicePositionFullRestored() {
    qqt_practice_position_restore::noteFullCheckpointRestored();
    qqt_practice_position_restore::clear("verified complete restore");
}
static bool practicePositionCanRecord() {
    return !practicePositionMode && qqt_practice_position_restore::recordingAllowed();
}
static bool practicePositionStopNativeRecording() {
    void* layer = clientLayer();
    if (!layer || !QqtPracticeNativeRecord::Read(layer).recording) return true;
    QqtPracticeNativeRecord::Snapshot after;
    return QqtPracticeNativeRecord::Stop(layer, practiceNativeRecordGate(), after) ==
        QqtPracticeNativeRecord::Result::Ok;
}
static int practicePositionSaveNative() {
    practiceBubbleCorrectionReset();
    practicePositionInit();
    const auto result = qqt_practice_position_restore::save(true);
    if (result.code == qqt_practice_position_restore::Refusal::Ok) {
        qqt_practice_restore_mode::noteSave(practiceRestoreModeState,qqt_practice_restore_mode::kPosition);
        QqtPracticeMp4Mark();
    }
    practiceTracef("position save result=%d\n",int(result.code));
    return int(result.code);
}
static int practicePositionRestoreNative() {
    practicePositionInit();
    // Position restore is an explicit timeline boundary for the input buffer,
    // even though it rewrites actors without rebuilding the scene.
    practiceBubbleCorrectionReset();
    // Same needs-save gate as the full checkpoint and the native F9 router: a
    // mode switch must not let this entry read a save made in the other mode.
    if (!qqt_practice_restore_mode::restoreAllowed(practiceRestoreModeState)) {
        ++practiceRestoreModeState.refusals;
        practiceTracef("position restore refused: mode needs save\n");
        return int(qqt_practice_position_restore::detail::fail(
            qqt_practice_position_restore::Refusal::NoSnapshot,
            "mode changed: press F5 once in this mode or restart").code);
    }
    if (practicePositionGuard() == qqt_practice_position_restore::Refusal::Ok &&
        !practicePositionStopNativeRecording())
        return int(qqt_practice_position_restore::detail::fail(
            qqt_practice_position_restore::Refusal::ApplyRefused,
            "native recording could not be stopped").code);
    const auto snapshot = qqt_practice_position_restore::info();
    practicePositionParticipantCount=0;
    if (void* player = practicePositionPlayer(currentGame()))
        practicePositionParticipants[practicePositionParticipantCount++]=player;
    for (unsigned i=0; i<snapshot.monsters && practicePositionParticipantCount<257; ++i) {
        const auto& sample = snapshot.samples[i];
        void* actor = practicePositionFind(currentGame(),sample.id);
        if (actor && actor==sample.actor && practicePositionAlive(actor))
            practicePositionParticipants[practicePositionParticipantCount++]=actor;
    }
    LARGE_INTEGER frequency{},start{},finish{};
    QueryPerformanceFrequency(&frequency);
    QueryPerformanceCounter(&start);
    const auto result = qqt_practice_position_restore::restore(true);
    QueryPerformanceCounter(&finish);
    if (result.code == qqt_practice_position_restore::Refusal::Ok) (void)QqtPracticeMp4Rewind();
    practicePositionParticipantCount=0;
    practicePositionElapsedUs = frequency.QuadPart>0 ?
        static_cast<unsigned long long>((finish.QuadPart-start.QuadPart)*1000000/frequency.QuadPart) : 0;
    if (!qqt_practice_position_restore::recordingAllowed()) {
        practice_checkpoint::g_recording=false;
        practice_checkpoint::g_invalid=true;
    }
    practiceTracef("position restore result=%d applied=%d skipped=%d usec=%llu\n",
        int(result.code),result.applied,result.skipped,practicePositionElapsedUs);
    return int(result.code);
}
static PyObject* practicePositionModePy(PyObject*,PyObject* args) {
    int mode=0;
    if (!parse(args,"i",&mode)) return nullptr;
    if (!supported || !practiceInstalled || !qqt_practice_restore_mode::valid(mode)) return integer(0);
    // select() arms needs_save only on a real change, so the 50 ms UI pump may
    // re-push the current mode without locking F9.
    qqt_practice_restore_mode::select(practiceRestoreModeState,mode);
    practicePositionMode=mode==qqt_practice_restore_mode::kPosition;
    if (practicePositionMode && practicePositionGuard() == qqt_practice_position_restore::Refusal::Ok)
        (void)practicePositionStopNativeRecording();
    return integer(1);
}
static PyObject* practiceRestoreModeStatusPy(PyObject*,PyObject*) {
    // Read-only: never changes needs_save, the mode or the snapshot.
    return buildValue("(iii)",practiceRestoreModeState.needsSave?1:0,
        practiceRestoreModeState.lastSaved,practiceRestoreModeState.current);
}
static PyObject* practiceRestoreModeResetPy(PyObject*,PyObject*) {
    practicePositionInit();
    // Restart flow only: require an F5 in this run and drop the in-memory
    // position snapshot. Disk checkpoints and the journal are not touched.
    qqt_practice_restore_mode::reset(practiceRestoreModeState);
    qqt_practice_position_restore::clear("practice restart");
    practiceTracef("restore mode reset needs_save=1 current=%d\n",practiceRestoreModeState.current);
    return integer(1);
}
static PyObject* practiceRestartContextPy(PyObject*,PyObject*) {
    // Read-only context for the restart flow. map comes from the live game
    // object (game+0x18, the same field the position module reads); level/role
    // are the reviewed current practice profile values, which the verified
    // full restore also re-applies (features.cpp practiceCheckpointRestore).
    void* game=currentGame();
    const bool active=supported && practiceInstalled && inPractice() && practiceAdventure &&
        game && practice_checkpoint::validGameForRecord(game);
    if (!active) return buildValue("(iiii)",0,0,0,0);
    return buildValue("(iiii)",1,int(practicePositionMap(game)),
        practiceLevel,practiceRole);
}
static PyObject* practicePositionSavePy(PyObject*,PyObject* args) {
    int scope=1;
    if (!parse(args,"|i",&scope)) return nullptr;
    if (scope!=1) return integer(int(qqt_practice_position_restore::Refusal::MonsterScopeMismatch));
    return integer(practicePositionSaveNative());
}
static PyObject* practicePositionRestorePy(PyObject*,PyObject* args) {
    int scope=1;
    if (!parse(args,"|i",&scope)) return nullptr;
    if (scope!=1) return integer(int(qqt_practice_position_restore::Refusal::MonsterScopeMismatch));
    return integer(practicePositionRestoreNative());
}
static PyObject* practicePositionStatusPy(PyObject*,PyObject*) {
    practicePositionInit();
    const auto s=qqt_practice_position_restore::status();
    return buildValue("(iiiiiiiiiiiiK)",int(s.installed),int(s.snapshot),int(s.recordingBlocked),
        int(s.monsterScope),int(s.saves),int(s.restores),int(s.refusals),int(s.monsters),
        int(s.lastCode),int(s.sceneGeneration),int(s.sessionGeneration),int(s.map),practicePositionElapsedUs);
}
