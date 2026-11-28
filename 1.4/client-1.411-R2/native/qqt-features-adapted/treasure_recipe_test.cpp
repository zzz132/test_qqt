#include <array>
#include <cassert>
#include <cstdio>
#include <fstream>
#include <iterator>
#include <vector>
#include "practice_rules.h"

static void u32(unsigned char* p,uint32_t v) { std::memcpy(p,&v,4); }
static void u16(unsigned char* p,uint16_t v) { std::memcpy(p,&v,2); }
int main(int argc,char** argv) {
    std::array<unsigned char,182> raw{};
    std::memcpy(raw.data(),"QPR1",4);u32(raw.data()+4,1);u32(raw.data()+8,1112);
    u32(raw.data()+12,5);u32(raw.data()+16,123);std::memset(raw.data()+20,'A',32);
    std::memcpy(raw.data()+84,"treasure12_8.map",16);u16(raw.data()+148,2);
    u32(raw.data()+152,1);u16(raw.data()+156,1);u32(raw.data()+158,150);u16(raw.data()+162,8);
    std::memcpy(raw.data()+164,"QPD1",4);u16(raw.data()+168,2);
    u32(raw.data()+170,3);u16(raw.data()+174,12);u32(raw.data()+176,101);u16(raw.data()+180,6);
    qqt_practice::Recipe recipe;
    assert(qqt_practice::parseRecipe(raw.data(),unsigned(raw.size()),1112,recipe));
    assert(recipe.count==2 && recipe.pendingCount==2);
    std::array<unsigned char,qqt_practice::beginSize> begin{};
    begin[qqt_practice::playerCount]=1;u32(begin.data()+4,1112);
    for(unsigned n=0;n<2;++n) {
        assert(qqt_practice::applyRecipe(begin.data(),recipe));
        assert(begin[qqt_practice::sceneCount]==2 && begin[0x25b]==2);
        assert(!std::memcmp(begin.data()+qqt_practice::scenes,raw.data()+152,12));
        assert(!std::memcmp(begin.data()+0x25c,raw.data()+170,12));
    }
    auto bad=raw;u32(bad.data()+176,3);assert(!qqt_practice::parseRecipe(bad.data(),unsigned(bad.size()),1112,recipe));
    bad=raw;u32(bad.data()+176,150);assert(!qqt_practice::parseRecipe(bad.data(),unsigned(bad.size()),1112,recipe));
    bad=raw;u16(bad.data()+174,59);assert(!qqt_practice::parseRecipe(bad.data(),unsigned(bad.size()),1112,recipe));
    bad=raw;u16(bad.data()+168,33);assert(!qqt_practice::parseRecipe(bad.data(),unsigned(bad.size()),1112,recipe));
    bad=raw;bad[164]='X';assert(!qqt_practice::parseRecipe(bad.data(),unsigned(bad.size()),1112,recipe));
    assert(!qqt_practice::parseRecipe(raw.data(),unsigned(raw.size()-1),1112,recipe));
    assert(!qqt_practice::parseRecipe(raw.data(),164,1112,recipe));
    assert(recipe.pendingCount==2 && qqt_practice::read16(recipe.pending+4)==12);
    bad=raw;u16(bad.data()+174,58);assert(qqt_practice::parseRecipe(bad.data(),unsigned(bad.size()),1112,recipe));
    std::puts("PASS treasure recipe: exact hidden/reserve application, idempotency, malformed/truncated/duplicate/objective reserve rejection, 64-item boundary");
    for(int i=1;i<argc;++i) {
        std::ifstream file(argv[i],std::ios::binary);
        std::vector<unsigned char> bytes((std::istreambuf_iterator<char>(file)),std::istreambuf_iterator<char>());
        assert(bytes.size()>=152);
        const auto map=qqt_practice::read32(bytes.data()+8);
        assert(qqt_practice::parseRecipe(bytes.data(),unsigned(bytes.size()),map,recipe));
        begin.fill(0);begin[qqt_practice::playerCount]=1;u32(begin.data()+4,map);
        assert(qqt_practice::applyRecipe(begin.data(),recipe));
        assert(begin[qqt_practice::sceneCount]==recipe.count && begin[0x25b]==recipe.pendingCount);
        assert(!std::memcmp(begin.data()+qqt_practice::scenes,recipe.items,recipe.count*6));
        assert(!std::memcmp(begin.data()+0x25c,recipe.pending,recipe.pendingCount*6));
        std::printf("PASS actual helper recipe map %u: hidden kinds=%u, reserve kinds=%u\n",map,recipe.count,recipe.pendingCount);
    }
}
