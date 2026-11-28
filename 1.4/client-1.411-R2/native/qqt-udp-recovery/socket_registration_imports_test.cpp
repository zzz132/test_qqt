// Ordinary optional-import transactions only. Never calls a patched function,
// Hooks::Install, native gameplay, Stage/provider setup, or a game DLL entry.
// Optional --mfc maps the pinned bundled image with DONT_RESOLVE_DLL_REFERENCES.
#define QQT_UDP_RECOVERY_TEST
#include "hooks.h"
#include <algorithm>
#include <cstdio>
#include <string>
#include <vector>

namespace {
using QqtUDPRecovery::Hooks;
unsigned assertions = 0, failures = 0, fixtureErrors = 0, cases = 0;
struct Failure {};
void Require(bool condition, const char* label, bool fixture = false) {
    ++assertions;
    if (condition) return;
    ++failures;
    if (fixture) ++fixtureErrors;
    std::printf("%s %s win32=%lu\n", fixture ? "FIXTURE_ERROR" : "ASSERT_FAIL", label,
        static_cast<unsigned long>(GetLastError()));
    throw Failure{};
}
template<class Function> void Case(const char* name, Function function) {
    ++cases;
    const auto oldFailures = failures;
    try { function(); } catch (const Failure&) {}
    std::printf("CASE %s %s\n", name, failures == oldFailures ? "PASS" : "FAIL");
}
DWORD Protection(const void* address) {
    MEMORY_BASIC_INFORMATION info{};
    Require(VirtualQuery(address, &info, sizeof(info)) == sizeof(info), "query only own fixture page", true);
    return info.Protect;
}
void WriteOwn(void* address, const void* bytes, size_t size) {
    DWORD old = 0, unused = 0;
    Require(VirtualProtect(address, size, PAGE_READWRITE, &old) != FALSE, "make own fixture page writable", true);
    std::memcpy(address, bytes, size);
    Require(VirtualProtect(address, size, old, &unused) != FALSE, "restore own fixture page protection", true);
}
template<class T> void WriteOwn(T* address, T value) { WriteOwn(address, &value, sizeof(value)); }

struct Image {
    static constexpr DWORD kSize = 0x5000, kLookup = 0x1200, kSlots = 0x2000;
    unsigned char* bytes = nullptr;
    explicit Image(bool ordinal = false) {
        bytes = static_cast<unsigned char*>(VirtualAlloc(nullptr, kSize, MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE));
        Require(bytes != nullptr, "allocate own synthetic PE", true);
        auto* dos = reinterpret_cast<IMAGE_DOS_HEADER*>(bytes);
        dos->e_magic = IMAGE_DOS_SIGNATURE; dos->e_lfanew = 0x100;
        auto* nt = NT(); nt->Signature = IMAGE_NT_SIGNATURE;
        nt->FileHeader.Machine = IMAGE_FILE_MACHINE_I386;
        nt->FileHeader.SizeOfOptionalHeader = sizeof(IMAGE_OPTIONAL_HEADER32);
        nt->OptionalHeader.Magic = IMAGE_NT_OPTIONAL_HDR32_MAGIC;
        nt->OptionalHeader.SizeOfImage = kSize;
        nt->OptionalHeader.NumberOfRvaAndSizes = IMAGE_NUMBEROF_DIRECTORY_ENTRIES;
        nt->OptionalHeader.DataDirectory[IMAGE_DIRECTORY_ENTRY_IMPORT] = {0x1000, 2 * sizeof(IMAGE_IMPORT_DESCRIPTOR)};
        auto* d = Descriptors(); d->Name = 0x1100; d->OriginalFirstThunk = kLookup; d->FirstThunk = kSlots;
        std::memcpy(bytes + d->Name, "WS2_32.dll", 11);
        const char* functions[] = {"sendto", "closesocket", "recvfrom", "send", "recv", "socket", "WSAAsyncSelect"};
        const ULONG_PTR mandatory[] = {reinterpret_cast<ULONG_PTR>(&Hooks::Send), reinterpret_cast<ULONG_PTR>(&Hooks::Close),
            reinterpret_cast<ULONG_PTR>(&Hooks::Receive), reinterpret_cast<ULONG_PTR>(&Hooks::SendConnected),
            reinterpret_cast<ULONG_PTR>(&Hooks::ReceiveConnected), reinterpret_cast<ULONG_PTR>(&Hooks::Create)};
        for (unsigned n = 0; n < 7; ++n) {
            const DWORD name = 0x1300 + n * 64;
            std::memcpy(bytes + name + 2, functions[n], std::strlen(functions[n]) + 1);
            Lookup()[n] = n == 6 && ordinal ? IMAGE_ORDINAL_FLAG32 | 101 : name;
            Slots()[n] = static_cast<DWORD>(n < 6 ? mandatory[n] : reinterpret_cast<ULONG_PTR>(&::WSAAsyncSelect));
        }
    }
    ~Image() { if (bytes) VirtualFree(bytes, 0, MEM_RELEASE); }
    Image(const Image&) = delete;
    IMAGE_NT_HEADERS32* NT() { return reinterpret_cast<IMAGE_NT_HEADERS32*>(bytes + 0x100); }
    IMAGE_IMPORT_DESCRIPTOR* Descriptors() { return reinterpret_cast<IMAGE_IMPORT_DESCRIPTOR*>(bytes + 0x1000); }
    DWORD* Lookup() { return reinterpret_cast<DWORD*>(bytes + kLookup); }
    DWORD* Slots() { return reinterpret_cast<DWORD*>(bytes + kSlots); }
    HMODULE Module() { return reinterpret_cast<HMODULE>(bytes); }
    std::vector<unsigned char> Copy() const { return {bytes, bytes + kSize}; }
    void ReadOnlySlots() {
        DWORD old = 0;
        Require(VirtualProtect(bytes + kSlots, 0x1000, PAGE_READONLY, &old) != FALSE, "protect own IAT page", true);
    }
};
void RejectedUnchanged(Image& image, int failAfter = -1) {
    image.ReadOnlySlots();
    const auto before = image.Copy(); const auto protection = Protection(image.Slots());
    Require(!Hooks::TestAsyncImport(image.Module(), failAfter), "optional transaction rejects");
    Require(before == image.Copy(), "rejection changes no image byte or mandatory slot");
    Require(Protection(image.Slots()) == protection, "rejection restores IAT protection");
}
void Synthetic() {
    for (const bool ordinal : {false, true}) {
        Case(ordinal ? "ordinal101-original-and-idempotent" : "name-original-and-idempotent", [&] {
            Image image(ordinal);
            if (sizeof(ULONG_PTR) != 4) { RejectedUnchanged(image); return; }
            image.ReadOnlySlots(); auto expected = image.Copy(); const auto protection = Protection(image.Slots());
            const DWORD replacement = static_cast<DWORD>(reinterpret_cast<ULONG_PTR>(&Hooks::AsyncSelect));
            std::memcpy(expected.data() + Image::kSlots + 6 * sizeof(DWORD), &replacement, sizeof(replacement));
            Require(Hooks::TestAsyncImport(image.Module()), "exact optional slot accepted");
            Require(expected == image.Copy(), "only async-select slot changes; six mandatory slots retained");
            Require(Protection(image.Slots()) == protection, "success restores page protection");
            Require(Hooks::TestAsyncImport(image.Module()), "already-installed optional slot accepted");
            Require(expected == image.Copy(), "idempotent transaction changes nothing else");
        });
    }
    Case("failAfter0-original-byte-and-page-rollback", [] { Image image; RejectedUnchanged(image, 0); });
    Case("unknown-original-pointer", [] { Image image; image.Slots()[6] = 0x12345678; RejectedUnchanged(image); });
    Case("duplicate-name-and-ordinal", [] {
        Image image; image.Lookup()[7] = IMAGE_ORDINAL_FLAG32 | 101;
        image.Slots()[7] = static_cast<DWORD>(reinterpret_cast<ULONG_PTR>(&::WSAAsyncSelect));
        RejectedUnchanged(image);
    });
    Case("duplicate-descriptor", [] {
        Image image; image.Descriptors()[1] = image.Descriptors()[0];
        image.NT()->OptionalHeader.DataDirectory[IMAGE_DIRECTORY_ENTRY_IMPORT].Size = 3 * sizeof(IMAGE_IMPORT_DESCRIPTOR);
        RejectedUnchanged(image);
    });
    Case("descriptor-no-terminator", [] {
        Image image; image.NT()->OptionalHeader.DataDirectory[IMAGE_DIRECTORY_ENTRY_IMPORT].Size = sizeof(IMAGE_IMPORT_DESCRIPTOR);
        RejectedUnchanged(image);
    });
    Case("lookup-no-terminator", [] {
        Image image; image.Descriptors()[0].OriginalFirstThunk = Image::kSize - 4;
        *reinterpret_cast<DWORD*>(image.bytes + Image::kSize - 4) = IMAGE_ORDINAL_FLAG32 | 101;
        image.Slots()[0] = static_cast<DWORD>(reinterpret_cast<ULONG_PTR>(&::WSAAsyncSelect));
        RejectedUnchanged(image);
    });
    Case("bad-import-rva", [] {
        Image image; image.NT()->OptionalHeader.DataDirectory[IMAGE_DIRECTORY_ENTRY_IMPORT].VirtualAddress = Image::kSize;
        RejectedUnchanged(image);
    });
    Case("misaligned-iat", [] { Image image; image.Descriptors()[0].FirstThunk++; RejectedUnchanged(image); });
    Case("unterminated-library-name", [] {
        Image image; image.Descriptors()[0].Name = Image::kSize - 1; image.bytes[Image::kSize - 1] = 'X';
        RejectedUnchanged(image);
    });
    Case("unterminated-function-name", [] {
        Image image; image.Lookup()[6] = Image::kSize - 3; image.bytes[Image::kSize - 1] = 'X';
        RejectedUnchanged(image);
    });
    Case("missing-optional-import", [] { Image image; image.Lookup()[6] = IMAGE_ORDINAL_FLAG32 | 102; RejectedUnchanged(image); });
    Case("wrong-image-machine", [] { Image image; image.NT()->FileHeader.Machine = IMAGE_FILE_MACHINE_AMD64; RejectedUnchanged(image); });
    if (sizeof(ULONG_PTR) != 4) Case("x64-rejects-32bit-mfc-optional-slot", [] {
        Image image; const auto before = image.Copy();
        Require(!Hooks::TestMfcAsyncImport(image.Module(), image.Module()), "x64 optional MFC patch rejected");
        Require(before == image.Copy(), "x64 rejection changes no PE32 bytes");
    });
}

struct MappedImage {
    HMODULE module = nullptr;
    explicit MappedImage(const wchar_t* path) {
        Require(GetModuleHandleW(L"MFC42.DLL") == nullptr, "no previously initialized MFC image in fixture", true);
        module = LoadLibraryExW(path, nullptr, DONT_RESOLVE_DLL_REFERENCES);
        Require(module != nullptr, "map bundled MFC without entrypoint or dependency resolution", true);
    }
    ~MappedImage() { if (module) FreeLibrary(module); }
};
void BundledMfc(const wchar_t* path) {
    if (sizeof(ULONG_PTR) != 4) {
        std::puts("MFC_STATIC_MAPPING not_applicable_in_x64; PE32 optional-patch rejection tested");
        return;
    }
    MappedImage image(path);
    auto* base = reinterpret_cast<unsigned char*>(image.module);
    Require(QqtUDPRecovery::PinnedBundledMfc(image.module, image.module), "exact disk hash and same-directory pin", true);
    // The same mapped module supplies the sibling-directory control. No vqqsdl,
    // TenQQt, MFC entrypoint, delayed thunk, or patched callable is executed.
    auto* slot = reinterpret_cast<DWORD*>(base + 0xde1d4);
    const DWORD thunk = static_cast<DWORD>(reinterpret_cast<ULONG_PTR>(base + 0x97d72));
    Require(*slot == thunk, "unresolved MFC async-select slot really contains pinned thunk", true);
    const DWORD baselineSlot = *slot;
    const DWORD mappedProtection = Protection(slot);
    // A first write to a SEC_IMAGE page may change its reported protection.
    // Establish the OS's own write/restore result before judging Commit; a01
    // compared every later observation with the untouched mapping instead.
    DWORD rawOld = 0, rawTemporary = 0;
    Require(VirtualProtect(slot, sizeof(*slot), PAGE_READWRITE, &rawOld) != FALSE,
        "raw own MFC protection control opens page", true);
    *slot = baselineSlot;
    Require(VirtualProtect(slot, sizeof(*slot), rawOld, &rawTemporary) != FALSE,
        "raw own MFC protection control restores returned protection", true);
    const DWORD baselineProtection = Protection(slot);
    MEMORY_BASIC_INFORMATION rawInfo{};
    Require(VirtualQuery(slot, &rawInfo, sizeof(rawInfo)) == sizeof(rawInfo), "raw own MFC image metadata", true);
    std::printf("MFC_RAW_PROTECTION before=0x%lx returned_old=0x%lx temporary=0x%lx after=0x%lx type=0x%lx\n",
        static_cast<unsigned long>(mappedProtection), static_cast<unsigned long>(rawOld),
        static_cast<unsigned long>(rawTemporary), static_cast<unsigned long>(baselineProtection),
        static_cast<unsigned long>(rawInfo.Type));
    Require(rawInfo.Type == MEM_IMAGE && rawOld == mappedProtection && *slot == baselineSlot,
        "raw control is same image page and preserves original thunk", true);
    // PAGE_WRITECOPY already permits writes; the resulting private page is
    // PAGE_READWRITE. Accept only unchanged protection or that exact transition
    // demonstrated by the native control, never newly executable permissions.
    Require((baselineProtection == mappedProtection ||
            (mappedProtection == PAGE_WRITECOPY && baselineProtection == PAGE_READWRITE)) &&
        !(baselineProtection & (PAGE_EXECUTE | PAGE_EXECUTE_READ | PAGE_EXECUTE_READWRITE | PAGE_EXECUTE_WRITECOPY)),
        "raw control preserves permissions or performs only documented copy-on-write transition", true);
    const unsigned mandatoryOffsets[] = {0xde1bc, 0xde1c0, 0xde1d0, 0xde1d8, 0xde1dc, 0xde188};
    std::vector<DWORD> mandatory;
    for (const auto offset : mandatoryOffsets) mandatory.push_back(*reinterpret_cast<DWORD*>(base + offset));
    const auto checkMandatory = [&] {
        for (size_t i = 0; i < mandatory.size(); ++i)
            Require(*reinterpret_cast<DWORD*>(base + mandatoryOffsets[i]) == mandatory[i], "MFC mandatory slot unchanged");
        const auto actualProtection = Protection(slot);
        if (actualProtection != baselineProtection) std::printf("MFC_PROTECTION actual=0x%lx raw_control=0x%lx\n",
            static_cast<unsigned long>(actualProtection), static_cast<unsigned long>(baselineProtection));
        Require(actualProtection == baselineProtection, "MFC optional page protection equals native write/restore control");
    };
    Case("pinned-MFC-thunk-success-and-idempotent", [&] {
        Require(Hooks::TestMfcAsyncImport(image.module, image.module), "MFC unresolved thunk accepted");
        Require(*slot == static_cast<DWORD>(reinterpret_cast<ULONG_PTR>(&Hooks::MfcAsyncSelect)), "MFC only optional replacement installed");
        checkMandatory();
        Require(Hooks::TestMfcAsyncImport(image.module, image.module), "MFC optional install idempotent");
        checkMandatory();
    });
    WriteOwn(slot, baselineSlot);
    Case("pinned-MFC-failAfter0-rollback", [&] {
        Require(!Hooks::TestMfcAsyncImport(image.module, image.module, 0), "MFC injected failure rejected");
        Require(*slot == baselineSlot, "MFC failed transaction restores original thunk"); checkMandatory();
    });
    const auto legacy = QqtUDPRecovery::LegacyAsyncSelect();
    Require(legacy != nullptr, "ordinary system WSOCK32 export resolved only", true);
    WriteOwn(slot, static_cast<DWORD>(reinterpret_cast<ULONG_PTR>(legacy)));
    Case("pinned-MFC-resolved-legacy-export", [&] {
        Require(Hooks::TestMfcAsyncImport(image.module, image.module), "MFC actual legacy export accepted");
        Require(*slot == static_cast<DWORD>(reinterpret_cast<ULONG_PTR>(&Hooks::MfcAsyncSelect)), "legacy replaced only in optional slot");
        checkMandatory();
    });
    WriteOwn(slot, DWORD{0x12345678});
    Case("pinned-MFC-unknown-pointer-refused", [&] {
        Require(!Hooks::TestMfcAsyncImport(image.module, image.module), "MFC third-party pointer refused");
        Require(*slot == 0x12345678, "MFC unknown pointer untouched"); checkMandatory();
    });
    WriteOwn(slot, baselineSlot);
    auto* lookup = reinterpret_cast<DWORD*>(base + 0xccb24 + 19 * 4);
    const DWORD savedLookup = *lookup;
    WriteOwn(lookup, DWORD{IMAGE_ORDINAL_FLAG32 | 102});
    Case("pinned-MFC-tampered-lookup-refused", [&] {
        Require(!Hooks::TestMfcAsyncImport(image.module, image.module), "MFC altered ordinal rejected");
        Require(*slot == baselineSlot && *lookup == (IMAGE_ORDINAL_FLAG32 | 102), "altered lookup and original slot unchanged");
        checkMandatory();
    });
    WriteOwn(lookup, savedLookup);
    Case("pinned-MFC-other-directory-sibling-refused", [&] {
        Require(!Hooks::TestMfcAsyncImport(image.module, GetModuleHandleW(nullptr)), "MFC unrelated directory rejected");
        Require(*slot == baselineSlot, "wrong sibling does not patch slot"); checkMandatory();
    });
    Require(*slot == baselineSlot && *lookup == savedLookup, "own static MFC mapping restored before unload");
}
} // namespace

int wmain(int argc, wchar_t** argv) {
    std::printf("ABI pointer_bits=%u no_patched_function_calls=true\n", static_cast<unsigned>(sizeof(void*) * 8));
    try {
        Require(argc == 1 || (argc == 3 && !std::wcscmp(argv[1], L"--mfc")), "known fixture arguments", true);
        Synthetic();
        if (argc == 3) BundledMfc(argv[2]);
        else std::puts("MFC_STATIC_MAPPING NOT_RUN no --mfc argument");
    } catch (const Failure&) {
    } catch (...) {
        ++failures; ++fixtureErrors; std::puts("FIXTURE_ERROR unexpected exception");
    }
    std::printf("RESULT cases=%u assertions=%u failed=%u fixture_errors=%u\n", cases, assertions, failures, fixtureErrors);
    return fixtureErrors ? 2 : failures ? 1 : 0;
}
