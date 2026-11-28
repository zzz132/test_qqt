// Stub-only syntax check for the guarded features.cpp insertions.
//
// This does not build or link qqtfeatures.pyd, does not include the real
// features.cpp, and does not call any game or Win32 API.  It proves that the
// inserted blocks parse against the frozen constant names and the QA header.
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <cstdint>
#include <cstring>

#include "qqt_private_input_qa.h"

struct PyObject;
static int parse(PyObject*, const char*, ...) { return 0; }
static PyObject* buildValue(const char*, ...) { return nullptr; }

static bool supported = true;
namespace qqt_bubble_fallback { static uint64_t contextRevision = 1; }
static unsigned g_inputPollInstalled = 0;
static bool installPracticeInputPoll() { return true; }

static void* clientLayer() {
    return reinterpret_cast<void*>(static_cast<uintptr_t>(0x806a78));
}

static bool inPractice() { return false; }

template <class T>
static T& field(void* pointer, unsigned offset) {
    return *reinterpret_cast<T*>(static_cast<unsigned char*>(pointer) + offset);
}

namespace practice_checkpoint {
constexpr uintptr_t kLayer = 0x806a78;
constexpr size_t kOffGame = 0x7d4;
constexpr size_t kOffMap = 0x18;
constexpr size_t kOffState = 0x08;
constexpr size_t kOffPlayer = 0x4b34;
constexpr size_t kOffRule = 0x4ea4;
constexpr size_t kOffClock = 0x4b48;
constexpr size_t kOffInputManager = 0x5c8;
constexpr size_t kOffInputCodeLeft = 0x4f;
constexpr size_t kOffInputCodeRight = 0x50;
constexpr size_t kOffInputCodeUp = 0x51;
constexpr size_t kOffInputCodeDown = 0x52;
enum class Phase { Idle, Replay, Failed };
inline Phase phase() { return Phase::Idle; }
inline uint32_t sceneMode() { return 1; }
} // namespace practice_checkpoint

static bool practiceInputCodes(void* manager, uint8_t codes[32]) {
    auto* bytes = static_cast<unsigned char*>(manager);
    if (!bytes) return false;
    for (int index = 0; index < 32; ++index) codes[index] = bytes[0x4f + index];
    return true;
}

static void practiceInputApply(unsigned char* keys, const uint8_t codes[32],
                               uint32_t mask) {
    std::memset(keys, 0, 256);
    for (int bit = 0; bit < 32; ++bit)
        if (codes[bit] && (mask & (1u << bit))) keys[codes[bit]] = 0x80;
}

#include "features_qa_state.inc"
#include "features_qa_methods.inc"

// The real features.cpp references these from practiceInputFillBuffer and the
// method table; this stub references them only to keep -Wunused-function
// meaningful for the rest of the block.
void syntaxCheckUses() {
    (void)&qqt_private_input_qa_native::poll;
    (void)&qqt_private_input_qa_native::cancel;
    (void)&qqtPrivateInputQaArmPy;
    (void)&qqtPrivateInputQaStatusPy;
}
