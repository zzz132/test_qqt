#pragma once

namespace QqtBubbleForge {

inline void __fastcall SetBattleEffectPosition(void* effect, void*, int x, int y) {
    // The battle bubble passes its center. The authored forge layers sit above that anchor.
    const auto setPosition = reinterpret_cast<void(__thiscall*)(void*, int, int)>(0x40c900);
    setPosition(effect, x + 10, y + 26);
}

} // namespace QqtBubbleForge
