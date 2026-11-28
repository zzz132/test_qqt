#pragma once

namespace QqtNameplatePreference {

inline void __cdecl Save(unsigned mode) {
    const wchar_t value[] = {static_cast<wchar_t>(L'0' + mode), L'\0'};
    WritePrivateProfileStringW(L"appearance", L"nameplate_mode", value, settingsPath);
}

// The static .qqfx patch owns the live mode and invokes Save on a new F8 edge.
inline void Bind() {
    auto* base = reinterpret_cast<unsigned char*>(GetModuleHandleW(nullptr));
    const auto* dos = reinterpret_cast<const IMAGE_DOS_HEADER*>(base);
    const auto* nt = reinterpret_cast<const IMAGE_NT_HEADERS32*>(base + dos->e_lfanew);
    const auto* section = IMAGE_FIRST_SECTION(nt);
    constexpr DWORD payloadRva = 0xD36000;
    constexpr size_t modeOffset = 0xF01, saveOffset = 0xF04;
    using SaveMode = decltype(&Save);
    for (unsigned index = 0; index < nt->FileHeader.NumberOfSections; ++index, ++section) {
        if (section->VirtualAddress != payloadRva ||
            section->Misc.VirtualSize < saveOffset + sizeof(SaveMode)) continue;
        auto* payload = base + payloadRva;
        if (std::memcmp(payload, "QQTFX013", 8) != 0) return;
        wchar_t value[3] = {};
        const DWORD length = GetPrivateProfileStringW(
            L"appearance", L"nameplate_mode", L"", value, 3, settingsPath);
        payload[modeOffset] = length == 1 && value[0] >= L'0' && value[0] <= L'2'
            ? static_cast<unsigned char>(value[0] - L'0') : 0;
        *reinterpret_cast<SaveMode*>(payload + saveOffset) = &Save;
        return;
    }
}

}
