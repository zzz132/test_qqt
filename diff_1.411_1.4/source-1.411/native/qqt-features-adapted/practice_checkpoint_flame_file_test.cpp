// Read-only x86 file-format check. Never attaches to or starts a game.
#include "practice_checkpoint_package.h"
#include <cassert>
#include <cstdio>

using namespace qqt_practice_checkpoint_v2;

int wmain(int argc, wchar_t** argv) {
    static_assert(sizeof(void*) == 4, "x86 fixture required");
    assert(argc > 1);
    for (int i = 1; i < argc; ++i) {
        FILE* file = _wfopen(argv[i], L"rb");
        assert(file);
        assert(std::fseek(file, 0, SEEK_END) == 0);
        const long length = std::ftell(file);
        assert(length >= static_cast<long>(kHeaderBytes) && length <= static_cast<long>(kMaxFileBytes));
        assert(std::fseek(file, 0, SEEK_SET) == 0);
        std::vector<uint8_t> bytes(static_cast<size_t>(length));
        assert(std::fread(bytes.data(), 1, bytes.size(), file) == bytes.size());
        assert(std::fclose(file) == 0);
        Package package;
        assert(decode(bytes.data(), bytes.size(), package) == Refusal::Ok);
        assert(validateReplayInputs(package) == Refusal::Ok);
        if (package.formatVersion < kFlamePolicyVersion)
            assert(package.legacyFlameWindow == 1 && initialLegacyFlameWindow(package));
        if (package.formatVersion < kVersion)
            assert(package.legacyPseudoTiming == 1 && initialLegacyPseudoTiming(package));
        std::vector<uint8_t> encoded;
        assert(encode(package, encoded) == Refusal::Ok && encoded == bytes);
        std::printf("file=%d version=%u initial_legacy=%u entries=%zu native_steps=%u unchanged=1\n",
            i, package.formatVersion, package.legacyFlameWindow, package.entries.size(), nativeFrameCount(package));
    }
    std::puts("read-only checkpoint compatibility PASS; no native-game replay performed");
}
