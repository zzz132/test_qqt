#pragma once
// Practice MP4 recorder capture (qqt-scale side).
//
// Called from the Present hook only while the MP4 recorder asks for frames.
// Uses the same GPU readback path as SpectatorFrame::Capture
// (CopyRects -> CreateImageSurface -> LockRect) but:
//   * copies the whole requested game area, never a 600x520 compressed wire;
//   * never touches the desktop, another window or the spectator texture;
//   * is completely idle (no readback, no lock, no file IO) when the recorder
//     does not request a frame.
//
// The recorder lives in the features module (qqtfeatures.pyd). Resolve its C
// ABI dynamically so qqt-scale keeps no link-time dependency on it, matching
// the existing SpectatorFrame Present() indirection.
#include "compat.h"
#include "scale_math.h"
#include <cstdint>
#include <cstring>
#include <vector>

class PracticeVideoCapture {
public:
    ~PracticeVideoCapture() { Reset(); }

    void Reset() {
        if (readback_) { readback_->Release(); readback_ = nullptr; }
        readbackWidth_ = readbackHeight_ = 0;
        readbackFormat_ = 0;
    }

    // True only when the recorder is running and has a free 60 fps slot.
    static bool Wanted() {
        using Request = int(__cdecl*)();
        auto request = reinterpret_cast<Request>(Api("QqtPracticeMp4Request"));
        return request && request() != 0;
    }

    // Capture the full area and hand it to the recorder. Returns false when
    // the recorder did not take the frame; callers keep rendering regardless.
    bool Capture(IDirect3DDevice8* device, IDirect3DSurface8* target, const ScaleArea& area) {
        if (!device || !target) return false;
        if (area.width < 2 || area.height < 2) return false;
        D3DSURFACE_DESC desc{};
        if (FAILED(target->GetDesc(&desc))) return false;
        if (desc.MultiSampleType != D3DMULTISAMPLE_NONE) return false;
        if (desc.Format != D3DFMT_X8R8G8B8 && desc.Format != D3DFMT_A8R8G8B8 && desc.Format != D3DFMT_R5G6B5)
            return false;
        if (area.x < 0 || area.y < 0 || area.x + area.width > int(desc.Width) ||
            area.y + area.height > int(desc.Height))
            return false;
        if (!readback_ || int(desc.Format) != readbackFormat_ || area.width != readbackWidth_ ||
            area.height != readbackHeight_) {
            Reset();
            if (FAILED(device->CreateImageSurface(area.width, area.height, desc.Format, &readback_)))
                return false;
            readbackWidth_ = area.width;
            readbackHeight_ = area.height;
            readbackFormat_ = int(desc.Format);
        }
        RECT source{area.x, area.y, area.x + area.width, area.y + area.height};
        POINT dest{0, 0};
        if (FAILED(device->CopyRects(target, &source, 1, readback_, &dest))) return false;
        D3DLOCKED_RECT bits{};
        if (FAILED(readback_->LockRect(&bits, nullptr, D3DLOCK_READONLY))) return false;
        bool ok = false;
        // Present runs under a no-throw path: a std::bad_alloc here (or in the
        // recorder Submit) must not escape and must never leave the readback
        // surface locked, otherwise the whole game client hangs/crashes.
        try {
            if (desc.Format == D3DFMT_R5G6B5) {
                bgra_.resize((size_t)area.width * area.height * 4);
                for (int y = 0; y < area.height; ++y) {
                    const auto* row = static_cast<const unsigned char*>(bits.pBits) + (size_t)y * bits.Pitch;
                    auto* out = bgra_.data() + (size_t)y * area.width * 4;
                    for (int x = 0; x < area.width; ++x) {
                        uint16_t p = 0;
                        std::memcpy(&p, row + (size_t)x * 2, 2);
                        out[(size_t)x * 4 + 0] = (unsigned char)((p & 31) * 255 / 31);
                        out[(size_t)x * 4 + 1] = (unsigned char)(((p >> 5) & 63) * 255 / 63);
                        out[(size_t)x * 4 + 2] = (unsigned char)(((p >> 11) & 31) * 255 / 31);
                        out[(size_t)x * 4 + 3] = 255;
                    }
                }
                ok = Submit(bgra_.data(), area.width, area.height, area.width * 4);
            } else {
                // Top-down 32-bit rows; the recorder copies the frame immediately,
                // so the locked surface is handed over without an extra CPU copy.
                ok = Submit(bits.pBits, area.width, area.height, (int)bits.Pitch);
            }
        } catch (...) {
            ok = false;
        }
        readback_->UnlockRect();
        return ok;
    }

private:
    static FARPROC Api(const char* name) {
        HMODULE module = GetModuleHandleW(L"qqtfeatures.pyd");
        if (!module) return nullptr;
        return GetProcAddress(module, name);
    }
    static bool Submit(const void* bgra, int width, int height, int stride) {
        using SubmitFn = int(__cdecl*)(const void*, int, int, int);
        auto submit = reinterpret_cast<SubmitFn>(Api("QqtPracticeMp4Submit"));
        return submit && submit(bgra, width, height, stride) != 0;
    }

    IDirect3DSurface8* readback_ = nullptr;
    int readbackWidth_ = 0, readbackHeight_ = 0, readbackFormat_ = 0;
    std::vector<unsigned char> bgra_;
};
