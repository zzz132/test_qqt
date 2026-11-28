#include "practice_record_qbv.h"
#include <new>

// File side of the complete QBV writer. Everything here is Win32 plus the
// zlib1.dll C API the client already loads:
//   compressBound(unsigned long) / compress2(unsigned char*, unsigned long*,
//               const unsigned char*, unsigned long, int) / uncompress(...)
// llvm-readobj on this client's zlib1.dll lists undecorated compress,
// compress2, compressBound and uncompress, so no decorated/stdcall ABI is
// assumed. The compressed stream written here is a standard zlib stream; the
// client inflates it with its statically linked zlib 1.1.3, which accepts the
// format regardless of the producing zlib version. Byte identity of the
// *compressed* file is therefore not claimed - only identity of the inflated
// layout, which the runtime check below verifies.
namespace QqtPracticeQbv {

struct WriteOutcome {
    int status = 0;              // 0 ok; see WriteStatus
    unsigned entries = 0;
    unsigned nativeEntries = 0;  // directory size of the native file we replaced
    size_t rawBytes = 0;
    size_t compressedBytes = 0;
    size_t nativeRawBytes = 0;
    bool reusedEnvelope = false;  // no new native file: envelope came from the cache
    bool hasEnvelope = false;     // `envelope` below is valid
    Envelope envelope;            // envelope this rewrite used (for the caller cache)
    wchar_t path[512] = {};
};

enum WriteStatus {
    WriteOk = 0,
    WriteNoEnvelope = 1,        // kept: the container reader is no longer used
    WriteNoEvents = 2,
    WriteOverflow = 3,
    WriteSnapshotFailed = 4,
    WriteCompressUnavailable = 5,
    WriteCompressFailed = 6,
    WriteFindFailed = 7,
    WriteWriteFailed = 9,
    WriteVerifyFailed = 11,
    WriteBuildFailed = 12,
    WriteReadFailed = 13,
    WriteParseFailed = 14,
    WriteNativeMismatch = 15,   // this build's layout differs -> do not touch it
    WriteTooLarge = 16,
};

using Compress2Fn = int (*)(unsigned char*, unsigned long*, const unsigned char*, unsigned long, int);
using CompressBoundFn = unsigned long (*)(unsigned long);
using UncompressFn = int (*)(unsigned char*, unsigned long*, const unsigned char*, unsigned long);

inline bool LoadZlib(HMODULE& module, Compress2Fn& compress2, CompressBoundFn& compressBound,
                     UncompressFn& uncompress) {
    if (!module) module = GetModuleHandleW(L"zlib1.dll");
    if (!module) module = LoadLibraryW(L"zlib1.dll");
    if (!module) return false;
    compress2 = reinterpret_cast<Compress2Fn>(GetProcAddress(module, "compress2"));
    compressBound = reinterpret_cast<CompressBoundFn>(GetProcAddress(module, "compressBound"));
    uncompress = reinterpret_cast<UncompressFn>(GetProcAddress(module, "uncompress"));
    return compress2 && compressBound && uncompress;
}

// Compresses a raw QBV buffer into the zlib container the native writer also
// produces. Returns a malloc'd buffer (caller frees) or nullptr.
inline unsigned char* Compress(const unsigned char* raw, size_t size, size_t& outSize, int level = 6) {
    outSize = 0;
    static HMODULE module = nullptr;
    static Compress2Fn compress2 = nullptr;
    static CompressBoundFn compressBound = nullptr;
    static UncompressFn uncompress = nullptr;
    if (!LoadZlib(module, compress2, compressBound, uncompress)) return nullptr;
    const unsigned long bound = compressBound(static_cast<unsigned long>(size));
    if (!bound) return nullptr;
    auto* out = static_cast<unsigned char*>(std::malloc(bound));
    if (!out) return nullptr;
    unsigned long length = bound;
    const int rc = compress2(out, &length, raw, static_cast<unsigned long>(size), level);
    if (rc != 0 || !length) {
        std::free(out);
        return nullptr;
    }
    outSize = length;
    return out;
}

// Inflates a file read from disk. The uncompressed size is not stored in the
// file, so the buffer grows until uncompress succeeds or MaxRawBytes is hit.
inline bool Inflate(const unsigned char* source, size_t sourceSize, unsigned char*& out,
                    size_t& outSize) {
    out = nullptr;
    outSize = 0;
    if (!source || !sourceSize) return false;
    static HMODULE module = nullptr;
    static Compress2Fn compress2 = nullptr;
    static CompressBoundFn compressBound = nullptr;
    static UncompressFn uncompress = nullptr;
    if (!LoadZlib(module, compress2, compressBound, uncompress)) return false;
    size_t capacity = sourceSize * 8 + 4096;
    if (capacity < 0x10000) capacity = 0x10000;
    while (capacity <= MaxRawBytes) {
        auto* buffer = static_cast<unsigned char*>(std::malloc(capacity));
        if (!buffer) return false;
        unsigned long length = static_cast<unsigned long>(capacity);
        const int rc = uncompress(buffer, &length, source, static_cast<unsigned long>(sourceSize));
        if (rc == 0 && length) {
            out = buffer;
            outSize = length;
            return true;
        }
        std::free(buffer);
        if (rc != -5) return false;   // Z_BUF_ERROR is the only retryable result
        capacity *= 2;
    }
    return false;
}

inline void AppendText(wchar_t* buffer, size_t capacity, const wchar_t* text) {
    if (!buffer || !capacity || !text) return;
    size_t used = 0;
    while (used + 1 < capacity && buffer[used]) ++used;
    while (used + 1 < capacity && *text) buffer[used++] = *text++;
    buffer[used] = 0;
}

// Decimal append without printf formatting (no locale, no secure-CRT API).
inline void AppendUint(wchar_t* buffer, size_t capacity, unsigned value) {
    if (!buffer || !capacity) return;
    size_t used = 0;
    while (used + 1 < capacity && buffer[used]) ++used;
    wchar_t digits[12] = {};
    size_t count = 0;
    do {
        digits[count++] = static_cast<wchar_t>(L'0' + value % 10);
        value /= 10;
    } while (value && count < sizeof(digits) / sizeof(digits[0]));
    while (count && used + 1 < capacity) buffer[used++] = digits[--count];
    buffer[used] = 0;
}

// Finds the newest Record\<uin>\*.qbv written at or after `since`. The native
// save names the file itself (a localized date/time string), so the file is
// located by directory and modified time rather than by rebuilding its name.
// The 2 s slack absorbs the filesystem timestamp granularity of a save that was
// just requested; two saves closer than that are not a supported flow (the
// native container stops at the first save).
inline bool FindNewestRecording(uint32_t uin, const FILETIME& since, wchar_t* directory,
                                size_t directoryCapacity, wchar_t* newest, size_t newestCapacity) {
    if (!directory || !newest || !newestCapacity) return false;
    wchar_t cwd[400] = {};
    if (!GetCurrentDirectoryW(static_cast<DWORD>(sizeof(cwd) / sizeof(cwd[0])), cwd)) return false;
    directory[0] = 0;
    AppendText(directory, directoryCapacity, cwd);
    AppendText(directory, directoryCapacity, L"\\Record\\");
    AppendUint(directory, directoryCapacity, uin);
    wchar_t pattern[640] = {};
    AppendText(pattern, sizeof(pattern) / sizeof(pattern[0]), directory);
    AppendText(pattern, sizeof(pattern) / sizeof(pattern[0]), L"\\*.qbv");
    ULARGE_INTEGER floor{};
    floor.LowPart = since.dwLowDateTime;
    floor.HighPart = since.dwHighDateTime;
    floor.QuadPart = floor.QuadPart > 20000000ULL ? floor.QuadPart - 20000000ULL : 0;
    FILETIME oldest{};
    oldest.dwLowDateTime = floor.LowPart;
    oldest.dwHighDateTime = floor.HighPart;
    WIN32_FIND_DATAW data{};
    HANDLE handle = FindFirstFileW(pattern, &data);
    if (handle == INVALID_HANDLE_VALUE) return false;
    bool found = false;
    FILETIME best{};
    wchar_t bestName[300] = {};
    do {
        if (data.dwFileAttributes & FILE_ATTRIBUTE_DIRECTORY) continue;
        if (!data.nFileSizeHigh && !data.nFileSizeLow) continue;   // failed save left a stub
        if (CompareFileTime(&data.ftLastWriteTime, &oldest) < 0) continue;
        if (!found || CompareFileTime(&data.ftLastWriteTime, &best) > 0) {
            best = data.ftLastWriteTime;
            wcsncpy_s(bestName, sizeof(bestName) / sizeof(bestName[0]), data.cFileName, _TRUNCATE);
            found = true;
        }
    } while (FindNextFileW(handle, &data));
    FindClose(handle);
    if (!found) return false;
    newest[0] = 0;
    AppendText(newest, newestCapacity, directory);
    AppendText(newest, newestCapacity, L"\\");
    AppendText(newest, newestCapacity, bestName);
    return newest[0] != 0;
}

// Reads a whole file into a malloc'd buffer. Refuses anything above
// MaxRawBytes*2 (a compressed QBV can never be larger than its raw form by more
// than a few percent, so this also bounds a corrupted file).
inline bool ReadWholeFile(const wchar_t* path, unsigned char*& data, size_t& size) {
    data = nullptr;
    size = 0;
    if (!path) return false;
    HANDLE handle = CreateFileW(path, GENERIC_READ, FILE_SHARE_READ | FILE_SHARE_WRITE, nullptr,
                                OPEN_EXISTING, FILE_ATTRIBUTE_NORMAL, nullptr);
    if (handle == INVALID_HANDLE_VALUE) return false;
    LARGE_INTEGER length{};
    bool ok = GetFileSizeEx(handle, &length) && length.QuadPart > 0 &&
        length.QuadPart <= static_cast<LONGLONG>(MaxRawBytes * 2);
    if (ok) {
        auto* buffer = static_cast<unsigned char*>(std::malloc(static_cast<size_t>(length.QuadPart)));
        if (!buffer) {
            ok = false;
        } else {
            size_t read = 0;
            while (read < static_cast<size_t>(length.QuadPart)) {
                DWORD chunk = static_cast<DWORD>(
                    static_cast<size_t>(length.QuadPart) - read > 0x10000
                        ? 0x10000
                        : static_cast<size_t>(length.QuadPart) - read);
                DWORD done = 0;
                if (!ReadFile(handle, buffer + read, chunk, &done, nullptr) || done != chunk) {
                    ok = false;
                    break;
                }
                read += done;
            }
            if (ok) {
                data = buffer;
                size = read;
            } else {
                std::free(buffer);
            }
        }
    }
    CloseHandle(handle);
    return ok;
}

// Writes through a sibling temp file and replaces the target atomically, so a
// failed or partial write never leaves a corrupt recording behind.
inline bool WriteAtomic(const wchar_t* path, const void* data, size_t size) {
    if (!path || (!data && size)) return false;
    wchar_t temp[600] = {};
    AppendText(temp, sizeof(temp) / sizeof(temp[0]), path);
    AppendText(temp, sizeof(temp) / sizeof(temp[0]), L".qbtmp");
    HANDLE handle = CreateFileW(temp, GENERIC_WRITE, 0, nullptr, CREATE_ALWAYS,
                                FILE_ATTRIBUTE_NORMAL, nullptr);
    if (handle == INVALID_HANDLE_VALUE) return false;
    bool ok = false;
    do {
        const auto* bytes = static_cast<const unsigned char*>(data);
        size_t written = 0;
        while (written < size) {
            DWORD chunk = static_cast<DWORD>(size - written > 0x10000 ? 0x10000 : size - written);
            DWORD done = 0;
            if (!WriteFile(handle, bytes + written, chunk, &done, nullptr) || done != chunk) break;
            written += done;
        }
        if (written == size && FlushFileBuffers(handle)) ok = true;
    } while (false);
    CloseHandle(handle);
    if (!ok) {
        DeleteFileW(temp);
        return false;
    }
    if (!MoveFileExW(temp, path, MOVEFILE_REPLACE_EXISTING | MOVEFILE_WRITE_THROUGH)) {
        DeleteFileW(temp);
        return false;
    }
    return true;
}

// Replaces the directory of the file the native writer just produced with the
// complete event log. Order of operations matters:
//   1. locate and read the native file (0x5a35fb writes it synchronously),
//   2. inflate and parse it,
//   3. cross-check the parse against the live container and require the module
//      to rebuild the exact inflated bytes,
//   4. build the new raw buffer from the log with the same envelope,
//   5. compress, then atomically replace the file.
// Steps 2-3 are the same-build proof: if this client ever changes the layout,
// the cross-check or the rebuild differs and the native file is left untouched
// with status WriteNativeMismatch instead of being overwritten with a guess.
//
// The native writer produces one file per scene: after the first save the
// container state is 3 and a later 0x5a35fb in the same scene writes nothing
// (measured), so the search finds no new file. In that case the caller may pass
// the envelope and path of the rewrite it already produced for the SAME scene
// generation; the complete log is then written again over that file instead of
// refusing and leaving the newest events unsaved. A different generation must
// never reuse it, which is the caller's check.
inline WriteOutcome RewriteNativeSave(void* layer, uint32_t uin, const FILETIME& since,
                                     const Log& log, const Envelope* fallback = nullptr,
                                     const wchar_t* fallbackPath = nullptr) {
    WriteOutcome outcome;
    // Cheap refusals first: nothing is read, located or written for an empty or
    // overflowed log, so the native file is untouched.
    if (!log.Count()) {
        outcome.status = WriteNoEvents;
        return outcome;
    }
    if (log.Overflowed()) {
        outcome.status = WriteOverflow;
        return outcome;
    }
    Envelope envelope;
    bool haveEnvelope = false;
    wchar_t directory[400] = {};
    if (FindNewestRecording(uin, since, directory, sizeof(directory) / sizeof(directory[0]),
                            outcome.path, sizeof(outcome.path) / sizeof(outcome.path[0]))) {
        unsigned char* disk = nullptr;
        size_t diskSize = 0;
        if (!ReadWholeFile(outcome.path, disk, diskSize)) {
            outcome.status = WriteReadFailed;
            return outcome;
        }
        unsigned char* raw = nullptr;
        size_t rawSize = 0;
        const bool inflated = Inflate(disk, diskSize, raw, rawSize);
        std::free(disk);
        if (!inflated) {
            outcome.status = WriteParseFailed;
            return outcome;
        }
        outcome.nativeRawBytes = rawSize;
        auto* parsed = new (std::nothrow) Parsed();
        if (!parsed) {
            std::free(raw);
            outcome.status = WriteBuildFailed;
            return outcome;
        }
        if (!ParseRaw(raw, rawSize, *parsed)) {
            delete parsed;
            std::free(raw);
            outcome.status = WriteParseFailed;
            return outcome;
        }
        outcome.nativeEntries = parsed->count;
        const auto* container = layer ? static_cast<const unsigned char*>(layer) + 0x44e2c : nullptr;
        if (!CrossCheckContainer(container, *parsed) || !RebuildIdentical(raw, rawSize, *parsed)) {
            delete parsed;
            std::free(raw);
            outcome.status = WriteNativeMismatch;
            return outcome;
        }
        envelope = parsed->envelope;
        haveEnvelope = true;
        delete parsed;
        std::free(raw);
    }
    else if (fallback && fallback->Valid() && fallbackPath && fallbackPath[0]) {
        envelope = *fallback;
        AppendText(outcome.path, sizeof(outcome.path) / sizeof(outcome.path[0]), fallbackPath);
        outcome.reusedEnvelope = true;
        haveEnvelope = true;
    }
    else {
        outcome.status = WriteFindFailed;
        return outcome;
    }
    if (!haveEnvelope) {
        outcome.status = WriteFindFailed;
        return outcome;
    }
    const Log::Sizes sizes = log.Size();
    if (!sizes.count) {
        outcome.status = WriteNoEvents;
        return outcome;
    }
    auto* entries = static_cast<Entry*>(std::malloc(sizes.count * sizeof(Entry)));
    auto* payload = static_cast<unsigned char*>(std::malloc(sizes.payload ? sizes.payload : 1));
    if (!entries || !payload) {
        std::free(entries);
        std::free(payload);
        outcome.status = WriteBuildFailed;
        return outcome;
    }
    unsigned count = 0;
    const bool copied = log.Snapshot(entries, sizes.count, count, payload, sizes.payload);
    size_t builtSize = 0;
    unsigned char* built = copied ? BuildRaw(envelope, entries, count, payload, sizes.payload, builtSize)
                                  : nullptr;
    const bool verified = built && VerifyRaw(built, builtSize, count);
    std::free(entries);
    std::free(payload);
    if (!copied) {
        std::free(built);
        outcome.status = WriteSnapshotFailed;
        return outcome;
    }
    if (!built) {
        outcome.status = WriteBuildFailed;
        return outcome;
    }
    if (!verified) {
        std::free(built);
        outcome.status = WriteVerifyFailed;
        return outcome;
    }
    size_t compressed = 0;
    unsigned char* stream = Compress(built, builtSize, compressed);
    std::free(built);
    if (!stream) {
        outcome.status = WriteCompressFailed;
        return outcome;
    }
    const bool written = WriteAtomic(outcome.path, stream, compressed);
    std::free(stream);
    if (!written) {
        outcome.status = WriteWriteFailed;
        return outcome;
    }
    outcome.entries = count;
    outcome.rawBytes = builtSize;
    outcome.compressedBytes = compressed;
    outcome.envelope = envelope;
    outcome.hasEnvelope = true;
    outcome.status = WriteOk;
    return outcome;
}
}  // namespace QqtPracticeQbv
