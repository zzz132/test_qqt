#pragma once
// Compact local input data, replayed by the real native engine. No video,
// heap image, pointer relocation, external process or network sender.
// Include after practice_checkpoint_native.h and practice_record_qbv_file.cpp.
namespace QqtPracticeDataReplay {
using namespace qqt_practice_checkpoint_v2;
namespace Native = qqt_practice_checkpoint_native;
inline constexpr unsigned char Magic[8] = {'Q','Q','T','P','R','1','4',0};

inline Refusal Save(unsigned slot, const Package& source) {
    Package compact = source;
    const Refusal boundary = validateReplayInputs(compact);
    if (boundary != Refusal::Ok) return boundary;
    // FA2 is an output of the native input/AI step, not an independent input.
    // Real-game proof: removing all 219 movement packets from the 35 s
    // banana/glue/bubble/damage journal still verifies c6de923d1bec44b2.
    compact.entries.erase(std::remove_if(compact.entries.begin(), compact.entries.end(),
        [](const Entry& entry) { return entry.kind == Kind::LocalMove; }), compact.entries.end());
    std::vector<uint8_t> raw;
    Refusal code = encode(compact, raw);
    if (code != Refusal::Ok) return code;
    size_t zippedSize = 0;
    unsigned char* zipped = QqtPracticeQbv::Compress(raw.data(), raw.size(), zippedSize, 9);
    if (!zipped) return Refusal::Io;
    std::vector<uint8_t> file(Magic, Magic + sizeof(Magic));
    file.insert(file.end(), zipped, zipped + zippedSize);
    std::free(zipped);
    const auto path = Native::slotPath(slot, L"qpr");
    if (path.empty()) return Refusal::Path;
    return Native::writeWholeFile(path, file.data(), file.size()) ? Refusal::Ok : Refusal::Io;
}

inline Refusal Load(unsigned slot, Package& package, uint32_t* diskBytes = nullptr) {
    const auto path = Native::slotPath(slot, L"qpr");
    if (path.empty()) return Refusal::Path;
    std::vector<uint8_t> file;
    if (!Native::readWholeFile(path, file)) return Refusal::Io;
    if (file.size() <= sizeof(Magic) || std::memcmp(file.data(), Magic, sizeof(Magic)))
        return Refusal::BadMagic;
    unsigned char* raw = nullptr;
    size_t rawSize = 0;
    if (!QqtPracticeQbv::Inflate(file.data() + sizeof(Magic), file.size() - sizeof(Magic), raw, rawSize))
        return Refusal::BadPayload;
    Refusal code = decode(raw, rawSize, package);
    std::free(raw);
    if (code == Refusal::Ok) code = validateReplayInputs(package);
    if (code == Refusal::Ok && diskBytes) *diskBytes = static_cast<uint32_t>(file.size());
    return code;
}
} // namespace QqtPracticeDataReplay
