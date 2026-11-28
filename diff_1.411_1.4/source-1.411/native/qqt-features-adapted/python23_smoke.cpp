#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <cstdio>
#include <string>
#include <fstream>
#include <iterator>
int main(int argc,char** argv) {
    if (argc != 3 && argc != 4) return 2;
    HMODULE python=LoadLibraryA(argv[1]);
    if (!python) { printf("python23 load failed: %lu\n",GetLastError()); return 3; }
    std::string rendererPath=std::string(argv[2])+"\\d3d8.dll";
    if (!LoadLibraryA(rendererPath.c_str())) { printf("renderer load failed: %lu\n",GetLastError()); return 6; }
    auto initialize=reinterpret_cast<void(__cdecl*)()>(GetProcAddress(python,"Py_Initialize"));
    auto finalize=reinterpret_cast<void(__cdecl*)()>(GetProcAddress(python,"Py_Finalize"));
    auto run=reinterpret_cast<int(__cdecl*)(const char*)>(GetProcAddress(python,"PyRun_SimpleString"));
    auto noSite=reinterpret_cast<int*>(GetProcAddress(python,"Py_NoSiteFlag"));
    if (!initialize || !finalize || !run || !noSite) return 4;
    *noSite=1; initialize();
    std::string script="import sys\nsys.path.insert(0, r'";
    script+=argv[2];
    script+="')\nimport qqtfeatures, qqtrender\nassert qqtfeatures.available() == 0\nassert qqtfeatures.practice_status() == (0,0,0,0,0,0)\nassert qqtfeatures.practice_latency(500) == 0\nassert qqtfeatures.practice_latency_diagnostics() == (0,0,0,0,0,0,0,0,0,0)\nassert qqtfeatures.petrification_status() == (0,0,0,0)\nfor name in ('login_fps','login_action','saved_login','remember_login','appearance','practice_setup','practice_control','practice_stage_status'):\n    assert hasattr(qqtfeatures,name)\nassert qqtrender.available() == 1\nassert qqtrender.panel_available() == 1\nassert qqtrender.login_frame() == 1\nassert qqtrender.login_controls(256,1,1) == 1\nassert qqtrender.login_controls(144,1,1) == 0\nassert qqtrender.end_login() == 1\nprint 'Python 2.3 feature and renderer bridges passed.'\n";
    if (argc == 4) {
        // Optional payload checks run outside a Client.exe fixture. They need
        // the Python extension, not a render device or its UI availability.
        script="import sys\nsys.path.insert(0, r'";
        script+=argv[2];
        script+="')\nimport qqtfeatures\nassert qqtfeatures.available() == 0\n";
    }
    int result=run(script.c_str());
    if (result == 0 && argc == 4) {
        std::ifstream input(argv[3], std::ios::binary);
        if (!input) { finalize(); return 7; }
        const std::string extra((std::istreambuf_iterator<char>(input)), std::istreambuf_iterator<char>());
        result=run(extra.c_str());
    }
    finalize();
    return result == 0 ? 0 : 5;
}
