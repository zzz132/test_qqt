#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include "feline_pet_animation.h"
#include <cassert>
#include <initializer_list>
#include <cstdio>

int main() {
    using namespace QqtFelineAnimation;
    (void)&Install;
    static_assert(sizeof(void*)==4,"run the client ABI test as x86");
    unsigned char pet[0x80]={},sprite[0x80]={},stand[0x48]={},walk[0x48]={};
    Field<void*>(pet,0x20)=sprite;
    Field<void*>(sprite,0x44)=stand;Field<void*>(sprite,0x50)=walk;
    // Match retail objects: type/level remain zero; only the packed model is stored.
    for (unsigned model: {100u,126u,130u,131u,132u,133u,134u,135u,136u,137u,138u,139u}) {
        Field<std::uint32_t>(pet,0x10)=0x24000001u | (model<<8);
        Field<int>(stand,0x18)=177;Field<int>(walk,0x18)=133;
        Configure(pet);
        const bool owned=model>=131&&model<=138;
        assert(Field<int>(stand,0x18)==(owned?188:177));
        assert(Field<int>(walk,0x18)==(owned?150:133));
        assert(Duration(0x24000001u|(model<<8),2)==0);
    }
    CreateDirectoryA("config",nullptr);
    assert(WritePrivateProfileStringA("Pet33050","IdleMS","200",".\\config\\PetCfg.ini"));
    assert(WritePrivateProfileStringA("Pet33050","WalkMS","80",".\\config\\PetCfg.ini"));
    for(unsigned model: {40150u,40151u,40152u}) {
        assert(Duration(0x24000001u|(model<<8),1)==300);
        assert(Duration(0x24000001u|(model<<8),4)==120);
        assert(Duration(0x24000001u|(model<<8),2)==0);
    }
    assert(Duration(0x24000001u|(43000u<<8),1)==0);
    std::puts("downloaded species: native INI timings and all three growth stages passed");
    // No animation loaded yet: configuration is safe before lazy creation.
    Field<void*>(sprite,0x44)=nullptr;Field<void*>(sprite,0x50)=nullptr;Configure(pet);
    Field<void*>(pet,0x20)=nullptr;Configure(pet);Configure(nullptr);
    std::puts("feline timing: old species/egg retained; all 4 species and levels passed");
}
