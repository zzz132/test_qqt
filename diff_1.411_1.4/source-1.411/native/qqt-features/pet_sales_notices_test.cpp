#include "adventure_notices.h"
#include "feature_commands.h"
#include <cassert>

int main() {
    unsigned char data[0x800]{};
    constexpr char record[]="QQT_PET_SALE|1000001|quote|28047|0123456789abcdef0123456789abcdef|20000|2|1800000000";
    uint16_t size=sizeof(record)-1;
    uint32_t identity=0x4000;
    std::memcpy(data+4,&size,2);
    std::memcpy(data+6,record,size);
    std::memcpy(data+0x40a,&identity,4);
    assert(QqtAdventureNotices::Capture(data));
    assert(QqtAdventureNotices::Pop()==record);
    assert(QqtAdventureNotices::Pop().empty());
    uint32_t source=1000001;
    std::memcpy(data+0x406,&source,4);
    assert(!QqtAdventureNotices::Capture(data));
    source=0; identity=0;
    std::memcpy(data+0x406,&source,4);
    std::memcpy(data+0x40a,&identity,4);
    assert(!QqtAdventureNotices::Capture(data));
    identity=0x4000; size=501;
    std::memcpy(data+0x40a,&identity,4);
    std::memcpy(data+4,&size,2);
    assert(!QqtAdventureNotices::Capture(data));
    assert(QqtFeatureCommands::Allowed("/qqt petsell quote 28047"));
    assert(QqtFeatureCommands::Allowed("/qqt petsell sell 28047 0123456789abcdef0123456789abcdef"));
    assert(!QqtFeatureCommands::Allowed("/qqt petsellx quote 28047"));
    assert(!QqtFeatureCommands::Allowed("/qqt petsell quote 28047\nhello"));
    assert(!QqtFeatureCommands::Allowed("hello /qqt petsell quote 28047"));
    assert(!QqtFeatureCommands::Allowed("/qqt say hello"));
}
