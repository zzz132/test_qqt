// Real-byte acceptance for the complete QBV writer.
//
// Two layers:
//   A. The client's own QBV files (Tutorial1/3 and the two practice recordings)
//      are inflated, parsed with this module and re-serialized; the rebuild must
//      equal the inflated bytes exactly. That is the same-build proof that the
//      module's layout is the native layout - no fixture is invented.
//   B. End to end through RewriteNativeSave on a copied sample inside a
//      temporary Record\<uin> tree: the complete log must replace the native
//      directory, repeated saves must keep working, and every refusal path must
//      leave the native file byte-identical.
//
// The container image passed to RewriteNativeSave only carries the values the
// cross-check reads (count, block 0 id, first/last ring tick); it is built from
// the parsed sample, so the check is exercised with the real numbers.
//
// Usage: practice_record_qbv_file_test.exe <workdir> <sample.qbv> [<sample.qbv>...]
#include "practice_record_qbv_file.cpp"

#include <cstdio>
#include <string>
#include <vector>

namespace {
int checks = 0;
int failures = 0;
void check(const char* name, bool ok) {
    ++checks;
    if (!ok) {
        ++failures;
        std::printf("FAIL %s\n", name);
    }
}

using namespace QqtPracticeQbv;

std::vector<unsigned char> readFile(const wchar_t* path) {
    std::vector<unsigned char> out;
    unsigned char* data = nullptr;
    size_t size = 0;
    if (!ReadWholeFile(path, data, size)) return out;
    out.assign(data, data + size);
    std::free(data);
    return out;
}

bool writeFile(const wchar_t* path, const std::vector<unsigned char>& data) {
    return WriteAtomic(path, data.data(), data.size());
}

bool sameBytes(const std::vector<unsigned char>& a, const std::vector<unsigned char>& b) {
    return a.size() == b.size() && (a.empty() || std::memcmp(a.data(), b.data(), a.size()) == 0);
}

// Container image large enough for the cross-check fields.
struct ContainerImage {
    std::vector<unsigned char> storage;
    explicit ContainerImage(const Parsed& parsed) {
        storage.assign(0x44e2c + 0xa090 + static_cast<size_t>(parsed.count) * 0x20 + 0x20, 0);
        auto* container = storage.data() + 0x44e2c;
        std::memcpy(container + 0x04, parsed.envelope.header, 16);
        const uint32_t second = parsed.envelope.fixed[0].second;
        std::memcpy(container + 0x14 + 4, &second, 4);
        uint32_t count = parsed.count;
        std::memcpy(container + 0xa08c, &count, 4);
        for (uint32_t i = 0; i < parsed.count; ++i) {
            uint32_t tick = parsed.entries[i].tick;
            std::memcpy(container + 0xa090 + static_cast<size_t>(i) * 0x20 + 0x04, &tick, 4);
        }
    }
    void* layer() { return storage.data(); }
};

struct LogBuilder {
    Log log;
    std::vector<unsigned char> payload;
    void add(uint32_t tick, uint16_t schema, uint32_t sequence, unsigned fill, uint16_t length,
             uint32_t tail0 = 0, uint32_t tail1 = 0) {
        payload.assign(length, static_cast<unsigned char>(fill));
        log.Append(tick, schema, sequence, payload.data(), length, tail0, tail1);
    }
};

std::vector<unsigned char> inflateOrEmpty(const std::vector<unsigned char>& disk) {
    std::vector<unsigned char> out;
    unsigned char* raw = nullptr;
    size_t rawSize = 0;
    if (!Inflate(disk.data(), disk.size(), raw, rawSize)) return out;
    out.assign(raw, raw + rawSize);
    std::free(raw);
    return out;
}

void reportSample(const wchar_t* path) {
    const std::vector<unsigned char> disk = readFile(path);
    check("sample-file-read", !disk.empty());
    if (disk.empty()) return;
    const std::vector<unsigned char> raw = inflateOrEmpty(disk);
    check("sample-inflate", !raw.empty());
    if (raw.empty()) return;
    Parsed parsed;
    check("sample-parse", ParseRaw(raw.data(), raw.size(), parsed));
    if (!parsed.count && failures) return;
    check("sample-rebuild-identical", RebuildIdentical(raw.data(), raw.size(), parsed));
    check("sample-count-positive", parsed.count > 0);
    check("sample-count-below-player", parsed.count <= NativePlayerSlots);
    check("sample-block0-id", parsed.envelope.fixed[0].second == 4001);
    check("sample-schema", parsed.count && parsed.entries[0].schema >= 0xfa2 &&
                               parsed.entries[0].schema <= 0xfa5);
    // Round-trip through this module's compressor: the resulting stream must
    // inflate back to the same raw bytes.
    size_t compressedSize = 0;
    unsigned char* compressed = Compress(raw.data(), raw.size(), compressedSize);
    check("sample-compress", compressed != nullptr && compressedSize != 0);
    if (compressed) {
        unsigned char* back = nullptr;
        size_t backSize = 0;
        const bool ok = Inflate(compressed, compressedSize, back, backSize);
        check("sample-compress-roundtrip",
              ok && backSize == raw.size() && std::memcmp(back, raw.data(), raw.size()) == 0);
        std::free(back);
        std::printf("sample entries=%u raw=%zu disk=%zu our_compressed=%zu\n", parsed.count,
                    raw.size(), disk.size(), compressedSize);
        std::free(compressed);
    }
}

std::wstring join(const std::wstring& a, const wchar_t* b) {
    std::wstring out = a;
    if (!out.empty() && out.back() != L'\\') out.push_back(L'\\');
    out += b;
    return out;
}

}  // namespace

int wmain(int argc, wchar_t** argv) {
    if (argc < 3) {
        std::printf("usage: %ls <workdir> <sample.qbv> [<sample.qbv>...]\n", argv[0]);
        return 2;
    }
    // The client's zlib1.dll is loaded from the sample's directory tree;
    // nothing is copied or installed. Inside the game the module uses the
    // already loaded DLL instead.
    {
        std::wstring directory = argv[2];
        const size_t slash = directory.find_last_of(L"\\/");
        if (slash != std::wstring::npos) directory.resize(slash);
        bool loaded = false;
        for (int depth = 0; depth < 4 && !directory.empty(); ++depth) {
            std::wstring candidate = directory + L"\\zlib1.dll";
            const DWORD attributes = GetFileAttributesW(candidate.c_str());
            if (attributes != INVALID_FILE_ATTRIBUTES) {
                loaded = LoadLibraryW(candidate.c_str()) != nullptr;
                std::printf("zlib_load=%d depth=%d error=%lu\n", loaded ? 1 : 0, depth,
                            loaded ? 0ul : GetLastError());
                if (loaded) break;
            }
            const size_t parent = directory.find_last_of(L"\\/");
            if (parent == std::wstring::npos) break;
            directory.resize(parent);
        }
    }
    const std::wstring work = argv[1];
    for (int i = 2; i < argc; ++i) reportSample(argv[i]);

    // --- B. end-to-end rewrite on a real sample -----------------------------
    const std::wstring recordRoot = join(join(work, L"Record"), L"252003723");
    CreateDirectoryW(work.c_str(), nullptr);
    CreateDirectoryW(join(work, L"Record").c_str(), nullptr);
    CreateDirectoryW(recordRoot.c_str(), nullptr);
    const std::wstring target = join(recordRoot, L"fixture.qbv");
    const std::vector<unsigned char> sampleDisk = readFile(argv[2]);
    const std::vector<unsigned char> sampleRaw = inflateOrEmpty(sampleDisk);
    Parsed sampleParsed;
    if (!sampleDisk.empty() && !sampleRaw.empty() &&
        ParseRaw(sampleRaw.data(), sampleRaw.size(), sampleParsed)) {
        ContainerImage container(sampleParsed);
        wchar_t previous[400] = {};
        GetCurrentDirectoryW(400, previous);
        SetCurrentDirectoryW(work.c_str());

        // 1. normal rewrite: the native directory is replaced by the log.
        check("rewrite-write-sample", writeFile(target.c_str(), sampleDisk));
        static LogBuilder first;   // Log is ~14 MB: never place it on the stack
        first.add(3000, 0x0fa2, 1, 0x11, 29);
        first.add(3000, 0x0fa2, 2, 0x22, 29);
        first.add(3032, 0x0fa3, 3, 0x33, 15);
        FILETIME since{};
        GetSystemTimeAsFileTime(&since);
        WriteOutcome outcome = RewriteNativeSave(container.layer(), 252003723u, since, first.log);
        check("rewrite-ok", outcome.status == WriteOk);
        check("rewrite-entries", outcome.entries == 3);
        check("rewrite-native-entries", outcome.nativeEntries == sampleParsed.count);
        check("rewrite-raw-bytes", outcome.rawBytes > 0);
        std::vector<unsigned char> rewritten = inflateOrEmpty(readFile(target.c_str()));
        Parsed parsedRewritten;
        check("rewrite-parse", ParseRaw(rewritten.data(), rewritten.size(), parsedRewritten));
        check("rewrite-count", parsedRewritten.count == 3);
        check("rewrite-ticks", parsedRewritten.count == 3 &&
                                   parsedRewritten.entries[0].tick == 3000 &&
                                   parsedRewritten.entries[2].tick == 3032);
        check("rewrite-schemas", parsedRewritten.count == 3 &&
                                     parsedRewritten.entries[2].schema == 0x0fa3);
        check("rewrite-envelope-kept",
              parsedRewritten.envelope.header[1] == sampleParsed.envelope.header[1] &&
                  parsedRewritten.envelope.fixed[0].length == sampleParsed.envelope.fixed[0].length &&
                  parsedRewritten.envelope.extraCount == sampleParsed.envelope.extraCount &&
                  parsedRewritten.envelope.extra[0].length == sampleParsed.envelope.extra[0].length);
        check("rewrite-not-native-bytes", !sameBytes(rewritten, sampleRaw));

        // 2. repeated save: the native writer (0x5a35fb) rewrites the file from
        // the container each time, so the test restores the native sample first;
        // the log keeps growing and the file follows it.
        check("rewrite-rewrite-native", writeFile(target.c_str(), sampleDisk));
        first.add(3199, 0x0fa2, 4, 0x44, 29);
        first.add(3199, 0x0fa4, 5, 0x55, 20);
        outcome = RewriteNativeSave(container.layer(), 252003723u, since, first.log);
        check("rewrite-repeat-ok", outcome.status == WriteOk && outcome.entries == 5);
        rewritten = inflateOrEmpty(readFile(target.c_str()));
        check("rewrite-repeat-parse", ParseRaw(rewritten.data(), rewritten.size(), parsedRewritten) &&
                                          parsedRewritten.count == 5);

        // 2b. long session: the native ring stops at 0x400 events, the log does
        // not. A 3000-event log must reach the file complete, with the native
        // envelope and the first/last ticks of the whole session.
        {
            static LogBuilder longSession;
            for (unsigned i = 0; i < 3000; ++i)
                longSession.add(3000 + i * 16, 0x0fa2, i + 1, static_cast<unsigned char>(i), 29);
            check("long-restore-native", writeFile(target.c_str(), sampleDisk));
            WriteOutcome longOutcome =
                RewriteNativeSave(container.layer(), 252003723u, since, longSession.log);
            check("long-ok", longOutcome.status == WriteOk);
            check("long-entries", longOutcome.entries == 3000);
            check("long-above-native-ring", longOutcome.entries > 0x400);
            check("long-native-entries", longOutcome.nativeEntries == sampleParsed.count);
            std::vector<unsigned char> longRaw = inflateOrEmpty(readFile(target.c_str()));
            Parsed longParsed;
            check("long-parse", ParseRaw(longRaw.data(), longRaw.size(), longParsed));
            check("long-count", longParsed.count == 3000);
            check("long-first-tick", longParsed.count == 3000 && longParsed.entries[0].tick == 3000);
            check("long-last-tick",
                  longParsed.count == 3000 && longParsed.entries[2999].tick == 3000 + 2999u * 16);
            check("long-last-payload",
                  longParsed.count == 3000 && longParsed.entries[2999].length == 29 &&
                      longParsed.payload[longParsed.entries[2999].payloadOffset] ==
                          static_cast<unsigned char>(2999));
            check("long-below-player-slots", longParsed.count <= NativePlayerSlots);
            std::printf("long_session entries=%u raw=%zu compressed=%zu\n", longOutcome.entries,
                        longOutcome.rawBytes, longOutcome.compressedBytes);
        }

        // 2c. directory bound: MaxEntries is accepted, MaxEntries+1 is an
        // overflow that must not write anything.
        {
            static LogBuilder capacity;
            for (unsigned i = 0; i < MaxEntries; ++i)
                capacity.add(3000 + i, 0x0fa2, i + 1, 0x7f, 29);
            check("capacity-count", capacity.log.Count() == MaxEntries);
            check("capacity-restore-native", writeFile(target.c_str(), sampleDisk));
            WriteOutcome capacityOutcome =
                RewriteNativeSave(container.layer(), 252003723u, since, capacity.log);
            check("capacity-ok", capacityOutcome.status == WriteOk);
            check("capacity-entries", capacityOutcome.entries == MaxEntries);
            check("capacity-under-player", capacityOutcome.entries <= NativePlayerSlots);
            std::printf("capacity_session entries=%u raw=%zu compressed=%zu\n",
                        capacityOutcome.entries, capacityOutcome.rawBytes,
                        capacityOutcome.compressedBytes);
            const unsigned char extra[1] = {1};
            check("capacity-overflow-append",
                  !capacity.log.Append(1, 0x0fa2, 0, extra, 1, 0, 0) &&
                      capacity.log.Overflowed());
            check("capacity-restore-native-2", writeFile(target.c_str(), sampleDisk));
            const std::vector<unsigned char> before = readFile(target.c_str());
            const WriteOutcome overflowed =
                RewriteNativeSave(container.layer(), 252003723u, since, capacity.log);
            check("capacity-overflow-refused",
                  overflowed.status == WriteOverflow &&
                      sameBytes(before, readFile(target.c_str())));
        }

        // 3. refusals leave the native file untouched. The native sample is
        // restored first so every refusal is reached with a valid native file.
        auto expectRefusal = [&](const char* name, int status, const Log& log,
                                 const FILETIME& at) {
            check("rewrite-restore-native", writeFile(target.c_str(), sampleDisk));
            const std::vector<unsigned char> before = readFile(target.c_str());
            WriteOutcome refused = RewriteNativeSave(container.layer(), 252003723u, at, log);
            const std::vector<unsigned char> after = readFile(target.c_str());
            check(name, refused.status == status && sameBytes(before, after));
        };
        static Log emptyLog;
        expectRefusal("refuse-empty-log", WriteNoEvents, emptyLog, since);
        static Log overflowLog;
        {
            const unsigned char body[1] = {1};
            overflowLog.Append(3000, 0x0fa2, 1, body, 1, 0, 0);
            overflowLog.MarkOverflow();
        }
        expectRefusal("refuse-overflow", WriteOverflow, overflowLog, since);
        FILETIME future{};
        GetSystemTimeAsFileTime(&future);
        ULARGE_INTEGER bump{};
        bump.LowPart = future.dwLowDateTime;
        bump.HighPart = future.dwHighDateTime;
        bump.QuadPart += 3600ULL * 10000000ULL;
        future.dwLowDateTime = bump.LowPart;
        future.dwHighDateTime = bump.HighPart;
        expectRefusal("refuse-find", WriteFindFailed, first.log, future);

        // A native file whose bytes this module cannot reproduce must not be
        // overwritten: a stale head byte breaks the parse, an extra directory
        // entry breaks the count. Both leave the file untouched.
        std::vector<unsigned char> corrupt = sampleRaw;
        corrupt.push_back(0);
        size_t compressedSize = 0;
        unsigned char* stream = Compress(corrupt.data(), corrupt.size(), compressedSize);
        check("corrupt-compress", stream != nullptr);
        if (stream) {
            writeFile(target.c_str(), std::vector<unsigned char>(stream, stream + compressedSize));
            std::free(stream);
            const std::vector<unsigned char> before = readFile(target.c_str());
            const WriteOutcome refused =
                RewriteNativeSave(container.layer(), 252003723u, since, first.log);
            check("refuse-parse", refused.status == WriteParseFailed &&
                                      sameBytes(before, readFile(target.c_str())));
        }

        // Layout drift: the container no longer agrees with the file.
        writeFile(target.c_str(), sampleDisk);
        ContainerImage drifted(sampleParsed);
        uint32_t driftedCount = sampleParsed.count + 1;
        std::memcpy(drifted.storage.data() + 0x44e2c + 0xa08c, &driftedCount, 4);
        const std::vector<unsigned char> before = readFile(target.c_str());
        const WriteOutcome drift =
            RewriteNativeSave(drifted.layer(), 252003723u, since, first.log);
        check("refuse-native-mismatch", drift.status == WriteNativeMismatch &&
                                            sameBytes(before, readFile(target.c_str())));

        // A foreign id in block 0 is also a layout mismatch.
        ContainerImage wrongId(sampleParsed);
        uint32_t id = 4002;
        std::memcpy(wrongId.storage.data() + 0x44e2c + 0x14 + 4, &id, 4);
        check("refuse-wrong-block-id",
              RewriteNativeSave(wrongId.layer(), 252003723u, since, first.log).status ==
                  WriteNativeMismatch);

        SetCurrentDirectoryW(previous);
    } else {
        check("fixture-parse", false);
    }

    std::printf("{\"checks\":%d,\"failures\":%d,\"real_samples\":%d}\n", checks, failures,
                argc - 2);
    return failures ? 1 : 0;
}
