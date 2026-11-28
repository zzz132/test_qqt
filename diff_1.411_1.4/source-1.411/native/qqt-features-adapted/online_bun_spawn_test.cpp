#include "online_bun_spawn.h"
#define main inheritedGameplayMain
#include "gameplay_test.cpp"
#undef main

// Real x86 calling-convention fixture. Only the original native constructors
// and VC6 cell-container primitives are models; the hook/selection is the
// production header, compared against production Go/actual-map coordinates.
namespace {
using Cell=qqt_online_bun::Cell;
struct ModelActor {uint16_t id;uint8_t team;Cell cell;float x,y;bool registered;};
ModelActor actors[8];void* actorPointers[8];
Cell poolA[32],poolB[32],reserved[32],expected[8];
unsigned nativeTeamCalls=0,nativeFreeCalls=0,failureMode=0;
unsigned originalPoolA=0,originalPoolB=0;

void vector(void* out,Cell* values,unsigned count) {
    field<Cell*>(out,4)=values;field<Cell*>(out,8)=values+count;field<Cell*>(out,12)=values+32;
}
void construct(const Cell* cells) {
    const unsigned count=beginData[0x12];
    for (unsigned i=0;i<count;++i) {
        const auto* row=beginData+0x13+i*0x49;
        actors[i]={qqt_online_bun::read16(row),row[3],cells[i],float(cells[i].col*40+20),float(cells[i].row*40+20),true};
        actorPointers[i]=actors+i;
    }
    field<void**>(scene,0x133c)=actorPointers;
    field<void**>(scene,0x1340)=actorPointers+count;
    field<void**>(scene,0x1344)=actorPointers+8;
    field<uint16_t>(scene,0x396c)=uint16_t(count);
    field<uint32_t>(scene,0x3834)=count;
    for (unsigned i=0;i<count;++i) {
        if (actors[i].id==field<uint16_t>(scene,0x3820)) field<void*>(scene,0x3824)=field<void*>(scene,0x3828)=actors+i;
        if (actors[i].id==field<uint16_t>(beginData,0x10)) field<void*>(scene,0x3830)=actors+i;
    }
}
unsigned char __thiscall originalTeam(void* s,void* begin,void* map) {
    assert(s==scene&&begin==beginData&&map==mapData);++nativeTeamCalls;
    if (field<unsigned>(map,0x24)!=3) return 0x5a; // unchanged other-mode route
    qqt_online_bun::Layout teams;assert(qqt_online_bun::layout(begin,teams));
    if (teams.count%2 || teams.countA!=teams.countB) return 0; // actual PE gate
    if (failureMode==1) return 0;
    if (failureMode==2) throw 7;
    qqt_online_bun::Plan plan;assert(qqt_online_bun::makePlan(begin,map,plan));
    construct(plan.cells);
    std::memcpy(poolA,mapData+0x3640,originalPoolA*sizeof(Cell));vector(scene+0x3800,poolA,originalPoolA);
    std::memcpy(poolB,mapData+0x3664,originalPoolB*sizeof(Cell));vector(scene+0x3810,poolB,originalPoolB);
    std::memcpy(reserved,plan.reserved,plan.reservedCount*sizeof(Cell));vector(scene+0x395c,reserved,plan.reservedCount);
    return 1;
}
unsigned char __thiscall originalFree(void* s,void* begin,void* map) {
    assert(s==scene&&begin==beginData&&map==mapData);++nativeFreeCalls;
    assert(field<unsigned>(map,0x363c)==beginData[0x12]&&field<unsigned>(map,0x3660)==0);
    if (failureMode==1) return 0;
    if (failureMode==2) throw 7;
    Cell positions[8];std::memcpy(positions,mapData+0x3640,beginData[0x12]*sizeof(Cell));
    construct(positions);
    std::memcpy(poolA,positions,beginData[0x12]*sizeof(Cell));vector(scene+0x3800,poolA,beginData[0x12]);
    vector(scene+0x3810,poolB,0);
    std::memcpy(reserved,positions,beginData[0x12]*sizeof(Cell));vector(scene+0x395c,reserved,beginData[0x12]);
    return 1;
}
void __thiscall copyCells(void* map,void* out) {
    assert(map==mapData);
    const bool a=out==scene+0x3800;assert(a||out==scene+0x3810);
    assert(field<Cell*>(out,4)==field<Cell*>(out,8));
    const unsigned count=field<unsigned>(map,a?0x363c:0x3660);
    std::memcpy(field<Cell*>(out,4),mapData+(a?0x3640:0x3664),count*sizeof(Cell));
    field<Cell*>(out,8)=field<Cell*>(out,4)+count;
}
void __thiscall appendCell(void* out,const void* cell) {
    assert(out==scene+0x395c);
    auto*& last=field<Cell*>(out,8);assert(last<field<Cell*>(out,12));
    *last++=*static_cast<const Cell*>(cell);
}
uintptr_t addresses(uintptr_t address) {
    switch(address) {
    case 0x5b68d3:return reinterpret_cast<uintptr_t>(&originalTeam);
    case 0x5b653f:return reinterpret_cast<uintptr_t>(&originalFree);
    case 0x5c1b2a:case 0x5c1b71:return reinterpret_cast<uintptr_t>(&copyCells);
    case 0x5bd690:return reinterpret_cast<uintptr_t>(&appendCell);
    default:return 0;
    }
}
void compareOriginalRandom(const char* filename) {
    // The harness extracts and pins this self-contained 190-byte arithmetic
    // function from the original Client.exe (no calls/absolute data accesses).
    // Execute only that function, not a client image or any game constructor.
    auto* input=std::fopen(filename,"rb");assert(input);
    uint8_t code[191];const auto size=std::fread(code,1,sizeof(code),input);
    assert(std::fclose(input)==0&&size==190);
    void* page=VirtualAlloc(nullptr,size,MEM_RESERVE|MEM_COMMIT,PAGE_READWRITE);assert(page);
    std::memcpy(page,code,size);DWORD previous=0;
    assert(VirtualProtect(page,size,PAGE_EXECUTE_READ,&previous));
    assert(FlushInstructionCache(GetCurrentProcess(),page,size));
    using Random=uint32_t (__thiscall*)(uint32_t*);
    const auto original=reinterpret_cast<Random>(page);
    for (uint32_t seed:{0U,1U,7U,0x12345678U,0x87654321U,0xffffffffU}) {
        uint32_t a=seed,b=seed;
        for (unsigned i=0;i<128;++i) {
            assert(original(&a)==qqt_online_bun::random(b)&&a==b);
        }
    }
    assert(VirtualFree(page,0,MEM_RELEASE));
    std::puts("PASS: original PE x86 RNG arithmetic, 768 outputs/state transitions match production sampler");
}
unsigned number() {unsigned value;assert(std::scanf("%u",&value)==1);return value;}
void resetScene(uint16_t localID) {
    std::memset(scene,0,sizeof(scene));std::memset(actors,0,sizeof(actors));
    field<uint16_t>(scene,0x3820)=localID;
    vector(scene+0x3800,poolA,0);vector(scene+0x3810,poolB,0);vector(scene+0x395c,reserved,0);
}
void validateActors() {
    const unsigned count=beginData[0x12];
    assert(field<uint16_t>(scene,0x396c)==count&&field<uint32_t>(scene,0x3834)==count);
    assert(field<void**>(scene,0x1340)-field<void**>(scene,0x133c)==static_cast<std::ptrdiff_t>(count));
    for (unsigned i=0;i<count;++i) {
        assert(actors[i].registered&&actors[i].id==field<uint16_t>(beginData,0x13+i*0x49));
        assert(qqt_online_bun::same(actors[i].cell,expected[i]));
        assert(actors[i].x==expected[i].col*40+20&&actors[i].y==expected[i].row*40+20);
        for (unsigned j=0;j<i;++j) assert(!qqt_online_bun::same(actors[i].cell,actors[j].cell));
        assert(actorPointers[i]==actors+i);
    }
    const auto* local=static_cast<ModelActor*>(field<void*>(scene,0x3828));
    bool participant=false;
    for (unsigned i=0;i<count;++i) if (actors[i].id==field<uint16_t>(scene,0x3820)) participant=true;
    assert(participant?(local&&local->id==field<uint16_t>(scene,0x3820)):local==nullptr);
    assert(static_cast<ModelActor*>(field<void*>(scene,0x3830))->id==field<uint16_t>(beginData,0x10));
    assert(field<Cell*>(scene,0x3808)-field<Cell*>(scene,0x3804)==static_cast<std::ptrdiff_t>(originalPoolA));
    assert(field<Cell*>(scene,0x3818)-field<Cell*>(scene,0x3814)==static_cast<std::ptrdiff_t>(originalPoolB));
    assert(std::memcmp(poolA,mapData+0x3640,originalPoolA*sizeof(Cell))==0);
    assert(std::memcmp(poolB,mapData+0x3664,originalPoolB*sizeof(Cell))==0);
    // A later respawn consumes the preserved, nonempty original camp pool,
    // even where initial placement borrowed an unused opposite-camp cell.
    for (unsigned i=0;i<count;++i) {
        const bool a=actors[i].team==beginData[0x16];
        const auto* start=field<Cell*>(scene,a?0x3804:0x3814);
        const auto* end=field<Cell*>(scene,a?0x3808:0x3818);
        assert(end>start);uint32_t seed=17+i;
        const Cell respawn=start[qqt_online_bun::random(seed)%unsigned(end-start)];
        bool real=false;for(auto* cell=start;cell!=end;++cell) real=real||qqt_online_bun::same(*cell,respawn);
        assert(real);
    }
}
}

int main(int argc,char** argv) {
    static_assert(sizeof(void*)==4,"Real x86 ABI required");
    assert(argc<=2);
    if (argc==2) compareOriginalRandom(argv[1]);
    gameplayAddressOverride=&addresses;
    field<unsigned char>(clientLayer(),0x56f04)=0;
    const unsigned vectors=number();assert(vectors>0&&vectors<10000);
    unsigned asym=0,controls=0;uint16_t firstLocal=0;
    unsigned char firstMap[sizeof(mapData)]={},firstBegin[sizeof(beginData)]={};
    for(unsigned index=0;index<vectors;++index) {
        const unsigned mapID=number(),seed=number(),count=number(),a=number(),b=number();
        const auto localID=uint16_t(number()),arbitratorID=uint16_t(number());
        assert(count>=2&&count<=8&&a>0&&a<=8&&b>0&&b<=8);
        std::memset(mapData,0xa5,sizeof(mapData));std::memset(beginData,0,sizeof(beginData));
        field<unsigned>(mapData,0x24)=3;field<unsigned>(mapData,0x363c)=a;field<unsigned>(mapData,0x3660)=b;
        field<unsigned>(mapData,0x36a8)=seed;field<unsigned>(beginData,4)=mapID;field<unsigned>(beginData,8)=seed;
        for(unsigned i=0;i<a+b;++i) {
            const unsigned row=number(),col=number();assert(row<=255&&col<=255);
            field<Cell>(mapData,i<a?0x3640+i*4:0x3664+(i-a)*4)={uint16_t(row),uint16_t(col)};
        }
        beginData[0x12]=uint8_t(count);
        for(unsigned i=0;i<count;++i) {
            const unsigned id=number(),team=number(),row=number(),col=number();
            field<uint16_t>(beginData,0x13+i*0x49)=uint16_t(id);beginData[0x15+i*0x49]=7;beginData[0x16+i*0x49]=uint8_t(team);
            expected[i]={uint16_t(row),uint16_t(col)};
        }
        field<uint16_t>(beginData,0x10)=arbitratorID;
        originalPoolA=a;originalPoolB=b;resetScene(localID);
        unsigned char oldMap[sizeof(mapData)],oldBegin[sizeof(beginData)];
        std::memcpy(oldMap,mapData,sizeof(mapData));std::memcpy(oldBegin,beginData,sizeof(beginData));
        qqt_online_bun::Layout teams;assert(qqt_online_bun::layout(beginData,teams));
        const unsigned freeBefore=nativeFreeCalls,teamBefore=nativeTeamCalls;
        const bool balanced=teams.countA==teams.countB;
        assert(practiceTeamSpawn(scene,nullptr,beginData,mapData)==unsigned(balanced));
        assert(std::memcmp(mapData,oldMap,sizeof(mapData))==0&&std::memcmp(beginData,oldBegin,sizeof(beginData))==0);
        if(!balanced) {
            ++asym;assert(nativeFreeCalls==freeBefore&&nativeTeamCalls==teamBefore);
            assert(field<uint16_t>(scene,0x396c)==0&&!field<void*>(scene,0x3828));
        } else {
            ++controls;assert(nativeTeamCalls==teamBefore+1&&nativeFreeCalls==freeBefore);validateActors();
            if(controls==1) {std::memcpy(firstMap,mapData,sizeof(mapData));std::memcpy(firstBegin,beginData,sizeof(beginData));firstLocal=localID;}
        }
    }
    assert(asym&&controls);
    for(unsigned fail:{1U,2U}) {
        std::memcpy(mapData,firstMap,sizeof(mapData));std::memcpy(beginData,firstBegin,sizeof(beginData));resetScene(firstLocal);
        const unsigned before=nativeFreeCalls,teamBefore=nativeTeamCalls;failureMode=fail;
        bool threw=false;unsigned char result=0;
        try {result=practiceTeamSpawn(scene,nullptr,beginData,mapData);} catch(int code) {assert(code==7);threw=true;}
        assert((fail==1&&result==0&&!threw)||(fail==2&&threw));
        assert(nativeFreeCalls==before&&nativeTeamCalls==teamBefore+1);
        assert(std::memcmp(mapData,firstMap,sizeof(mapData))==0&&std::memcmp(beginData,firstBegin,sizeof(beginData))==0);
    }
    failureMode=0;
    std::memcpy(mapData,firstMap,sizeof(mapData));std::memcpy(beginData,firstBegin,sizeof(beginData));
    originalPoolA=field<unsigned>(mapData,0x363c);originalPoolB=field<unsigned>(mapData,0x3660);
    qqt_online_bun::Plan viewerPlan;assert(qqt_online_bun::makePlan(beginData,mapData,viewerPlan));
    std::memcpy(expected,viewerPlan.cells,viewerPlan.count*sizeof(Cell));resetScene(30000);
    assert(practiceTeamSpawn(scene,nullptr,beginData,mapData)==1);
    validateActors();assert(!field<void*>(scene,0x3828));
    for (unsigned invalid=0;invalid<7;++invalid) {
        std::memcpy(mapData,firstMap,sizeof(mapData));std::memcpy(beginData,firstBegin,sizeof(beginData));resetScene(firstLocal);
        switch(invalid) {
        case 0:beginData[0x12]=9;break;
        case 1:field<uint16_t>(beginData,0x13+0x49)=field<uint16_t>(beginData,0x13);break;
        case 2:beginData[0x16+0x49]=beginData[0x16];break;
        case 3:field<unsigned>(mapData,0x363c)=0;break;
        case 4:field<unsigned>(mapData,0x3660)=9;break;
        case 5:field<uint16_t>(mapData,0x3640)=256;break;
        case 6:field<Cell>(mapData,0x3664)=field<Cell>(mapData,0x3640);break;
        }
        unsigned char badMap[sizeof(mapData)],badBegin[sizeof(beginData)];
        std::memcpy(badMap,mapData,sizeof(mapData));std::memcpy(badBegin,beginData,sizeof(beginData));
        const auto freeBefore=nativeFreeCalls,teamBefore=nativeTeamCalls;
        assert(practiceTeamSpawn(scene,nullptr,beginData,mapData)==0);
        assert(nativeFreeCalls==freeBefore&&nativeTeamCalls==teamBefore);
        assert(std::memcmp(mapData,badMap,sizeof(mapData))==0&&std::memcmp(beginData,badBegin,sizeof(beginData))==0);
    }
    std::memcpy(mapData,firstMap,sizeof(mapData));std::memcpy(beginData,firstBegin,sizeof(beginData));
    for(unsigned rule:{6U,7U,8U,13U}) {
        field<unsigned>(mapData,0x24)=rule;
        const unsigned before=nativeTeamCalls;
        assert(practiceTeamSpawn(scene,nullptr,beginData,mapData)==0x5a&&nativeTeamCalls==before+1);
    }
    std::printf("PASS x86 Bun: %u actual-resource Go vectors, %u unequal rejected before construction, %u balanced original-path controls; grid/root/registry/respawn models; map and begin unchanged; failure/exception no second constructor; other modes original\n",vectors,asym,controls);
}
