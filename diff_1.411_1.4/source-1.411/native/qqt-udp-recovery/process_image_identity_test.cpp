// Portable ordinary diagnostic-image regression test.
//
// Only this test image, an explicitly supplied same-directory test reader,
// and their own Publisher/Reader are used. No Hooks, sockets, game modules,
// Stage/provider, process VM, remote process lookup or gameplay assertions.
// Requires Windows FileIdInfo and a filesystem supporting real hard links.
// Missing prerequisites are fixture failures (nonzero), never skipped tests.
//
// Exactly six cases at BOTH Reader.Open and the standalone reader CLI:
// original, true hardlink and dotted alias must pass; independent same-byte
// copy, wrong creation time and nonexistent image must be rejected.
// A fully successful run reports 12 PASS, zero business/fixture/cleanup
// failures and skip=0. The baseline CLI/channel image predicates can be used
// unchanged with this same test source and assertions for a red control.
//
// The executable's actual OS image parent defines the permitted directory.
// Its name must begin "process_image_identity_test". --reader must
// resolve to that same directory, have the prefix
// "qqt_socket_observation_read", and be a regular non-reparse EXE.
// New alias/copy names include this process's PID and full creation FILETIME.
// All targets are checked/logged before creation; existing paths are refused.
// Only own newly-created aliases/copies are retained. There is no deletion.
//
// Minimal CI proposal (cmd; append after the existing reader --help check):
// cl /nologo /std:c++17 /EHsc /O2 /Fe:process_image_identity_test.exe native\qqt-udp-recovery\process_image_identity_test.cpp /link Advapi32.lib || exit /b 1
// process_image_identity_test.exe --reader "%CD%\qqt_socket_observation_read.exe" || exit /b 1
// Reuse the reader already compiled by that Windows job; no other workflow
// steps change. Do not add the repository root to the include search.
//
// LLVM-MinGW alternative for each x86/x64 compiler, with both output images in
// the same artifact directory (choose names satisfying the prefixes above):
// clang++ -std=c++17 -O2 -Wall -Wextra -Werror -static -municode
//         <source.cpp> -o <output.exe> -ladvapi32
// For a source kept outside the repository add -iquote <repo>/native/qqt-udp-recovery.
// There is no variant macro or dependency on isolated candidate header copies.

#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include "socket_receive_facts.h"
#include "socket_snapshot_channel.h"
#include "process_image_identity.h"
#include <array>
#include <iostream>
#include <stdexcept>
#include <string>

namespace channel = qqt_snapshot_channel;
namespace facts = QqtSocketObservation;
namespace imageid = qqt_process_image_identity;
static constexpr wchar_t FixturePrefix[] = L"process_image_identity_test";
static constexpr wchar_t ReaderPrefix[] = L"qqt_socket_observation_read";
static unsigned passed = 0, failed = 0, cleanupFailures = 0;
static void Require(bool ok, const char* why) { if (!ok) throw std::runtime_error(why); }
static void Check(bool ok, const char* why) {
    std::cout << (ok ? "PASS " : "BUSINESS_FAIL ") << why << '\n' << std::flush;
    if (ok) ++passed; else ++failed;
}
struct Handle {
    HANDLE value = INVALID_HANDLE_VALUE;
    Handle() = default;
    explicit Handle(HANDLE h) : value(h) {}
    ~Handle() { Reset(); }
    void Reset(HANDLE h = INVALID_HANDLE_VALUE) {
        if (value && value != INVALID_HANDLE_VALUE && !CloseHandle(value)) ++cleanupFailures;
        value = h;
    }
    Handle(const Handle&) = delete;
    Handle& operator=(const Handle&) = delete;
};
static std::string UTF8(const std::wstring& value) {
    const int size = WideCharToMultiByte(CP_UTF8, WC_ERR_INVALID_CHARS, value.c_str(),
                                       static_cast<int>(value.size()), nullptr, 0, nullptr, nullptr);
    Require(size > 0, "path UTF-8 conversion failed");
    std::string result(static_cast<size_t>(size), '\0');
    Require(WideCharToMultiByte(CP_UTF8, WC_ERR_INVALID_CHARS, value.c_str(), static_cast<int>(value.size()),
                               result.data(), size, nullptr, nullptr) == size, "path UTF-8 conversion failed");
    return result;
}
static bool SameText(const std::wstring& a, const std::wstring& b) {
    return CompareStringOrdinal(a.c_str(), -1, b.c_str(), -1, TRUE) == CSTR_EQUAL;
}
static std::wstring Parent(const std::wstring& path) {
    const auto slash = path.find_last_of(L"\\/");
    Require(slash != std::wstring::npos, "absolute path has no parent");
    return path.substr(0, slash + 1);
}
static std::wstring Leaf(const std::wstring& path) { return path.substr(path.find_last_of(L"\\/") + 1); }
static std::wstring FullPath(const wchar_t* path) {
    std::array<wchar_t, 32768> value{};
    const DWORD n = GetFullPathNameW(path, static_cast<DWORD>(value.size()), value.data(), nullptr);
    Require(n && n < value.size(), "absolute path resolution failed");
    return std::wstring(value.data(), n);
}
static std::wstring FinalDirectory(const std::wstring& path) {
    Handle directory(CreateFileW(path.c_str(), FILE_READ_ATTRIBUTES, FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE,
        nullptr, OPEN_EXISTING, FILE_FLAG_BACKUP_SEMANTICS, nullptr));
    Require(directory.value != INVALID_HANDLE_VALUE, "open own containing directory failed");
    std::array<wchar_t, 32768> resolved{};
    const DWORD n = GetFinalPathNameByHandleW(directory.value, resolved.data(), static_cast<DWORD>(resolved.size()),
                                           FILE_NAME_NORMALIZED | VOLUME_NAME_DOS);
    Require(n && n < resolved.size(), "resolve own containing directory failed");
    return std::wstring(resolved.data(), n);
}
static void RequireOwnPath(const std::wstring& path, const wchar_t* prefix, const std::wstring& resolvedDirectory) {
    Require(SameText(FinalDirectory(Parent(path)), resolvedDirectory), "path resolves outside the test image directory");
    const std::wstring leaf = Leaf(path);
    Require(leaf.rfind(prefix, 0) == 0, "only the fixture/reader artifact prefix is allowed");
    Require(leaf.size() > 4 && SameText(leaf.substr(leaf.size() - 4), L".exe"),
            "fixture/reader artifact must be an EXE");
    Require(imageid::DefaultStreamPath(path.c_str()), "alternate data stream path is not a fixture image");
}
static void RequireReader(const std::wstring& path, const std::wstring& resolvedDirectory) {
    RequireOwnPath(path, ReaderPrefix, resolvedDirectory);
    const DWORD attributes = GetFileAttributesW(path.c_str());
    Require(attributes != INVALID_FILE_ATTRIBUTES &&
            !(attributes & (FILE_ATTRIBUTE_DIRECTORY | FILE_ATTRIBUTE_REPARSE_POINT)),
            "reader must be an existing regular test EXE, not a reparse point");
}
static void RequireNew(const std::wstring& path, const std::wstring& resolvedDirectory) {
    RequireOwnPath(path, FixturePrefix, resolvedDirectory);
    const DWORD attributes = GetFileAttributesW(path.c_str());
    const DWORD error = attributes == INVALID_FILE_ATTRIBUTES ? GetLastError() : ERROR_SUCCESS;
    std::cout << "CREATION_TARGET absolute_path=" << UTF8(path) << " absent="
              << (attributes == INVALID_FILE_ATTRIBUTES && error == ERROR_FILE_NOT_FOUND)
              << " win32_error=" << error << '\n' << std::flush;
    Require(attributes == INVALID_FILE_ATTRIBUTES && error == ERROR_FILE_NOT_FOUND,
            "refuse existing artifact or uncertain target path");
}
static void FileIdentity(const std::wstring& path, imageid::FileIdentity& id) {
    imageid::File file(path.c_str());
    Require(file.value != INVALID_HANDLE_VALUE, "open own fixture image metadata failed");
    Require(imageid::Query(file.value, id), "FileIdInfo unavailable; fixture prerequisite failed (no skip)");
    std::cout << "FILE_ID path=" << UTF8(path) << " volume=" << id.volume << " id=";
    static constexpr char hex[] = "0123456789abcdef";
    for (unsigned char byte : id.file) std::cout << hex[byte >> 4] << hex[byte & 15];
    std::cout << '\n' << std::flush;
}
static bool SameIdentity(const imageid::FileIdentity& a, const imageid::FileIdentity& b) {
    return a.volume == b.volume && std::memcmp(a.file, b.file, sizeof(a.file)) == 0;
}
static bool EqualOwnBytes(const std::wstring& first, const std::wstring& second) {
    Handle a(CreateFileW(first.c_str(), GENERIC_READ, FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE,
                         nullptr, OPEN_EXISTING, FILE_ATTRIBUTE_NORMAL, nullptr));
    Handle b(CreateFileW(second.c_str(), GENERIC_READ, FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE,
                         nullptr, OPEN_EXISTING, FILE_ATTRIBUTE_NORMAL, nullptr));
    Require(a.value != INVALID_HANDLE_VALUE && b.value != INVALID_HANDLE_VALUE, "open self/copy bytes failed");
    LARGE_INTEGER left{}, right{};
    Require(GetFileSizeEx(a.value, &left) && GetFileSizeEx(b.value, &right) &&
            left.QuadPart > 0 && left.QuadPart <= 32 * 1024 * 1024 && left.QuadPart == right.QuadPart,
            "self/copy size mismatch or fixture image exceeds 32MiB budget");
    std::array<unsigned char, 4096> x{}, y{};
    LONGLONG total = 0;
    while (total < left.QuadPart) {
        DWORD nx = 0, ny = 0;
        Require(ReadFile(a.value, x.data(), static_cast<DWORD>(x.size()), &nx, nullptr) &&
                ReadFile(b.value, y.data(), static_cast<DWORD>(y.size()), &ny, nullptr), "read own fixture bytes failed");
        if (!nx || nx != ny || std::memcmp(x.data(), y.data(), nx) != 0) return false;
        total += nx;
    }
    return total == left.QuadPart;
}

struct ChildResult { DWORD exit = 0; std::string text; };
struct OwnChild {
    Handle process, thread;
    ~OwnChild() {
        if (process.value != INVALID_HANDLE_VALUE && WaitForSingleObject(process.value, 0) == WAIT_TIMEOUT) {
            // Only the child created by THIS fixture; never an arbitrary PID.
            if (!TerminateProcess(process.value, 98) || WaitForSingleObject(process.value, 2000) != WAIT_OBJECT_0)
                ++cleanupFailures;
        }
    }
};
static std::wstring Quote(const std::wstring& path) {
    Require(path.find(L'"') == std::wstring::npos && !path.empty() && path.back() != L'\\', "unexpected quote argument");
    return L"\"" + path + L"\"";
}
static ChildResult InvokeReader(const std::wstring& reader, const std::wstring& workingDirectory,
                                channel::Identity identity, const std::wstring& image) {
    SECURITY_ATTRIBUTES inheritable{sizeof(SECURITY_ATTRIBUTES), nullptr, TRUE};
    HANDLE rawRead = nullptr, rawWrite = nullptr;
    Require(CreatePipe(&rawRead, &rawWrite, &inheritable, 0) != FALSE, "create child stdout pipe failed");
    Handle input(rawRead), output(rawWrite);
    Require(SetHandleInformation(input.value, HANDLE_FLAG_INHERIT, 0) != FALSE, "child read pipe inheritance failed");
    Handle nullInput(CreateFileW(L"NUL", GENERIC_READ, FILE_SHARE_READ | FILE_SHARE_WRITE,
                                 &inheritable, OPEN_EXISTING, FILE_ATTRIBUTE_NORMAL, nullptr));
    Require(nullInput.value != INVALID_HANDLE_VALUE, "child empty stdin failed");
    std::wstring command = Quote(reader) + L" --pid " + std::to_wstring(identity.pid) + L" --created " +
        std::to_wstring(identity.created) + L" --image " + Quote(image) + L" --duration-ms 0 --max-age-ms 60000";
    STARTUPINFOW startup{}; startup.cb = sizeof(startup);
    startup.dwFlags = STARTF_USESTDHANDLES | STARTF_USESHOWWINDOW; startup.wShowWindow = SW_HIDE;
    startup.hStdInput = nullInput.value; startup.hStdOutput = output.value; startup.hStdError = output.value;
    PROCESS_INFORMATION made{};
    std::cout << "CHILD_BEGIN image_argument=" << UTF8(image) << " created=" << identity.created << '\n' << std::flush;
    Require(CreateProcessW(reader.c_str(), command.data(), nullptr, nullptr, TRUE, CREATE_NO_WINDOW, nullptr,
                           workingDirectory.c_str(), &startup, &made) != FALSE, "create own standalone reader child failed");
    OwnChild child; child.process.Reset(made.hProcess); child.thread.Reset(made.hThread);
    output.Reset(); nullInput.Reset();
    ChildResult result;
    const ULONGLONG deadline = GetTickCount64() + 8000;
    for (;;) {
        DWORD available = 0;
        const BOOL peeked = PeekNamedPipe(input.value, nullptr, 0, nullptr, &available, nullptr);
        const DWORD pipeError = peeked ? ERROR_SUCCESS : GetLastError();
        Require(peeked || pipeError == ERROR_BROKEN_PIPE, "read child stdout availability failed");
        if (available) {
            std::array<char, 4096> bytes{}; DWORD received = 0;
            const DWORD capacity = available < bytes.size() ? available : static_cast<DWORD>(bytes.size());
            Require(ReadFile(input.value, bytes.data(), capacity, &received, nullptr) != FALSE && received,
                    "read child stdout failed");
            result.text.append(bytes.data(), received);
            std::cout.write(bytes.data(), received); std::cout.flush();
            Require(result.text.size() <= 65536, "child output budget exhausted; fixture incomplete");
        }
        const DWORD life = WaitForSingleObject(child.process.value, 0);
        Require(life == WAIT_OBJECT_0 || life == WAIT_TIMEOUT, "wait own reader child failed");
        if (life == WAIT_OBJECT_0 && !available) break;
        Require(GetTickCount64() < deadline, "own reader child timed out; fixture incomplete");
        if (!available) WaitForSingleObject(child.process.value, 10);
    }
    Require(GetExitCodeProcess(child.process.value, &result.exit) != FALSE, "child exit metadata failed");
    std::cout << "CHILD_END exit=" << result.exit << '\n' << std::flush;
    return result;
}

int wmain(int argc, wchar_t** argv) {
    unsigned fixtures = 0;
    try {
        Require(argc == 3 && std::wcscmp(argv[1], L"--reader") == 0, "use --reader OWN_STANDALONE_READER_EXE");
        std::array<wchar_t, 32768> image{}; DWORD characters = static_cast<DWORD>(image.size());
        Require(QueryFullProcessImageNameW(GetCurrentProcess(), 0, image.data(), &characters) != FALSE,
                "own process image metadata failed");
        const std::wstring original(image.data(), characters);
        const std::wstring workingDirectory = Parent(original);
        const std::wstring resolvedDirectory = FinalDirectory(workingDirectory);
        const std::wstring reader = FullPath(argv[2]);
        RequireOwnPath(original, FixturePrefix, resolvedDirectory);
        RequireReader(reader, resolvedDirectory);
        channel::Identity self{};
        Require(channel::ProcessIdentity(GetCurrentProcess(), GetCurrentProcessId(), self), "own PID creation metadata failed");
        const std::wstring artifact = original + L".P" + std::to_wstring(self.pid) +
            L".C" + std::to_wstring(self.created);
        const std::wstring hardlink = artifact + L".hardlink.exe", copy = artifact + L".copy.exe";
        const std::wstring missing = artifact + L".missing.exe", dotted = workingDirectory + L".\\" + Leaf(original);
        std::cout << "OWN_PROCESS pid=" << self.pid << " created=" << self.created << " image=" << UTF8(original)
                  << " resolved_directory=" << UTF8(resolvedDirectory) << '\n' << std::flush;
        RequireNew(hardlink, resolvedDirectory); RequireNew(copy, resolvedDirectory); RequireNew(missing, resolvedDirectory);
        Require(CreateHardLinkW(hardlink.c_str(), original.c_str(), nullptr) != FALSE, "create own new hardlink failed");
        Require(CopyFileW(original.c_str(), copy.c_str(), TRUE) != FALSE, "create own new byte copy failed");
        imageid::FileIdentity originalID{}, linkID{}, copyID{}, dottedID{};
        FileIdentity(original, originalID); FileIdentity(hardlink, linkID);
        FileIdentity(copy, copyID); FileIdentity(dotted, dottedID);
        Require(SameIdentity(originalID, linkID) && SameIdentity(originalID, dottedID) &&
                !SameIdentity(originalID, copyID), "physical alias/copy preconditions failed");
        Require(!SameText(original, hardlink) && !SameText(original, dotted), "alias text must differ from OS image name");
        Require(EqualOwnBytes(original, copy), "independent copy is not byte-for-byte identical");
        std::cout << "SCENARIO_ESTABLISHED hardlink_same_file=1 dotted_same_file=1 copy_different_file=1 copy_byte_equal=1\n" << std::flush;

        channel::Publisher publisher;
        Require(publisher.Open(true, facts::kSchema).ok(), "own ordinary publisher open failed");
        facts::Core core;
        Require(core.SetEnabled(true, GetTickCount64()), "own empty synthetic core initialization failed");
        const auto publish = [&]() {
            facts::Snapshot sample{};
            Require(core.Snapshot(sample, GetTickCount64()), "own synthetic snapshot failed");
            Require(publisher.Publish(&sample, sizeof(sample), sample.sampledAt).ok(), "own ordinary publication failed");
            return sample;
        };
        struct Case { const char* name; const std::wstring* image; bool allowed; bool wrongCreation; };
        const std::array<Case, 6> cases{{
            {"original", &original, true, false}, {"hardlink", &hardlink, true, false},
            {"dotted-alias", &dotted, true, false}, {"identical-byte-copy", &copy, false, false},
            {"wrong-creation", &hardlink, false, true}, {"missing-image", &missing, false, false}
        }};
        for (const auto& item : cases) {
            const auto sample = publish();
            channel::Identity target = self; if (item.wrongCreation) ++target.created;
            channel::Reader direct;
            const auto opened = direct.Open(target, facts::kSchema, item.image->c_str());
            bool ok = false;
            if (item.allowed && opened.ok()) {
                channel::Snapshot wire{}; channel::ReadState state{};
                ok = direct.Read(wire, state, 10, 60000).ok() && state.snapshotValid && state.processAlive &&
                    !state.producerClosed && wire.size == sizeof(sample) &&
                    std::memcmp(wire.bytes.data(), &sample, sizeof(sample)) == 0;
            } else if (!item.allowed) {
                ok = opened.code == (item.wrongCreation ? channel::Code::IdentityMismatch : channel::Code::ImageMismatch);
            }
            std::cout << "DIRECT case=" << item.name << " code=" << channel::Name(opened.code) << " error=" << opened.error << '\n';
            const std::string directLabel = std::string("Reader.Open ") + item.name;
            Check(ok, directLabel.c_str());
            direct.Close();
            publish();
            const ChildResult child = InvokeReader(reader, workingDirectory, target, *item.image);
            if (item.allowed) {
                ok = child.exit == 0 && child.text.find("\"event\":\"reader_attached\"") != std::string::npos &&
                     child.text.find("\"countersPresented\":true") != std::string::npos;
            } else {
                const char* status = item.wrongCreation ? "\"status\":\"IdentityMismatch\"" : "\"status\":\"ImageMismatch\"";
                ok = child.exit == 1 && child.text.find(status) != std::string::npos &&
                     child.text.find("\"event\":\"reader_attached\"") == std::string::npos &&
                     child.text.find("\"countersPresented\":true") == std::string::npos;
            }
            const std::string cliLabel = std::string("outer-CLI ") + item.name;
            Check(ok, cliLabel.c_str());
        }
        std::cout << "ARTIFACTS_RETAINED hardlink=" << UTF8(hardlink) << " copy=" << UTF8(copy) << '\n';
    } catch (const std::exception& error) {
        ++fixtures; std::cout << "FIXTURE_FAILURE " << error.what() << '\n';
    }
    std::cout << "SUMMARY pass=" << passed << " business_fail=" << failed << " fixture_fail=" << fixtures
              << " skip=0 cleanup_fail=" << cleanupFailures << " expected_assertions=12\n";
    if (fixtures || cleanupFailures) return 2;
    return failed ? 1 : (passed == 12 ? 0 : 2);
}
