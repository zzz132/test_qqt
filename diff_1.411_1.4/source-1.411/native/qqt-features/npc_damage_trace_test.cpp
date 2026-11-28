#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#define QQT_PRACTICE_LATENCY_INSTALL_TEST 1
#include "npc_damage_trace.h"
#include <cstdio>
#include <cstdlib>
#include <filesystem>
#include <fstream>
#include <iterator>
#include <vector>
using namespace QqtNPCDamageTrace;
static unsigned checks=0;
static void Need(bool ok,const char* message) {
    ++checks;if(!ok){std::fprintf(stderr,"FAIL: %s\n",message);std::exit(2);}
}
template<class T> static void Put(void* p,std::ptrdiff_t offset,T v){std::memcpy(static_cast<Byte*>(p)+offset,&v,sizeof(v));}
static Byte game[0x4eb0]{},rule[16]{},actor[0xa00]{},stats[0x400]{},body[16]{},frame[0x100]{},flames[2][0x40]{};
static std::uintptr_t pointers[2]{},roster[1]{};
static bool infinite=false;
static constexpr std::pair<std::uintptr_t,std::size_t> Ranges[]={{0x5a0000,0x70000},{0x7a0000,0x10000},{0x800000,0x10000},{0x850000,0x10000}};
static std::size_t imageSize=0;
static void Reserve() {
    for(auto range:Ranges){
        if(VirtualAlloc(reinterpret_cast<void*>(range.first),range.second,MEM_RESERVE|MEM_COMMIT,PAGE_EXECUTE_READWRITE)!=reinterpret_cast<void*>(range.first)){
            MEMORY_BASIC_INFORMATION info{};VirtualQuery(reinterpret_cast<void*>(range.first),&info,sizeof(info));
            std::fprintf(stderr,"FIXTURE_ADDRESS_CONFLICT address=%08x error=%lu state=%lu type=%lu\n",unsigned(range.first),GetLastError(),info.State,info.Type);
            std::exit(86); // Only this loader-address conflict may be retried.
        }
        Need(true,"reserve exact native instruction range");
    }
}
static void Load(const wchar_t* path) {
    std::ifstream file{std::filesystem::path(path),std::ios::binary};Need(file.good(),"open pinned input Client");
    const std::vector<Byte> bytes{std::istreambuf_iterator<char>(file),std::istreambuf_iterator<char>()};
    const auto* dos=reinterpret_cast<const IMAGE_DOS_HEADER*>(bytes.data());
    Need(dos->e_magic==IMAGE_DOS_SIGNATURE && dos->e_lfanew>0 && std::size_t(dos->e_lfanew)+sizeof(IMAGE_NT_HEADERS32)<=bytes.size(),"PE header bounds");
    const auto* nt=reinterpret_cast<const IMAGE_NT_HEADERS32*>(bytes.data()+dos->e_lfanew);
    Need(nt->Signature==IMAGE_NT_SIGNATURE && nt->OptionalHeader.ImageBase==0x400000,"x86 original address contract");
    imageSize=nt->OptionalHeader.SizeOfImage;
    const auto* sections=IMAGE_FIRST_SECTION(nt);
    for(unsigned i=0;i<nt->FileHeader.NumberOfSections;++i){const auto& s=sections[i];
        Need(std::size_t(s.PointerToRawData)+s.SizeOfRawData<=bytes.size(),"section file bounds");
        const std::uintptr_t start=std::uintptr_t(0x400000)+s.VirtualAddress,end=start+s.SizeOfRawData;
        for(auto range:Ranges){const auto left=(std::max)(start,range.first),right=(std::min)(end,range.first+range.second);
            if(left<right)std::memcpy(reinterpret_cast<void*>(left),bytes.data()+s.PointerToRawData+left-start,right-left);
        }
    }
}
static void Setup(unsigned hp=30000,unsigned defense=0) {
    Put<void*>(reinterpret_cast<void*>(0x80724c),0,game);
    Put<Byte>(reinterpret_cast<void*>(0x85d97c),0,1);
    Put<void*>(game,0x4ea4,rule);Put<unsigned>(rule,8,12);Put<unsigned>(game,0x10,99);Put<unsigned>(game,0x18,1602);Put<unsigned>(game,0x4b48,5000);
    Put<std::uintptr_t>(actor,0,0x7a1f54);Put<std::uint16_t>(actor,0x328,30300);Put<void*>(actor,0x400,stats);Put<void*>(actor,0x3fc,game+0x1310);Put<unsigned>(actor,0x938,defense);
    Put<unsigned>(stats,0xe0,hp^0x1234);Put<unsigned>(stats,0x2fc,30000^0x1234);
    roster[0]=reinterpret_cast<std::uintptr_t>(actor);Put<void*>(game,0x264c,roster);Put<void*>(game,0x2650,roster+1);
    for(unsigned i=0;i<2;++i)pointers[i]=reinterpret_cast<std::uintptr_t>(flames[i]);
    Put<unsigned>(flames[0],0x24,21500);Put<unsigned>(flames[1],0x24,65536);
    Put<void*>(frame+0x80,-0x38,pointers);Put<void*>(frame+0x80,-0x34,pointers+2);
    Put<std::uint16_t>(frame+0x80,-0x2c,30300);Put<unsigned>(frame+0x80,-0x2a,5010);Put<std::uint16_t>(frame+0x80,-0x21,8500);
    infiniteFlag=&infinite;
}
static void Reset(){auto& data=QQT_NPCDamageTraceV1;data.lastSequence=data.overwritten=0;data.version=0;std::memset(data.records,0,sizeof(data.records));}
static const Record& Last(){auto& d=QQT_NPCDamageTraceV1;Need(d.lastSequence!=0,"numeric record exists");return d.records[(d.lastSequence-1)%Capacity];}
static void CheckCapture() {
    Setup();Reset();Registers saved{};saved.esi=reinterpret_cast<std::uintptr_t>(actor);saved.ebx=reinterpret_cast<std::uintptr_t>(game+0x1310);saved.ebp=reinterpret_cast<std::uintptr_t>(frame+0x80);saved.eax=30000;
    QqtAdventureDamage::beforeHPObserver=ObserveBefore;QqtAdventureDamage::packetHPObserver=ObservePacket;
    const auto original=saved;
    for(bool enabled:{false,true}){
        infinite=enabled;QqtAdventureDamage::qqtAdventureDamageBeforeHP(&saved);const auto& row=Last();
        Need(row.kind==BeforeHP && row.hp==30000 && row.infinite==unsigned(enabled),"infinite on and off captured without altering HP");
        Need(row.maximumRaw==(30000^0x1234) && row.defense==0,"legacy encoded maximum preserved in evidence");
        Need(row.rawLow==87036 && row.rawHigh==0 && row.flames==2 && (row.flags&RawTruncated),"record full raw sum before WORD truncation");
        QqtAdventureDamage::qqtAdventureDamageHP(&saved);Need(Last().kind==PacketHP && Last().after==8500 && Last().messageTick==5010,"exact native packet after calculation even when reward ledger is not armed");
    }
    Need(!std::memcmp(&saved,&original,sizeof(saved)),"register snapshot const and unchanged");
    Need((Read<unsigned>(stats,0xe0)^0x1234)==30000,"no stat write");
    Put<std::uintptr_t>(frame+0x80,-0x34,reinterpret_cast<std::uintptr_t>(pointers)+600*4);ObserveBefore(&saved);Need(Last().flags&BadVector,"malformed vector bounded");
    Put<void*>(frame+0x80,-0x34,pointers+2);
    const auto count=QQT_NPCDamageTraceV1.lastSequence;
    Put<std::uint16_t>(actor,0x328,1);ObserveBefore(&saved);Need(QQT_NPCDamageTraceV1.lastSequence==count,"player excluded");
    Put<std::uint16_t>(actor,0x328,30300);Put<void*>(reinterpret_cast<void*>(0x80724c),0,nullptr);ObserveBefore(&saved);Need(QQT_NPCDamageTraceV1.lastSequence==count,"old-scene object excluded");Setup();
    Reset();for(unsigned i=0;i<Capacity+5;++i){Record row{};row.hp=i;Append(row);}
    Need(QQT_NPCDamageTraceV1.lastSequence==Capacity+5 && QQT_NPCDamageTraceV1.overwritten==5 && !(QQT_NPCDamageTraceV1.version&1),"fixed ring and stable reader generation");
    QqtAdventureDamage::beforeHPObserver=QqtAdventureDamage::packetHPObserver=nullptr;
}
struct Result {unsigned eax=0,ecx=0,ebx=0,esi=0,edi=0,ebp=0,esp=0,flags=0;double first=0,second=0;};
static void U32(std::vector<Byte>& b,std::uintptr_t v){auto* p=reinterpret_cast<Byte*>(&v);b.insert(b.end(),p,p+4);}
static Result Execute(std::uintptr_t address,unsigned hp,unsigned after) {
    auto* code=static_cast<Byte*>(VirtualAlloc(nullptr,4096,MEM_RESERVE|MEM_COMMIT,PAGE_EXECUTE_READWRITE));Need(code!=nullptr,"owned thunk runner");
    Result out{};std::vector<Byte> b{0x55,0x53,0x56,0x57};
    for(auto v:{std::pair<Byte,std::uintptr_t>{0xbb,reinterpret_cast<std::uintptr_t>(actor)},{0xbe,reinterpret_cast<std::uintptr_t>(body)},{0xbd,reinterpret_cast<std::uintptr_t>(frame+0x80)},{0xbf,0x12345678},{0xb8,hp},{0xb9,after},{0xba,address}}){b.push_back(v.first);U32(b,v.second);}
    b.insert(b.end(),{0xd9,0xe8,0xd9,0xeb,0xf9,0xff,0xd2,0x9c,0x8f,0x05});U32(b,reinterpret_cast<std::uintptr_t>(&out.flags));
    b.push_back(0xa3);U32(b,reinterpret_cast<std::uintptr_t>(&out.eax));
    for(auto v:{std::pair<Byte,unsigned>{0x0d,1},{0x1d,2},{0x35,3},{0x3d,4},{0x2d,5},{0x25,6}}){b.insert(b.end(),{0x89,v.first});U32(b,reinterpret_cast<std::uintptr_t>(&out)+v.second*4);}
    b.insert(b.end(),{0xdd,0x1d});U32(b,reinterpret_cast<std::uintptr_t>(&out.first));b.insert(b.end(),{0xdd,0x1d});U32(b,reinterpret_cast<std::uintptr_t>(&out.second));
    b.insert(b.end(),{0x5f,0x5e,0x5b,0x5d,0xc3});std::memcpy(code,b.data(),b.size());FlushInstructionCache(GetCurrentProcess(),code,b.size());reinterpret_cast<void(__cdecl*)()>(code)();VirtualFree(code,0,MEM_RELEASE);return out;
}
static void CheckNative() {
    Setup();Reset();const qqt_practice_latency::Image image{reinterpret_cast<Byte*>(0x400000),imageSize};
    Byte old[6]{};std::memcpy(old,reinterpret_cast<void*>(0x6020c1),6);auto oldPointer=Read<std::uintptr_t>(reinterpret_cast<void*>(0x7a1fa4),0);
    *reinterpret_cast<Byte*>(0x6020c6)=0xc3; // End immediately after the copied two instructions.
    for(int failure:{0,1}){qqt_practice_latency::Transaction tx(image);Need(Plan(image,tx) && tx.size()==2,"two-site passive plan");Need(!tx.commit(failure),"transaction rollback");Need(!std::memcmp(old,reinterpret_cast<void*>(0x6020c1),5) && Read<std::uintptr_t>(reinterpret_cast<void*>(0x7a1fa4),0)==oldPointer,"both passive sites restored on failure");}
    for(unsigned hp:{8884u,21500u,30000u,32767u,32768u,65535u,1000000u,10000000u})for(unsigned after:{0u,1u,8884u,30000u}){
        std::memcpy(reinterpret_cast<void*>(0x6020c1),old,5);const auto baseline=Execute(0x6020c1,hp,after);
        {qqt_practice_latency::Transaction tx(image);Need(Plan(image,tx) && tx.commit(),"commit passive native capture");}
        const auto observed=Execute(0x6020c1,hp,after);
        Need(baseline.eax==observed.eax && baseline.ecx==observed.ecx && baseline.ebx==observed.ebx && baseline.esi==observed.esi && baseline.edi==observed.edi && baseline.ebp==observed.ebp && baseline.flags==observed.flags,"real signed-WORD popup calculation, integer registers and arithmetic flags unchanged");
        Need(baseline.first==observed.first && baseline.second==observed.second && baseline.second==1.0,"x87 stack unchanged");
        Need(Last().kind==ReceiveHP && Last().hp==hp && Last().after==after,"capture full returned HP alongside native remaining WORD");
        Put<unsigned>(actor,0x6ec,0);PopupBridge(actor,nullptr,int(hp));Need(Read<unsigned>(actor,0x6ec)==hp && Last().kind==Popup && Last().popup==hp,"actual original native popup setter retains exact DWORD");
        Put<std::uintptr_t>(reinterpret_cast<void*>(0x7a1fa4),0,oldPointer);
    }
    std::memcpy(reinterpret_cast<void*>(0x6020c1),old,6);
    auto* site=reinterpret_cast<Byte*>(0x6020c1);*site^=1;{qqt_practice_latency::Transaction tx(image);Need(!Plan(image,tx),"unexpected native arithmetic rejected");}*site^=1;
}
int wmain(int argc,wchar_t** argv) {
    static_assert(sizeof(void*)==4,"actual x86 native ABI");Reserve();Need(argc==2 || (argc==3 && !std::wcscmp(argv[2],L"--hold")),"explicit Client path");Load(argv[1]);CheckCapture();CheckNative();
    std::printf("PASS: %u checks; passive native popup trace; 32 arithmetic cases; original registers, flags, x87, HP and encoded maximum preserved\n",checks);
    if(argc==3){std::fflush(stdout);(void)std::getchar();}
    for(auto range:Ranges)VirtualFree(reinterpret_cast<void*>(range.first),0,MEM_RELEASE);return 0;
}
