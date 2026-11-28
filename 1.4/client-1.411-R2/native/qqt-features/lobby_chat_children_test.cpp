// Isolated QA: invoke the retail gameUI children enumerator, not a reimplementation.
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <cstdio>
#include <cassert>
#include <string>
struct PyObject;
int wmain(int argc,wchar_t**argv) {
 assert(argc==3);SetDllDirectoryW(argv[1]);HMODULE py=LoadLibraryW(L"python23.dll");assert(py);
 auto init=(void(__cdecl*)())GetProcAddress(py,"Py_Initialize");auto run=(int(__cdecl*)(const char*))GetProcAddress(py,"PyRun_SimpleString");*reinterpret_cast<int*>(GetProcAddress(py,"Py_NoSiteFlag"))=1;init();
 HANDLE f=CreateFileW(argv[2],GENERIC_READ,FILE_SHARE_READ,nullptr,OPEN_EXISTING,0,nullptr);assert(f!=INVALID_HANDLE_VALUE);DWORD n=GetFileSize(f,nullptr),got=0;std::string script(n,'\0');assert(ReadFile(f,&script[0],n,&got,nullptr));CloseHandle(f);assert(got==n&&run(script.c_str())==0);
 HMODULE ui=LoadLibraryW(L"gameUI.dll");if(!ui){printf("load gameUI error %lu\n",GetLastError());return 2;}
 using AddModule=PyObject*(__cdecl*)(const char*);using ModuleDict=PyObject*(__cdecl*)(PyObject*);using Eval=PyObject*(__cdecl*)(const char*,int,PyObject*,PyObject*);using Size=int(__cdecl*)(PyObject*);
 auto globals=((ModuleDict)GetProcAddress(py,"PyModule_GetDict"))(((AddModule)GetProcAddress(py,"PyImport_AddModule"))("__main__"));
 auto eval=(Eval)GetProcAddress(py,"PyRun_String");auto size=(Size)GetProcAddress(py,"PyList_Size");
 struct Wrapper{void* unused;PyObject* object;};struct Iterator{PyObject* list;int pos;};
 using Items=Iterator*(__thiscall*)(Iterator*,Wrapper*);auto items=(Items)((unsigned char*)ui+0x13ff);
 const unsigned char expected[]={0x8b,0x44,0x24,0x04,0x56,0x57,0x68};assert(!memcmp((void*)items,expected,sizeof(expected)));
 assert(run("class BrokenChildren(original.children):\n    chatList=original.children.chatList\n")==0);
 for(const char* expression:{"BrokenChildren","UI_children_selRoom.children.chatArea.children.chatPanel.children","UI_children_selRoom.children.chatArea.children.kinchatPanel.children","UI_children_selRoom.children.chatArea.children.wisperPanel.children"}) {
  PyObject* cls=eval(expression,258,globals,globals);assert(cls);Wrapper wrapper{nullptr,cls};Iterator it{};items(&it,&wrapper);int count=size(it.list);printf("native PyDict_Items %s = %d\n",expression,count);if(expression[0]=='B')assert(count==3);else assert(count==8);
 }
 puts("PASS actual gameUI native child enumerator: broken inheritance loses controls; flattened children expose every original control");
 return 0;
}
