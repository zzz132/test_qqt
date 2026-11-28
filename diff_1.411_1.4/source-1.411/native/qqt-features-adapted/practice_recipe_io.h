#pragma once
#include <bcrypt.h>
#include <cstdio>
#include <cwchar>
#include "practice_rules.h"

namespace qqt_practice {
class Handle {
public:
    HANDLE value = nullptr;
    ~Handle() { if (value && value != INVALID_HANDLE_VALUE) CloseHandle(value); }
    Handle() = default;
    Handle(const Handle&) = delete;
    Handle& operator=(const Handle&) = delete;
};
inline bool verifyRecipeMap(const wchar_t* root, const Recipe& recipe) {
    wchar_t name[64], path[MAX_PATH];
    if (!MultiByteToWideChar(CP_UTF8, 0, recipe.file, -1, name, 64) ||
        std::swprintf(path, MAX_PATH, L"%ls\\map\\%ls", root, name) < 0) return false;
    Handle file;
    file.value = CreateFileW(path, GENERIC_READ, FILE_SHARE_READ, nullptr, OPEN_EXISTING, 0, nullptr);
    if (file.value == INVALID_HANDLE_VALUE) return false;
    uint32_t header[2]; DWORD read = 0;
    if (!ReadFile(file.value, header, sizeof(header), &read, nullptr) || read != sizeof(header) ||
        (header[0] != 3 && header[0] != 4) || header[1] != recipe.rule ||
        SetFilePointer(file.value, 0, nullptr, FILE_BEGIN) == INVALID_SET_FILE_POINTER) return false;
    BCRYPT_ALG_HANDLE algorithm = nullptr;
    BCRYPT_HASH_HANDLE hash = nullptr;
    if (BCryptOpenAlgorithmProvider(&algorithm, BCRYPT_MD5_ALGORITHM, nullptr, 0) < 0) return false;
    bool ok = BCryptCreateHash(algorithm, &hash, nullptr, 0, nullptr, 0, 0) >= 0;
    uint8_t buffer[4096], digest[16];
    while (ok) {
        if (!ReadFile(file.value, buffer, sizeof(buffer), &read, nullptr)) { ok = false; break; }
        if (!read) break;
        ok = BCryptHashData(hash, buffer, read, 0) >= 0;
    }
    if (ok) ok = BCryptFinishHash(hash, digest, sizeof(digest), 0) >= 0;
    if (hash) BCryptDestroyHash(hash);
    BCryptCloseAlgorithmProvider(algorithm, 0);
    if (!ok) return false;
    constexpr char hex[] = "0123456789ABCDEF";
    for (unsigned i = 0; i < 16; ++i)
        if (recipe.hash[2*i] != hex[digest[i] >> 4] || recipe.hash[2*i+1] != hex[digest[i] & 15]) return false;
    return true;
}
inline bool loadRecipeFromRoot(const wchar_t* root, uint32_t map, Recipe& result) {
    wchar_t executable[MAX_PATH], command[2*MAX_PATH + 100];
    if (std::swprintf(executable, MAX_PATH, L"%ls\\qqt-practice-rules.exe", root) < 0) return false;
    uint32_t seed = 0;
    if (BCryptGenRandom(nullptr, reinterpret_cast<PUCHAR>(&seed), 4, BCRYPT_USE_SYSTEM_PREFERRED_RNG) < 0)
        return false;
    if (!seed) seed = 1;
    if (std::swprintf(command, sizeof(command)/sizeof(command[0]),
        L"\"%ls\" -client-root \"%ls\" -map %u -seed %u", executable, root, map, seed) < 0) return false;
    SECURITY_ATTRIBUTES security = {sizeof(security), nullptr, TRUE};
    Handle pipeRead, pipeWrite, nullFile;
    if (!CreatePipe(&pipeRead.value, &pipeWrite.value, &security, 0) ||
        !SetHandleInformation(pipeRead.value, HANDLE_FLAG_INHERIT, 0)) return false;
    nullFile.value = CreateFileW(L"NUL", GENERIC_READ | GENERIC_WRITE, FILE_SHARE_READ | FILE_SHARE_WRITE,
        &security, OPEN_EXISTING, 0, nullptr);
    if (nullFile.value == INVALID_HANDLE_VALUE) return false;
    STARTUPINFOEXW startup = {};
    startup.StartupInfo.cb = sizeof(startup);
    startup.StartupInfo.dwFlags = STARTF_USESTDHANDLES | STARTF_USESHOWWINDOW;
    startup.StartupInfo.wShowWindow = SW_HIDE;
    startup.StartupInfo.hStdOutput = pipeWrite.value;
    startup.StartupInfo.hStdInput = startup.StartupInfo.hStdError = nullFile.value;
    SIZE_T attributeSize = 0;
    InitializeProcThreadAttributeList(nullptr, 1, 0, &attributeSize);
    startup.lpAttributeList = static_cast<LPPROC_THREAD_ATTRIBUTE_LIST>(HeapAlloc(GetProcessHeap(), 0, attributeSize));
    if (!startup.lpAttributeList) return false;
    HANDLE handles[] = {pipeWrite.value, nullFile.value};
    bool initialized = InitializeProcThreadAttributeList(startup.lpAttributeList, 1, 0, &attributeSize) != FALSE;
    bool ok = initialized && UpdateProcThreadAttribute(startup.lpAttributeList, 0,
        PROC_THREAD_ATTRIBUTE_HANDLE_LIST, handles, sizeof(handles), nullptr, nullptr) != FALSE;
    PROCESS_INFORMATION process = {};
    if (ok) ok = CreateProcessW(executable, command, nullptr, nullptr, TRUE,
        CREATE_NO_WINDOW | EXTENDED_STARTUPINFO_PRESENT, nullptr, root, &startup.StartupInfo, &process) != FALSE;
    if (initialized) DeleteProcThreadAttributeList(startup.lpAttributeList);
    HeapFree(GetProcessHeap(), 0, startup.lpAttributeList);
    if (!ok) return false;
    Handle processHandle, threadHandle;
    processHandle.value = process.hProcess; threadHandle.value = process.hThread;
    CloseHandle(pipeWrite.value); pipeWrite.value = nullptr;
    uint8_t bytes[recipeMaxSize + 1]; unsigned size = 0;
    const ULONGLONG deadline = GetTickCount64() + 10000;
    for (;;) {
        DWORD available = 0;
        if (!PeekNamedPipe(pipeRead.value, nullptr, 0, nullptr, &available, nullptr)) {
            if (GetLastError() != ERROR_BROKEN_PIPE) ok = false;
            break;
        }
        if (available) {
            DWORD read = 0;
            if (size == sizeof(bytes) || !ReadFile(pipeRead.value, bytes + size,
                std::min<DWORD>(available, static_cast<DWORD>(sizeof(bytes) - size)), &read, nullptr) || !read) {
                ok = false; break;
            }
            size += read;
            if (size > recipeMaxSize) { ok = false; break; }
        } else if (WaitForSingleObject(processHandle.value, 0) == WAIT_OBJECT_0) break;
        if (GetTickCount64() >= deadline) { ok = false; break; }
        Sleep(1);
    }
    DWORD exitCode = STILL_ACTIVE;
    if (ok && WaitForSingleObject(processHandle.value, 0) != WAIT_OBJECT_0) {
        const ULONGLONG now = GetTickCount64();
        ok = WaitForSingleObject(processHandle.value, static_cast<DWORD>(deadline > now ? deadline - now : 0)) == WAIT_OBJECT_0;
    }
    if (!ok) { TerminateProcess(processHandle.value, 1); WaitForSingleObject(processHandle.value, 3000); return false; }
    Recipe next;
    if (!GetExitCodeProcess(processHandle.value, &exitCode) || exitCode != 0 ||
        !parseRecipe(bytes, size, map, next) || !verifyRecipeMap(root, next)) return false;
    result = next;
    return true;
}
inline bool loadRecipe(uint32_t map, Recipe& result) {
    wchar_t root[MAX_PATH];
    const DWORD length = GetModuleFileNameW(nullptr, root, MAX_PATH);
    if (!length || length >= MAX_PATH) return false;
    wchar_t* separator = std::wcsrchr(root, L'\\');
    if (!separator) return false;
    *separator = 0;
    return loadRecipeFromRoot(root, map, result);
}
} // namespace qqt_practice
