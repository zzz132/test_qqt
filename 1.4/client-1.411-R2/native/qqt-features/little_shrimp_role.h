#pragma once

namespace QqtLittleShrimp {

constexpr unsigned Role = 200;

static void __fastcall initializeAttributes(void* attributes, void*) {
    void* actor = field<void*>(attributes, 0x2e8);
    auto& role = field<unsigned char>(actor, 0x394);
    const auto initialize = native<void (__thiscall*)(void*)>(0x5aa74e);
    if (role != Role) {
        initialize(attributes);
        return;
    }

    // Native initialization remaps roles 101–250 to the large Nian Beast.
    // The packager reserves unplayable slot 12 for Little Shrimp's six stats.
    role = 12;
    initialize(attributes);
    role = Role;
}

static void __fastcall tickRoom(void* room, void*, unsigned elapsed) {
    native<void (__thiscall*)(void*, unsigned)>(0x457740)(room, elapsed);

    constexpr int Stand = 1;
    constexpr int Wait = 11;
    constexpr int StandMs = 7000;
    constexpr int FrameMs = 200;
    constexpr int WaitFrames = 10;
    FILETIME utc{};
    GetSystemTimeAsFileTime(&utc);
    const uint64_t ticks = (uint64_t(utc.dwHighDateTime) << 32) | utc.dwLowDateTime;
    const int phase = static_cast<int>((ticks / 10000) % (StandMs + FrameMs * WaitFrames));
    const int desired = phase < StandMs ? Stand : Wait;

    for (unsigned seat = 0; seat < 8; ++seat) {
        void* wrapper = field<void*>(room, 0x230 + seat * sizeof(void*));
        if (!wrapper || !field<unsigned char>(room, 0x2a0 + seat)) continue;
        void* sprite = field<void*>(wrapper, 4);
        if (!sprite || field<unsigned>(sprite, 0x258) != Role) continue;
        const int action = field<int>(sprite, 0x268);
        if (action != Stand && action != Wait) continue;

        // Respect the native room-animation preference.
        void* host = native<void* (__cdecl*)()>(0x427670)();
        if (!native<unsigned char (__thiscall*)(void*)>(0x45bee0)(
                static_cast<unsigned char*>(host) + 0x64)) return;

        void* cloth = field<void*>(sprite, 0x2ac);
        if (!cloth) continue;
        // Select the action before consulting its frame count. The native
        // animation may only finish loading when its first pose is drawn.
        if (action != desired)
            native<void (__thiscall*)(void*, int, int)>(0x442000)(
                wrapper, desired, desired == Wait ? 1 : -1);
        if (field<int>(cloth, 0x14) == desired) {
            void* clip = field<void*>(cloth, 0x3c + desired * sizeof(void*));
            if (desired == Stand) field<int>(cloth, 0x28) = 0;
            else if (clip && native<int (__thiscall*)(void*)>(0x427250)(clip) == WaitFrames)
                field<int>(cloth, 0x28) = (phase - StandMs) / FrameMs;
        }

        // Keep the native random countdown from interrupting this seat's
        // clock-driven cycle. Other room actions retain their own handling.
        field<int>(room, (desired == Wait ? 0x280 : 0x260) + seat * sizeof(int)) = 1000;
    }
}

static void __fastcall playPortraitLoss(void* portrait, void*) {
    if (field<unsigned>(portrait, 4) != Role) {
        native<NoArgs>(0x5dd38d)(portrait);
        return;
    }

    // The retail portrait helper excludes roles >= 32. Role 200 has a
    // complete loss clip, so select it and face forward as retail does.
    void* sprite = field<void*>(portrait, 0x2c);
    if (!sprite) return;
    native<void (__thiscall*)(void*, int, int)>(0x424a60)(sprite, 8, -1);
    native<void (__thiscall*)(void*, int)>(0x4032d3)(sprite, 270);
}

static void __fastcall changeShopRole(void* avatar, void*, int step, int includeAll) {
    auto& model = field<int>(avatar, 0xc);
    auto& baseRole = field<int>(avatar, 0x10);
    if (includeAll && (step == 1 || step == -1)) {
        // Insert Little Shrimp at the retail wrap between roles 22 and 1.
        if ((model == 22 && step == 1) || (model == 1 && step == -1)) {
            // The shop reads baseRole for models >= 100, including role 200.
            model = Role;
            baseRole = Role;
            native<NoArgs>(0x405b64)(avatar);
            return;
        }
        if (model >= 100 && baseRole == Role)
            model = step == 1 ? 22 : 1;
    }
    native<void (__thiscall*)(void*, int, int)>(0x405b8c)(avatar, step, includeAll);
}

static void install() {
    redirect(0x5a817f, 0x5aa74e, reinterpret_cast<void*>(&initializeAttributes), 0xe8);
    replacePointer(0x799bfc, 0x40b357, reinterpret_cast<void*>(&tickRoom));
    redirect(0x5e208d, 0x5dd38d, reinterpret_cast<void*>(&playPortraitLoss));
    redirect(0x6132b3, 0x5dd38d, reinterpret_cast<void*>(&playPortraitLoss), 0xe8);
    redirect(0x47d820, 0x405b8c, reinterpret_cast<void*>(&changeShopRole), 0xe8);
}

}
