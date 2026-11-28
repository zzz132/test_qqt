#define QQT_OWN_DIRECTORY_IO_TEST
void BeforeLeafOpenForOwnedTest();
#include <memory_own_directory_io.h>
#include <cstdio>

static unsigned checks=0,failures=0,calls=0;
static bool armed=false,renamed=false;
static DWORD renameError=0;
static std::wstring sourceDirectory,destinationDirectory;
static void Check(bool value,const char* name){++checks;if(!value){++failures;
    std::printf("FAIL %s error=%lu\n",name,static_cast<unsigned long>(GetLastError()));}}

// Inserted at the same pre-leaf-open seam in both owned test projections.
// No callback or function declaration is inserted into the production helper.
void BeforeLeafOpenForOwnedTest(){
    if(!armed)return;armed=false;++calls;
    SetLastError(ERROR_SUCCESS);
    renamed=MoveFileExW(sourceDirectory.c_str(),destinationDirectory.c_str(),0)!=FALSE;
    renameError=GetLastError();
    std::printf("PRELEAF_ANCESTOR_RENAME success=%u error=%lu\n",unsigned(renamed),static_cast<unsigned long>(renameError));
}
static bool ReadOwned(HANDLE file){
    char text[16]{};DWORD bytes=0;
    return file!=INVALID_HANDLE_VALUE&&ReadFile(file,text,sizeof(text),&bytes,nullptr)&&bytes==5&&std::memcmp(text,"OWNED",5)==0;
}
int wmain(int argc,wchar_t** argv){
    if(argc!=2)return 99;
    std::array<wchar_t,32768> buffer{};
    const DWORD count=GetModuleFileNameW(nullptr,buffer.data(),DWORD(buffer.size()));
    Check(count&&count<buffer.size(),"own executable path");if(!count||count>=buffer.size())return 23;
    const std::wstring image(buffer.data(),count);
    const auto slash=image.find_last_of(L'\\');if(slash==std::wstring::npos)return 99;
    const std::wstring root=image.substr(0,slash+1);
    sourceDirectory=root+L"ancestor";destinationDirectory=argv[1];
    {QqtOwnDirectoryIO::Handle file(QqtOwnDirectoryIO::Open((root+L"inside.txt").c_str(),GENERIC_READ,FILE_SHARE_READ));
     Check(ReadOwned(file.Get()),"scope initialized with real inside read");}
    {QqtOwnDirectoryIO::Handle deleteRoot(CreateFileW(root.c_str(),DELETE,
        FILE_SHARE_READ|FILE_SHARE_WRITE|FILE_SHARE_DELETE,nullptr,OPEN_EXISTING,FILE_FLAG_BACKUP_SEMANTICS,nullptr));
     const DWORD error=GetLastError();
     Check(deleteRoot.Get()==INVALID_HANDLE_VALUE&&error==ERROR_SHARING_VIOLATION,"held known root denies DELETE access");}
    DWORD before=0,after=0;Check(GetProcessHandleCount(GetCurrentProcess(),&before)!=FALSE,"own handle baseline");
    QqtOwnDirectoryIO::counters={};armed=true;
    {QqtOwnDirectoryIO::Handle file(QqtOwnDirectoryIO::Open((sourceDirectory+L"\\child\\leaf.txt").c_str(),
        GENERIC_READ,FILE_SHARE_READ|FILE_SHARE_WRITE|FILE_SHARE_DELETE));
     Check(calls==1&&!armed,"one pre-leaf rename attempt after two opened parents");
     Check(!renamed&&renameError==ERROR_SHARING_VIOLATION,"ancestor cannot move outside while leaf resolves");
     Check(ReadOwned(file.Get()),"legitimate leaf read still succeeds");
     std::array<wchar_t,32768> finalName{};
     const DWORD n=file.Get()==INVALID_HANDLE_VALUE?0:GetFinalPathNameByHandleW(file.Get(),finalName.data(),DWORD(finalName.size()),0);
     std::wstring normalized;
     const bool normalizedOk=n&&n<finalName.size()&&QqtOwnDirectoryIO::Normalize(finalName.data(),normalized);
     Check(normalizedOk&&QqtOwnDirectoryIO::EqualPrefix(normalized,root),"actually opened leaf remains under own root");
     if(normalizedOk)std::wprintf(L"OPENED_LEAF_FINAL=%ls\n",normalized.c_str());}
    Check(QqtOwnDirectoryIO::counters.relativeOpens==3,"one relative open for each two parents and leaf");
    if(renamed){Check(MoveFileExW(destinationDirectory.c_str(),sourceDirectory.c_str(),0)!=FALSE,"restore only owned old-red directory");}
    Check(GetProcessHandleCount(GetCurrentProcess(),&after)!=FALSE&&before==after,"temporary parent and leaf handles released");
    // Parent handles protect resolution, then close. The leaf share mode remains
    // the caller's mode; after Open returns, an owned ancestor can move again.
    const bool movable=MoveFileExW(sourceDirectory.c_str(),destinationDirectory.c_str(),0)!=FALSE;
    Check(movable,"parent lease is bounded to the open operation");
    if(movable)Check(MoveFileExW(destinationDirectory.c_str(),sourceDirectory.c_str(),0)!=FALSE,"restore owned post-open probe");
    std::printf("ANCESTOR_RENAME checks=%u failures=%u preleaf_renamed=%u error=%lu\n",checks,failures,unsigned(renamed),static_cast<unsigned long>(renameError));
    return failures?23:0;
}
