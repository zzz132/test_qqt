// File side of the practice checkpoint: save-root anchoring plus an atomic
// write-flush-replace sequence on a private temporary file. No game state is
// read or written here.
#include "practice_checkpoint.h"

#include <windows.h>

#include <cwchar>

namespace qqt_practice_checkpoint {

namespace {

bool isAbsolute(const wchar_t* path) {
    const size_t length = std::wcslen(path);
    if (length >= 3 && path[1] == L':' && (path[2] == L'\\' || path[2] == L'/')) return true;
    return length >= 2 && path[0] == L'\\' && path[1] == L'\\';
}

bool isDriveRoot(const wchar_t* path) {
    const size_t length = std::wcslen(path);
    return length <= 3 && length >= 2 && path[1] == L':';
}

bool hasReparsePoint(const wchar_t* absolute) {
    // Walk the existing prefix; components that do not exist yet are created by
    // the caller and cannot redirect the write.
    wchar_t prefix[kMaxPath];
    const size_t length = std::wcslen(absolute);
    if (!length || length >= kMaxPath) return true;
    size_t index = 0;
    if (absolute[1] == L':') index = 3;  // "C:\"
    for (;;) {
        while (index < length && absolute[index] == L'\\') ++index;
        if (index >= length) break;
        const size_t begin = index;
        while (index < length && absolute[index] != L'\\') ++index;
        if (index != length) {
            if (index >= kMaxPath) return true;
            std::wmemcpy(prefix, absolute, index);
            prefix[index] = 0;
            const DWORD attributes = GetFileAttributesW(prefix);
            if (attributes == INVALID_FILE_ATTRIBUTES) break;  // rest is new
            if (attributes & FILE_ATTRIBUTE_REPARSE_POINT) return true;
            ++index;  // skip separator
            if (index <= begin) return true;
        } else {
            const DWORD attributes = GetFileAttributesW(absolute);
            if (attributes != INVALID_FILE_ATTRIBUTES && (attributes & FILE_ATTRIBUTE_REPARSE_POINT))
                return true;
            break;
        }
    }
    return false;
}

bool validName(const wchar_t* name) {
    if (!name) return false;
    unsigned length = 0;
    for (; name[length]; ++length) {
        const wchar_t value = name[length];
        if (!((value >= L'a' && value <= L'z') || (value >= L'A' && value <= L'Z') ||
              (value >= L'0' && value <= L'9') || value == L'_' || value == L'-' || value == L'.'))
            return false;
        if (length >= 63) return false;
    }
    const wchar_t suffix[] = L".qcpt";
    if (length <= 5) return false;
    for (unsigned i = 0; i < 5; ++i)
        if (name[length - 5 + i] != suffix[i]) return false;
    return !std::wcsstr(name, L"..");
}

int compose(wchar_t (&out)[kMaxPath], const wchar_t* format, const wchar_t* a, const wchar_t* b) {
    return std::swprintf(out, kMaxPath, format, a, b);
}

unsigned long nextTemporary() {
    static volatile LONG counter = 0;
    return static_cast<unsigned long>(InterlockedIncrement(&counter));
}

}  // namespace

bool resolveSaveRoot(const wchar_t* requested, wchar_t (&resolved)[kMaxPath]) {
    if (!requested || !*requested) return false;
    const size_t length = std::wcslen(requested);
    if (length >= kMaxPath - 96) return false;
    if (!isAbsolute(requested) || std::wcsstr(requested, L"..")) return false;
    const DWORD written = GetFullPathNameW(requested, kMaxPath, resolved, nullptr);
    if (!written || written >= kMaxPath) return false;
    if (isDriveRoot(resolved)) return false;  // never write beside the volume
    return !hasReparsePoint(resolved);
}

bool defaultFileOps(FileOps& ops) {
    ops.context = nullptr;
    ops.createExclusive = [](void*, const wchar_t* path) -> void* {
        HANDLE file = CreateFileW(path, GENERIC_WRITE, 0, nullptr, CREATE_NEW,
                                  FILE_ATTRIBUTE_NORMAL, nullptr);
        return file == INVALID_HANDLE_VALUE ? nullptr : file;
    };
    ops.writeAll = [](void*, void* handle, const void* data, unsigned size) {
        HANDLE file = static_cast<HANDLE>(handle);
        const auto* bytes = static_cast<const unsigned char*>(data);
        unsigned offset = 0;
        while (offset < size) {
            DWORD written = 0;
            if (!WriteFile(file, bytes + offset, size - offset, &written, nullptr) || !written) return false;
            offset += written;
        }
        return true;
    };
    ops.flush = [](void*, void* handle) {
        return FlushFileBuffers(static_cast<HANDLE>(handle)) != FALSE;
    };
    ops.close = [](void*, void* handle) {
        return CloseHandle(static_cast<HANDLE>(handle)) != FALSE;
    };
    ops.replaceFile = [](void*, const wchar_t* source, const wchar_t* target) {
        return MoveFileExW(source, target, MOVEFILE_REPLACE_EXISTING | MOVEFILE_WRITE_THROUGH) != FALSE;
    };
    ops.deleteFile = [](void*, const wchar_t* path) { return DeleteFileW(path) != FALSE; };
    ops.readFile = [](void*, const wchar_t* path, void* data, unsigned capacity, unsigned& size) {
        size = 0;
        HANDLE file = CreateFileW(path, GENERIC_READ, FILE_SHARE_READ, nullptr, OPEN_EXISTING,
                                  FILE_ATTRIBUTE_NORMAL, nullptr);
        if (file == INVALID_HANDLE_VALUE) return false;
        LARGE_INTEGER length{};
        if (!GetFileSizeEx(file, &length) || length.QuadPart < 0 ||
            length.QuadPart > static_cast<LONGLONG>(capacity)) {
            CloseHandle(file);
            return false;
        }
        DWORD read = 0;
        const BOOL ok = ReadFile(file, data, static_cast<DWORD>(length.QuadPart), &read, nullptr);
        CloseHandle(file);
        size = read;
        return ok != FALSE && read == static_cast<DWORD>(length.QuadPart);
    };
    return ops.createExclusive && ops.writeAll && ops.flush && ops.close &&
        ops.replaceFile && ops.deleteFile && ops.readFile;
}

// Write <name>.<pid>.<counter>.tmp with an exclusive handle, flush and close it,
// then replace the slot. On any failure only this call's temporary file is
// removed; the previous slot stays as it was.
Refusal storeBytes(const FileOps& ops, const wchar_t* root, const wchar_t* name,
                   const unsigned char* bytes, unsigned size) {
    if (!ops.createExclusive || !ops.writeAll || !ops.flush || !ops.close ||
        !ops.replaceFile || !ops.deleteFile) return Refusal::IoError;
    if (!bytes || size != kFileBytes) return Refusal::BadSize;
    wchar_t base[kMaxPath], target[kMaxPath], temporary[kMaxPath];
    if (!resolveSaveRoot(root, base)) return Refusal::PathRefused;
    if (!validName(name)) return Refusal::BadName;
    if (compose(target, L"%ls\\%ls", base, name) <= 0) return Refusal::PathRefused;
    const unsigned long stamp = nextTemporary();
    if (std::swprintf(temporary, kMaxPath, L"%ls\\%ls.%lu.%lu.tmp", base, name,
                      static_cast<unsigned long>(GetCurrentProcessId()), stamp) <= 0)
        return Refusal::PathRefused;
    CreateDirectoryW(base, nullptr);  // ignored: an existing directory is fine
    void* file = ops.createExclusive(ops.context, temporary);
    if (!file) return Refusal::IoError;
    bool ok = ops.writeAll(ops.context, file, bytes, size) && ops.flush(ops.context, file);
    if (!ops.close(ops.context, file)) ok = false;
    if (!ok) {
        ops.deleteFile(ops.context, temporary);
        return Refusal::IoError;
    }
    if (!ops.replaceFile(ops.context, temporary, target)) {
        ops.deleteFile(ops.context, temporary);
        return Refusal::IoError;
    }
    return Refusal::Ok;
}

Refusal store(const FileOps& ops, const wchar_t* root, const wchar_t* name, const Record& record) {
    unsigned char bytes[kFileBytes];
    const Refusal code = encode(record, bytes);
    if (code != Refusal::Ok) return code;
    return storeBytes(ops, root, name, bytes, kFileBytes);
}

Refusal load(const FileOps& ops, const wchar_t* root, const wchar_t* name, Record& record) {
    record = Record{};
    if (!ops.readFile) return Refusal::IoError;
    wchar_t base[kMaxPath], target[kMaxPath];
    if (!resolveSaveRoot(root, base)) return Refusal::PathRefused;
    if (!validName(name)) return Refusal::BadName;
    if (compose(target, L"%ls\\%ls", base, name) <= 0) return Refusal::PathRefused;
    unsigned char bytes[kFileBytes];
    unsigned size = 0;
    if (!ops.readFile(ops.context, target, bytes, kFileBytes, size)) return Refusal::IoError;
    return decode(bytes, size, record);
}

}  // namespace qqt_practice_checkpoint
