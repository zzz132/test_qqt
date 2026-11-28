#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <cstdio>
#include <string>
int wmain(int argc,wchar_t**argv){
 if(argc!=5)return 2;
 auto dll=LoadLibraryExW(argv[1],nullptr,LOAD_WITH_ALTERED_SEARCH_PATH);if(!dll)return 3;
 auto init=reinterpret_cast<void(__cdecl*)()>(GetProcAddress(dll,"Py_Initialize"));
 auto compile=reinterpret_cast<void*(__cdecl*)(const char*,const char*,int)>(GetProcAddress(dll,"Py_CompileString"));
 auto marshal=reinterpret_cast<void*(__cdecl*)(void*,int)>(GetProcAddress(dll,"PyMarshal_WriteObjectToString"));
 auto str=reinterpret_cast<char*(__cdecl*)(void*)>(GetProcAddress(dll,"PyString_AsString"));
 auto size=reinterpret_cast<int(__cdecl*)(void*)>(GetProcAddress(dll,"PyString_Size"));
 auto error=reinterpret_cast<void(__cdecl*)()>(GetProcAddress(dll,"PyErr_Print"));
 if(!init||!compile||!marshal||!str||!size||!error)return 4;
 *reinterpret_cast<int*>(GetProcAddress(dll,"Py_NoSiteFlag"))=1;
 *reinterpret_cast<int*>(GetProcAddress(dll,"Py_IgnoreEnvironmentFlag"))=1;
 auto read=[](const wchar_t*p){std::string s;if(FILE*f=_wfopen(p,L"rb")){for(int c;(c=fgetc(f))!=EOF;)s+=static_cast<char>(c);fclose(f);}return s;};
 auto original=read(argv[2]),rawDelta=read(argv[3]);std::string delta;for(char c:rawDelta)if(c!='\r')delta+=c;if(original.size()<8||delta.empty())return 5;
 constexpr char hex[]="0123456789abcdef";std::string source="# coding: utf-8\nimport marshal as _qqtDcMarshal\nexec _qqtDcMarshal.loads('";
 for(size_t i=8;i<original.size();++i){unsigned char c=original[i];source+="\\x";source+=hex[c>>4];source+=hex[c&15];}
 source+="')\ndel _qqtDcMarshal\n";source+=delta;
 init();auto object=compile(source.c_str(),"qqt_disconnect_ui.py",257);if(!object){error();return 6;}
 auto bytes=marshal(object,1);if(!bytes){error();return 7;}
 FILE*f=_wfopen(argv[4],L"wb");if(!f)return 8;
 fwrite(original.data(),1,8,f);fwrite(str(bytes),1,size(bytes),f);fclose(f);return 0;
}
