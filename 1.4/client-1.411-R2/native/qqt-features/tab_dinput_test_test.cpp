#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include "tab_dinput_test.h"
#include "tab_sample_test.h"
#include <cstdio>
#include <cstring>
#include <map>
#include <string>
#include <vector>

struct Fixture {
    std::map<uintptr_t,std::vector<uint8_t>> blocks;
    mutable std::map<uintptr_t,unsigned> reads;
    bool restoreDuringRead=false;
    template<class T> bool operator()(uintptr_t p,T& out)const {
        const auto count=++reads[p];
        auto it=blocks.find(p);if(it==blocks.end()||it->second.size()!=sizeof(out))return false;
        std::memcpy(&out,it->second.data(),sizeof(out));
        if(restoreDuringRead && p==0x5c87e1 && count>1)out[0]=0x8b;
        return true;
    }
};
std::vector<uint8_t> hex(const char* text) {
    std::vector<uint8_t> bytes;
    for(size_t n=0;text[n];n+=2) {
        unsigned value=0;if(std::sscanf(text+n,"%2x",&value)!=1)return {};
        bytes.push_back(static_cast<uint8_t>(value));
    }
    return bytes;
}
Fixture sample() {
    // Independent byte fixtures extracted without executing the supplied DLL:
    // file arrays DC9FD/DCA0B/DC947/DC99D; each skips its 8-byte E array header.
    Fixture f;
    f.blocks[0x5c87e1]=hex("e95a80130090");
    f.blocks[0x60dd47]=hex("e9672b0f0090");
    f.blocks[0x700840]=hex("b9487280008b59048b9b344b000053c705c67a6000beb10f00c705c17a600090908d45e8bb71f0ffc705c67a6000bea50f00c705c17a6000744c8d458b1d4c7280008b834c260000e95a7fecff90");
    f.blocks[0x7008b3]=hex("8b88344b00003b88404b00000f8494d4f0ffb9487280008b59048b9b344b000053c705c67a6000beb10f00c705c17a600090908d45e83671f0ffc705c67a6000bea50f00c705c17a6000744c8d45a14c728000e94ed4f0ff");
    return f;
}
int main() {
    unsigned cases=0;
    const auto check=[&](bool ok,const char* message) {
        ++cases;if(!ok)std::fprintf(stderr,"FAIL %s\n",message);return ok;
    };
    const Fixture known=sample();
    if(!check(QqtTabDinputTest::InstalledWith(known),"exact supplied hook pair"))return 1;
    // Both original instructions plus residual data are normal after disabling.
    auto clean=sample();clean.blocks[0x5c87e1]=hex("8b834c260000");clean.blocks[0x60dd47]=hex("8b88344b0000");
    if(!check(!QqtTabDinputTest::InstalledWith(clean),"restored entry points"))return 1;
    for(auto address:{0x5c87e1u,0x60dd47u,0x700840u,0x7008b3u}) {
        auto missing=sample();missing.blocks.erase(address);
        if(!check(!QqtTabDinputTest::InstalledWith(missing),"unreadable/absent block"))return 1;
        for(size_t byte=0;byte<known.blocks.at(address).size();++byte) {
            auto altered=sample();altered.blocks[address][byte]^=1;
            if(!check(!QqtTabDinputTest::InstalledWith(altered),"any altered hook/body byte"))return 1;
        }
    }
    auto race=sample();race.restoreDuringRead=true;
    if(!check(!QqtTabDinputTest::InstalledWith(race),"restored while reading bodies"))return 1;
    QqtTabSampleTest::Bytes input;
    input.knownDinputWall=QqtTabDinputTest::InstalledWith(known);
    QqtTabSampleTest::Detector detector;
    if(!check(detector.Observe(input,77,2,100,true)==3,"known DLL reaches distinct signature 3"))return 2;
    if(!check(!detector.Observe(input,77,2,15099,true),"shared 15 second budget"))return 1;
    if(!check(detector.Observe(input,77,2,15100,true)==3,"retry after budget"))return 1;
    detector={};if(!check(!detector.Observe(input,77,2,100,false),"unsupported client"))return 1;
    detector={};if(!check(!detector.Observe(input,0,2,100,true),"no current stage"))return 1;
    detector={};if(!check(!detector.Observe(input,77,20000,100,true),"invalid participant"))return 1;
    input.knownDinputWall=false;detector={};
    for(unsigned i=0;i<100000;++i)if(detector.Observe(input,77,2,i*16,true))return 1;
    ++cases;
    std::printf("PASS %u DLL fingerprint/identity/rate cases; 100000 unchanged-code frames; no sample execution\n",cases);
}
