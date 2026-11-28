// Ordinary, self-owned mapped PE32 import fixtures and system Winsock only.
// Does not call full Hooks::Install/TestInstallWithMfc, load real client DLLs,
// configure a session/Stage/provider, or open any game process.
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#define QQT_UDP_RECOVERY_TEST
#include "hooks.h"
#include <array>
#include <cstdio>
#include <stdexcept>
#include <string>

using QqtUDPRecovery::Hooks;
static_assert(sizeof(void*) == 4, "Only genuine x86 PE32 thunk layout is supported; do not build a host-layout hybrid");
static_assert(sizeof(IMAGE_THUNK_DATA) == sizeof(IMAGE_THUNK_DATA32), "PE32 IAT entries must be 32-bit");

namespace {
constexpr size_t kSlots = 10;
constexpr size_t kImageSize = 0x4000;
unsigned passed = 0;
unsigned failed = 0;
void Require(bool ok, const char* description) {
    if (!ok) throw std::runtime_error(description);
}
template<class F> void Case(const std::string& name, F run) {
    try {
        run();
        ++passed;
        std::printf("PASS %s\n", name.c_str());
    } catch (const std::exception& e) {
        ++failed;
        std::printf("FAIL %s: %s WSA=%d Win32=%lu\n", name.c_str(), e.what(),
                    WSAGetLastError(), static_cast<unsigned long>(GetLastError()));
    }
}
std::array<ULONG_PTR, kSlots + 1> Originals() {
    return {{reinterpret_cast<ULONG_PTR>(&::sendto), reinterpret_cast<ULONG_PTR>(&::recvfrom),
             reinterpret_cast<ULONG_PTR>(&::closesocket), reinterpret_cast<ULONG_PTR>(&::select),
             reinterpret_cast<ULONG_PTR>(&::send), reinterpret_cast<ULONG_PTR>(&::recv),
             reinterpret_cast<ULONG_PTR>(&::socket), reinterpret_cast<ULONG_PTR>(&::socket),
             reinterpret_cast<ULONG_PTR>(&::WSASocketA), reinterpret_cast<ULONG_PTR>(&::WSASocketW), 0}};
}
std::array<ULONG_PTR, kSlots + 1> Replacements() {
    return {{reinterpret_cast<ULONG_PTR>(&Hooks::Send), reinterpret_cast<ULONG_PTR>(&Hooks::Receive),
             reinterpret_cast<ULONG_PTR>(&Hooks::Close), reinterpret_cast<ULONG_PTR>(&Hooks::Select),
             reinterpret_cast<ULONG_PTR>(&Hooks::SendConnected), reinterpret_cast<ULONG_PTR>(&Hooks::ReceiveConnected),
             reinterpret_cast<ULONG_PTR>(&Hooks::Create), reinterpret_cast<ULONG_PTR>(&Hooks::Create),
             reinterpret_cast<ULONG_PTR>(&Hooks::WSACreateA), reinterpret_cast<ULONG_PTR>(&Hooks::WSACreateW), 0}};
}

struct Image {
    unsigned char* bytes = static_cast<unsigned char*>(
        VirtualAlloc(nullptr, kImageSize, MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE));
    ULONG_PTR* slots = nullptr;
    Image() {
        Require(bytes != nullptr, "own VirtualAlloc image");
        slots = reinterpret_cast<ULONG_PTR*>(bytes + 0x2000);
        auto* dos = reinterpret_cast<IMAGE_DOS_HEADER*>(bytes);
        dos->e_magic = IMAGE_DOS_SIGNATURE;
        dos->e_lfanew = 0x100;
        auto* nt = reinterpret_cast<IMAGE_NT_HEADERS32*>(bytes + 0x100);
        nt->Signature = IMAGE_NT_SIGNATURE;
        nt->FileHeader.Machine = IMAGE_FILE_MACHINE_I386;
        nt->FileHeader.NumberOfSections = 1;
        nt->FileHeader.SizeOfOptionalHeader = sizeof(IMAGE_OPTIONAL_HEADER32);
        nt->FileHeader.Characteristics = IMAGE_FILE_EXECUTABLE_IMAGE | IMAGE_FILE_32BIT_MACHINE;
        nt->OptionalHeader.Magic = IMAGE_NT_OPTIONAL_HDR32_MAGIC;
        nt->OptionalHeader.ImageBase = 0x400000;
        nt->OptionalHeader.SectionAlignment = 0x1000;
        nt->OptionalHeader.FileAlignment = 0x200;
        nt->OptionalHeader.SizeOfImage = kImageSize;
        nt->OptionalHeader.SizeOfHeaders = 0x1000;
        nt->OptionalHeader.Subsystem = IMAGE_SUBSYSTEM_WINDOWS_CUI;
        nt->OptionalHeader.NumberOfRvaAndSizes = IMAGE_NUMBEROF_DIRECTORY_ENTRIES;
        nt->OptionalHeader.DataDirectory[IMAGE_DIRECTORY_ENTRY_IMPORT] =
            {0x1000, 2 * sizeof(IMAGE_IMPORT_DESCRIPTOR)};
        auto* section = IMAGE_FIRST_SECTION(nt);
        std::memcpy(section->Name, ".idata", 7);
        section->VirtualAddress = 0x1000;
        section->Misc.VirtualSize = 0x3000;
        section->SizeOfRawData = 0x3000;
        section->PointerToRawData = 0x1000;
        section->Characteristics = IMAGE_SCN_CNT_INITIALIZED_DATA | IMAGE_SCN_MEM_READ | IMAGE_SCN_MEM_WRITE;
        auto* descriptor = reinterpret_cast<IMAGE_IMPORT_DESCRIPTOR*>(bytes + 0x1000);
        descriptor->Name = 0x1100;
        descriptor->OriginalFirstThunk = 0x1200;
        descriptor->FirstThunk = 0x2000;
        std::memcpy(bytes + 0x1100, "WS2_32.dll", 11);
        auto* names = reinterpret_cast<IMAGE_THUNK_DATA32*>(bytes + 0x1200);
        const unsigned ordinals[] = {20, 17, 3, 18, 19, 16, 23};
        for (size_t i = 0; i < 7; ++i)
            names[i].u1.Ordinal = IMAGE_ORDINAL_FLAG32 | ordinals[i];
        const char* functions[] = {"socket", "WSASocketA", "WSASocketW"};
        for (size_t i = 0; i < 3; ++i) {
            const DWORD rva = 0x1400 + static_cast<DWORD>(i) * 0x40;
            auto* name = reinterpret_cast<IMAGE_IMPORT_BY_NAME*>(bytes + rva);
            name->Hint = 0;
            std::memcpy(name->Name, functions[i], std::strlen(functions[i]) + 1);
            names[i + 7].u1.AddressOfData = rva;
        }
        const auto original = Originals();
        std::memcpy(slots, original.data(), sizeof(original));
    }
    Image(const Image&) = delete;
    Image& operator=(const Image&) = delete;
    ~Image() { if (bytes) VirtualFree(bytes, 0, MEM_RELEASE); }
    HMODULE Module() const { return reinterpret_cast<HMODULE>(bytes); }
    void Seal() {
        DWORD old = 0;
        Require(VirtualProtect(bytes, kImageSize, PAGE_READONLY, &old) != 0, "seal own PE image read-only");
    }
    std::array<unsigned char, kImageSize> Snapshot() const {
        std::array<unsigned char, kImageSize> copy{};
        std::memcpy(copy.data(), bytes, copy.size());
        return copy;
    }
    void CheckReadOnly() const {
        MEMORY_BASIC_INFORMATION info{};
        Require(VirtualQuery(slots, &info, sizeof(info)) == sizeof(info), "query own IAT page");
        Require(info.Protect == PAGE_READONLY, "IAT page protection restored");
    }
    void ExpectSlots(const std::array<ULONG_PTR, kSlots + 1>& expected) const {
        Require(std::memcmp(slots, expected.data(), sizeof(expected)) == 0, "all ten IAT slots and terminator exact");
        CheckReadOnly();
    }
    void ExpectBytes(const std::array<unsigned char, kImageSize>& expected) const {
        Require(std::memcmp(bytes, expected.data(), expected.size()) == 0, "whole own image unchanged");
        CheckReadOnly();
    }
};

struct SocketOwner {
    SOCKET value = INVALID_SOCKET;
    ~SocketOwner() { if (value != INVALID_SOCKET) ::closesocket(value); }
};
struct CreationResult {
    SOCKET socket;
    int winsock;
    DWORD win32;
};
void SeedErrors() {
    SetLastError(19771);
    WSASetLastError(19771);
}
CreationResult Capture(SOCKET socket) { return {socket, WSAGetLastError(), GetLastError()}; }
CreationResult NativeCreate(size_t slot, int family) {
    SeedErrors();
    if (slot < 8) return Capture(::socket(family, SOCK_DGRAM, IPPROTO_UDP));
    if (slot == 8) return Capture(::WSASocketA(family, SOCK_DGRAM, IPPROTO_UDP, nullptr, 0, WSA_FLAG_OVERLAPPED));
    return Capture(::WSASocketW(family, SOCK_DGRAM, IPPROTO_UDP, nullptr, 0, WSA_FLAG_OVERLAPPED));
}
CreationResult PatchedCreate(const Image& image, size_t slot, int family) {
    SeedErrors();
    if (slot < 8)
        return Capture(reinterpret_cast<Hooks::CreateFn>(image.slots[slot])(family, SOCK_DGRAM, IPPROTO_UDP));
    if (slot == 8)
        return Capture(reinterpret_cast<Hooks::WSACreateAFn>(image.slots[slot])(
            family, SOCK_DGRAM, IPPROTO_UDP, nullptr, 0, WSA_FLAG_OVERLAPPED));
    return Capture(reinterpret_cast<Hooks::WSACreateWFn>(image.slots[slot])(
        family, SOCK_DGRAM, IPPROTO_UDP, nullptr, 0, WSA_FLAG_OVERLAPPED));
}
sockaddr_in BindOwnUDP(SOCKET socket) {
    int type = 0;
    int length = sizeof(type);
    Require(::getsockopt(socket, SOL_SOCKET, SO_TYPE, reinterpret_cast<char*>(&type), &length) == 0 &&
                type == SOCK_DGRAM, "created handle is a real datagram socket");
    sockaddr_in address{};
    address.sin_family = AF_INET;
    address.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    Require(::bind(socket, reinterpret_cast<const sockaddr*>(&address), sizeof(address)) == 0, "bind own loopback UDP");
    length = sizeof(address);
    Require(::getsockname(socket, reinterpret_cast<sockaddr*>(&address), &length) == 0 &&
                address.sin_family == AF_INET && address.sin_port != 0, "own UDP receives an ephemeral port");
    const DWORD timeout = 1500;
    Require(::setsockopt(socket, SOL_SOCKET, SO_RCVTIMEO, reinterpret_cast<const char*>(&timeout), sizeof(timeout)) == 0,
            "bound own UDP receive timeout");
    return address;
}
void RealUDPContract(const Image& image, size_t slot, const char* module) {
    const auto native = NativeCreate(slot, AF_INET);
    SocketOwner nativeSocket{native.socket};
    const auto patched = PatchedCreate(image, slot, AF_INET);
    SocketOwner patchedSocket{patched.socket};
    Require(native.socket != INVALID_SOCKET && patched.socket != INVALID_SOCKET, "native and patched create both succeed");
    // Successful numeric handles must differ while both OS sockets are held.
    // Only their native success/error contract is comparable across two calls.
    Require(native.socket != patched.socket, "two independently owned OS sockets");
    Require(native.winsock == patched.winsock && native.win32 == patched.win32,
            "patched success preserves both native error values");
    const auto source = BindOwnUDP(native.socket);
    const auto target = BindOwnUDP(patched.socket);
    const char payload[] = "own-creation-iat-udp";
    Require(::sendto(native.socket, payload, sizeof(payload), 0,
                     reinterpret_cast<const sockaddr*>(&target), sizeof(target)) == static_cast<int>(sizeof(payload)),
            "native system send to patched-created own socket");
    char received[64]{};
    sockaddr_in from{};
    int length = sizeof(from);
    const int count = ::recvfrom(patched.socket, received, sizeof(received), 0,
                                  reinterpret_cast<sockaddr*>(&from), &length);
    Require(count == static_cast<int>(sizeof(payload)) && std::memcmp(payload, received, sizeof(payload)) == 0,
            "actual own UDP payload is exact");
    Require(from.sin_family == AF_INET && from.sin_addr.s_addr == source.sin_addr.s_addr &&
                from.sin_port == source.sin_port, "actual own UDP source address and port are exact");
    std::printf("CONTRACT module=%s slot=%zu success=1 native_wsa=%d patched_wsa=%d native_win32=%lu patched_win32=%lu\n",
                module, slot, native.winsock, patched.winsock,
                static_cast<unsigned long>(native.win32), static_cast<unsigned long>(patched.win32));
}
void FailureContract(const Image& image, size_t slot, const char* module) {
    const auto native = NativeCreate(slot, -1);
    SocketOwner nativeSocket{native.socket};
    const auto patched = PatchedCreate(image, slot, -1);
    SocketOwner patchedSocket{patched.socket};
    Require(native.socket == INVALID_SOCKET && patched.socket == native.socket, "patched failure returns exact native INVALID_SOCKET");
    Require(native.winsock != 0 && native.winsock == patched.winsock && native.win32 == patched.win32,
            "patched failure preserves both actual native error values");
    std::printf("CONTRACT module=%s slot=%zu success=0 native_wsa=%d patched_wsa=%d native_win32=%lu patched_win32=%lu\n",
                module, slot, native.winsock, patched.winsock,
                static_cast<unsigned long>(native.win32), static_cast<unsigned long>(patched.win32));
}
} // namespace

int main() {
    WSADATA wsa{};
    if (::WSAStartup(MAKEWORD(2, 2), &wsa) != 0) {
        std::puts("FIXTURE_ERROR WSAStartup; passed=0 failed=1 skipped=0");
        return 2;
    }
    try {
        Image first;
        Image second;
        first.Seal();
        second.Seal();
        Case("real-x86-PE32-shape-original-ten-imports", [&] {
            auto* nt = reinterpret_cast<const IMAGE_NT_HEADERS32*>(first.bytes + 0x100);
            Require(nt->FileHeader.Machine == IMAGE_FILE_MACHINE_I386 &&
                        nt->OptionalHeader.Magic == IMAGE_NT_OPTIONAL_HDR32_MAGIC, "actual PE32 machine and optional layout");
            first.ExpectSlots(Originals());
            second.ExpectSlots(Originals());
            const auto* names = reinterpret_cast<const IMAGE_THUNK_DATA32*>(first.bytes + 0x1200);
            Require(names[6].u1.Ordinal == (IMAGE_ORDINAL_FLAG32 | 23), "real ordinal 23 thunk");
            const char* expected[] = {"socket", "WSASocketA", "WSASocketW"};
            for (size_t i = 0; i < 3; ++i) {
                Require(!IMAGE_SNAP_BY_ORDINAL32(names[i + 7].u1.Ordinal), "named import is not ordinal");
                const auto* name = reinterpret_cast<const IMAGE_IMPORT_BY_NAME*>(first.bytes + names[i + 7].u1.AddressOfData);
                Require(std::strcmp(reinterpret_cast<const char*>(name->Name), expected[i]) == 0, "real named thunk text");
            }
        });
        Case("TestInstall-exact-original-to-replacement-both-images", [&] {
            Require(Hooks::TestInstall(first.Module(), second.Module()), "TestInstall succeeds");
            first.ExpectSlots(Replacements());
            second.ExpectSlots(Replacements());
        });
        Case("TestInstall-idempotent-whole-images", [&] {
            const auto beforeFirst = first.Snapshot();
            const auto beforeSecond = second.Snapshot();
            Require(Hooks::TestInstall(first.Module(), second.Module()), "repeat TestInstall succeeds");
            first.ExpectBytes(beforeFirst);
            second.ExpectBytes(beforeSecond);
            first.ExpectSlots(Replacements());
            second.ExpectSlots(Replacements());
        });
        for (int failAt = 0; failAt < static_cast<int>(kSlots * 2); ++failAt) {
            Case("transaction-rollback-at-slot-" + std::to_string(failAt), [&] {
                Image a;
                Image b;
                a.Seal();
                b.Seal();
                const auto beforeA = a.Snapshot();
                const auto beforeB = b.Snapshot();
                Require(!Hooks::TestInstall(a.Module(), b.Module(), failAt), "injected failure rejects transaction");
                a.ExpectBytes(beforeA);
                b.ExpectBytes(beforeB);
                a.ExpectSlots(Originals());
                b.ExpectSlots(Originals());
            });
        }
        for (unsigned module = 0; module < 2; ++module) {
            for (size_t slot = 6; slot < kSlots; ++slot) {
                Case("unknown-pointer-rejects-whole-transaction-module-" + std::to_string(module) +
                         "-slot-" + std::to_string(slot), [&] {
                    Image a;
                    Image b;
                    (module ? b : a).slots[slot] = static_cast<ULONG_PTR>(0x12345678);
                    a.Seal();
                    b.Seal();
                    const auto beforeA = a.Snapshot();
                    const auto beforeB = b.Snapshot();
                    Require(!Hooks::TestInstall(a.Module(), b.Module()), "unknown import pointer rejects");
                    a.ExpectBytes(beforeA);
                    b.ExpectBytes(beforeB);
                });
            }
        }
        for (unsigned module = 0; module < 2; ++module) {
            const auto& image = module ? second : first;
            const char* name = module ? "second" : "first";
            for (size_t slot = 6; slot < kSlots; ++slot) {
                Case("patched-real-UDP-success-module-" + std::to_string(module) + "-slot-" + std::to_string(slot),
                     [&] { RealUDPContract(image, slot, name); });
                Case("patched-native-failure-contract-module-" + std::to_string(module) + "-slot-" + std::to_string(slot),
                     [&] { FailureContract(image, slot, name); });
            }
        }
    } catch (const std::exception& e) {
        ++failed;
        std::printf("FIXTURE_ERROR %s\n", e.what());
    }
    if (::WSACleanup() != 0) {
        ++failed;
        std::puts("FIXTURE_ERROR WSACleanup");
    }
    std::printf("RESULT passed=%u failed=%u skipped=0; x86-self-owned-PE32-only; full-Install/real-MFC/game/Stage/provider NOT_RUN\n",
                passed, failed);
    return failed ? 1 : 0;
}
