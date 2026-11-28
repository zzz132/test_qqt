// Isolated sender fixture with a deterministic, length-framed connection.
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <winsock2.h>
#include <windows.h>
#include <atomic>
#include <cassert>
#include <cstdio>
#include <deque>
#include <set>
#include <string>
#include <vector>
#include "spectator_cadence.h"
#include "spectator_names.h"
#include "../common/scene_data.h"

namespace QqtScreen {
struct State {
    unsigned mode = 0;
    std::atomic<ULONGLONG> heartbeat{0};
    SRWLOCK lock = SRWLOCK_INIT;
    std::string outgoingRoster;
    std::vector<QqtScreenNames::Name> pendingNames;
};
State& Get() { static State state; return state; }
uint64_t Microseconds() { return GetTickCount64() * 1000; }

using QqtSceneData::BE32;
static std::deque<unsigned char> replies;
static unsigned writes, assetRequests, frameRequests, stopAt;
static uint32_t currentID, nextOffset, totalLength;
static bool Transfer(SOCKET, void* data, int size, bool sending) {
    auto* bytes = static_cast<unsigned char*>(data);
    if (!sending) {
        assert(replies.size() >= size_t(size));
        for (int i = 0; i < size; ++i) {
            bytes[i] = replies.front();
            replies.pop_front();
        }
        return true;
    }
    assert(replies.empty() && size <= 128 * 1024);
    ++writes;
    unsigned requests = 0;
    for (int at = 0; at < size;) {
        const auto* request = bytes + at;
        const uint32_t length = BE32(request);
        assert(length > 86 && length <= uint32_t(size - at));
        assert(std::memcmp(request + 4, "QSV1G", 5) == 0);
        assert(std::string(reinterpret_cast<const char*>(request + 9), 64) == std::string(64, 'a'));
        const uint32_t id = BE32(request + 74);
        const uint32_t total = BE32(request + 78);
        const uint32_t offset = BE32(request + 82);
        if (!offset) {
            assert(nextOffset == totalLength && id > currentID);
            currentID = id;
            nextOffset = 0;
            totalLength = total;
        }
        assert(id == currentID && total == totalLength && offset == nextOffset);
        nextOffset += length - 86;
        assert(nextOffset <= totalLength);
        assert(request[73] == 'A' || (request[73] == 'S' && assetRequests == 130));
        if (request[73] == 'A') ++assetRequests;
        else ++frameRequests;
        const unsigned char result = stopAt == assetRequests ? 'I' : 'S';
        replies.insert(replies.end(), {0, 0, 0, 5, result});
        at += int(length);
        ++requests;
    }
    assert(requests <= 8);
    return true;
}
}

#include "scene_publisher.h"

static void Run(bool stop, bool checkBatching) {
    using namespace QqtScenePublisher;
    QqtScreen::writes = QqtScreen::assetRequests = QqtScreen::frameRequests = 0;
    QqtScreen::currentID = QqtScreen::nextOffset = QqtScreen::totalLength = 0;
    QqtScreen::stopAt = stop ? 3 : 0;
    Reset();
    auto& state = Get();
    state.wanted = true;
    auto frame = std::make_shared<Bytes>(20, 0);
    (*frame)[4] = 1;
    state.frame = frame;
    // 128 stage textures. Include a large texture with three fragments.
    for (unsigned i = 0; i < 128; ++i) {
        state.compressed[std::to_string(i)] = std::make_shared<Bytes>(i == 127 ? 129000 : 100, 42);
    }
    std::set<std::string> sent;
    uint32_t transfer = 0, sequence = 0;
    unsigned char response = 'S';
    assert(Pump(INVALID_SOCKET, std::string(64, 'a'), sent, transfer, sequence, response));
    assert(QqtScreen::replies.empty());
    if (stop) {
        assert(!state.wanted && QqtScreen::frameRequests == 0 && sequence == 0);
        return;
    }
    assert(QqtScreen::assetRequests == 130 && QqtScreen::frameRequests == 1);
    assert(sent.size() == 128 && sequence == 1);
    std::printf("128 materials, 130 asset requests, 1 frame, %u round trips\n", QqtScreen::writes);
    if (checkBatching) assert(QqtScreen::writes <= 20);
}

int wmain(int argc, wchar_t** argv) {
    if ((argc != 2 && argc != 3) || !LoadLibraryExW(argv[1], nullptr, LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR | LOAD_LIBRARY_SEARCH_DEFAULT_DIRS)) return 2;
    Run(false, argc == 3);
    Run(true, false);
}
