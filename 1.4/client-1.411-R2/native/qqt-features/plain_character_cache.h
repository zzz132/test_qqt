#pragma once

// Allocators can reuse a native sprite address for a different player next
// round. Both appearance renderers share this cache and must also agree on
// the current match and the colour used to construct its base parts.
static PlainCharacter* findPlainCharacter(void* sprite, unsigned role) {
    void* layer = clientLayer();
    void* scene = field<void*>(layer, 0x7d4);
    const auto gameID = field<uint32_t>(layer, 0xe);
    const auto mode = field<uint32_t>(layer, 0x56ee0);
    static void* cachedScene = nullptr;
    static uint32_t cachedGameID = 0, cachedMode = 0;
    if (scene != cachedScene || gameID != cachedGameID || mode != cachedMode) {
        for (auto& item : plain) clear(item);
        cachedScene = scene;
        cachedGameID = gameID;
        cachedMode = mode;
    }
    for (auto& item : plain) {
        if (item.source != sprite) continue;
        if (item.sprite && item.role == role &&
            field<unsigned>(item.sprite, 0x25c) == field<unsigned>(sprite, 0x25c))
            return &item;
        clear(item);
    }
    return nullptr;
}
