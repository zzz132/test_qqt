#include "inventory_ids.h"
#include <cassert>
#include <cstdint>
#include <cstdio>

int main() {
    constexpr uint16_t ids[]={0,451,32767,32768,32990,34001,34002,34003,34004,34005,34006,34007,34010,34011,34012,34013,65535};
    auto* code=static_cast<unsigned char*>(VirtualAlloc(nullptr,4096,MEM_COMMIT|MEM_RESERVE,PAGE_EXECUTE_READWRITE));
    assert(code);
    // The retail signed ITEM_INFO load, executed with the real x86 ABI.
    const unsigned char original[]={0x8b,0x44,0x24,0x04,0x0f,0xbf,0x00,0xc3};
    std::memcpy(code,original,sizeof(original));
    using Lookup=int (__cdecl*)(const uint16_t*);
    auto lookup=reinterpret_cast<Lookup>(code);
    uint16_t high=32990,low=451;
    assert(lookup(&high)==-32546 && lookup(&low)==451);
    QqtInventoryIDs::Site site{4,{0x0f,0xbf,0x00,0},3};
    assert(QqtInventoryIDs::matches(code,site));
    assert(QqtInventoryIDs::apply(code,site));
    for(uint16_t id:ids)
        assert(lookup(&id)==id);
    assert(QqtInventoryIDs::matches(code,site) && QqtInventoryIDs::apply(code,site));
    code[6]=0x01;
    assert(!QqtInventoryIDs::matches(code,site));
    // Check all bytes of the real stack-relative wear guard and both DWORD
    // serializers; a matching opcode alone must not authorize a patch.
    for(const auto& wear:QqtInventoryIDs::clientSites) {
        QqtInventoryIDs::Site local=wear;
        local.rva=32;
        std::memcpy(code+local.rva,wear.bytes.data(),wear.length);
        assert(QqtInventoryIDs::matches(code,local));
        assert(QqtInventoryIDs::apply(code,local));
        assert(code[local.rva+1]==0xb7 && QqtInventoryIDs::matches(code,local));
        code[local.rva+local.length-1]^=1;
        assert(!QqtInventoryIDs::matches(code,local));

        // Execute the exact retail stack-relative instruction, including the
        // SIB-addressed DWORD serializers. ECX is the zero record offset.
        const unsigned char prologue[]={0x55,0x8b,0x6c,0x24,0x08,0x31,0xc9};
        std::memcpy(code,prologue,sizeof(prologue));
        local.rva=sizeof(prologue);
        std::memcpy(code+local.rva,wear.bytes.data(),wear.length);
        const unsigned char tail[]={0x8b,static_cast<unsigned char>(wear.length==4?0xc0:wear.length==7?0xc1:0xc2),0x5d,0xc3};
        std::memcpy(code+local.rva+wear.length,tail,sizeof(tail));
        using WearLoad=int (__cdecl*)(uintptr_t);
        auto wearLoad=reinterpret_cast<WearLoad>(code);
        const uintptr_t displacement=wear.length==4?0x24:wear.length==7?0x3048:0x2458;
        assert(wearLoad(reinterpret_cast<uintptr_t>(&high)+displacement)==-32546);
        assert(QqtInventoryIDs::apply(code,local));
        for(uint16_t id:ids)
            assert(wearLoad(reinterpret_cast<uintptr_t>(&id)+displacement)==id);
    }
    for(const auto& entry:QqtInventoryIDs::appearanceSites) {
        auto local=entry;local.rva=64;
        std::memcpy(code+64,entry.bytes.data(),entry.length);
        assert(QqtInventoryIDs::matches(code,local));
        code[64+entry.length-1]^=1;
        assert(!QqtInventoryIDs::matches(code,local));

        // EDX+ECX is the room record address; ESI is the match record.
        const unsigned char setup[]={0x56,0x8b,0x54,0x24,0x08,0x89,0xd6,0x31,0xc9};
        std::memcpy(code,setup,sizeof(setup));
        const unsigned length=entry.bytes[2]==0x04?4:3;
        std::memcpy(code+sizeof(setup),entry.bytes.data(),length);
        code[sizeof(setup)+length]=0x5e;
        code[sizeof(setup)+length+1]=0xc3;
        assert(lookup(&high)==-32546 && lookup(&low)==451);
        local.rva=sizeof(setup);local.length=length;
        assert(QqtInventoryIDs::matches(code,local) && QqtInventoryIDs::apply(code,local));
        for(uint16_t id:ids)
            assert(lookup(&id)==id);
    }
    auto subCall=QqtInventoryIDs::appearanceSubCall;
    subCall.rva=64;
    std::memcpy(code+64,subCall.bytes.data(),subCall.length);
    assert(QqtInventoryIDs::matches(code,subCall));
    code[65]=0xb7;
    assert(!QqtInventoryIDs::matches(code,subCall));
    constexpr uintptr_t clientBase=0x400000;
    // Real adventure equipment assembly observed at Client+0x4925fe:
    // category lookup succeeds, but every resource lookup still gets a
    // sign-extended ITEM_INFO ID. Preserve this separate return path.
    for(uint16_t id:ids) {
        const int signedID=id<32768 ? id : int(id)-65536;
        assert(QqtInventoryIDs::adventureItemID(signedID,clientBase+0x4925fe,clientBase,
                   QqtInventoryIDs::adventureSubIDReturn)==id);
        assert(QqtInventoryIDs::adventureItemID(signedID,clientBase+0x4925ff,clientBase,
                   QqtInventoryIDs::adventureSubIDReturn)==signedID);
        assert(QqtInventoryIDs::adventureItemID(signedID,clientBase+0x4925fe,clientBase,
                   QqtInventoryIDs::adventureTypeNameReturn)==signedID);
    }
    for(const auto site:{QqtInventoryIDs::adventureTypeNameReturn,QqtInventoryIDs::adventureSubIDReturn}) {
        for(uint16_t id:ids) {
            const int signedID=id<32768 ? id : int(id)-65536;
            assert(QqtInventoryIDs::adventureItemID(signedID,clientBase+site,clientBase,site)==id);
            assert(QqtInventoryIDs::adventureItemID(signedID,clientBase+site+1,clientBase,site)==signedID);
        }
    }
    // Execute the forge filter's exact SIB-addressed ID load. ESI is the
    // record offset; preserve this callee-saved register around the fixture.
    const unsigned char forgeLoad[]={0x56,0x8b,0x44,0x24,0x08,0x31,0xf6,
                                    0x0f,0xbf,0x04,0x06,0x5e,0xc3};
    std::memcpy(code,forgeLoad,sizeof(forgeLoad));
    assert(lookup(&high)==-32546);
    QqtInventoryIDs::Site forge=QqtInventoryIDs::sectionSites[1];
    forge.rva=7;
    assert(QqtInventoryIDs::matches(code,forge));
    assert(QqtInventoryIDs::apply(code,forge));
    for(uint16_t id:ids)
        assert(lookup(&id)==id);
    auto checkInventoryLoad=[&](const QqtInventoryIDs::Site& entry) {
        auto local=entry;local.rva=64;
        std::memcpy(code+64,entry.bytes.data(),entry.length);
        assert(QqtInventoryIDs::matches(code,local) && QqtInventoryIDs::apply(code,local));
        code[64+entry.length-1]^=1;
        assert(!QqtInventoryIDs::matches(code,local));
        // The Section's only SIB load is the forge filter executed above.
        if(&entry==&QqtInventoryIDs::sectionSites[1])return;
        const unsigned char setup[]={0x53,0x56,0x57,0x8b,0x44,0x24,0x10,
            0x89,0xc3,0x89,0xc1,0x89,0xc2,0x89,0xc6,0x89,0xc7};
        std::memcpy(code,setup,sizeof(setup));
        local.rva=sizeof(setup);
        // The shop's SIB loads index a base pointer held in EBX or ESI.
        if(entry.length==4) {
            const unsigned char sib[]={0x31,0xc0,0x31,0xc9};
            std::memcpy(code+local.rva,sib,sizeof(sib));
            local.rva+=sizeof(sib);
        }
        std::memcpy(code+local.rva,entry.bytes.data(),entry.length);
        const unsigned char resultReg=(entry.bytes[2]>>3)&7;
        const unsigned char done[]={0x8b,static_cast<unsigned char>(0xc0|resultReg),0x5f,0x5e,0x5b,0xc3};
        std::memcpy(code+local.rva+entry.length,done,sizeof(done));
        assert(lookup(&high)==-32546);
        assert(QqtInventoryIDs::apply(code,local));
        for(uint16_t id:ids)
            assert(lookup(&id)==id);
    };
    for(const auto& entry:QqtInventoryIDs::sectionSites)checkInventoryLoad(entry);
    for(const auto& entry:QqtInventoryIDs::shopSites)checkInventoryLoad(entry);
    VirtualFree(code,0,MEM_RELEASE);
    std::puts("PASS: real x86 inventory lookup preserves every uint16 ID; unknown instruction rejected");
}
