// Practice-mode local MP4 recorder. See practice_mp4_recorder.h for contract.
//
// Pipeline (all off the Present thread):
//   BGRA (bounded queue, 4 frames) -> scale/letterbox to 1200x900 -> NV12
//   -> Microsoft H264 encoder MFT (no B-frames, forced IDR at anchors)
//   -> append-only sample spool (survives F9 trim by SetEndOfFile)
//   -> at Stop: SinkWriter with identical H264 in/out (no transcode),
//      samples re-timestamped at exactly 1/60 s -> atomic rename to MP4.
#include "practice_mp4_recorder.h"

#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <mfapi.h>
#include <mfidl.h>
#include <mfreadwrite.h>
#include <mftransform.h>
#include <codecapi.h>
#include <icodecapi.h>
#include <mferror.h>

#include <algorithm>
#include <atomic>
#include <cstdio>
#include <cstring>
#include <deque>
#include <string>
#include <vector>

namespace {

// CODECAPI GUIDs pinned from the SDK values (mingw codecapi.h exposes them as
// __uuidof only; keep literal values so this TU needs no INITGUID object).
const GUID kForceKeyFrame   = {0x398c1b98, 0x8353, 0x475a, {0x9e, 0xf2, 0x8f, 0x26, 0x5d, 0x26, 0x03, 0x45}};
const GUID kDefaultBPictures = {0x8d390aac, 0xdc5c, 0x4200, {0xb5, 0x7f, 0x81, 0x4d, 0x04, 0xba, 0xba, 0xb2}};
const GUID kRateControlMode = {0x1c0608e9, 0x370c, 0x4710, {0x8a, 0x58, 0xcb, 0x61, 0x81, 0xc4, 0x24, 0x23}};
const GUID kQualityVsSpeed  = {0x98332df8, 0x03cd, 0x476b, {0x89, 0xfa, 0x3f, 0x9e, 0x44, 0x2d, 0xec, 0x9f}};
const GUID kMeanBitRate     = {0xf7222374, 0x2144, 0x4815, {0xb5, 0x50, 0xa3, 0x7f, 0x8e, 0x12, 0xee, 0x52}};
const GUID kGopSize         = {0x95f31b26, 0x95a4, 0x41aa, {0x93, 0x03, 0x24, 0x6a, 0x7f, 0xc6, 0xee, 0xf1}};

const int kWidth = QQT_MP4_WIDTH;
const int kHeight = QQT_MP4_HEIGHT;
const int kQueue = QQT_MP4_QUEUE_FRAMES;
const int kBitsPerSecond = 8000000;
// Gap/tail filling ends at the fixed event timestamp; memory remains bounded.
const wchar_t kOutDirName[] = L"practice-videos";
const wchar_t kSpoolExt[] = L".qspool";

struct Frame {
    std::vector<unsigned char> bgra;
    int width = 0, height = 0, stride = 0;
    long long capture_ticks = 0;  // QPC at Submit (sample time, never encode time)
    long long slot = -1;          // 60 Hz slot granted by Request()
};

// Frames, Mark, Rewind and Stop share one ordered FIFO, so the worker applies
// them in the order the game submitted them: a Mark cannot jump ahead of
// frames sampled before F5, and a Rewind cannot swallow frames sampled after
// F9. Control items carry the QPC of their call, not the worker's pick-up time.
enum WorkKind { kWorkFrame = 0, kWorkMark = 1, kWorkRewind = 2, kWorkStop = 3 };

struct WorkItem {
    int kind = kWorkFrame;
    Frame frame;
    long long call_ticks = 0;
};

struct StatusData {
    int state = QQT_MP4_IDLE;
    int submitted = 0, encoded = 0, dropped = 0, anchors = 0, rewinds = 0, keyframes = 0;
    unsigned long long elapsed_ms = 0, bytes = 0;
    std::wstring last_path;
    std::string error;
};

CRITICAL_SECTION g_cs;
HANDLE g_wake = nullptr;
HANDLE g_thread = nullptr;
bool g_cs_ready = false;
bool g_mf_ready = false;
bool g_quit = false;
bool g_worker_active = false;   // worker has an open session
// Bounded frame queue shared with the control order. Frames are capped at
// kQueue; Mark/Rewind/Stop are always accepted so an F9 at the moment the
// queue is full still lands after the frames sampled before it.
std::deque<WorkItem> g_queue;
int g_queued_frames = 0;
StatusData g_status;
std::wstring g_out_dir;
std::wstring g_install_dir;
bool g_start_req = false;
bool g_anchor_ready = false;
long long g_qpc0 = 0, g_qpf = 1;   // 60 Hz timeline origin taken at Start()
long long g_next_slot = 0;         // next slot Request() may grant
long long g_grant_slot = -1;       // slot granted to the frame being submitted
long long g_mark_ticks = 0;        // de-duplicates a double F5 path

void Lock() { if (g_cs_ready) EnterCriticalSection(&g_cs); }
void Unlock() { if (g_cs_ready) LeaveCriticalSection(&g_cs); }

// Exception-safe lock for the C ABI: a queue push_back bad_alloc must not
// leave the recorder critical section held (the Present thread would hang).
struct CsScope {
    bool locked;
    CsScope() : locked(g_cs_ready) { if (locked) EnterCriticalSection(&g_cs); }
    ~CsScope() { if (locked) LeaveCriticalSection(&g_cs); }
};

void SetErrorLocked(const std::string& text) {
    g_status.error = text;
    g_status.state = QQT_MP4_ERROR;
}

// One failed worker step ends the recording. The UI reads ERROR plus the text
// from status; nothing blocks the Present thread.
void FailSessionLocked(const std::string& text) {
    SetErrorLocked(text);
    g_queue.clear();
    g_queued_frames = 0;
    g_start_req = false;
    g_worker_active = false;
    g_anchor_ready = false;
    g_grant_slot = -1;
}

// Exact 60 Hz slot deadline in QPC ticks: qpc0 + round(slot * qpf / 60).
// Deadlines advance from the recording origin, so an error can never
// accumulate and a 64 fps Present loop still gets 60 distinct pictures per
// second (a relative `now - last` test would quantize to 32).
inline long long DeadlineFor(long long slot) {
    return g_qpc0 + (slot * g_qpf + QQT_MP4_FPS / 2) / QQT_MP4_FPS;
}

template <class T> void Release(T*& p) { if (p) { p->Release(); p = nullptr; } }

std::string HrText(const char* what, HRESULT hr) {
    char buf[160];
    std::snprintf(buf, sizeof(buf), "%s failed hr=0x%08lx", what, (unsigned long)hr);
    return std::string(buf);
}

// Runs on the recorder worker thread only. The caller (game UI / Python)
// may already be STA, so COM is never initialized from Start().
bool EnsureMf(std::string* err) {
    if (g_mf_ready) return true;
    HRESULT hr = CoInitializeEx(nullptr, COINIT_MULTITHREADED);
    if (FAILED(hr) && hr != RPC_E_CHANGED_MODE) { *err = HrText("CoInitializeEx", hr); return false; }
    hr = MFStartup(MF_VERSION, MFSTARTUP_FULL);
    if (FAILED(hr)) { *err = HrText("MFStartup", hr); return false; }
    g_mf_ready = true;
    return true;
}

// ---------------------------------------------------------------- pixels

inline unsigned char Clamp255(int v) { return (unsigned char)(v < 0 ? 0 : (v > 255 ? 255 : v)); }

// Bilinear BGRA -> BGRA at recorder size, aspect preserved with black bars.
// The common 1200x900 game area goes through a plain row copy (no bilinear
// scaling), including bottom-up D3D surfaces.
void ScaleToRgb(const Frame& f, std::vector<unsigned char>& dst) {
    const bool bottomUp = f.stride < 0;
    const int srcStride = bottomUp ? -f.stride : f.stride;
    dst.resize((size_t)kWidth * kHeight * 4);
    if (f.width == kWidth && f.height == kHeight && srcStride == kWidth * 4) {
        if (!bottomUp) {
            std::memcpy(dst.data(), f.bgra.data(), (size_t)kWidth * kHeight * 4);
        } else {
            for (int y = 0; y < kHeight; ++y) {
                std::memcpy(dst.data() + (size_t)y * kWidth * 4,
                            f.bgra.data() + (size_t)(kHeight - 1 - y) * srcStride,
                            (size_t)kWidth * 4);
            }
        }
        return;
    }
    std::fill(dst.begin(), dst.end(), (unsigned char)0);
    const long long srcW = f.width, srcH = f.height;
    const long long scaleNum = std::min<long long>((long long)kWidth, (long long)kHeight * srcW / srcH);
    const long long dstW = std::max<long long>(2, std::min<long long>(kWidth, (long long)kHeight * srcW / std::max<long long>(1, srcH)));
    const long long dstH = std::max<long long>(2, std::min<long long>(kHeight, (long long)kWidth * srcH / std::max<long long>(1, srcW)));
    (void)scaleNum;
    const int offX = (kWidth - (int)dstW) / 2;
    const int offY = (kHeight - (int)dstH) / 2;
    for (int y = 0; y < (int)dstH; ++y) {
        // Fixed point 16.16 source coordinate, center sampled.
        const long long sy = ((2LL * y + 1) * srcH * 65536 / (2LL * dstH)) - 32768;
        int y0 = (int)(sy >> 16); int fy = (int)(sy & 0xffff);
        if (y0 < 0) { y0 = 0; fy = 0; }
        if (y0 >= f.height - 1) { y0 = std::max(0, f.height - 1); fy = 0; }
        const int sy1 = std::min(f.height - 1, y0 + 1);
        const unsigned char* r0 = f.bgra.data() + (size_t)(bottomUp ? (f.height - 1 - y0) : y0) * srcStride;
        const unsigned char* r1 = f.bgra.data() + (size_t)(bottomUp ? (f.height - 1 - sy1) : sy1) * srcStride;
        unsigned char* out = dst.data() + ((size_t)(y + offY) * kWidth + offX) * 4;
        for (int x = 0; x < (int)dstW; ++x) {
            const long long sx = ((2LL * x + 1) * srcW * 65536 / (2LL * dstW)) - 32768;
            int x0 = (int)(sx >> 16); int fx = (int)(sx & 0xffff);
            if (x0 < 0) { x0 = 0; fx = 0; }
            if (x0 >= f.width - 1) { x0 = std::max(0, f.width - 1); fx = 0; }
            const int x1 = std::min(f.width - 1, x0 + 1);
            const int ix0 = x0 * 4, ix1 = x1 * 4;
            for (int c = 0; c < 4; ++c) {
                const int top = r0[ix0 + c] * (65536 - fx) + r0[ix1 + c] * fx;
                const int bot = r1[ix0 + c] * (65536 - fx) + r1[ix1 + c] * fx;
                const int v = (int)(((long long)top * (65536 - fy) + (long long)bot * fy) >> 32);
                out[x * 4 + c] = (unsigned char)v;
            }
        }
    }
}

// BT.601 studio-range BGRA -> NV12.
void RgbToNv12(const std::vector<unsigned char>& rgb, std::vector<unsigned char>& nv12) {
    nv12.resize((size_t)kWidth * kHeight * 3 / 2);
    unsigned char* yp = nv12.data();
    unsigned char* uv = nv12.data() + (size_t)kWidth * kHeight;
    for (int y = 0; y < kHeight; ++y) {
        const unsigned char* row = rgb.data() + (size_t)y * kWidth * 4;
        for (int x = 0; x < kWidth; ++x) {
            const int b = row[x * 4 + 0], g = row[x * 4 + 1], r = row[x * 4 + 2];
            yp[(size_t)y * kWidth + x] = Clamp255(((66 * r + 129 * g + 25 * b + 128) >> 8) + 16);
        }
    }
    for (int y = 0; y < kHeight; y += 2) {
        for (int x = 0; x < kWidth; x += 2) {
            int b = 0, g = 0, r = 0;
            for (int dy = 0; dy < 2; ++dy) {
                const unsigned char* row = rgb.data() + (size_t)(y + dy) * kWidth * 4;
                for (int dx = 0; dx < 2; ++dx) {
                    b += row[(x + dx) * 4 + 0]; g += row[(x + dx) * 4 + 1]; r += row[(x + dx) * 4 + 2];
                }
            }
            b >>= 2; g >>= 2; r >>= 2;
            unsigned char* q = uv + (size_t)(y / 2) * kWidth + x;
            q[0] = Clamp255(((-38 * r - 74 * g + 112 * b + 128) >> 8) + 128);
            q[1] = Clamp255(((112 * r - 94 * g - 18 * b + 128) >> 8) + 128);
        }
    }
}

// ---------------------------------------------------------------- encoder

bool FindEncoder(IMFTransform** out, std::string* err) {
    MFT_REGISTER_TYPE_INFO inInfo = {MFMediaType_Video, MFVideoFormat_NV12};
    MFT_REGISTER_TYPE_INFO outInfo = {MFMediaType_Video, MFVideoFormat_H264};
    IMFActivate** acts = nullptr;
    UINT32 count = 0;
    HRESULT hr = MFTEnumEx(MFT_CATEGORY_VIDEO_ENCODER,
                           MFT_ENUM_FLAG_SYNCMFT | MFT_ENUM_FLAG_SORTANDFILTER,
                           &inInfo, &outInfo, &acts, &count);
    if (FAILED(hr)) { *err = HrText("MFTEnumEx", hr); return false; }
    bool found = false;
    for (UINT32 i = 0; i < count && !found; ++i) {
        IMFTransform* mft = nullptr;
        if (SUCCEEDED(acts[i]->ActivateObject(IID_IMFTransform, reinterpret_cast<void**>(&mft))) && mft) {
            *out = mft;
            found = true;
        }
    }
    for (UINT32 i = 0; i < count; ++i) acts[i]->Release();
    CoTaskMemFree(acts);
    if (!found) { *err = "no synchronous H264 encoder MFT (NV12 in, H264 out)"; return false; }
    return true;
}

IMFMediaType* MakeEncodedType(IMFMediaType* source) {
    IMFMediaType* t = nullptr;
    if (FAILED(MFCreateMediaType(&t))) return nullptr;
    t->SetGUID(MF_MT_MAJOR_TYPE, MFMediaType_Video);
    t->SetGUID(MF_MT_SUBTYPE, MFVideoFormat_H264);
    MFSetAttributeSize(t, MF_MT_FRAME_SIZE, kWidth, kHeight);
    MFSetAttributeRatio(t, MF_MT_FRAME_RATE, QQT_MP4_FPS, 1);
    MFSetAttributeRatio(t, MF_MT_PIXEL_ASPECT_RATIO, 1, 1);
    t->SetUINT32(MF_MT_AVG_BITRATE, kBitsPerSecond);
    t->SetUINT32(MF_MT_INTERLACE_MODE, MFVideoInterlace_Progressive);
    if (source) {
        UINT32 v = 0;
        if (SUCCEEDED(source->GetUINT32(MF_MT_MPEG2_PROFILE, &v))) t->SetUINT32(MF_MT_MPEG2_PROFILE, v);
        if (SUCCEEDED(source->GetUINT32(MF_MT_MPEG2_LEVEL, &v))) t->SetUINT32(MF_MT_MPEG2_LEVEL, v);
        BYTE blob[512]; UINT32 blobSize = 0;
        if (SUCCEEDED(source->GetBlob(MF_MT_MPEG_SEQUENCE_HEADER, blob, sizeof(blob), &blobSize)) && blobSize) {
            t->SetBlob(MF_MT_MPEG_SEQUENCE_HEADER, blob, blobSize);
        }
    }
    return t;
}

// Annex-B scan for an IDR (nal_unit_type 5) slice.
bool HasIdr(const unsigned char* p, size_t n) {
    for (size_t i = 0; i + 3 < n; ++i) {
        if (p[i] == 0 && p[i + 1] == 0 && p[i + 2] == 1) {
            const int type = p[i + 3] & 0x1f;
            if (type == 5) return true;
            if (type == 1 || type == 5 || type == 6 || type == 7 || type == 8 || type == 9) {
                // keep scanning: SEI may precede an IDR slice
            }
        }
    }
    return false;
}

struct SpoolRecordHeader {
    unsigned int size;
    unsigned int flags;      // 1 = clean point / keyframe
    unsigned long long slot; // effective 60 Hz slot at capture (timeline unit)
};

class Encoder {
public:
    IMFTransform* mft = nullptr;
    ICodecAPI* codec = nullptr;
    std::vector<unsigned char> seq_header;
    int profile = 0;
    int level = 0;
    int frames_in = 0;

    bool Open(std::string* err) {
        if (!FindEncoder(&mft, err)) return false;
        if (FAILED(mft->QueryInterface(__uuidof(ICodecAPI), reinterpret_cast<void**>(&codec)))) codec = nullptr;
        if (codec) {
            VARIANT v; VariantInit(&v);
            v.vt = VT_UI4; v.ulVal = 0;
            codec->SetValue(&kDefaultBPictures, &v);       // no B-frames: every DTS == PTS
            v.ulVal = 120;
            codec->SetValue(&kGopSize, &v);
            v.ulVal = 1;                                   // CBR
            codec->SetValue(&kRateControlMode, &v);
            v.ulVal = 90;                                  // bias to speed
            codec->SetValue(&kQualityVsSpeed, &v);
            v.vt = VT_UI4; v.ulVal = kBitsPerSecond;
            codec->SetValue(&kMeanBitRate, &v);
            VariantClear(&v);
        }
        // The inbox H264 encoder MFT only publishes its input types after the
        // output type is set, so negotiate output first.
        IMFMediaType* out = MakeEncodedType(nullptr);
        if (!out) { *err = "MFCreateMediaType(output) failed"; return false; }
        HRESULT hr = mft->SetOutputType(0, out, 0);
        out->Release();
        if (FAILED(hr)) { *err = HrText("encoder SetOutputType(H264)", hr); return false; }
        IMFMediaType* in = nullptr;
        if (FAILED(MFCreateMediaType(&in))) { *err = "MFCreateMediaType(input) failed"; return false; }
        in->SetGUID(MF_MT_MAJOR_TYPE, MFMediaType_Video);
        in->SetGUID(MF_MT_SUBTYPE, MFVideoFormat_NV12);
        MFSetAttributeSize(in, MF_MT_FRAME_SIZE, kWidth, kHeight);
        MFSetAttributeRatio(in, MF_MT_FRAME_RATE, QQT_MP4_FPS, 1);
        MFSetAttributeRatio(in, MF_MT_PIXEL_ASPECT_RATIO, 1, 1);
        in->SetUINT32(MF_MT_INTERLACE_MODE, MFVideoInterlace_Progressive);
        hr = mft->SetInputType(0, in, 0);
        in->Release();
        if (FAILED(hr)) { *err = HrText("encoder SetInputType(NV12)", hr); return false; }
        RefreshOutputType(err);
        mft->ProcessMessage(MFT_MESSAGE_NOTIFY_BEGIN_STREAMING, 0);
        mft->ProcessMessage(MFT_MESSAGE_NOTIFY_START_OF_STREAM, 0);
        return true;
    }

    void RefreshOutputType(std::string* err) {
        IMFMediaType* out = nullptr;
        if (FAILED(mft->GetOutputCurrentType(0, &out)) || !out) {
            if (err) *err = "encoder GetOutputCurrentType failed";
            return;
        }
        UINT32 v = 0;
        if (SUCCEEDED(out->GetUINT32(MF_MT_MPEG2_PROFILE, &v))) profile = (int)v;
        if (SUCCEEDED(out->GetUINT32(MF_MT_MPEG2_LEVEL, &v))) level = (int)v;
        BYTE blob[512]; UINT32 blobSize = 0;
        if (SUCCEEDED(out->GetBlob(MF_MT_MPEG_SEQUENCE_HEADER, blob, sizeof(blob), &blobSize)) && blobSize)
            seq_header.assign(blob, blob + blobSize);
        out->Release();
    }

    void Close() {
        if (mft) {
            mft->ProcessMessage(MFT_MESSAGE_NOTIFY_END_OF_STREAM, 0);
            mft->ProcessMessage(MFT_MESSAGE_NOTIFY_END_STREAMING, 0);
            mft->ProcessMessage(MFT_MESSAGE_COMMAND_FLUSH, 0);
        }
        Release(codec);
        Release(mft);
    }
};

// ---------------------------------------------------------------- session

class Session {
public:
    ~Session() { CloseSpool(); EncoderShutdown(); }

    bool Begin(const std::wstring& outDir, const std::wstring& installDir, long long origin_ticks,
               std::string* err) {
        out_dir_ = outDir;
        install_dir_ = installDir;
        spool_path_ = outDir + L"\\staging-" + std::to_wstring(GetCurrentProcessId()) + L"-" +
                      std::to_wstring(GetTickCount64() & 0xffff) + kSpoolExt;
        h_spool_ = CreateFileW(spool_path_.c_str(), GENERIC_READ | GENERIC_WRITE,
                               FILE_SHARE_READ, nullptr, CREATE_ALWAYS, FILE_ATTRIBUTE_NORMAL, nullptr);
        if (h_spool_ == INVALID_HANDLE_VALUE) {
            h_spool_ = nullptr;
            *err = "cannot create staging spool under practice-videos";
            return false;
        }
        if (!enc_.Open(err)) return false;
        samples_ = 0;
        keyframes_ = 0;
        anchors_ = 0;
        bytes_ = 0;
        anchor_offset_ = 0;
        anchor_samples_ = 0;
        anchor_keyframes_ = 0;
        anchor_last_slot_ = 0;
        anchor_valid_ = true;   // recording start is anchor 0
        force_key_ = true;
        last_slot_ = -1;
        last_spool_slot_ = -1;
        shift_ = 0;
        have_hold_ = false;
        // The 60 Hz timeline starts at the Start click (caller-supplied QPC),
        // so a slow encoder open does not shift the whole file.
        LARGE_INTEGER q{}; QueryPerformanceCounter(&q);
        qpc0_ = origin_ticks > 0 ? origin_ticks : q.QuadPart;
        LARGE_INTEGER f{}; QueryPerformanceFrequency(&f); qpf_ = f.QuadPart ? f.QuadPart : 1;
        started_tick_ = GetTickCount64();
        return true;
    }

    // F5: fill the tail up to the F5 call's 60 Hz boundary (strict CFR: every
    // picture owns exactly one slot), then drain and anchor at the real
    // end-of-spool offset. The restarted encoder begins the next segment with
    // an IDR at the F5 slot.
    bool Mark(long long call_ticks, std::string* err) {
        const long long at = SlotForTicks(call_ticks);
        if (!FillTo(at - shift_ - 1, err)) return false;
        if (!Drain(err)) return false;
        anchor_offset_ = bytes_;
        anchor_samples_ = samples_;
        anchor_keyframes_ = keyframes_;
        anchor_last_slot_ = samples_ > 0 ? last_slot_ : 0;
        anchor_valid_ = true;
        ++anchors_;
        if (!RestartEncoder(err)) return false;
        force_key_ = true;
        return true;
    }

    // F9 (verified restore only): drop everything sampled after the anchor and
    // continue the timeline at the anchor. `call_ticks` is the QPC of the F9
    // call, so the discarded wall-clock span is subtracted instead of leaving
    // a hole that the CFR filler would turn into duplicated frames.
    bool Rewind(long long call_ticks, std::string* err) {
        if (!anchor_valid_ || anchor_offset_ > bytes_) { *err = "no anchor"; return false; }
        if (!SeekSpool(anchor_offset_) || !SetEndOfFile(h_spool_)) { *err = "spool truncate failed"; return false; }
        bytes_ = anchor_offset_;
        samples_ = anchor_samples_;
        keyframes_ = anchor_keyframes_;
        // Anchors stay valid: multiple F9 calls trim every new failed attempt
        // back to the same F5 point (or to 0 when F5 happened before recording).
        anchor_valid_ = true;
        // Rebase: the next picture's slot must continue at the anchor, not
        // cover the discarded attempt. With no kept sample (anchor 0) the new
        // first picture simply becomes the file origin.
        const long long at = SlotForTicks(call_ticks);
        const long long base = samples_ > 0 ? anchor_last_slot_ : 0;
        shift_ = at > base ? at - base : shift_;
        last_slot_ = samples_ > 0 ? anchor_last_slot_ : -1;
        last_spool_slot_ = last_slot_;
        have_hold_ = false;   // held picture belongs to the discarded attempt
        if (!RestartEncoder(err)) return false;
        force_key_ = true;
        return true;
    }

    // One picture = exactly one 60 Hz slot. A missing slot (queue drop, encoder
    // busy, game stall) is filled with the last converted NV12 picture, so the
    // mux writes strict CFR 166666/166667 durations instead of VFR. The
    // duplicate reuses NV12: no extra ScaleToRgb/RgbToNv12 on the hot path.
    bool Encode(Frame&& f, std::string* err) {
        if (!enc_.mft) { *err = "encoder missing"; return false; }
        // The Request() slot is authoritative; the QPC stays as the sample time
        // for evidence and for frames submitted without a grant.
        long long slot = f.slot >= 0 ? f.slot : SlotForTicks(f.capture_ticks);
        long long eff = slot - shift_;
        if (eff < 0) eff = 0;
        if (last_slot_ >= 0 && eff <= last_slot_) return true;  // slot already has a picture
        if (!FillTo(eff - 1, err)) return false;
        if (!EncodeFrameAt(f, eff, err)) return false;
        last_slot_ = eff;
        return true;
    }

    // Converts once, encodes the real picture at its slot, then keeps the NV12
    // as the source for gap/tail duplicates.
    bool EncodeFrameAt(const Frame& f, long long eff, std::string* err) {
        ScaleToRgb(f, rgb_);
        RgbToNv12(rgb_, nv12_);
        if (!EncodeNv12(nv12_, eff, err)) return false;
        nv12_.swap(nv12_hold_);
        have_hold_ = true;
        return true;
    }

    // Encodes one NV12 picture with the exact PTS of its slot. A restarted
    // encoder starts at PTS 0 internally, but the slot keeps growing; Pump()
    // maps the produced sample time back to that global slot.
    bool EncodeNv12(const std::vector<unsigned char>& nv12, long long eff, std::string* err) {
        if (!enc_.mft) { *err = "encoder missing"; return false; }
        if (force_key_ && enc_.codec) {
            VARIANT v; VariantInit(&v); v.vt = VT_UI4; v.ulVal = 1;
            enc_.codec->SetValue(&kForceKeyFrame, &v);
            VariantClear(&v);
        }
        force_key_ = false;

        const long long pts = TimeForFrame(eff);
        IMFMediaBuffer* buf = nullptr;
        IMFSample* sample = nullptr;
        HRESULT hr = MFCreateMemoryBuffer((DWORD)nv12.size(), &buf);
        if (SUCCEEDED(hr)) hr = buf->Lock(reinterpret_cast<BYTE**>(&map_), nullptr, nullptr);
        if (SUCCEEDED(hr)) {
            std::memcpy(map_, nv12.data(), nv12.size());
            buf->Unlock(); map_ = nullptr;
            buf->SetCurrentLength((DWORD)nv12.size());
        }
        if (SUCCEEDED(hr)) hr = MFCreateSample(&sample);
        if (SUCCEEDED(hr)) hr = sample->AddBuffer(buf);
        if (SUCCEEDED(hr)) hr = sample->SetSampleTime(pts);
        // One full 60 Hz slot per sample: strict CFR even when this picture is
        // a duplicate. DTS == PTS (no B-frames) keeps the MP4 muxer from
        // dropping reordered/zero-DTS samples.
        if (SUCCEEDED(hr)) hr = sample->SetSampleDuration(TimeForFrame(eff + 1) - pts);
        if (SUCCEEDED(hr)) hr = sample->SetUINT64(MFSampleExtension_DecodeTimestamp, (UINT64)pts);
        if (SUCCEEDED(hr)) {
            hr = enc_.mft->ProcessInput(0, sample, 0);
            if (hr == MF_E_NOTACCEPTING) {
                if (!Pump(err)) { Release(sample); Release(buf); return false; }
                hr = enc_.mft->ProcessInput(0, sample, 0);
            }
        }
        Release(sample);
        Release(buf);
        if (FAILED(hr)) { *err = HrText("encoder ProcessInput", hr); return false; }
        ++enc_.frames_in;
        return Pump(err);
    }

    // Duplicates the held NV12 up to `target` (inclusive) so every slot up to
    // an F5/F9/Stop call boundary has a real picture. `target` is fixed from
    // the call QPC; the loop never re-reads the clock (no recursive fill).
    bool FillTo(long long target, std::string* err) {
        // last_slot_ (fed input), not samples_ (encoder output): a restarted
        // encoder buffers inputs, so samples_ stays 0 while pictures are
        // already on the timeline. Gating on samples_ silently skipped gap
        // fills after F9 and shortened the file.
        if (last_slot_ < 0 || !have_hold_ || target <= last_slot_) return true;
        long long count = target - last_slot_;
        // Preserve the full requested interval, including a long held picture.
        for (long long i = 0; i < count; ++i) {
            if (!EncodeNv12(nv12_hold_, last_slot_ + 1, err)) return false;
            ++last_slot_;
        }
        return true;
    }

    bool Finalize(long long stop_ticks, std::string* err, StatusData* status) {
        // The last picture is held to the 60 Hz boundary of the pause click, so
        // the file spans exactly the wall clock from Start to Stop minus the
        // trimmed span. No extra encode: the mux extends the last sample's
        // duration (the tail frame stays on screen until the pause).
        // A restarted encoder may still hold every post-F9 picture internally
        // (samples_ == 0) until DRAIN; only a session with no picture at all is
        // an error here.
        if (samples_ == 0 && last_slot_ < 0) { *err = "no frames were captured"; return false; }
        long long end = SlotForTicks(stop_ticks) - shift_;
        if (end <= last_slot_) end = last_slot_ + 1;
        // Hold the last picture to the pause's 60 Hz boundary with real CFR
        // samples (reusing NV12), never by stretching one sample's duration.
        if (!FillTo(end - 1, err)) return false;
        if (enc_.mft) enc_.mft->ProcessMessage(MFT_MESSAGE_COMMAND_DRAIN, 0);
        if (!Pump(err)) return false;
        EncoderShutdown();
        if (samples_ == 0) { *err = "no frames were captured"; return false; }
        if (!FlushFileBuffers(h_spool_)) { *err = "spool flush failed"; return false; }
        if (enc_.seq_header.empty()) { *err = "encoder produced no H264 sequence header"; return false; }
        const std::wstring temp = out_dir_ + L"\\.part-" + std::to_wstring(GetCurrentProcessId()) + L"-" +
                                  std::to_wstring(GetTickCount64() & 0xffff) + L".mp4";
        if (!Mux(temp, err)) { DeleteFileW(temp.c_str()); return false; }
        ULONGLONG size = 0;
        HANDLE h = CreateFileW(temp.c_str(), GENERIC_READ, FILE_SHARE_READ, nullptr, OPEN_EXISTING, 0, nullptr);
        if (h != INVALID_HANDLE_VALUE) {
            LARGE_INTEGER li{}; if (GetFileSizeEx(h, &li)) size = (ULONGLONG)li.QuadPart;
            CloseHandle(h);
        }
        const std::wstring finalPath = NextFreeName();
        if (!MoveFileExW(temp.c_str(), finalPath.c_str(), MOVEFILE_WRITE_THROUGH)) {
            const DWORD e = GetLastError();
            DeleteFileW(temp.c_str());
            char buf[96]; std::snprintf(buf, sizeof(buf), "rename to final mp4 failed err=%lu", (unsigned long)e);
            *err = buf;
            return false;
        }
        status->last_path = finalPath;
        status->bytes = size;
        status->elapsed_ms = GetTickCount64() - started_tick_;
        status->encoded = samples_;
        status->keyframes = keyframes_;
        status->anchors = anchors_;
        CloseSpool();
        DeleteFileW(spool_path_.c_str());
        return true;
    }

    void Abort() {
        CloseSpool();
        DeleteFileW(spool_path_.c_str());
        EncoderShutdown();
    }

    int encoded() const { return samples_; }
    int keyframes() const { return keyframes_; }
    int anchors() const { return anchors_; }
    bool anchorValid() const { return anchor_valid_; }
    unsigned long long elapsed() const { return GetTickCount64() - started_tick_; }

private:
    static long long TimeForFrame(long long index) {
        // Exact CFR: round(index * 10,000,000 / 60) so durations alternate
        // 166666/166667 and no drift accumulates.
        return (index * 10000000LL + 30) / 60;
    }

    long long SlotForTicks(long long ticks) const {
        if (ticks <= 0 || qpf_ <= 0) return 0;
        const long long delta = ticks - qpc0_;
        return delta <= 0 ? 0 : (delta * QQT_MP4_FPS) / qpf_;
    }

    // Flushes every pending encoder output; used by F5 before the anchor is
    // taken so the anchor offset really is the end of the pre-F5 segment.
    bool Drain(std::string* err) {
        if (!enc_.mft) return true;
        const HRESULT hr = enc_.mft->ProcessMessage(MFT_MESSAGE_COMMAND_DRAIN, 0);
        if (FAILED(hr)) { *err = HrText("encoder drain", hr); return false; }
        return Pump(err);
    }

    // A fresh encoder guarantees the next sample is a self-contained IDR at
    // the anchor; the mux keeps one sequence header for the whole file.
    bool RestartEncoder(std::string* err) {
        EncoderShutdown();
        std::string openErr;
        if (!enc_.Open(&openErr)) { *err = openErr.empty() ? "encoder restart failed" : openErr; return false; }
        return true;
    }

    bool SeekSpool(unsigned long long offset) {
        LARGE_INTEGER li{}; li.QuadPart = (LONGLONG)offset;
        return SetFilePointerEx(h_spool_, li, nullptr, FILE_BEGIN) != 0;
    }

    bool AppendSample(const unsigned char* data, size_t size, bool key, long long slot, std::string* err) {
        // Strictly increasing spool slots are what lets the mux write one CFR
        // sample per slot; a repeated or reversed slot would reuse a PTS.
        if (samples_ > 0 && slot <= last_spool_slot_) {
            char b[96];
            std::snprintf(b, sizeof(b), "spool slot %lld after %lld", slot, last_spool_slot_);
            *err = b; return false;
        }
        SpoolRecordHeader hdr{};
        hdr.size = (unsigned int)size;
        hdr.flags = key ? 1u : 0u;
        hdr.slot = (unsigned long long)slot;
        DWORD written = 0;
        if (!WriteFile(h_spool_, &hdr, sizeof(hdr), &written, nullptr) || written != sizeof(hdr)) {
            *err = "spool write failed"; return false;
        }
        if (size && !WriteFile(h_spool_, data, (DWORD)size, &written, nullptr)) { *err = "spool write failed"; return false; }
        bytes_ += sizeof(hdr) + size;
        ++samples_;
        if (key) ++keyframes_;
        last_spool_slot_ = slot;
        return true;
    }

    // Reads the produced sample's real PTS back from the encoder output and
    // maps it onto the global 60 Hz slot: round(ts * 60 / 10,000,000), with
    // +0.5 slot so 166666 never floors into the previous frame. ProcessOutput
    // may lag one input or return several during Drain; the old "current input
    // index" made all of those share one wrong PTS.
    bool Pump(std::string* err) {
        for (;;) {
            MFT_OUTPUT_STREAM_INFO info{};
            if (FAILED(enc_.mft->GetOutputStreamInfo(0, &info))) { *err = "GetOutputStreamInfo failed"; return false; }
            const bool providesSamples = (info.dwFlags & MFT_OUTPUT_STREAM_PROVIDES_SAMPLES) != 0;
            IMFMediaBuffer* buf = nullptr;
            IMFSample* sample = nullptr;
            if (!providesSamples) {
                if (FAILED(MFCreateMemoryBuffer(info.cbSize, &buf)) || FAILED(MFCreateSample(&sample)) ||
                    FAILED(sample->AddBuffer(buf))) {
                    Release(sample); Release(buf);
                    *err = "output sample allocation failed";
                    return false;
                }
            }
            MFT_OUTPUT_DATA_BUFFER out{};
            out.dwStreamID = 0;
            out.pSample = sample;
            DWORD flags = 0;
            HRESULT hr = enc_.mft->ProcessOutput(0, 1, &out, &flags);
            if (hr == MF_E_TRANSFORM_NEED_MORE_INPUT) {
                Release(out.pSample); Release(buf);
                return true;
            }
            if (hr == MF_E_TRANSFORM_STREAM_CHANGE) {
                Release(out.pSample); Release(buf);
                IMFMediaType* outType = nullptr;
                if (SUCCEEDED(enc_.mft->GetOutputAvailableType(0, 0, &outType)) && outType) {
                    enc_.mft->SetOutputType(0, outType, 0);
                    outType->Release();
                }
                std::string e;
                enc_.RefreshOutputType(&e);
                if (!e.empty()) { *err = e; return false; }
                continue;
            }
            if (hr == MF_E_TRANSFORM_STREAM_CHANGE || FAILED(hr)) {
                Release(out.pSample); Release(buf);
                *err = HrText("encoder ProcessOutput", hr);
                return false;
            }
            IMFSample* produced = out.pSample ? out.pSample : sample;
            if (produced) {
                IMFMediaBuffer* contiguous = nullptr;
                BYTE* data = nullptr;
                DWORD length = 0;
                if (SUCCEEDED(produced->ConvertToContiguousBuffer(&contiguous)) && contiguous) {
                    contiguous->Lock(&data, nullptr, &length);
                    bool key = false;
                    UINT32 clean = 0;
                    if (SUCCEEDED(produced->GetUINT32(MFSampleExtension_CleanPoint, &clean)) && clean) key = true;
                    if (HasIdr(data, length)) key = true;
                    LONGLONG ts = 0;
                    if (FAILED(produced->GetSampleTime(&ts)) || ts < 0) {
                        contiguous->Unlock(); contiguous->Release();
                        Release(out.pSample); Release(buf);
                        *err = "encoder output has no valid sample time";
                        return false;
                    }
                    const long long slot = (ts * QQT_MP4_FPS + 5000000) / 10000000;
                    if (!AppendSample(data, length, key, slot, err)) {
                        contiguous->Unlock(); contiguous->Release();
                        Release(out.pSample); Release(buf);
                        return false;
                    }
                    contiguous->Unlock();
                    contiguous->Release();
                } else {
                    Release(out.pSample); Release(buf);
                    *err = "output buffer missing";
                    return false;
                }
            }
            if (!providesSamples) { Release(out.pSample); }
            else { Release(out.pSample); }
            Release(buf);
            if (enc_.seq_header.empty()) { std::string e; enc_.RefreshOutputType(&e); if (!e.empty()) { *err = e; return false; } }
        }
    }

    bool Mux(const std::wstring& temp, std::string* err) {
        // Pass 1 validates that spool slots are strictly increasing and keeps
        // them for a sanity count. Pass 2 writes strict CFR: sample i is
        // PTS = round(i * 1e7 / 60), DTS = PTS, duration = PTS(i+1) - PTS(i),
        // even when the slot numbers had to skip (bounded fill). Timestamps
        // start at the first kept picture.
        std::vector<long long> slots;
        if (!SeekSpool(0)) { *err = "spool seek failed"; return false; }
        for (;;) {
            SpoolRecordHeader hdr{};
            DWORD read = 0;
            if (!ReadFile(h_spool_, &hdr, sizeof(hdr), &read, nullptr) || read == 0) break;
            if (read != sizeof(hdr) || hdr.size > 32u * 1024u * 1024u) { *err = "spool record corrupt"; return false; }
            if (hdr.size) {
                LARGE_INTEGER skip{}; skip.QuadPart = hdr.size;
                if (!SetFilePointerEx(h_spool_, skip, nullptr, FILE_CURRENT)) { *err = "spool seek failed"; return false; }
            }
            const long long slot = (long long)hdr.slot;
            if (!slots.empty() && slot <= slots.back()) { *err = "spool slots not strictly increasing"; return false; }
            slots.push_back(slot);
        }
        if ((int)slots.size() != samples_) {
            char b[96]; std::snprintf(b, sizeof(b), "spool records %d vs %d samples", (int)slots.size(), samples_);
            *err = b; return false;
        }
        if (slots.empty()) { *err = "no frames were captured"; return false; }
        if (!SeekSpool(0)) { *err = "spool seek failed"; return false; }
        IMFAttributes* attrs = nullptr;
        IMFSinkWriter* writer = nullptr;
        IMFMediaType* outType = nullptr;
        IMFMediaType* inType = nullptr;
        HRESULT hr = MFCreateAttributes(&attrs, 2);
        if (SUCCEEDED(hr)) hr = attrs->SetGUID(MF_TRANSCODE_CONTAINERTYPE, MFTranscodeContainerType_MPEG4);
        if (SUCCEEDED(hr)) hr = attrs->SetUINT32(MF_SINK_WRITER_DISABLE_THROTTLING, TRUE);
        if (SUCCEEDED(hr)) hr = MFCreateSinkWriterFromURL(temp.c_str(), nullptr, attrs, &writer);
        Release(attrs);
        if (FAILED(hr)) { Release(writer); *err = HrText("MFCreateSinkWriterFromURL", hr); return false; }
        DWORD stream = 0;
        // Official pass-through requires identical compressed types. Build one
        // complete H264 type (encoder profile/level + real sequence header) and
        // give AddStream and SetInputMediaType the same attribute set.
        outType = MakeEncodedType(nullptr);
        if (outType && enc_.profile) outType->SetUINT32(MF_MT_MPEG2_PROFILE, (UINT32)enc_.profile);
        if (outType && enc_.level) outType->SetUINT32(MF_MT_MPEG2_LEVEL, (UINT32)enc_.level);
        if (outType) outType->SetBlob(MF_MT_MPEG_SEQUENCE_HEADER, enc_.seq_header.data(), (UINT32)enc_.seq_header.size());
        if (!outType || FAILED(hr = writer->AddStream(outType, &stream))) {
            Release(outType); Release(writer);
            *err = HrText("SinkWriter AddStream", hr); return false;
        }
        inType = nullptr;
        if (SUCCEEDED(MFCreateMediaType(&inType)) && inType) outType->CopyAllItems(inType);
        hr = inType ? writer->SetInputMediaType(stream, inType, nullptr) : E_OUTOFMEMORY;
        Release(inType);
        Release(outType);
        if (FAILED(hr)) { Release(writer); *err = HrText("SinkWriter SetInputMediaType(H264)", hr); return false; }
        hr = writer->BeginWriting();
        if (FAILED(hr)) { Release(writer); *err = HrText("SinkWriter BeginWriting", hr); return false; }

        int index = 0;
        bool ok = true;
        for (;;) {
            SpoolRecordHeader hdr{};
            DWORD read = 0;
            if (!ReadFile(h_spool_, &hdr, sizeof(hdr), &read, nullptr) || read == 0) break;
            if (read != sizeof(hdr) || hdr.size > 32u * 1024u * 1024u) { *err = "spool record corrupt"; ok = false; break; }
            std::vector<unsigned char> payload(hdr.size);
            if (hdr.size && (!ReadFile(h_spool_, payload.data(), hdr.size, &read, nullptr) || read != hdr.size)) {
                *err = "spool payload truncated"; ok = false; break;
            }
            const long long pts = TimeForFrame(index);
            const long long dur = TimeForFrame(index + 1) - pts;
            IMFMediaBuffer* buf = nullptr;
            IMFSample* sample = nullptr;
            HRESULT hr2 = MFCreateMemoryBuffer(hdr.size ? hdr.size : 1, &buf);
            BYTE* dst = nullptr;
            if (SUCCEEDED(hr2)) hr2 = buf->Lock(&dst, nullptr, nullptr);
            if (SUCCEEDED(hr2)) {
                if (hdr.size) std::memcpy(dst, payload.data(), hdr.size);
                buf->Unlock();
                buf->SetCurrentLength(hdr.size);
            }
            if (SUCCEEDED(hr2)) hr2 = MFCreateSample(&sample);
            if (SUCCEEDED(hr2)) hr2 = sample->AddBuffer(buf);
            if (SUCCEEDED(hr2)) hr2 = sample->SetSampleTime(pts);
            if (SUCCEEDED(hr2)) hr2 = sample->SetSampleDuration(dur);
            // No B-frames: DTS == PTS. Without an explicit DTS the MPEG-4 sink
            // treated every sample as decode time 0 and silently dropped most
            // of them (40 written -> 16 in the file).
            if (SUCCEEDED(hr2)) hr2 = sample->SetUINT64(MFSampleExtension_DecodeTimestamp, (UINT64)pts);
            if (SUCCEEDED(hr2) && (hdr.flags & 1)) sample->SetUINT32(MFSampleExtension_CleanPoint, 1);
            if (SUCCEEDED(hr2)) hr2 = writer->WriteSample(stream, sample);
            Release(sample);
            Release(buf);
            if (FAILED(hr2)) { *err = HrText("SinkWriter WriteSample", hr2); ok = false; break; }
            ++index;
        }
        if (ok && index != samples_) {
            char b[96]; std::snprintf(b, sizeof(b), "mux sample mismatch: %d vs %d", index, samples_);
            *err = b; ok = false;
        }
        HRESULT fin = writer->Finalize();
        Release(writer);
        if (ok && FAILED(fin)) { *err = HrText("SinkWriter Finalize", fin); ok = false; }
        if (!ok) DeleteFileW(temp.c_str());
        return ok;
    }

    std::wstring NextFreeName() const {
        SYSTEMTIME st{}; GetLocalTime(&st);
        wchar_t base[64];
        std::swprintf(base, 64, L"QQT-practice-%04d%02d%02d-%02d%02d%02d", st.wYear, st.wMonth, st.wDay,
                      st.wHour, st.wMinute, st.wSecond);
        for (int i = 0; i < 1000; ++i) {
            wchar_t name[96];
            std::swprintf(name, 96, L"%s-%03d.mp4", base, i);
            const std::wstring full = out_dir_ + L"\\" + name;
            if (GetFileAttributesW(full.c_str()) == INVALID_FILE_ATTRIBUTES) return full;
        }
        return out_dir_ + L"\\" + base + L"-xxx.mp4";
    }

    void CloseSpool() {
        if (h_spool_) { CloseHandle(h_spool_); h_spool_ = nullptr; }
    }
    void EncoderShutdown() { enc_.Close(); map_ = nullptr; }

    Encoder enc_;
    std::wstring out_dir_, install_dir_, spool_path_;
    HANDLE h_spool_ = nullptr;
    unsigned char* map_ = nullptr;
    std::vector<unsigned char> rgb_, nv12_, nv12_hold_;
    unsigned long long bytes_ = 0, anchor_offset_ = 0, started_tick_ = 0;
    int samples_ = 0, keyframes_ = 0, anchors_ = 0, anchor_samples_ = 0, anchor_keyframes_ = 0;
    bool anchor_valid_ = false, force_key_ = true, have_hold_ = false;
    long long qpc0_ = 0, qpf_ = 1, shift_ = 0, last_slot_ = -1;
    long long anchor_last_slot_ = 0, last_spool_slot_ = -1;
};

// ---------------------------------------------------------------- worker

std::wstring BuildOutDir(const std::wstring& install) {
    std::wstring dir = install;
    if (!dir.empty() && dir.back() != L'\\' && dir.back() != L'/') dir += L'\\';
    return dir + kOutDirName;
}

bool EnsureDir(const std::wstring& dir) {
    if (GetFileAttributesW(dir.c_str()) != INVALID_FILE_ATTRIBUTES) return true;
    return CreateDirectoryW(dir.c_str(), nullptr) != 0 || GetLastError() == ERROR_ALREADY_EXISTS;
}

DWORD WINAPI WorkerProc(void*) {
    Session session;
    std::string err;
    if (!EnsureMf(&err)) {
        Lock(); SetErrorLocked(err.empty() ? "Media Foundation unavailable" : err); Unlock();
    }
    for (;;) {
        WorkItem item;
        bool have = false, start = false, active = false;
        Lock();
        if (g_quit && !g_worker_active && g_queue.empty()) { Unlock(); break; }
        if (!g_worker_active && g_start_req) {
            g_start_req = false;
            g_worker_active = true;
            start = true;
        }
        active = g_worker_active;
        // Start must not pop anything: the first Frame/Mark/Rewind/Stop queued
        // while Media Foundation opened is real work and used to be discarded
        // by the `continue` below.
        if (active && !start && !g_queue.empty()) {
            item = std::move(g_queue.front());
            g_queue.pop_front();
            if (item.kind == kWorkFrame && g_queued_frames > 0) --g_queued_frames;
            have = true;
        }
        const std::wstring outDir = g_out_dir;
        const std::wstring installDir = g_install_dir;
        const long long origin = g_qpc0;
        Unlock();

        try {
        if (!active) { WaitForSingleObject(g_wake, 200); continue; }
        if (start) {
            err.clear();
            if (!session.Begin(outDir, installDir, origin, &err)) {
                Lock(); FailSessionLocked(err.empty() ? "recorder start failed" : err); Unlock();
                session.Abort();
                continue;
            }
            Lock();
            if (g_status.state == QQT_MP4_STARTING) g_status.state = QQT_MP4_RECORDING;
            g_anchor_ready = true;  // recording start is anchor 0
            Unlock();
            continue;               // pick up frames queued during startup
        }
        if (!have) { WaitForSingleObject(g_wake, 20); continue; }
        std::string e;
        if (item.kind == kWorkMark) {
            if (!session.Mark(item.call_ticks, &e)) {
                Lock(); FailSessionLocked(e); Unlock();
                session.Abort();
                continue;
            }
            Lock();
            g_status.encoded = session.encoded();
            g_status.keyframes = session.keyframes();
            g_status.anchors = session.anchors();
            g_anchor_ready = session.anchorValid();
            Unlock();
        } else if (item.kind == kWorkRewind) {
            if (!session.Rewind(item.call_ticks, &e)) {
                Lock(); FailSessionLocked(e); Unlock();
                session.Abort();
                continue;
            }
            Lock();
            ++g_status.rewinds;
            g_status.encoded = session.encoded();
            g_status.keyframes = session.keyframes();
            g_status.anchors = session.anchors();
            g_status.elapsed_ms = session.elapsed();
            g_anchor_ready = session.anchorValid();
            Unlock();
        } else if (item.kind == kWorkStop) {
            StatusData result;
            const bool ok = session.Finalize(item.call_ticks, &err, &result);
            Lock();
            g_worker_active = false;
            g_queue.clear();
            g_queued_frames = 0;
            g_start_req = false;
            g_anchor_ready = false;
            g_grant_slot = -1;
            if (ok && result.last_path.size()) {
                g_status.state = QQT_MP4_READY;
                g_status.last_path = result.last_path;
                g_status.bytes = result.bytes;
                g_status.elapsed_ms = result.elapsed_ms;
                g_status.encoded = result.encoded;
                g_status.keyframes = result.keyframes;
                g_status.anchors = result.anchors;
                g_status.error.clear();
            } else {
                SetErrorLocked(err.empty() ? "recorder finalize failed" : err);
            }
            Unlock();
            session.Abort();
        } else if (!session.Encode(std::move(item.frame), &e)) {
            Lock(); FailSessionLocked(e); Unlock();
            session.Abort();
        } else {
            Lock();
            g_status.encoded = session.encoded();
            g_status.keyframes = session.keyframes();
            g_status.anchors = session.anchors();
            g_status.elapsed_ms = session.elapsed();
            Unlock();
        }
        } catch (...) {
            // Never let a std::bad_alloc or MF exception cross the worker
            // thread boundary: that terminates the whole game process.
            Lock();
            FailSessionLocked("recorder exception");
            Unlock();
            session.Abort();
        }
    }
    return 0;
}

bool StartWorker(std::string* err) {
    if (g_thread) return true;
    g_wake = CreateEventW(nullptr, FALSE, FALSE, nullptr);
    if (!g_wake) { *err = "CreateEvent failed"; return false; }
    g_thread = CreateThread(nullptr, 0, WorkerProc, nullptr, 0, nullptr);
    if (!g_thread) { *err = "CreateThread failed"; CloseHandle(g_wake); g_wake = nullptr; return false; }
    return true;
}

}  // namespace

// ---------------------------------------------------------------- C ABI

extern "C" {

int QqtPracticeMp4Start(const wchar_t* install_dir) {
    try {
    if (!install_dir || !*install_dir) return 0;
    std::string err;
    if (!g_cs_ready) {
        InitializeCriticalSection(&g_cs);
        g_cs_ready = true;
    }
    const std::wstring outDir = BuildOutDir(install_dir);
    if (!EnsureDir(outDir)) {
        Lock(); SetErrorLocked("cannot create practice-videos directory"); Unlock();
        return 0;
    }
    if (!StartWorker(&err)) {
        Lock(); SetErrorLocked(err); Unlock();
        return 0;
    }
    // The 60 Hz timeline starts at the Start call, not at the first encoded
    // frame, so the file still covers the pause minus 0.
    LARGE_INTEGER q{}; QueryPerformanceCounter(&q);
    LARGE_INTEGER f{}; QueryPerformanceFrequency(&f);
    {
    CsScope cs;
    if (g_worker_active || g_start_req || g_status.state == QQT_MP4_RECORDING ||
        g_status.state == QQT_MP4_STARTING || g_status.state == QQT_MP4_FINALIZING) {
        return 0;  // never mix two recordings
    }
    g_queue.clear();
    g_queued_frames = 0;
    g_grant_slot = -1;
    g_next_slot = 0;
    g_qpc0 = q.QuadPart;
    g_qpf = f.QuadPart ? f.QuadPart : 1;
    g_mark_ticks = 0;
    g_status = StatusData();
    g_status.state = QQT_MP4_STARTING;
    g_out_dir = outDir;
    g_install_dir = install_dir;
    g_start_req = true;
    g_anchor_ready = false;
    }
    if (g_wake) SetEvent(g_wake);
    // Async on purpose: Media Foundation + the encoder open on the worker while
    // the game keeps rendering. Up to kQueue frames are sampled meanwhile and
    // any failure surfaces through status instead of a frozen Start call.
    return 1;
    } catch (...) {
        if (g_cs_ready) { Lock(); SetErrorLocked("recorder start exception"); Unlock(); }
        return 0;
    }
}

void QqtPracticeMp4Stop(void) {
    if (!g_cs_ready) return;
    LARGE_INTEGER q{}; QueryPerformanceCounter(&q);
    try {
        CsScope cs;
        if (g_status.state == QQT_MP4_RECORDING || g_status.state == QQT_MP4_STARTING) {
            WorkItem item;  // ordered after every frame sampled before the pause
            item.kind = kWorkStop;
            item.call_ticks = q.QuadPart;
            g_queue.push_back(std::move(item));
            g_status.state = QQT_MP4_FINALIZING;
        }
    } catch (...) {
        Lock(); FailSessionLocked("recorder stop exception"); Unlock();
    }
    if (g_wake) SetEvent(g_wake);
}

int QqtPracticeMp4Request(void) {
    if (!g_cs_ready) return 0;
    LARGE_INTEGER q{}; QueryPerformanceCounter(&q);
    int ok = 0;
    Lock();
    const bool live = g_status.state == QQT_MP4_RECORDING || g_status.state == QQT_MP4_STARTING;
    if (live && g_queued_frames < kQueue && g_qpf > 0) {
        // Fixed 60 Hz phase: the deadline of slot n is qpc0 + round(n*qpf/60).
        // A 64 fps Present loop therefore grants 60 distinct slots per second;
        // a relative `now - last >= qpf/60` test would grant only ~32.
        const long long now = q.QuadPart;
        long long slot = g_next_slot;
        if (now >= DeadlineFor(slot)) {
            while (now >= DeadlineFor(slot + 1)) ++slot;  // skip missed slots
            g_grant_slot = slot;
            g_next_slot = slot + 1;
            ok = 1;
        }
    }
    Unlock();
    return ok;
}

int QqtPracticeMp4Submit(const void* bgra, int width, int height, int stride) {
    try {
    if (!bgra || width < 8 || height < 8 || stride == 0) return 0;
    if (width > 8192 || height > 8192) return 0;
    Frame frame;
    const int absStride = stride < 0 ? -stride : stride;
    if (absStride < width * 4) return 0;
    frame.width = width;
    frame.height = height;
    frame.stride = stride;
    LARGE_INTEGER q{}; QueryPerformanceCounter(&q);
    frame.capture_ticks = q.QuadPart;
    frame.bgra.resize((size_t)absStride * height);
    std::memcpy(frame.bgra.data(), bgra, frame.bgra.size());
    if (!g_cs_ready) return 0;
    {
        CsScope cs;
        const bool live = g_status.state == QQT_MP4_RECORDING || g_status.state == QQT_MP4_STARTING;
        if (!live) return 0;
        frame.slot = g_grant_slot >= 0 ? g_grant_slot
                                       : (q.QuadPart - g_qpc0) * QQT_MP4_FPS / (g_qpf ? g_qpf : 1);
        g_grant_slot = -1;
        // Bounded: drop the oldest frame, never a control item, so F5/F9/pause
        // keep their position even when the encoder is momentarily behind.
        while (g_queued_frames >= kQueue) {
            for (auto it = g_queue.begin(); it != g_queue.end(); ++it) {
                if (it->kind == kWorkFrame) { g_queue.erase(it); --g_queued_frames; break; }
            }
            ++g_status.dropped;
        }
        WorkItem item;
        item.kind = kWorkFrame;
        item.frame = std::move(frame);
        g_queue.push_back(std::move(item));
        ++g_queued_frames;
        ++g_status.submitted;
    }
    if (g_wake) SetEvent(g_wake);
    return 1;
    } catch (...) {
        return 0;
    }
}

void QqtPracticeMp4Mark(void) {
    if (!g_cs_ready) return;
    LARGE_INTEGER q{}; QueryPerformanceCounter(&q);
    try {
        CsScope cs;
        const bool live = g_status.state == QQT_MP4_RECORDING || g_status.state == QQT_MP4_STARTING;
        // F5 can arrive from the panel button and the native hotkey at once; one
        // anchor per press is enough and keeps anchors/rewinds symmetric.
        if (live && q.QuadPart - g_mark_ticks > g_qpf / 5) {
            WorkItem item;
            item.kind = kWorkMark;
            item.call_ticks = q.QuadPart;
            g_queue.push_back(std::move(item));
            g_mark_ticks = q.QuadPart;
        }
    } catch (...) {
        Lock(); FailSessionLocked("recorder mark exception"); Unlock();
    }
    if (g_wake) SetEvent(g_wake);
}

int QqtPracticeMp4Rewind(void) {
    if (!g_cs_ready) return 0;
    LARGE_INTEGER q{}; QueryPerformanceCounter(&q);
    int ok = 0;
    try {
        CsScope cs;
        if (g_status.state == QQT_MP4_RECORDING && g_anchor_ready && g_worker_active) {
            // The caller only reaches this after the restore was verified; frames
            // sampled after F9 stay queued behind this item and are kept.
            WorkItem item;
            item.kind = kWorkRewind;
            item.call_ticks = q.QuadPart;
            g_queue.push_back(std::move(item));
            ok = 1;
        }
    } catch (...) {
        ok = 0;
    }
    if (ok && g_wake) SetEvent(g_wake);
    return ok;
}

void QqtPracticeMp4GetStatus(QqtPracticeMp4Status* out) {
    if (!out) return;
    std::memset(out, 0, sizeof(*out));
    if (!g_cs_ready) return;
    Lock();
    out->state = g_status.state;
    out->frames_submitted = g_status.submitted;
    out->frames_encoded = g_status.encoded;
    out->frames_dropped = g_status.dropped;
    out->anchors = g_status.anchors;
    out->rewinds = g_status.rewinds;
    out->keyframes = g_status.keyframes;
    out->elapsed_ms = g_status.elapsed_ms;
    out->bytes = g_status.bytes;
    out->last_path[0] = 0;
    if (!g_status.last_path.empty()) {
        wcsncpy(out->last_path, g_status.last_path.c_str(), 511);
        out->last_path[511] = 0;
    }
    out->error[0] = 0;
    if (!g_status.error.empty()) {
        std::strncpy(out->error, g_status.error.c_str(), 255);
        out->error[255] = 0;
    }
    Unlock();
}

int QqtPracticeMp4FlushForExit(unsigned timeout_ms) {
    if (!g_cs_ready || !g_thread) return 1;
    QqtPracticeMp4Stop();
    Lock(); g_quit = true; Unlock();
    if (g_wake) SetEvent(g_wake);
    const DWORD r = WaitForSingleObject(g_thread, timeout_ms ? timeout_ms : 15000);
    if (r == WAIT_OBJECT_0) {
        CloseHandle(g_thread); g_thread = nullptr;
        if (g_wake) { CloseHandle(g_wake); g_wake = nullptr; }
        return 1;
    }
    return 0;
}

}  // extern "C"
