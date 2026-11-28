#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <cstdio>
#include <string>

int main(int argc, char** argv) {
    if (argc != 3) return 2;
    HMODULE python = LoadLibraryA(argv[1]);
    if (!python) { std::printf("python23 load failed: %lu\n", GetLastError()); return 3; }
    auto initialize = reinterpret_cast<void(__cdecl*)()>(GetProcAddress(python, "Py_Initialize"));
    auto finalize = reinterpret_cast<void(__cdecl*)()>(GetProcAddress(python, "Py_Finalize"));
    auto run = reinterpret_cast<int(__cdecl*)(const char*)>(GetProcAddress(python, "PyRun_SimpleString"));
    auto noSite = reinterpret_cast<int*>(GetProcAddress(python, "Py_NoSiteFlag"));
    if (!initialize || !finalize || !run || !noSite) return 4;
    *noSite = 1;
    initialize();
    std::string script = "import sys\nsys.path.insert(0, r'";
    script += argv[2];
    script += "')\nimport qqtfeatures\n"
        "assert qqtfeatures.available() == 0\n"
        "assert qqtfeatures.real_secondary_status() == (0,0,0,0,0,0,0,0)\n"
        "assert qqtfeatures.practice_latency(500) == 0\n"
        "assert qqtfeatures.practice_status() == (0,0,0,0,0,0)\n"
        "print 'Python 2.3 route module import and unsupported-client guards passed.'\n";
    int result = run(script.c_str());
    finalize();
    return result == 0 ? 0 : 5;
}
