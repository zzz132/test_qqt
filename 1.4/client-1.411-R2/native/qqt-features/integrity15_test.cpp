#define QQT_INTEGRITY15_FIXTURE 1
#include "integrity15.h"
#include <cassert>
#include <cstdio>
#include <iostream>

using namespace QqtIntegrity15;
struct InertImage {
    unsigned char* memory=nullptr;size_t size=0;
    ~InertImage(){if(memory)VirtualFree(memory,0,MEM_RELEASE);}
    void Map(const wchar_t* path,uintptr_t preferred){
        HANDLE file=CreateFileW(path,GENERIC_READ,FILE_SHARE_READ,nullptr,OPEN_EXISTING,0,nullptr);assert(file!=INVALID_HANDLE_VALUE);
        DWORD bytes=GetFileSize(file,nullptr),received=0;assert(bytes>sizeof(IMAGE_DOS_HEADER)&&bytes<32*1024*1024);
        std::vector<unsigned char> raw(bytes);assert(ReadFile(file,raw.data(),bytes,&received,nullptr)&&received==bytes);CloseHandle(file);
        auto* dos=reinterpret_cast<IMAGE_DOS_HEADER*>(raw.data());assert(dos->e_magic==IMAGE_DOS_SIGNATURE&&dos->e_lfanew>0&&size_t(dos->e_lfanew)+sizeof(IMAGE_NT_HEADERS32)<raw.size());
        auto* pe=reinterpret_cast<IMAGE_NT_HEADERS32*>(raw.data()+dos->e_lfanew);assert(pe->Signature==IMAGE_NT_SIGNATURE&&pe->OptionalHeader.Magic==IMAGE_NT_OPTIONAL_HDR32_MAGIC);
        size=pe->OptionalHeader.SizeOfImage;assert(size&&size<32*1024*1024&&pe->OptionalHeader.SizeOfHeaders<=raw.size());
        memory=static_cast<unsigned char*>(VirtualAlloc(reinterpret_cast<void*>(preferred),size,MEM_COMMIT|MEM_RESERVE,PAGE_READWRITE));assert(memory);
        std::memcpy(memory,raw.data(),pe->OptionalHeader.SizeOfHeaders);
        auto* section=IMAGE_FIRST_SECTION(pe);
        assert(reinterpret_cast<unsigned char*>(section+pe->FileHeader.NumberOfSections)<=raw.data()+raw.size());
        for(size_t i=0;i<pe->FileHeader.NumberOfSections;++i){const auto& row=section[i];
            assert(uint64_t(row.PointerToRawData)+row.SizeOfRawData<=raw.size()&&uint64_t(row.VirtualAddress)+row.SizeOfRawData<=size);
            if(row.SizeOfRawData)std::memcpy(memory+row.VirtualAddress,raw.data()+row.PointerToRawData,row.SizeOfRawData);}
        // Deliberately no LoadLibrary, relocator, import resolution, DllMain or
        // executable protection. Only these private inert buffers are changed.
    }
};
struct Reads {std::vector<uintptr_t> addresses;};
static bool CountRead(uintptr_t address,unsigned char& value,void* argument){
    static_cast<Reads*>(argument)->addresses.push_back(address);return ReadByte(address,value,nullptr);
}
static std::string Ready(const Core& core,const std::string& challenge){
    const auto& c=core.Scope();return "QQT_I15|"+std::to_string(c.uin)+"|READY|"+challenge+"|"+std::to_string(c.game)+"|"+std::to_string(c.stage)+"|"+manifestSHA256+"|"+core.Producer()+"|"+std::to_string(c.room);
}
static std::string Ack(const Core& core,const std::string& challenge,uint32_t sequence){
    return "QQT_I15|"+std::to_string(core.Scope().uin)+"|ACK|"+challenge+"|"+std::to_string(sequence)+"|no_confirmed_change|";
}
static void CoreRegression(const Snapshot& original){
    const std::string producer(32,'a'),challenge(32,'b');
    Core core;std::array<unsigned char,16> identity{};identity[0]=1;assert(core.SetLogin(original.before.uin,identity));
    const auto hello=core.Next(original,0,producer);assert(hello.find("/qqt integrity15 ready ")==0&&hello.size()<500);
    assert(core.Next(original,1,producer).empty());assert(core.Next(original,3000,producer)==hello);
    assert(!core.Control(original.before.uin,0x4000,Ready(core,challenge)));
    assert(!core.Control(0,0,Ready(core,challenge)));
    assert(core.Control(0,0x4000,Ready(core,challenge)));
    const auto first=core.Next(original,3250,producer);assert(first.find("/qqt integrity15 report ")==0);
    assert(core.Next(original,3500,producer).empty());
    assert(core.Next(original,6250,producer)==first); // Local-send success is not ACK.
    assert(core.Control(0,0x4000,Ready(core,challenge))); // Late READY does not reset pending sequence.
    assert(!core.Control(0,0x4000,Ack(core,std::string(32,'c'),1)));
    assert(!core.Control(0,0x4000,Ack(core,challenge,2)));
    assert(core.Control(0,0x4000,Ack(core,challenge,1)));
    assert(!core.Control(0,0x4000,Ack(core,challenge,1)));
    assert(core.Next(original,6500,producer).empty());
    auto changed=original;changed.bytes[0]^=1;
    const auto second=core.Next(changed,6750,producer);assert(second.find(" 2 7fff ")!=std::string::npos);
    assert(core.Next(original,9750,producer)==second); // Keep the captured proof until an actual ACK.
    assert(core.Control(0,0x4000,Ack(core,challenge,2)));
    auto other=original;other.after.stage++;
    assert(core.Next(other,10000,producer).empty());assert(!core.Control(0,0x4000,Ack(core,challenge,2)));
    assert(!core.Next(original,10250,std::string(32,'d')).empty());
    assert(!core.Control(0,0x4000,Ready(core,challenge).replace(Ready(core,challenge).find(std::string(32,'d')),32,producer)));
    for(int mode=0;mode<4;++mode){auto unbound=original;
        if(mode==0)unbound.before.offlineReplay=unbound.after.offlineReplay=true;
        if(mode==1)unbound.before.online=unbound.after.online=false;
        if(mode==2)unbound.knownModules=false;
        if(mode==3){unbound.before.uin++;unbound.after=unbound.before;}
        assert(core.Next(unbound,11000+mode*250,producer).empty());}
    core.Close();assert(core.Next(original,13000,producer).empty());
    assert(core.SetLogin(original.before.uin,identity));assert(!core.Next(original,14000,producer).empty());
    auto lobby=original;lobby.before.room=lobby.after.room=0;lobby.before.game=lobby.after.game=0;lobby.before.stage=lobby.after.stage=0;
    assert(!core.Next(lobby,15000,std::string(32,'e')).empty());
    identity[0]=2;assert(core.SetLogin(original.before.uin,identity));
    assert(!core.Control(0,0x4000,Ready(core,challenge))); // Fresh password proof invalidates old control.
    std::printf("native_ready=%s\nnative_report=%s\n",hello.c_str(),first.c_str());
}
static uint64_t sampleClock=0;
static Context sampleContext;
static bool throwContext=false;
static std::array<ModuleView,2> sampleModules;
static bool versionChangesWhileSampling=false;
static unsigned inspections=0;
static std::vector<std::string> sent;
static Context Current(){if(throwContext)throw std::bad_alloc();return sampleContext;}
static uint64_t Clock(){return sampleClock;}
static std::array<ModuleView,2> Modules(){auto result=sampleModules;if(versionChangesWhileSampling&&++inspections%2==0)result[0].verified=false;return result;}
static bool Send(int inRoom,const char* text){assert(inRoom==1);sent.emplace_back(text);return true;}
static bool PipeSend(int inRoom,const char* text){assert(inRoom==1);std::cout<<text<<std::endl;return true;}
static std::vector<std::string> Words(const std::string& text){std::vector<std::string> values;std::istringstream input(text);std::string word;while(input>>word)values.push_back(word);return values;}
static void MonitorRegression(const Context& context,const std::array<ModuleView,2>& modules,const std::array<unsigned char,32>& key,const std::array<unsigned char,16>& identity){
    sampleContext=context;sampleModules=modules;
    Monitor monitor;monitor.TestSources(&Clock,&Modules);
    assert(monitor.SetSession(context.uin,identity.data(),identity.size(),key.data(),key.size()));
    monitor.Tick(&Current,&Send);assert(sent.size()==1);
    const auto hello=Words(sent.back());assert(hello.size()==15);
    const auto rawHello=sent.back().substr(5,sent.back().size()-5-65);
    assert(EqualMAC(CommandMAC(key,identity,rawHello),hello.back()));
    const std::string challenge(32,'b');
    const auto reply="QQT_I15|"+std::to_string(context.uin)+"|READY|"+challenge+"|"+std::to_string(context.game)+"|"+std::to_string(context.stage)+"|"+manifestSHA256+"|"+hello[4]+"|"+std::to_string(context.room);
    assert(!monitor.Control(0,0x4000,reply));assert(!monitor.Control(0,0x4000,reply+"|"+std::string(64,'0')));
    assert(monitor.Control(0,0x4000,reply+"|"+NoticeMAC(key,identity,reply)));
    sampleClock=250;monitor.Tick(&Current,&Send);assert(sent.size()==2);
    const auto report=sent.back();const auto words=Words(report);assert(words.size()==11&&words[7]=="1");
    assert(EqualMAC(CommandMAC(key,identity,report.substr(5,report.size()-5-65)),words.back()));
    sampleClock=500;monitor.Tick(&Current,&Send);assert(sent.size()==2);
    sampleClock=3250;monitor.Tick(&Current,&Send);assert(sent.size()==3&&sent.back()==report);
    const auto ack="QQT_I15|"+std::to_string(context.uin)+"|ACK|"+challenge+"|1|no_confirmed_change|";
    assert(!monitor.Control(0,0x4000,ack));assert(monitor.Control(0,0x4000,ack+"|"+NoticeMAC(key,identity,ack)));
    sampleClock=3500;monitor.Tick(&Current,&Send);assert(sent.size()==3);
    throwContext=true;sampleClock=3750;monitor.Tick(&Current,&Send);assert(sent.size()==3);
    throwContext=false;sampleClock=4000;monitor.Tick(&Current,&Send);assert(sent.size()==4); // OOM/fault released the lock and invalidated the old challenge.
    sampleContext.offlineReplay=true;sampleClock=4250;monitor.Tick(&Current,&Send);assert(sent.size()==4);
    assert(!monitor.Control(0,0x4000,ack+"|"+NoticeMAC(key,identity,ack)));
    monitor.Close();sampleClock=4500;monitor.Tick(&Current,&Send);assert(sent.size()==4);
    sampleContext=context;versionChangesWhileSampling=true;inspections=0;
    Monitor changing;changing.TestSources(&Clock,&Modules);assert(changing.SetSession(context.uin,identity.data(),identity.size(),key.data(),key.size()));
    sampleClock=4750;changing.Tick(&Current,&Send);assert(sent.size()==4);
    versionChangesWhileSampling=false;sampleClock=5000;changing.Tick(&Current,&Send);assert(sent.size()==5);
}
static void CacheReplacementRegression(uintptr_t image){
    std::array<wchar_t,32768> exe{};const DWORD length=GetModuleFileNameW(nullptr,exe.data(),DWORD(exe.size()));assert(length&&length<exe.size());
    std::wstring folder(exe.data());folder=folder.substr(0,folder.find_last_of(L"\\/")+1);
    const std::wstring path=folder+L"cache-version-fixture-"+std::to_wstring(GetCurrentProcessId())+L".bin",replacement=path+L".replacement";
    const auto create=[](const std::wstring& name,const char* bytes){HANDLE file=CreateFileW(name.c_str(),GENERIC_READ|GENERIC_WRITE,FILE_SHARE_READ|FILE_SHARE_WRITE|FILE_SHARE_DELETE,nullptr,CREATE_NEW,0,nullptr);assert(file!=INVALID_HANDLE_VALUE);
        DWORD size=0;assert(WriteFile(file,bytes,3,&size,nullptr)&&size==3);return file;};
    HANDLE first=create(path,"abc");FILETIME creation{},access{},written{};assert(GetFileTime(first,&creation,&access,&written));CloseHandle(first);
    auto known=moduleSpecs[0];known.sha256="ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad";
    ModuleCache cache;assert(cache.InspectImage(image,path.c_str(),known).verified);
    HANDLE second=create(replacement,"xyz");assert(SetFileTime(second,&creation,&access,&written));CloseHandle(second);
    assert(MoveFileExW(replacement.c_str(),path.c_str(),MOVEFILE_REPLACE_EXISTING));
    // Same name/size/write time, different file: never inherit an old hash pin.
    const bool accepted=cache.InspectImage(image,path.c_str(),known).verified;
    assert(DeleteFileW(path.c_str()));assert(!accepted);
}
static void CacheInPlaceRegression(uintptr_t image){
    std::array<wchar_t,32768> exe{};const DWORD length=GetModuleFileNameW(nullptr,exe.data(),DWORD(exe.size()));assert(length&&length<exe.size());
    std::wstring folder(exe.data());folder=folder.substr(0,folder.find_last_of(L"\\/")+1);
    const auto path=folder+L"cache-inplace-fixture-"+std::to_wstring(GetCurrentProcessId())+L".bin";
    HANDLE file=CreateFileW(path.c_str(),GENERIC_READ|GENERIC_WRITE,FILE_SHARE_READ|FILE_SHARE_WRITE|FILE_SHARE_DELETE,nullptr,CREATE_NEW,0,nullptr);assert(file!=INVALID_HANDLE_VALUE);
    DWORD size=0;assert(WriteFile(file,"abc",3,&size,nullptr)&&size==3);FILETIME written{};assert(GetFileTime(file,nullptr,nullptr,&written));CloseHandle(file);
    auto known=moduleSpecs[0];known.sha256="ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad";
    ModuleCache cache;assert(cache.InspectImage(image,path.c_str(),known).verified);
    Sleep(5); // Separate the filesystem change timestamp in this tiny fixture.
    file=CreateFileW(path.c_str(),GENERIC_WRITE,FILE_SHARE_READ|FILE_SHARE_WRITE|FILE_SHARE_DELETE,nullptr,OPEN_EXISTING,0,nullptr);assert(file!=INVALID_HANDLE_VALUE);
    assert(WriteFile(file,"xyz",3,&size,nullptr)&&size==3);assert(SetFileTime(file,nullptr,nullptr,&written));CloseHandle(file);
    const bool accepted=cache.InspectImage(image,path.c_str(),known).verified;assert(DeleteFileW(path.c_str()));assert(!accepted);
}
int wmain(int argc,wchar_t** argv){
    const bool pipe=argc==5&&std::wstring(argv[1])==L"--pipe";
    assert(pipe||argc==3);
    std::array<unsigned char,32> key{};key.fill(0x51);std::array<unsigned char,16> identity{};identity[0]=1;
    const std::string command="integrity15 report bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb 1000001 77 78 1 7fff 7532740f7e0f32006a2b34740f0f7e";
    const std::string notice="QQT_I15|1000001|ACK|bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb|1|no_confirmed_change|";
    assert(CommandMAC(key,identity,command)=="a54ab91cec7ccbc106557f9bacb381d1d20bc762ec062d552e977cf848a523b1");
    assert(NoticeMAC(key,identity,notice)=="a58b22ab7a15e6490263a6f69857712fa4bef4c5a0330f82c3dc4512448dc553");
    assert(!EqualMAC(CommandMAC(key,identity,command),NoticeMAC(key,identity,command)));
    const auto clientPath=argv[pipe?2:1],sectionPath=argv[pipe?3:2];
    InertImage client,section;client.Map(clientPath,0x30000000);section.Map(sectionPath,0x50000000);
    ModuleCache one,two;
    std::array<ModuleView,2> modules{{one.InspectImage(reinterpret_cast<uintptr_t>(client.memory),clientPath,moduleSpecs[0]),
        two.InspectImage(reinterpret_cast<uintptr_t>(section.memory),sectionPath,moduleSpecs[1])}};
    assert(modules[0].verified&&modules[1].verified);
    Context context;context.uin=1000001;context.room=7;context.game=77;context.stage=78;context.online=true;context.offlineReplay=false;
    if(pipe){
        const std::wstring inputIdentity(argv[4]);assert(inputIdentity.size()==32);
        for(size_t i=0;i<16;++i){const auto nibble=[](wchar_t c){assert((c>=L'0'&&c<=L'9')||(c>=L'a'&&c<=L'f'));return c<=L'9'?c-L'0':c-L'a'+10;};
            identity[i]=static_cast<unsigned char>((nibble(inputIdentity[i*2])<<4)|nibble(inputIdentity[i*2+1]));}
        context.game=context.stage=0;sampleContext=context;sampleModules=modules;
        Monitor monitor;monitor.TestSources(&Clock,&Modules);assert(monitor.SetSession(context.uin,identity.data(),identity.size(),key.data(),key.size()));
        monitor.Tick(&Current,&PipeSend); // Actual native-generated signed READY.
        std::string line;assert(bool(std::getline(std::cin,line)));assert(monitor.Control(0,0x4000,line));
        sampleClock=250;monitor.Tick(&Current,&PipeSend); // Normal baseline seq1.
        assert(bool(std::getline(std::cin,line)));assert(monitor.Control(0,0x4000,line)); // Actual Go server ACK.
        sampleClock=500;monitor.Tick(&Current,&PipeSend); // No duplicate after ACK.
        auto* point=reinterpret_cast<unsigned char*>(modules[0].base+pointSpecs[0].rva);*point^=1;
        sampleClock=750;monitor.Tick(&Current,&PipeSend);*point^=1; // Modified private-buffer seq2.
        return 0; // Deliberately make no claim that a post-ban ACK was delivered.
    }
    Reads reads;const auto initial=SamplePoints(context,modules,&CountRead,&reads);assert(initial.knownModules&&initial.readable==0x7fff&&reads.addresses.size()==15);
    for(size_t i=0;i<pointSpecs.size();++i){const auto& point=pointSpecs[i];const auto address=modules[point.module-1].base+point.rva;
        assert(reads.addresses[i]==address&&initial.bytes[i]==point.expected);
        auto* value=reinterpret_cast<unsigned char*>(address);*value^=1;
        auto sample=SamplePoints(context,modules);assert(sample.bytes[i]==(point.expected^1));*value^=1;
        value[1]^=1;sample=SamplePoints(context,modules);assert(sample.bytes==initial.bytes);value[1]^=1;
    }
    DWORD previous=0,ignored=0;const auto protectedPoint=modules[0].base+pointSpecs[0].rva;
    assert(VirtualProtect(reinterpret_cast<void*>(protectedPoint&~uintptr_t(0xfff)),4096,PAGE_NOACCESS,&previous));
    const auto unreadable=SamplePoints(context,modules);assert(!(unreadable.readable&1));
    assert(VirtualProtect(reinterpret_cast<void*>(protectedPoint&~uintptr_t(0xfff)),4096,previous,&ignored));
    auto unknown=moduleSpecs[0];unknown.sha256="0000000000000000000000000000000000000000000000000000000000000000";
    assert(!one.InspectImage(modules[0].base,clientPath,unknown).verified);
    assert(one.InspectImage(modules[0].base,clientPath,moduleSpecs[0]).verified);
    modules[0].verified=false;Reads noReads;assert(!SamplePoints(context,modules,&CountRead,&noReads).knownModules&&noReads.addresses.empty());
    CoreRegression(initial);
    modules[0].verified=true;MonitorRegression(context,modules,key,identity);
    CacheReplacementRegression(modules[0].base);
    CacheInPlaceRegression(modules[0].base);
    std::puts("PASS: real pinned PE bytes at two ASLR bases; exactly 15 one-byte reads; neighbors ignored; read/version/replay/account/stage failure closed; actual ACK retries and nonce lifecycle");
}
