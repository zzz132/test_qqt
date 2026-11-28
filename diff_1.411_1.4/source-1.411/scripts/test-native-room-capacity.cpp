#include <windows.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <vector>

using Init = void (__thiscall *)(void *, uint16_t, uint16_t);
using Query = void (__thiscall *)(void *, int *, int, int, int);
using Next = void (__thiscall *)(void *);

int wmain(int argc, wchar_t **argv) {
    SetErrorMode(SEM_FAILCRITICALERRORS | SEM_NOGPFAULTERRORBOX);
    if (argc != 2) return 2;
    HMODULE module = LoadLibraryExW(argv[1], nullptr, LOAD_WITH_ALTERED_SEARCH_PATH);
    if (!module) { printf("load_error=%lu\n", GetLastError()); return 3; }
    auto base = reinterpret_cast<unsigned char *>(module);
    const unsigned char initSignature[] = {0x56, 0x8b, 0xf1, 0xe8, 0xe3, 0x4f, 0xfc, 0xff};
    if (memcmp(base + 0x3c542, initSignature, sizeof(initSignature))) return 4;
    std::vector<unsigned char> object(0x6000, 0);
    auto init = reinterpret_cast<Init>(base + 0x3c542);
    auto query = reinterpret_cast<Query>(base + 0x3c5be);
    auto next = reinterpret_cast<Next>(base + 0x3cbc5);
    for (uint16_t count : {uint16_t(100), uint16_t(400)}) {
        memset(object.data(), 0, object.size());
        init(object.data(), 1, count);
        if (*reinterpret_cast<uint16_t *>(object.data() + 0x5146) != count) return 5;
        object[0x5220] = 2;
        *reinterpret_cast<int *>(object.data() + 0x5148) = 1;
        for (int i = 0; i < count; ++i) {
            *reinterpret_cast<int *>(object.data() + 4 + i * 0x34) = 1;
            object[0x34 + i * 0x34] = 2;
        }
        int *indices = reinterpret_cast<int *>(object.data() + 0x51bc);
        for (int i = 0; i < 8; ++i) indices[i] = -1;
        query(object.data(), indices, 3, 2, 0);
        if (count == 400) {
            for (int page = 0; page < 50; ++page) {
                for (int i = 0; i < 8; ++i) if (indices[i] != page * 8 + i) {
                    printf("page_error=%d slot=%d index=%d\n", page, i, indices[i]); return 6;
                }
                if (page == 12 || page == 13 || page == 49) printf("count=400 page=%d..%d\n", page * 8 + 1, page * 8 + 8);
                if (page < 49) next(object.data());
            }
        } else {
            for (int page = 0; page < 13; ++page) {
                for (int i = 0; i < 8; ++i) if (indices[i] >= 100) return 9;
                if (page < 12) next(object.data());
            }
            printf("count=100 last_page=");
            for (int i = 0; i < 8; ++i) printf("%s%d", i ? "," : "", indices[i] < 0 ? -1 : indices[i] + 1);
            printf("\n");
        }
    }
    printf("native_room_capacity_passed\n");
    FreeLibrary(module);
    return 0;
}
