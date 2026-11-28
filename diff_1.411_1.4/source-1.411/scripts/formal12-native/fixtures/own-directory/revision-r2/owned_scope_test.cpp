#define QQT_OWN_DIRECTORY_IO_TEST
#include "candidate/native/qqt-features/memory_own_directory_io.h"
#include "../test-inputs/memory_runtime_health.h"
#include <cstdio>

static unsigned checks=0,failures=0;
static void Check(bool value,const char* name){++checks;if(!value){++failures;
    std::printf("FAIL %s winerr=%lu\n",name,static_cast<unsigned long>(GetLastError()));}}
static std::wstring Executable(){std::array<wchar_t,32768> name{};
    const auto n=GetModuleFileNameW(nullptr,name.data(),DWORD(name.size()));return n&&n<name.size()?std::wstring(name.data(),n):std::wstring{};}
static bool ReadOwned(const std::wstring& path){
    QqtOwnDirectoryIO::Handle file(QqtOwnDirectoryIO::Open(path.c_str(),GENERIC_READ,FILE_SHARE_READ));
    if(file.Get()==INVALID_HANDLE_VALUE)return false;
    char value[16]{};DWORD count=0;
    return ReadFile(file.Get(),value,sizeof(value),&count,nullptr)&&count==5&&std::memcmp(value,"OWNED",5)==0;
}
int wmain(int argc,wchar_t** argv){
    if(argc!=2)return 99;
    const auto image=Executable();const auto slash=image.find_last_of(L'\\');
    Check(slash!=std::wstring::npos,"own executable identity");
    if(slash==std::wstring::npos)return 23;
    const auto root=image.substr(0,slash+1);
    Check(ReadOwned(root+L"inside.txt"),"real root-relative read");
    Check(QqtOwnDirectoryIO::counters.rootOpens==1,"one successful known root open");
    Check(QqtOwnDirectoryIO::ContainsFile(image.c_str()),"own executable mandatory scope");
    DWORD beforeHandles=0,afterHandles=0;
    Check(GetProcessHandleCount(GetCurrentProcess(),&beforeHandles)!=FALSE,"own handle baseline");
    const std::vector<std::wstring> outside{
        std::wstring(argv[1]),root.substr(0,root.size()-1)+L"-sibling\\unused.dll",
        L"\\\\server.invalid\\share\\never-open.dll",L"\\Device\\HarddiskVolume1\\never-open.dll",
        L"\\\\?\\GLOBALROOT\\Device\\never-open.dll",L"relative.dll",L"C:relative.dll",
        root+L"..\\outside\\secret.bin",root+L"inside.txt:payload",root+L"inner\\..\\inside.txt",
        root+L"inner\\\\x.dll",root+L"trailing.\\x.dll"};
    for(const auto& path:outside){
        QqtOwnDirectoryIO::counters={};
        QqtOwnDirectoryIO::Handle file(QqtOwnDirectoryIO::Open(path.c_str(),GENERIC_READ,FILE_SHARE_READ));
        Check(file.Get()==INVALID_HANDLE_VALUE,"outside or unknown excluded");
        Check(QqtOwnDirectoryIO::counters.rootOpens==0&&QqtOwnDirectoryIO::counters.relativeOpens==0&&
              QqtOwnDirectoryIO::counters.attributeQueries==0,"excluded zero file open or stat");
    }
    QqtOwnDirectoryIO::counters={};
    Check(ReadOwned(root+L"inner\\regular.txt"),"normal descendant success");
    Check(QqtOwnDirectoryIO::counters.relativeOpens==2,"one component per relative open");
    Check(ReadOwned(L"\\\\?\\"+root+L"inside.txt"),"extended DOS inside success");
    QqtOwnDirectoryIO::counters={};
    {QqtOwnDirectoryIO::Handle file(QqtOwnDirectoryIO::Open((root+L"leaf-junction").c_str(),
        FILE_READ_ATTRIBUTES,FILE_SHARE_READ|FILE_SHARE_WRITE|FILE_SHARE_DELETE,true));
     Check(file.Get()==INVALID_HANDLE_VALUE,"leaf junction never followed");}
    Check(QqtOwnDirectoryIO::counters.relativeOpens==1&&QqtOwnDirectoryIO::counters.reparses==1,
          "leaf stopped on first relative component");
    QqtOwnDirectoryIO::counters={};
    {QqtOwnDirectoryIO::Handle file(QqtOwnDirectoryIO::Open((root+L"parent-junction\\secret.bin").c_str(),
        GENERIC_READ,FILE_SHARE_READ));
     Check(file.Get()==INVALID_HANDLE_VALUE,"parent junction never followed");}
    Check(QqtOwnDirectoryIO::counters.relativeOpens==1&&QqtOwnDirectoryIO::counters.reparses==1,
          "parent stopped before external child");
    {QqtOwnDirectoryIO::Handle file(QqtOwnDirectoryIO::Open((root+L"missing.bin").c_str(),FILE_READ_ATTRIBUTES,
        FILE_SHARE_READ|FILE_SHARE_WRITE|FILE_SHARE_DELETE));
     Check(file.Get()==INVALID_HANDLE_VALUE&&GetLastError()==ERROR_FILE_NOT_FOUND,"missing preserves absent status");}
    Check(GetProcessHandleCount(GetCurrentProcess(),&afterHandles)!=FALSE&&beforeHandles==afterHandles,
          "success and rejection close temporary handles");
    using namespace QqtMemoryRuntime;
    RuntimeHealth h;h.state=HealthState::Sampled;
    auto observed=DeriveHealth(h,100);
    Check(observed.version==1&&observed.state==HealthState::Unavailable,"old schema mixed snapshot downgrades");
    h.state=HealthState::Stopped;h.reason=UnavailableReason::StopFailed;
    observed=DeriveHealth(h,100);
    Check(observed.state==HealthState::Stopped&&observed.reason==UnavailableReason::StopFailed,"old stopped diagnostic");
    h={};h.timerRegistered=true;h.registeredAt=100;h.timerGeneration=3;
    Check(DeriveHealth(h,200).state==HealthState::Registered,"registration is not a sample");
    h.callbackGeneration=3;h.generationLastTick=200;
    Check(DeriveHealth(h,200).reason==UnavailableReason::NoSession,"no session not qualified");
    h.sessionAvailable=true;h.state=HealthState::Sampled;h.sampledGeneration=3;
    Check(DeriveHealth(h,200).state==HealthState::Callback,"zero channels not sampled");
    h.samplingChannels=2;
    Check(DeriveHealth(h,200).state==HealthState::Sampled,"old exact positive control");
    h.sampledMaterialEpoch=1;
    Check(DeriveHealth(h,200).state!=HealthState::Sampled,"epoch mismatch downgrades");
    std::printf("OWN_DIRECTORY_IO checks=%u failures=%u external_opens=0\n",checks,failures);
    return failures?23:0;
}
