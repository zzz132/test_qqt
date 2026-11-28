#pragma once
// Image pathname matching for read-only diagnostic readers. This is not
// executable-content validation or evidence of game/network application.
// Callers retain their process handle, creation-time and object-access checks.
// Different paths require matching volume and 128-bit file IDs while both
// metadata handles remain open. Unsupported identity queries reject aliases.
// FileIdInfo requires Windows 8/Server 2012 and filesystem support; the existing
// exact-path case also remains available on older supported Windows versions.
// https://learn.microsoft.com/en-us/windows/win32/api/winbase/ns-winbase-file_id_info
#include <windows.h>
#include <cstddef>
#include <cstdint>
#include <cstring>
#include <cwchar>

namespace qqt_process_image_identity {
struct alignas(8) FileIdentity {
    uint64_t volume;
    unsigned char file[16];
};
static_assert(sizeof(FileIdentity) == 24 && offsetof(FileIdentity, file) == 8, "FILE_ID_INFO ABI");
inline bool Query(HANDLE file, FileIdentity& identity) {
    identity = {};
    if (GetFileType(file) != FILE_TYPE_DISK) return false;
    // FileIdInfo = 0x12. Keep compatibility with Vista-targeted SDK headers.
    if (!GetFileInformationByHandleEx(file, static_cast<FILE_INFO_BY_HANDLE_CLASS>(0x12),
                                    &identity, sizeof(identity))) return false;
    unsigned char present = 0;
    for (unsigned char byte : identity.file) present |= byte;
    return present != 0;
}
struct File {
    HANDLE value = INVALID_HANDLE_VALUE;
    explicit File(const wchar_t* path) : value(CreateFileW(path, FILE_READ_ATTRIBUTES,
        FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE, nullptr, OPEN_EXISTING,
        FILE_ATTRIBUTE_NORMAL, nullptr)) {}
    ~File() { if (value != INVALID_HANDLE_VALUE) CloseHandle(value); }
    File(const File&) = delete;
    File& operator=(const File&) = delete;
};
inline bool DefaultStreamPath(const wchar_t* path) {
    // File IDs do not distinguish alternate data streams. Only add alias
    // matching for ordinary file paths, preserving the existing exact case.
    const wchar_t* value = path;
    if (std::wcsncmp(value, L"\\\\?\\", 4) == 0) value += 4;
    if (value[0] && value[1] == L':' &&
        ((value[0] >= L'A' && value[0] <= L'Z') || (value[0] >= L'a' && value[0] <= L'z'))) value += 2;
    return std::wcschr(value, L':') == nullptr;
}
inline bool Matches(const wchar_t* actual, const wchar_t* expected) {
    if (!actual || !*actual || !expected || !*expected) return false;
    if (CompareStringOrdinal(actual, -1, expected, -1, TRUE) == CSTR_EQUAL) return true;
    if (!DefaultStreamPath(actual) || !DefaultStreamPath(expected)) return false;
    const File left(actual), right(expected);
    if (left.value == INVALID_HANDLE_VALUE || right.value == INVALID_HANDLE_VALUE) return false;
    FileIdentity a{}, b{};
    return Query(left.value, a) && Query(right.value, b) && a.volume == b.volume &&
           std::memcmp(a.file, b.file, sizeof(a.file)) == 0;
}
} // namespace qqt_process_image_identity
