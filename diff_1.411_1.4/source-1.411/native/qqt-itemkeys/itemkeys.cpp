// Small compatibility addon for installed clients, preserving existing DLLs.
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
struct PyObject;
using PyMethod = PyObject* (__cdecl*)(PyObject*, PyObject*);
struct PyMethodDef { const char* name; PyMethod call; int flags; const char* doc; };
static int (__cdecl* parse)(PyObject*, const char*, ...);
static PyObject* (__cdecl* integer)(long);
static PyObject* (__cdecl* initModule)(const char*, PyMethodDef*, const char*, PyObject*, int);
#include "../qqt-features/item_hotkeys_python.h"
static PyMethodDef methods[] = {
    QQT_ITEM_KEYS_METHODS
    {nullptr, nullptr, 0, nullptr}
};
extern "C" __declspec(dllexport) void __cdecl initqqtitemkeys() {
    HMODULE python = GetModuleHandleW(L"python23.dll");
    if (!python) return;
    parse = reinterpret_cast<decltype(parse)>(GetProcAddress(python, "PyArg_ParseTuple"));
    integer = reinterpret_cast<decltype(integer)>(GetProcAddress(python, "PyInt_FromLong"));
    initModule = reinterpret_cast<decltype(initModule)>(GetProcAddress(python, "Py_InitModule4"));
    if (!parse || !integer || !initModule) return;
    QqtItemKeys::Install();
    initModule("qqtitemkeys", methods, "QQTang extra item-key switches", nullptr, 1012);
}
