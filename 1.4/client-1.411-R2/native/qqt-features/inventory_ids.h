#pragma once
#include <windows.h>
#include <array>
#include <cstdint>
#include <cstring>
#if defined(_MSC_VER)
#include <intrin.h>
#endif

// ITEM_INFO carries a uint16 ID. Retail inventory and appearance paths
// sign-extend it before lookups, dropping authored IDs above 32767.
namespace QqtInventoryIDs {
struct Site { unsigned rva; std::array<unsigned char,8> bytes; unsigned length; };
// ActiveItemStatus first rejects a negative ITEM_INFO ID, then widens IDs
// into the DWORD wear/unwear request. All three loads must stay unsigned.
inline constexpr Site clientSites[]={
    {0x16b8eb,{0x0f,0xbf,0x8d,0xb8,0xcf,0xff,0xff},7},
    {0x16b9e7,{0x0f,0xbf,0x94,0x0d,0xa8,0xdb,0xff,0xff},8},
    {0x16bafa,{0x0f,0xbf,0x94,0x0d,0xa8,0xdb,0xff,0xff},8},
    // GetRoleItem: category lookup, resource lookup and returned worn ID.
    {0x16c5e3,{0x0f,0xbf,0x45,0xdc},4},
    {0x16c633,{0x0f,0xbf,0x45,0xdc},4},
    {0x16c654,{0x0f,0xbf,0x45,0xdc},4},
    // IsPlayerWearItem compares a positive argument with the same uint16.
    {0x16c791,{0x0f,0xbf,0x45,0xdc},4}
};
inline constexpr Site appearanceSites[]={
    // Waiting-room seat rebuild formats useCommItem with this item ID.
    {0x586f1,{0x0f,0xbf,0x04,0x0a,0x89,0x85,0x10,0x94},8},
    // Native actor assembly reads ITEM_INFO[0] for GetItemTypeName and
    // GetSubIDByItemID. Include the adjacent bytes in each signature.
    {0x47b6b7,{0x0f,0xbf,0x06,0x55,0x89,0x04,0x24,0xe8},8},
    {0x47e676,{0x0f,0xbf,0x06,0x9c,0x89,0x04,0x24,0xc6},8},
    {0x47f732,{0x0f,0xbf,0x06,0x8d,0xa4,0x24,0xfc,0xff},8},
    {0x4806bd,{0x0f,0xbf,0x06,0x8d,0xa4,0x24,0xfc,0xff},8},
    {0x480e5a,{0x0f,0xbf,0x06,0x8d,0xa4,0x24,0xfc,0xff},8},
    {0x48143a,{0x0f,0xbf,0x06,0x68,0x68,0x3a,0xe9,0x35},8},
    {0x48bde8,{0x0f,0xbf,0x06,0x51,0x89,0x04,0x24,0xc6},8},
};
// The generic clothing path forwards a widened ID through an obfuscated
// block. Repair its argument at the verified GetSubIDByItemID call.
inline constexpr Site appearanceSubCall={0x48cddd,{0xe8,0xd3,0x40,0xb8,0xff,0x8b,0x0c,0x24},8};
inline constexpr Site typeNameEntry={0x686b,{0xe9,0x60,0xd6,0x12,0x00},5};
inline constexpr Site subIDEntry={0x10eb5,{0xe9,0xc6,0x30,0x12,0x00},5};
inline constexpr unsigned adventureTypeNameReturn=0x486d42;
inline constexpr unsigned adventureSubIDReturn=0x47e9eb;
// Adventure's regular wearable assembly has its own protected sub-ID
// return path (observed for hair/mouth/cladorn/eye). Keep the older path.
inline constexpr unsigned adventureWearSubIDReturn=0x4925fe;
inline constexpr int adventureItemID(int id,uintptr_t caller,uintptr_t base,unsigned expectedReturn) {
    const bool wearableSub=expectedReturn==adventureSubIDReturn && caller==base+adventureWearSubIDReturn;
    return caller==base+expectedReturn || wearableSub ? static_cast<uint16_t>(id) : id;
}
inline constexpr Site shopSites[]={
    {0x5604,{0x0f,0xbf,0x00,0},3}, {0x5918,{0x0f,0xbf,0x3e,0},3},
    {0x59c9,{0x0f,0xbf,0x04,0x03},4}, {0x5b79,{0x0f,0xbf,0x07,0},3},
    {0x5b8c,{0x0f,0xbf,0x07,0},3}, {0x5c06,{0x0f,0xbf,0x04,0x0e},4},
    {0x5e8e,{0x0f,0xbf,0x04,0x03},4}, {0x5ecd,{0x0f,0xbf,0x0c,0x03},4},
    {0x5fda,{0x0f,0xbf,0x1f,0},3}, {0x605e,{0x0f,0xbf,0x1f,0},3},
    {0x60e0,{0x0f,0xbf,0x00,0},3}, {0x61c2,{0x0f,0xbf,0x00,0},3},
    {0x6255,{0x0f,0xbf,0x00,0},3}
};
inline constexpr Site sectionSites[]={
    {0x2a0d9,{0x0f,0xbf,0x1b,0},3},
    // Forge eligibility compares each owned uint16 ID with the INI catalog.
    {0x5e08,{0x0f,0xbf,0x04,0x06},4},
    // GetItemInfoFromSec: match the owned record, then classify its ID.
    {0x30346,{0x0f,0xbf,0x1a,0},3},
    {0x3036e,{0x0f,0xbf,0x07,0},3},
    {0x2fd78,{0x0f,0xbf,0x38,0},3},
    // Acknowledged inventory updates select the forge category and format
    // ui_addAvatar/ui_removeAvatar callbacks with the same uint16 ID.
    {0x4f9c,{0x0f,0xbf,0x06,0},3},
    {0x4fc7,{0x0f,0xbf,0x06,0},3},
    {0x4fed,{0x0f,0xbf,0x06,0},3},
    {0x5000,{0x0f,0xbf,0x06,0},3},
    {0x5026,{0x0f,0xbf,0x06,0},3},
    {0x503c,{0x0f,0xbf,0x06,0},3},
    {0x5062,{0x0f,0xbf,0x06,0},3},
    {0x50a2,{0x0f,0xbf,0x0e,0},3}
};
inline bool matches(unsigned char* base,const Site& site) {
    auto expected=site.bytes;
    const auto* code=base+site.rva;
    if(expected[0]==0x0f && expected[1]==0xbf && code[1]==0xb7)expected[1]=0xb7;
    return !std::memcmp(code,expected.data(),site.length);
}
inline bool apply(unsigned char* base,const Site& site) {
    auto* code=base+site.rva;
    if(code[1]==0xb7)return true;
    DWORD protect=0;
    if(!VirtualProtect(code,site.length,PAGE_EXECUTE_READWRITE,&protect))return false;
    code[1]=0xb7; // MOVZX word, same instruction length and register.
    DWORD ignored=0;VirtualProtect(code,site.length,protect,&ignored);
    FlushInstructionCache(GetCurrentProcess(),code,site.length);return true;
}
inline int __cdecl appearanceSubID(int id) {
    using Lookup=int (__cdecl*)(int);
    const auto base=reinterpret_cast<uintptr_t>(GetModuleHandleW(nullptr));
    return reinterpret_cast<Lookup>(base+subIDEntry.rva)(static_cast<uint16_t>(id));
}
// Adventure actor assembly reaches the lookup thunks from protected code.
// Convert its ITEM_INFO value at the two observed return addresses.
inline uintptr_t __cdecl adventureTypeName(int id,void* out) {
    using Lookup=uintptr_t (__cdecl*)(int,void*);
    const auto base=reinterpret_cast<uintptr_t>(GetModuleHandleW(nullptr));
#if defined(_MSC_VER)
    const auto caller=reinterpret_cast<uintptr_t>(_ReturnAddress());
#else
    const auto caller=reinterpret_cast<uintptr_t>(__builtin_return_address(0));
#endif
    return reinterpret_cast<Lookup>(base+0x133ed0)(adventureItemID(id,caller,base,adventureTypeNameReturn),out);
}
inline int __cdecl adventureSubID(int id) {
    using Lookup=int (__cdecl*)(int);
    const auto base=reinterpret_cast<uintptr_t>(GetModuleHandleW(nullptr));
#if defined(_MSC_VER)
    const auto caller=reinterpret_cast<uintptr_t>(_ReturnAddress());
#else
    const auto caller=reinterpret_cast<uintptr_t>(__builtin_return_address(0));
#endif
    return reinterpret_cast<Lookup>(base+0x133f80)(adventureItemID(id,caller,base,adventureSubIDReturn));
}
inline bool redirect(unsigned char* instruction,uintptr_t target) {
    DWORD protect=0;
    if(!VirtualProtect(instruction,5,PAGE_EXECUTE_READWRITE,&protect))return false;
    const auto displacement=static_cast<uint32_t>(target-reinterpret_cast<uintptr_t>(instruction+5));
    std::memcpy(instruction+1,&displacement,sizeof(displacement));
    DWORD ignored=0;
    VirtualProtect(instruction,5,protect,&ignored);
    FlushInstructionCache(GetCurrentProcess(),instruction,5);
    return true;
}
inline void installAppearance(unsigned char* client) {
    if(!matches(client,appearanceSubCall))return;
    for(const auto& site:appearanceSites)if(!matches(client,site))return;
    for(const auto& site:appearanceSites)if(!apply(client,site))return;
    redirect(client+appearanceSubCall.rva,reinterpret_cast<uintptr_t>(&appearanceSubID));
}
inline bool install() {
    auto* client=reinterpret_cast<unsigned char*>(GetModuleHandleW(nullptr));
    if(!client)return false;
    // A player can enter a room before the shop DLL has loaded. Scene
    // assembly has its own signatures and does not depend on the shop.
    installAppearance(client);
    if(matches(client,typeNameEntry))
        redirect(client+typeNameEntry.rva,reinterpret_cast<uintptr_t>(&adventureTypeName));
    if(matches(client,subIDEntry))
        redirect(client+subIDEntry.rva,reinterpret_cast<uintptr_t>(&adventureSubID));
    auto* shop=reinterpret_cast<unsigned char*>(GetModuleHandleW(L"QQTShop2ND.dll"));
    auto* section=reinterpret_cast<unsigned char*>(GetModuleHandleW(L"QQTSection.dll"));
    if(!shop || !section)return false;
    for(const auto& site:clientSites)if(!matches(client,site))return false;
    for(const auto& site:shopSites)if(!matches(shop,site))return false;
    for(const auto& site:sectionSites)if(!matches(section,site))return false;
    for(const auto& site:clientSites)if(!apply(client,site))return false;
    for(const auto& site:shopSites)if(!apply(shop,site))return false;
    for(const auto& site:sectionSites)if(!apply(section,site))return false;
    return true;
}
}
