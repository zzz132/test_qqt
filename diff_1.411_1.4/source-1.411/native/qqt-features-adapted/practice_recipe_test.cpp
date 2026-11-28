#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <algorithm>
#include <cassert>
#include <cstdio>
#include "practice_recipe_io.h"

static void testEmptyOrdinaryPool() {
    uint8_t scratch[606], source[600] = {};
    const uint32_t ids[] = {150, 161};
    for (uint32_t id : ids) {
        std::memcpy(source, &id, 4);
        const uint16_t quantity = 6;
        std::memcpy(source + 4, &quantity, 2);
        int count = 1;
        assert(qqt_practice::generationItems(count, source, scratch) == scratch);
        assert(count == 2 && qqt_practice::read32(scratch) == 1 && qqt_practice::read16(scratch + 4) == 0);
        assert(!std::memcmp(scratch + 6, source, 6));
        assert(qqt_practice::read32(source) == id); // original GAME_BEGIN stays untouched
    }
    int count = 100;
    assert(qqt_practice::generationItems(count, source, scratch) == scratch && count == 101);
    const uint32_t ordinary = 116;
    std::memcpy(source, &ordinary, 4);
    count = 1;
    assert(qqt_practice::generationItems(count, source, scratch) == source && count == 1);
}

static void testHelperFailures() {
    wchar_t temporary[MAX_PATH], root[MAX_PATH], self[MAX_PATH], helper[MAX_PATH];
    assert(GetTempPathW(MAX_PATH, temporary));
    assert(GetTempFileNameW(temporary, L"qpr", 0, root));
    assert(DeleteFileW(root) && CreateDirectoryW(root, nullptr));
    assert(GetModuleFileNameW(nullptr, self, MAX_PATH));
    assert(std::swprintf(helper, MAX_PATH, L"%ls\\qqt-practice-rules.exe", root) > 0);
    assert(CopyFileW(self, helper, TRUE));
    qqt_practice::Recipe unchanged;
    unchanged.seed = 123;
    DWORD handlesBefore = 0, handlesAfter = 0;
    // Warm all failure paths before comparing process-wide handle counts.
    for (unsigned pass = 0; pass < 2; ++pass) {
        for (uint32_t map : {900001U, 900002U, 900003U, 900004U}) {
            const ULONGLONG started = GetTickCount64();
            assert(!qqt_practice::loadRecipeFromRoot(root, map, unchanged));
            assert(unchanged.seed == 123 && unchanged.count == 0);
            const ULONGLONG elapsed = GetTickCount64() - started;
            if (map == 900001) assert(elapsed >= 9900 && elapsed < 14000);
            else assert(elapsed < 5000);
        }
        if (pass == 0) assert(GetProcessHandleCount(GetCurrentProcess(), &handlesBefore));
    }
    assert(GetProcessHandleCount(GetCurrentProcess(), &handlesAfter));
    assert(handlesBefore == handlesAfter);
    assert(DeleteFileW(helper) && RemoveDirectoryW(root));
}

int wmain(int argc, wchar_t** argv) {
    static_assert(sizeof(void*) == 4, "Verify the x86 client bridge");
    // A copied test binary acts as a failing helper in an isolated temp folder.
    if (argc == 7 && !std::wcscmp(argv[1], L"-client-root")) {
        const unsigned map = static_cast<unsigned>(std::wcstoul(argv[4], nullptr, 10));
        if (map == 900001) Sleep(20000);
        if (map == 900003) return 1;
        const uint8_t garbage[qqt_practice::recipeMaxSize + 1] = {};
        const DWORD size = map == 900002 ? sizeof(garbage) : qqt_practice::recipeHeaderSize;
        DWORD written = 0;
        assert(WriteFile(GetStdHandle(STD_OUTPUT_HANDLE), garbage, size, &written, nullptr));
        return 0;
    }
    assert(argc == 3);
    testEmptyOrdinaryPool();
    testHelperFailures();
    qqt_practice::Recipe recipe;
    assert(!qqt_practice::loadRecipeFromRoot(L"Z:\\missing-practice-helper", 1201, recipe));
    for (uint32_t map : {1U, 701U, 801U, 1001U, 1101U, 1201U, 1301U, 1701U}) {
        assert(qqt_practice::loadRecipeFromRoot(argv[1], map, recipe));
        assert(recipe.map == map && recipe.seed && recipe.count <= 100);
        if (map == 1701) {
            for (uint32_t id : {116U, 119U, 120U}) {
                bool found = false;
                for (unsigned i = 0; i < recipe.count; ++i) {
                    const auto* item = recipe.items + 6*i;
                    if (qqt_practice::read32(item) == id) { assert(qqt_practice::read16(item + 4) == 4); found = true; }
                    assert(qqt_practice::read32(item) != 201 && qqt_practice::read32(item) != 203 && qqt_practice::read32(item) != 204);
                }
                assert(found);
            }
        }
    }
    // Save a normalized native-generator input for the real instruction test.
    uint8_t raw[qqt_practice::recipeMaxSize], scratch[606];
    HANDLE fixture = CreateFileW(argv[2], GENERIC_READ, FILE_SHARE_READ, nullptr, OPEN_EXISTING, 0, nullptr);
    assert(fixture != INVALID_HANDLE_VALUE);
    DWORD size = 0;
    assert(ReadFile(fixture, raw, sizeof(raw), &size, nullptr));
    CloseHandle(fixture);
    assert(qqt_practice::parseRecipe(raw, size, qqt_practice::read32(raw + 8), recipe));
    qqt_practice::Recipe untouched = recipe;
    raw[4] = 2;
    assert(!qqt_practice::parseRecipe(raw, size, recipe.map, recipe));
    assert(recipe.seed == untouched.seed && recipe.count == untouched.count);
    raw[4] = 1;
    assert(!qqt_practice::parseRecipe(raw, size - 1, recipe.map, recipe));
    assert(!qqt_practice::parseRecipe(raw, size, recipe.map + 1, recipe));
    assert(qqt_practice::verifyRecipeMap(argv[1], recipe));
    recipe.hash[0] = recipe.hash[0] == '0' ? '1' : '0';
    assert(!qqt_practice::verifyRecipeMap(argv[1], recipe));
    recipe = untouched;
    uint8_t begin[qqt_practice::beginSize] = {};
    begin[qqt_practice::playerCount] = 1;
    std::memcpy(begin + 4, &recipe.map, 4);
    assert(qqt_practice::applyRecipe(begin, recipe));
    assert(qqt_practice::applyRecipe(begin, recipe));
    assert(begin[qqt_practice::sceneCount] == recipe.count && qqt_practice::read32(begin + 12) == recipe.seed);
    begin[qqt_practice::playerCount] = 2;
    assert(!qqt_practice::applyRecipe(begin, recipe));
    // Force an empty ordinary pool, preserving the actual helper objectives.
    unsigned first = 0;
    while (first < recipe.count && !qqt_practice::specialItem(qqt_practice::read32(recipe.items + 6*first))) ++first;
    assert(first < recipe.count);
    int count = recipe.count - static_cast<int>(first);
    const void* input = qqt_practice::generationItems(count, recipe.items + 6*first, scratch);
    assert(input == scratch);
    wchar_t output[MAX_PATH];
    assert(std::swprintf(output, MAX_PATH, L"%ls.native", argv[2]) > 0);
    fixture = CreateFileW(output, GENERIC_WRITE, 0, nullptr, CREATE_ALWAYS, 0, nullptr);
    assert(fixture != INVALID_HANDLE_VALUE);
    DWORD written = 0;
    assert(WriteFile(fixture, &count, 4, &written, nullptr) && written == 4);
    assert(WriteFile(fixture, input, static_cast<DWORD>(count*6), &written, nullptr) && written == static_cast<DWORD>(count*6));
    CloseHandle(fixture);
    std::puts("PASS: x86 helper pipe, map hashes, recipe parsing, tank pool and empty-pool boundary");
    return 0;
}
