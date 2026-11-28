// Self-owned fixture measurements; BCrypt signature/MAC execution only.
// This does not prove actual game module/profile or patch lifetimes.
#include "../candidate/native/qqt-features/memory_window_v2_native.h"
#include <cassert>
#include <iostream>
int main(){
 using namespace QqtMemoryWindowV2;
 const std::string catalog=R"CAT(QQT-MW2-CATALOG
2
aa22f2c34c673b9c13cd55d33f28d18c532500739528fa375e862749eecdc2d2
2650fd7cd0a40099bd89acafc0df6bacd8f9bf70f94232d49d22c806313329a0
0ae9e90911dd9d4936a764273d46fee520acd8b8
19ba843d76b2b23edbcf98606165ac9eca5610a3b6c56714b8fa9959420814ac
3333333333333333333333333333333333333333333333333333333333333333
1,1423136074,14041088,dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68
2,1380785114,528384,bf63b0c613b7da85bbbebddcf80fd7b34f3eb8d72aa74b3f57f028af3d970272
3,1,4096,2222222222222222222222222222222222222222222222222222222222222222
)CAT";
 CatalogTrustAnchor anchor;anchor.publicXY={0x6b,0x17,0xd1,0xf2,0xe1,0x2c,0x42,0x47,0xf8,0xbc,0xe6,0xe5,0x63,0xa4,0x40,0xf2,0x77,0x03,0x7d,0x81,0x2d,0xeb,0x33,0xa0,0xf4,0xa1,0x39,0x45,0xd8,0x98,0xc2,0x96,0x4f,0xe3,0x42,0xe2,0xfe,0x1a,0x7f,0x9b,0x8e,0xe7,0xeb,0x4a,0x7c,0x0f,0x9e,0x16,0x2b,0xce,0x33,0x57,0x6b,0x31,0x5e,0xce,0xcb,0xb6,0x40,0x68,0x37,0xbf,0x51,0xf5};
 std::array<unsigned char,64> signature{{0x91,0xae,0x51,0xf6,0x2a,0xd9,0xbe,0x15,0xc1,0x65,0xe7,0x74,0xc4,0x84,0x4a,0x8c,0x2d,0xb4,0xc9,0xaf,0xe3,0x90,0x54,0x65,0x5e,0xfa,0x2e,0x3f,0xc8,0x38,0x16,0x21,0x86,0xbc,0xf1,0x0f,0xf5,0x88,0x12,0xf5,0xca,0x68,0x51,0x33,0xd9,0x15,0xbd,0x33,0x95,0x0c,0x5e,0x3f,0x33,0x04,0x61,0x57,0xef,0x15,0xa5,0x81,0xdd,0xbb,0x39,0x44}};
 assert(CatalogSHA256(catalog,nullptr)=="874cfe05d0bb3572f8da09757b306d805c91a0ca7f71ebb8e6952dd52240bbc5");
 assert(VerifyCatalogSignature(catalog,signature,&anchor));
 assert(!VerifyCatalogSignature(catalog+"x",signature,&anchor));
 signature[0]^=1;assert(!VerifyCatalogSignature(catalog,signature,&anchor));signature[0]^=1;
 CatalogTrustAnchor unavailable;assert(!VerifyCatalogSignature(catalog,signature,&unavailable));
 Catalog parsed;assert(ParseCatalog(catalog,parsed));assert(!ParseCatalog(catalog+"\n",parsed));
 std::array<unsigned char,32> key{{0x00,0x01,0x02,0x03,0x04,0x05,0x06,0x07,0x08,0x09,0x0a,0x0b,0x0c,0x0d,0x0e,0x0f,0x10,0x11,0x12,0x13,0x14,0x15,0x16,0x17,0x18,0x19,0x1a,0x1b,0x1c,0x1d,0x1e,0x1f}};
 std::array<unsigned char,16> identity{{0x11,0x12,0x13,0x14,0x15,0x16,0x17,0x18,0x19,0x1a,0x1b,0x1c,0x1d,0x1e,0x1f,0x20}};
 assert(CommandMAC(key,identity,"memorywindow v2 ready aa22f2c34c673b9c13cd55d33f28d18c532500739528fa375e862749eecdc2d2 2650fd7cd0a40099bd89acafc0df6bacd8f9bf70f94232d49d22c806313329a0 cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa 4294967295 4294967295 4294967295")=="e6da09b87e01ddcb603fdfc9f3adddb4d4f057bb1afb1236c57b13d29721544c");
 assert(CommandMAC(key,identity,"memorywindow v2 report bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb 4294967295 4294967295 4294967295 4294967295 ok 1ffff 751032c0744e0f84ba0200007e040f844701000032c06a032b8130010000be3412000074300f84940000000f84200200007e066a018bcfff501c")=="5caa1d834c9f1fd226cc786a1f593939127699db3ac0df9e0f8d3dbbf958c704");
 assert(CommandMAC(key,identity,"memorywindow v2 report bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb 1 0 0 1 profile_unverified 00000 00000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000")=="c34b669726ab83611aa0304de80a5630dc04ae91f19d1fcb97633432de0b843a");
 assert(NoticeMAC(key,identity,"QQT_MW2|4294967295|READY|bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb|4294967295|4294967295|aa22f2c34c673b9c13cd55d33f28d18c532500739528fa375e862749eecdc2d2|2650fd7cd0a40099bd89acafc0df6bacd8f9bf70f94232d49d22c806313329a0|cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc|aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa|65535")=="97f642ccd502d6c08cc3f91ffa372c13c70b0cdfe335fe15b9f36d6a36f5be52");
 assert(NoticeMAC(key,identity,"QQT_MW2|1|ACK|bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb|1|monitor_recorded|dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd")=="9bca7fc42209e795c91387662d6be9e75996c1a50c5ccac27740bb044b31121e");
 assert(NoticeMAC(key,identity,"QQT_MW2|1|ACK|bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb|2|monitor_health|eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee")=="ce494b75e6f00864edf99f93eaa3d928372277d8781a2a768e8bff7d7d831733");
 std::cout<<"BCrypt fixture signature and v2 MAC vectors checked; real game/profile still OPEN\n";
}
