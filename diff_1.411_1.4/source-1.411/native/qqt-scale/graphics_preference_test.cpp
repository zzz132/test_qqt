
#include "display_options.h"
#include <cassert>
#include <cstdio>
#include <cstring>
int main(int argc,char** argv) {
    assert(argc==2);const int expected=argv[1][0]-'0';
    auto renderer=LoadLibraryW(L".\\d3d8.dll");assert(renderer);
    assert(GetProcAddress(renderer,"QqtSetLoginOptions"));
    auto lib=LoadLibraryW(L".\\python23.dll");assert(lib);
    auto init=reinterpret_cast<void(__cdecl*)()>(GetProcAddress(lib,"Py_Initialize"));
    auto run=reinterpret_cast<int(__cdecl*)(const char*)>(GetProcAddress(lib,"PyRun_SimpleString"));
    auto end=reinterpret_cast<void(__cdecl*)()>(GetProcAddress(lib,"Py_Finalize"));
    assert(init && run && end);init();
    // Use the compiled extension and Windows profile APIs from the shipping build.
    char script[1600]{};
    std::snprintf(script,sizeof(script),
        "import sys\nsys.path.insert(0,'.')\nimport qqtrender as q\n"
        "assert q.login_hd_mode()==%d\nassert q.login_hd_mode(2)==-1\n"
        "assert q.login_controls(128,1,0)==1\nassert q.login_controls(512,1,1,1)==1\n"
        "assert q.login_controls(512,0,1,1,1)==1\nassert q.login_controls(1024,1,1,1,1)==0\n"
        "assert q.login_hd_mode(%d)==%d\nassert q.login_hd_mode()==%d\n",expected,1-expected,1-expected,1-expected);
    assert(QqtDisplayOptions::EnabledAtStartup()==bool(expected));
    assert(run(script)==0);
    assert(QqtDisplayOptions::Preference()==1-expected);
    assert(QqtDisplayOptions::EnabledAtStartup()==bool(expected));
    end();puts("PASS native Python 2.3 preference and restart boundary");
}
