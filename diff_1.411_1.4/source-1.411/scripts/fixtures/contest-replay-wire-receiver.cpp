// Isolated protocol fixture. Uses the production decoder and status parser;
// never loads the game, hooks, native feature module or renderer.
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include "scene_replay_receiver.h"
#include "spectator_replay_status.h"
#include <cstdio>
#include <iostream>

static int Nibble(char c) {
    if (c >= '0' && c <= '9') return c - '0';
    if (c >= 'a' && c <= 'f') return c - 'a' + 10;
    return -1;
}

int wmain(int argc, wchar_t** argv) {
    if (argc != 2) return 2;
    HMODULE zlib = LoadLibraryExW(argv[1], nullptr,
        LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR | LOAD_LIBRARY_SEARCH_DEFAULT_DIRS);
    if (!zlib) return 3;
    QqtSceneReplay::Reset();
    QqtReplayStatus::State timeline;
    std::string line;
    while (std::getline(std::cin, line)) {
        if (line.size() > 200000 || line.size() % 2) return 4;
        QqtSceneData::Bytes data;
        for (size_t i = 0; i < line.size(); i += 2) {
            const int a = Nibble(line[i]), b = Nibble(line[i + 1]);
            if (a < 0 || b < 0) return 5;
            data.push_back(static_cast<unsigned char>((a << 4) | b));
        }
        auto& state = QqtSceneReplay::Get();
        bool accepted = false, published = false;
        if (!data.empty() && data[0] == 'C' && !timeline.Terminal())
            accepted = QqtSceneReplay::Receive(data.data(), data.size(), state.epoch.load(), published);
        else if (!data.empty() && data[0] == 'T')
            accepted = timeline.Accept(data.data(), data.size(), state.lastSequence);
        unsigned version = 0;
        const unsigned size = QqtSceneReplay::Read(nullptr, 0, &version, timeline.status == 2);
        QqtSceneData::Bytes raw(size);
        if (size && QqtSceneReplay::Read(raw.data(), size, &version, timeline.status == 2) != size) return 6;
        std::printf("%u %u %u %d ", accepted ? 1 : 0, published ? 1 : 0,
            state.lastSequence, timeline.status);
        if (raw.empty()) std::printf("-");
        else for (auto b : raw) std::printf("%02x", unsigned(b));
        std::printf("\n");
        std::fflush(stdout);
    }
    QqtSceneReplay::Reset();
    FreeLibrary(zlib);
    return 0;
}
