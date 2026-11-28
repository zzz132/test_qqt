#pragma once
#include <cstdio>
#include "jie_prince_native.h"
#include "golden_prince_native.h"

namespace QqtBossPresentation {
constexpr uint16_t BossID = 30001; // Singleton entity in competitive Boss rounds.
constexpr int Birth = 14;
constexpr int Die = 6;
constexpr int Lose = 8;
constexpr int ReadyEnd = 2000; // 0x5c8a95 hides Ready/Go at this scene time.
constexpr int BirthFrameMs = 125;
constexpr DWORD DeathFrameMs = 200;

using ActorLookup = void* (__thiscall*)(void*, uint16_t);
using SpriteConstructor = void* (__thiscall*)(void*, unsigned, unsigned);
using SceneDestructor = void* (__thiscall*)(void*, unsigned);

struct Pose {
    unsigned role, variant;
    int x, y;
};

struct Clip {
    void* sprite = nullptr;
    void* cloth = nullptr;
    int frames = 0;

    void clear() {
        if (sprite) {
            native<NoArgs>(0x4247b0)(sprite);
            HeapFree(GetProcessHeap(), 0, sprite);
        }
        *this = {};
    }

    void load(Pose pose, int action) {
        sprite = HeapAlloc(GetProcessHeap(), HEAP_ZERO_MEMORY, 0x330);
        if (!sprite) return;
        native<SpriteConstructor>(0x424460)(sprite, pose.role, pose.variant);
        cloth = field<void*>(sprite, 0x278 + 13 * sizeof(void*));
        // SetAction selects a clip already loaded on the cloth. Birth and
        // death are optional slots, so load the requested asset explicitly.
        if (cloth) native<void (__thiscall*)(void*, int)>(0x425f10)(cloth, action);
        native<TwoArgs>(0x424a60)(sprite, action, 1);
        native<TwoArgs>(0x424990)(sprite, pose.x, pose.y);
        void* animation = cloth ? field<void*>(cloth, 0x3c + action * sizeof(void*)) : nullptr;
        if (!animation) return;
        // Optional clips can miss in the numeric cache. Bind a named-image
        // reference to this animation so each cache keeps its own entry type.
        const unsigned clothID = (field<unsigned>(cloth, 0x30) >> 8) & 0xffff;
        char path[64];
        std::snprintf(path, sizeof(path), "object\\cloth\\cloth%u_%s.img",
                      clothID, action == Birth ? "birth" : "die");
        using NamedImage = void* (__cdecl*)(const char*, int, int);
        void* image = native<NamedImage>(0x4047e1)(path, -1, 0);
        if (image) {
            void*& original = field<void*>(animation, 0x10);
            if (original) native<NoArgs>(0x5977bc)(original);
            original = image; // The native animation destructor releases it.
            frames = native<int (__thiscall*)(void*)>(0x40db6b)(animation);
        }
        if (frames < 2) frames = 0;
    }

    void draw(int frame) const {
        // CCharacterPart::Draw reads the frame index here. Only the unregistered
        // sprite's cloth changes, so no gameplay state or NPC update is delayed.
        field<int>(cloth, 0x28) = frame;
        native<NoArgs>(0x425220)(sprite);
    }
};

static bool installed = false;
static struct Presentation {
    void* game = nullptr;
    unsigned round = 0;
    void* drawingGame = nullptr;
    Clip birth, death;
    int birthStart = -1;
    int birthFrameMs = 0;
    void* deadSource = nullptr;
    Pose deathPose{};
    DWORD deathStart = 0;
    bool deathAttempted = false;
    bool replaceDeath = false;
} state;

static void reset() {
    state.birth.clear();
    state.death.clear();
    state = {};
}

static void selectScene(void* game) {
    const unsigned round = field<unsigned>(game, 0x14);
    if (state.game == game && state.round == round) return;
    reset();
    state.game = game;
    state.round = round;
}

static bool supportedRole(unsigned role) {
    return role == 24 || role == 28 || (role >= 29 && role <= 36) || role == 201 || role == 202 || role == 203;
}

static bool competitive(void* game) {
    if (!game || inPractice()) return false;
    void* rule = field<void*>(game, 0x4ea4);
    if (!rule) return false;
    const int type = field<int>(rule, 8);
    return type == 1 || type == 2;
}

static Pose poseOf(void* sprite) {
    return {field<unsigned>(sprite, 0x258), field<unsigned>(sprite, 0x25c),
            field<int>(sprite, 0x260), field<int>(sprite, 0x264)};
}

static void* bossSprite(void* game) {
    void* boss = native<ActorLookup>(0x5a287f)(static_cast<unsigned char*>(game) + 0x1310, BossID);
    return boss ? field<void*>(boss, 0x31c) : nullptr;
}

static void rememberDeath(void* receiver, int schema, const short* body, void* layer) {
    if (!installed || !receiver || schema != 0x0fa7 || !body || body[0] != BossID) return;
    void* game = field<void*>(receiver, 4);
    if (game != field<void*>(layer, 0x7d4) || !competitive(game)) return;
    selectScene(game);
    if (state.deadSource) return; // Native relays can deliver the same death more than once.
    void* sprite = bossSprite(game);
    if (!sprite || !supportedRole(field<unsigned>(sprite, 0x258))) return;
    state.deadSource = sprite;
    state.deathPose = poseOf(sprite);
}

static bool drawActor(void* sprite) {
    void* game = state.drawingGame;
    if (!game) return false;
    if (sprite == state.deadSource) {
        const int action = field<int>(sprite, 0x268);
        return state.replaceDeath && (action == Die || action == Lose);
    }
    const int elapsed = field<int>(game, 0xc);
    if ((elapsed >= ReadyEnd && !state.birth.sprite) || !supportedRole(field<unsigned>(sprite, 0x258)) ||
        sprite != bossSprite(game)) return false;

    if (state.birthStart < 0) {
        state.birthStart = elapsed;
        state.birth.load(poseOf(sprite), Birth);
        if (state.birth.frames) {
            // Shorten a late entrance to fit the remaining Ready/Go window.
            state.birthFrameMs = std::min(BirthFrameMs, (ReadyEnd - elapsed) / state.birth.frames);
        }
    }
    if (!state.birth.cloth) return false;
    if (state.birthFrameMs && elapsed < ReadyEnd) {
        const int frame = (elapsed - state.birthStart) / state.birthFrameMs;
        if (frame < state.birth.frames) {
            state.birth.draw(frame);
            return true;
        }
    }
    // The original controller can stay in Birth until gameplay ticks start.
    // Show the stand pose through that gap, then let the live sprite take over.
    if (field<int>(sprite, 0x268) != Birth) {
        state.birth.clear();
        return false;
    }
    native<TwoArgs>(0x424a60)(state.birth.sprite, 1, -1);
    state.birth.draw(0);
    return true;
}

static void __fastcall drawScene(void* game, void*) {
    if (competitive(game)) {
        selectScene(game);
        state.drawingGame = game;
        if (state.deadSource && !state.deathAttempted) {
            state.deathAttempted = true;
            state.birth.clear();
            state.death.load(state.deathPose, Die);
            state.replaceDeath = state.death.frames > 0;
            if (!state.replaceDeath) state.death.clear();
            state.deathStart = GetTickCount();
        }
    }
    QqtPrinceEquipmentNative::resolvePlacement(game);
    native<NoArgs>(0x5c871c)(game);
    QqtJiePrinceNative::draw(game);
    QqtGoldenPrinceNative::draw(game);
    if (state.drawingGame && state.death.sprite) {
        const DWORD frame = (GetTickCount() - state.deathStart) / DeathFrameMs;
        if (frame < static_cast<DWORD>(state.death.frames)) state.death.draw(static_cast<int>(frame));
        else state.death.clear();
    }
    state.drawingGame = nullptr;
}

static void* __fastcall destroyScene(void* game, void*, unsigned flags) {
    if (state.game == game) reset();
    return native<SceneDestructor>(0x5c82bd)(game, flags);
}
}
