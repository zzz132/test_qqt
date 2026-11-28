#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <winsock2.h>
#include <windows.h>
#include <algorithm>
#include <cassert>
#include <cstdio>
struct PyObject;
static int (__cdecl* parse)(PyObject*, const char*, ...);
static PyObject* (__cdecl* integer)(long);
static PyObject* (__cdecl* buildValue)(const char*, ...);
#include "spectator_screen.h"

int main() {
    std::string roster;
    for (unsigned seat = 1; seat <= 8; ++seat) {
        if (seat != 1) roster += ';';
        roster += std::to_string(seat) + ',' + std::to_string(619745055 + seat) + ",cdecc3fb7c2c3b";
    }
    assert(QqtScreenRoster::Valid(roster));
    for (const char* bad : {"1,7,41;1,8,42", "1,7,41;2,7,42", "9,7,41", "1,4294967296,41",
                            "1,7,0a", "1,7,4g", "1,7,4", "1,7,41;", "1,7,"})
        assert(!QqtScreenRoster::Valid(bad));
    assert(!QqtScreenRoster::Valid(std::string(513, 'x')));

    Gdiplus::GdiplusStartupInput input;
    ULONG_PTR gdiplus = 0;
    assert(Gdiplus::GdiplusStartup(&gdiplus, &input, nullptr) == Gdiplus::Ok);
    CLSID encoder{0x557cf401, 0x1a04, 0x11d3, {0x9a, 0x73, 0, 0, 0xf8, 0x1e, 0xf3, 0x2e}};
    std::vector<uint32_t> original(QqtScreen::Pixels, 0xff20a060), decoded;
    auto jpeg = QqtScreen::Encode(original, encoder);
    assert(!jpeg.empty());
    assert(QqtScreenRoster::Read(jpeg.data(), jpeg.size()).empty());
    assert(QqtScreen::Decode(jpeg.data(), jpeg.size(), decoded));
    const auto legacyPixels = decoded;
    assert(QqtScreenRoster::Attach(jpeg, roster));
    assert(jpeg.size() <= 60000);
    assert(QqtScreenRoster::Read(jpeg.data(), jpeg.size()) == roster);
    assert(QqtScreen::Decode(jpeg.data(), jpeg.size(), decoded));
    assert(decoded == legacyPixels); // Metadata must not change the viewport.
    for (size_t truncated = 0; truncated < roster.size() + sizeof(QqtScreenRoster::Signature) + 6; ++truncated)
        assert(QqtScreenRoster::Read(jpeg.data(), truncated).empty());
    auto duplicate = jpeg;
    assert(QqtScreenRoster::Attach(duplicate, roster));
    assert(QqtScreenRoster::Read(duplicate.data(), duplicate.size()).empty());
    auto oversized = std::vector<unsigned char>(60000, 0);
    oversized[0] = 0xff; oversized[1] = 0xd8;
    assert(!QqtScreenRoster::Attach(oversized, roster));
    assert(oversized.size() == 60000);
    auto& state = QqtScreen::Get();
    state.mode = 2; state.incomingRoster = roster; state.outgoingRoster = roster;
    const unsigned version = state.rosterVersion;
    QqtScreen::Stop();
    assert(state.incomingRoster.empty() && state.outgoingRoster.empty());
    assert(state.rosterVersion != version);
    Gdiplus::GdiplusShutdown(gdiplus);
    std::puts("PASS: 8 stable IDs, GBK names, malformed markers, legacy JPEG pixels, 60KB limit and view cleanup");
}
