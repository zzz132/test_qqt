#pragma once
#include <array>
#include <cwchar>

namespace QqtUDPRecovery {
// This is the bundled MFC42 image's ordinary delayed Winsock table, not an OS
// module or native gameplay hook. Preserve WSOCK32's recv/recvfrom wrappers.
struct MfcSocketAPI {
    using CreateFn = decltype(&::socket);
    using SendToFn = decltype(&::sendto);
    using CloseFn = decltype(&::closesocket);
    using ReceiveFromFn = decltype(&::recvfrom);
    using SendFn = decltype(&::send);
    using ReceiveFn = decltype(&::recv);
    HMODULE library = nullptr;
    CreateFn create = nullptr;
    SendToFn sendTo = nullptr;
    CloseFn close = nullptr;
    ReceiveFromFn receiveFrom = nullptr;
    SendFn send = nullptr;
    ReceiveFn receive = nullptr;
    bool Valid() const { return create && sendTo && close && receiveFrom && send && receive; }
    static const MfcSocketAPI& Get() {
        static const MfcSocketAPI api = [] {
            MfcSocketAPI result;
            // Hold one reference for the lifetime of the installed table.
            result.library = LoadLibraryExW(L"WSOCK32.dll", nullptr, LOAD_LIBRARY_SEARCH_SYSTEM32);
            if (result.library) {
                result.create = reinterpret_cast<CreateFn>(GetProcAddress(result.library, "socket"));
                result.sendTo = reinterpret_cast<SendToFn>(GetProcAddress(result.library, "sendto"));
                result.close = reinterpret_cast<CloseFn>(GetProcAddress(result.library, "closesocket"));
                result.receiveFrom = reinterpret_cast<ReceiveFromFn>(GetProcAddress(result.library, "recvfrom"));
                result.send = reinterpret_cast<SendFn>(GetProcAddress(result.library, "send"));
                result.receive = reinterpret_cast<ReceiveFn>(GetProcAddress(result.library, "recv"));
            }
            return result;
        }();
        return api;
    }
};

inline bool PinnedBundledMfc(HMODULE module, HMODULE sibling) {
    if (!module || !sibling) return false;
    wchar_t path[MAX_PATH]{}, adjacent[MAX_PATH]{};
    const DWORD n = GetModuleFileNameW(module, path, MAX_PATH);
    const DWORD m = GetModuleFileNameW(sibling, adjacent, MAX_PATH);
    if (!n || n >= MAX_PATH || !m || m >= MAX_PATH) return false;
    const auto slash = std::wcsrchr(path, L'\\');
    const auto other = std::wcsrchr(adjacent, L'\\');
    if (!slash || !other || slash-path != other-adjacent ||
        _wcsnicmp(path, adjacent, slash-path) || _wcsicmp(slash+1, L"MFC42.DLL")) return false;
    HANDLE file = CreateFileW(path, GENERIC_READ, FILE_SHARE_READ, nullptr, OPEN_EXISTING, 0, nullptr);
    if (file == INVALID_HANDLE_VALUE) return false;
    LARGE_INTEGER size{};
    bool ok = GetFileSizeEx(file, &size) && size.QuadPart == 1028096;
    BCRYPT_ALG_HANDLE alg = nullptr; BCRYPT_HASH_HANDLE hash = nullptr;
    if (ok) ok = BCryptOpenAlgorithmProvider(&alg, BCRYPT_SHA256_ALGORITHM, nullptr, 0) >= 0;
    if (ok) ok = BCryptCreateHash(alg, &hash, nullptr, 0, nullptr, 0, 0) >= 0;
    unsigned char buffer[8192]{}, digest[32]{}; DWORD read = 0; uint64_t total = 0;
    while (ok) {
        if (!ReadFile(file, buffer, sizeof(buffer), &read, nullptr)) { ok=false; break; }
        if (!read) break;
        total += read;
        if (total > 1028096) { ok=false; break; }
        ok = BCryptHashData(hash, buffer, read, 0) >= 0;
    }
    if (ok) ok = total == 1028096 && BCryptFinishHash(hash, digest, sizeof(digest), 0) >= 0;
    if (hash) BCryptDestroyHash(hash);
    if (alg) BCryptCloseAlgorithmProvider(alg, 0);
    CloseHandle(file);
    constexpr unsigned char pin[32] = {0x47,0xc3,0x1a,0x4c,0xb3,0xac,0x2c,0x78,0xff,0x78,0x87,0x4c,0xd5,0x0e,0x55,0x39,
        0x96,0xce,0x6d,0x49,0x5f,0xae,0x66,0x86,0xe9,0x84,0xe4,0x0a,0xbe,0x1c,0x35,0x81};
    // The reviewed UDP empty-FD_READ derivative keeps this exact Winsock
    // table. Accept its full-file identity as well as the original; all table,
    // thunk, sibling-directory and existing-pointer guards below still apply.
    // Reproduced by scripts/patch-mfc-udp-empty-dispatch.py, not a wildcard.
    constexpr unsigned char emptyDispatchPin[32] = {0x82,0xbb,0xc5,0xcf,0x4f,0xd1,0xca,0xa1,0x80,0x22,0xa1,0x6d,0x45,0x5b,0xe6,0x25,
        0x1a,0x0f,0x88,0xd1,0xef,0x21,0x53,0x34,0x42,0xc1,0x76,0xe3,0x67,0x3c,0x76,0xc8};
    return ok && (!std::memcmp(digest, pin, sizeof(pin)) ||
                  !std::memcmp(digest, emptyDispatchPin, sizeof(emptyDispatchPin)));
}

template<class Pending>
bool AppendMfcSocketImports(HMODULE module, HMODULE sibling, Pending& pending,
                            const std::array<ULONG_PTR,6>& replacements) {
    if (!PinnedBundledMfc(module, sibling)) return false;
    const auto base = reinterpret_cast<unsigned char*>(module);
    const auto dos = reinterpret_cast<const IMAGE_DOS_HEADER*>(base);
    if (dos->e_magic != IMAGE_DOS_SIGNATURE || dos->e_lfanew <= 0 || dos->e_lfanew > 4096) return false;
    const auto nt = reinterpret_cast<const IMAGE_NT_HEADERS32*>(base+dos->e_lfanew);
    if (nt->Signature != IMAGE_NT_SIGNATURE || nt->FileHeader.Machine != IMAGE_FILE_MACHINE_I386 ||
        nt->FileHeader.TimeDateStamp != 0x4110957e || nt->OptionalHeader.Magic != IMAGE_NT_OPTIONAL_HDR32_MAGIC ||
        nt->OptionalHeader.SizeOfImage != 0xfe000) return false;
    const auto& dir = nt->OptionalHeader.DataDirectory[IMAGE_DIRECTORY_ENTRY_DELAY_IMPORT];
    if (dir.VirtualAddress > 0xcc80c || dir.Size < 32 ||
        0xcc80c-dir.VirtualAddress > dir.Size-32 || dir.Size > 0xfe000-dir.VirtualAddress) return false;
    const auto desc = reinterpret_cast<const DWORD*>(base+0xcc80c);
    if (desc[0]!=1 || desc[1]!=0xb8b20 || desc[2]!=0xe1830 || desc[3]!=0xde188 ||
        desc[4]!=0xccb24 || desc[5]!=0xcdd68 || desc[6] || desc[7] ||
        std::memcmp(base+0xb8b20,"WSOCK32.dll",12)) return false;
    struct Entry { unsigned index, ordinal, thunk; };
    constexpr Entry entries[] = {{13,20,0x97d86},{14,3,0x97e26},{18,17,0x97d7c},{20,19,0x97d68},{21,16,0x97d5e},{0,23,0x97e12}};
    const auto& api = MfcSocketAPI::Get();
    if (!api.Valid()) return false;
    const std::array<ULONG_PTR,6> originals = {reinterpret_cast<ULONG_PTR>(api.sendTo),reinterpret_cast<ULONG_PTR>(api.close),
        reinterpret_cast<ULONG_PTR>(api.receiveFrom),reinterpret_cast<ULONG_PTR>(api.send),reinterpret_cast<ULONG_PTR>(api.receive),reinterpret_cast<ULONG_PTR>(api.create)};
    for (unsigned i=0;i<6;++i) {
        const auto& e=entries[i];
        const auto lookup=*reinterpret_cast<const DWORD*>(base+0xccb24+4*e.index);
        if (lookup != (IMAGE_ORDINAL_FLAG32|e.ordinal)) return false;
        auto slot=reinterpret_cast<ULONG_PTR*>(base+0xde188+4*e.index);
        const auto thunk=base+e.thunk;
        DWORD argument=0; int32_t relative=0;
        std::memcpy(&argument,thunk+1,4); std::memcpy(&relative,thunk+6,4);
        if (thunk[0]!=0xb8 || argument!=reinterpret_cast<ULONG_PTR>(slot) || thunk[5]!=0xe9 ||
            static_cast<int64_t>(e.thunk)+10+relative != 0x194f0) return false;
        const auto current=*slot;
        // Accept the exact unresolved thunk or the actual legacy export. An
        // unknown third-party pointer is never overwritten, even inside MFC.
        if (current!=originals[i] && current!=replacements[i] && current!=reinterpret_cast<ULONG_PTR>(thunk)) return false;
        pending.push_back({slot,current,replacements[i]});
    }
    return true;
}

// Optional registration diagnostics use their own transaction. Failure here
// never changes the six mandatory network slots above or prevents their install.
using MfcAsyncSelectFn = decltype(&::WSAAsyncSelect);
inline MfcAsyncSelectFn LegacyAsyncSelect() {
    const auto& api = MfcSocketAPI::Get();
    return api.library ? reinterpret_cast<MfcAsyncSelectFn>(
        GetProcAddress(api.library, "WSAAsyncSelect")) : nullptr;
}
template<class Pending>
bool AppendMfcAsyncSelectImport(HMODULE module, HMODULE sibling, Pending& pending,
                                ULONG_PTR replacement) {
    if (sizeof(ULONG_PTR) != 4 || !replacement || !PinnedBundledMfc(module, sibling)) return false;
    const auto base = reinterpret_cast<unsigned char*>(module);
    const auto dos = reinterpret_cast<const IMAGE_DOS_HEADER*>(base);
    if (dos->e_magic != IMAGE_DOS_SIGNATURE || dos->e_lfanew <= 0 || dos->e_lfanew > 4096) return false;
    const auto nt = reinterpret_cast<const IMAGE_NT_HEADERS32*>(base + dos->e_lfanew);
    if (nt->Signature != IMAGE_NT_SIGNATURE || nt->FileHeader.Machine != IMAGE_FILE_MACHINE_I386 ||
        nt->FileHeader.TimeDateStamp != 0x4110957e || nt->OptionalHeader.Magic != IMAGE_NT_OPTIONAL_HDR32_MAGIC ||
        nt->OptionalHeader.SizeOfImage != 0xfe000) return false;
    const auto& dir = nt->OptionalHeader.DataDirectory[IMAGE_DIRECTORY_ENTRY_DELAY_IMPORT];
    if (dir.VirtualAddress > 0xcc80c || dir.Size < 32 ||
        0xcc80c - dir.VirtualAddress > dir.Size - 32 || dir.Size > 0xfe000 - dir.VirtualAddress) return false;
    const auto desc = reinterpret_cast<const DWORD*>(base + 0xcc80c);
    if (desc[0] != 1 || desc[1] != 0xb8b20 || desc[2] != 0xe1830 || desc[3] != 0xde188 ||
        desc[4] != 0xccb24 || desc[5] != 0xcdd68 || desc[6] || desc[7] ||
        std::memcmp(base + 0xb8b20, "WSOCK32.dll", 12)) return false;
    constexpr unsigned index = 19, ordinal = 101, thunkRVA = 0x97d72;
    if (*reinterpret_cast<const DWORD*>(base + 0xccb24 + index * 4) !=
        (IMAGE_ORDINAL_FLAG32 | ordinal)) return false;
    auto* slot = reinterpret_cast<ULONG_PTR*>(base + 0xde188 + index * 4);
    const auto thunk = base + thunkRVA;
    DWORD argument = 0;
    int32_t relative = 0;
    std::memcpy(&argument, thunk + 1, 4);
    std::memcpy(&relative, thunk + 6, 4);
    if (thunk[0] != 0xb8 || argument != reinterpret_cast<ULONG_PTR>(slot) || thunk[5] != 0xe9 ||
        static_cast<int64_t>(thunkRVA) + 10 + relative != 0x194f0) return false;
    const auto original = LegacyAsyncSelect();
    if (!original) return false;
    const auto current = *slot;
    if (current != reinterpret_cast<ULONG_PTR>(original) && current != replacement &&
        current != reinterpret_cast<ULONG_PTR>(thunk)) return false;
    pending.push_back({slot, current, replacement});
    return true;
}
} // namespace QqtUDPRecovery
