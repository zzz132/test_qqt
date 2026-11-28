#include "adventure_notices.h"
#include "feature_commands.h"
#include <cassert>
#include <cstdio>

int main() {
    assert(QqtFeatureCommands::Allowed("/qqt today-competitive sync 1"));
    assert(!QqtFeatureCommands::Allowed("/qqt today-competitive-extra sync 1"));
    assert(!QqtFeatureCommands::Allowed("/qqt today-competitive sync 1\n"));
    assert(!QqtFeatureCommands::Allowed("ordinary chat"));
    unsigned char data[0x800]{};
    constexpr char record[]="QQT_COMPETITIVE_TODAY|9|1000001|7|8|30";
    uint16_t size=sizeof(record)-1;
    uint32_t identity=0x4000,source=0;
    std::memcpy(data+4,&size,2);std::memcpy(data+6,record,size);
    std::memcpy(data+0x406,&source,4);std::memcpy(data+0x40a,&identity,4);
    assert(QqtAdventureNotices::Capture(data));
    assert(QqtAdventureNotices::Pop()==record);
    source=1000001;std::memcpy(data+0x406,&source,4);
    assert(!QqtAdventureNotices::Capture(data));
    source=0;identity=0;std::memcpy(data+0x406,&source,4);std::memcpy(data+0x40a,&identity,4);
    assert(!QqtAdventureNotices::Capture(data));
    identity=0x4000;size=501;std::memcpy(data+0x40a,&identity,4);std::memcpy(data+4,&size,2);
    assert(!QqtAdventureNotices::Capture(data));
    assert(QqtAdventureNotices::Pop().empty());
    std::puts("PASS today competitive: command boundary, private server source, identity, length, queue");
}
