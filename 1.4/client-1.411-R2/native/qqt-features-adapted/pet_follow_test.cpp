#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include "../qqt-features/pet_follow.h"
#include <cassert>
#include <cstdio>
#include <fstream>
#include <iterator>
#include <vector>

int main(int argc,char** argv) {
    constexpr size_t size=0x60000;
    auto* image=static_cast<unsigned char*>(VirtualAlloc(nullptr,size,MEM_COMMIT|MEM_RESERVE,PAGE_READWRITE));
    assert(image);
    for (const auto& patch : QqtPetFollow::patches)
        std::memcpy(image+patch.rva,patch.bytes,patch.length);
    std::vector<unsigned char> baseline(image,image+size);
    image[QqtPetFollow::patches[3].rva]^=1;
    const std::vector<unsigned char> conflicting(image,image+size);
    assert(!QqtPetFollow::Apply(image,size));
    assert(!std::memcmp(image,conflicting.data(),size));
    std::memcpy(image,baseline.data(),size);
    assert(!QqtPetFollow::Apply(image,0x51bdb));
    assert(!std::memcmp(image,baseline.data(),size));
    assert(QqtPetFollow::Apply(image,size));
    auto expected=baseline;
    for (const auto& patch : QqtPetFollow::patches)
        std::memcpy(expected.data()+patch.rva+patch.operand,&patch.replacement,patch.width);
    assert(!std::memcmp(image,expected.data(),size));
    assert(QqtPetFollow::Apply(image,size));
    assert(!std::memcmp(image,expected.data(),size));
    // Reject a mixed revision before applying any remaining operands.
    std::memcpy(image+QqtPetFollow::patches[0].rva,QqtPetFollow::patches[0].bytes,QqtPetFollow::patches[0].length);
    const std::vector<unsigned char> mixed(image,image+size);
    assert(!QqtPetFollow::Apply(image,size));
    assert(!std::memcmp(image,mixed.data(),size));
    VirtualFree(image,0,MEM_RELEASE);
    std::puts("pet follow: unknown/mixed/short images rejected; exact operands and repeat installation passed");
    if (argc!=3) return argc==1 ? 0 : 2;
    std::ifstream input(argv[1],std::ios::binary);
    std::vector<unsigned char> raw((std::istreambuf_iterator<char>(input)),{});
    assert(raw.size()>0x1000);
    const auto* dos=reinterpret_cast<const IMAGE_DOS_HEADER*>(raw.data());
    assert(dos->e_magic==IMAGE_DOS_SIGNATURE && dos->e_lfanew>0);
    const auto* nt=reinterpret_cast<const IMAGE_NT_HEADERS32*>(raw.data()+dos->e_lfanew);
    assert(nt->Signature==IMAGE_NT_SIGNATURE && nt->OptionalHeader.ImageBase==0x400000);
    const size_t mappedSize=nt->OptionalHeader.SizeOfImage;
    image=static_cast<unsigned char*>(VirtualAlloc(nullptr,mappedSize,MEM_COMMIT|MEM_RESERVE,PAGE_READWRITE));
    assert(image);
    std::memcpy(image,raw.data(),nt->OptionalHeader.SizeOfHeaders);
    const auto* section=IMAGE_FIRST_SECTION(nt);
    for (unsigned i=0;i<nt->FileHeader.NumberOfSections;++i) {
        assert(section[i].PointerToRawData+section[i].SizeOfRawData<=raw.size());
        assert(section[i].VirtualAddress+section[i].SizeOfRawData<=mappedSize);
        std::memcpy(image+section[i].VirtualAddress,raw.data()+section[i].PointerToRawData,section[i].SizeOfRawData);
    }
    assert(QqtPetFollow::Apply(image,mappedSize));
    assert(QqtPetFollow::Apply(image,mappedSize));
    std::ofstream output(argv[2],std::ios::binary);
    output.write(reinterpret_cast<char*>(image),mappedSize);
    assert(output.good());
    VirtualFree(image,0,MEM_RELEASE);
    std::puts("real Client.exe: checked pet operands applied to detached mapped image");
}
