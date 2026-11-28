#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#ifdef QQT_RUNTIME_FIXTURE_DLL
// Inert metadata fixture, not an Easy Language program or cheat sample.
extern "C" __declspec(dllexport) int GetNewInf() { return 0; }
extern "C" __declspec(dllexport) int GetNewSock() { return 0; }
#else
#include <cstdio>
int wmain(int argc, wchar_t** argv) {
    if (argc != 2 || !LoadLibraryW(argv[1])) return 2;
    std::puts("ready"); std::fflush(stdout);
    Sleep(20000);
    return 0;
}
#endif
