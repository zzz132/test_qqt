// Small independent Python bridge; does not modify qqtfeatures or game state.
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include "display_options.h"
struct PyObject;
using Method=PyObject* (__cdecl*)(PyObject*,PyObject*);
struct PyMethodDef { const char* name;Method call;int flags;const char* doc; };
static PyObject* (__cdecl* integer)(long);
static int (__cdecl* parse)(PyObject*,const char*,...);
static HMODULE localRenderer() {
    wchar_t path[MAX_PATH]{};
    DWORD length=GetModuleFileNameW(nullptr,path,MAX_PATH);
    if(!length || length>=MAX_PATH)return nullptr;
    wchar_t* slash=wcsrchr(path,L'\\');
    if(!slash || size_t(slash-path)+10>=MAX_PATH)return nullptr;
    wcscpy_s(slash+1,MAX_PATH-(slash+1-path),L"d3d8.dll");
    return GetModuleHandleW(path);
}
static PyObject* invoke(const char* symbol) {
    HMODULE renderer=localRenderer();
    auto fn=renderer?reinterpret_cast<int(__cdecl*)()>(GetProcAddress(renderer,symbol)):nullptr;
    return integer(fn?fn():0);
}
static PyObject* available(PyObject*,PyObject*) { return invoke("QqtNativeLoginReady"); }
static PyObject* panelAvailable(PyObject*,PyObject*) { return invoke("QqtNativeLoginPanelReady"); }
static PyObject* loginFrame(PyObject*,PyObject*) { return invoke("QqtMarkLoginFrame"); }
static PyObject* loginEnd(PyObject*,PyObject*) { return invoke("QqtStopLoginFrame"); }
static PyObject* loginControls(PyObject*,PyObject* args) {
    int fps=0,show=0,remember=0,thousand=0,hd=0;
    if(!parse(args,"iii|ii",&fps,&show,&remember,&thousand,&hd))return nullptr;
    HMODULE renderer=localRenderer();
    auto options=renderer?reinterpret_cast<int(__cdecl*)(int,int,int,int,int)>(GetProcAddress(renderer,"QqtSetLoginOptions")):nullptr;
    if(options)return integer(options(fps,show,remember,thousand,hd));
    if(hd)return integer(0);
    auto extended=renderer?reinterpret_cast<int(__cdecl*)(int,int,int,int)>(GetProcAddress(renderer,"QqtSetLoginControlsEx")):nullptr;
    if(extended)return integer(extended(fps,show,remember,thousand));
    if(thousand)return integer(0);
    auto fn=renderer?reinterpret_cast<int(__cdecl*)(int,int,int)>(GetProcAddress(renderer,"QqtSetLoginControls")):nullptr;
    return integer(fn?fn(fps,show,remember):0);
}
static PyObject* roomMapWheel(PyObject*,PyObject* args) {
    int left,top,right,bottom,position,maximum;
    if(!parse(args,"iiiiii",&left,&top,&right,&bottom,&position,&maximum))return nullptr;
    using Poll = int(__cdecl*)(int,int,int,int,int,int);
    static Poll poll = nullptr;
    if(!poll) {
        HMODULE renderer=localRenderer();
        if(renderer)poll=reinterpret_cast<Poll>(GetProcAddress(renderer,"QqtPollRoomMapWheel"));
    }
    return integer(poll?poll(left,top,right,bottom,position,maximum):position);
}
static PyObject* loginHDMode(PyObject*,PyObject* args) {
    int value=-1;
    if(!parse(args,"|i",&value))return nullptr;
    return integer(QqtDisplayOptions::Preference(value));
}
static PyMethodDef methods[]={{"available",available,1,"Native login artwork availability"},
    {"panel_available",panelAvailable,1,"Sunny login panel availability"},
    {"login_frame",loginFrame,1,"Mark the login screen active"},
    {"end_login",loginEnd,1,"Stop painting the login screen"},
    {"login_controls",loginControls,1,"Update FPS and checkbox indicators"},
    {"room_map_wheel",roomMapWheel,1,"Read the pending map list scroll position"},
    {"login_hd_mode",loginHDMode,1,"Read or save the optional graphics setting for the next client start."},
    {nullptr,nullptr,0,nullptr}};
extern "C" __declspec(dllexport) void __cdecl initqqtrender() {
    HMODULE py=GetModuleHandleW(L"python23.dll");if(!py)return;
    integer=reinterpret_cast<PyObject*(__cdecl*)(long)>(GetProcAddress(py,"PyInt_FromLong"));
    parse=reinterpret_cast<int(__cdecl*)(PyObject*,const char*,...)>(GetProcAddress(py,"PyArg_ParseTuple"));
    auto init=reinterpret_cast<PyObject*(__cdecl*)(const char*,PyMethodDef*,const char*,PyObject*,int)>(GetProcAddress(py,"Py_InitModule4"));
    if(integer && parse && init)init("qqtrender",methods,"Native-resolution rendering bridge",nullptr,1012);
}
