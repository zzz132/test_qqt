#include "adventure_notices.h"
#include "feature_commands.h"
#include <cassert>
#include <cstdio>

int main() {
    assert(QqtFeatureCommands::Allowed("/qqt room-previews sync 1 1,2,3,4,5,6,7,8"));
    assert(!QqtFeatureCommands::Allowed("/qqt room-previews-extra sync 1 1"));
    assert(!QqtFeatureCommands::Allowed("/qqt room-previews sync 1 1\n"));
    unsigned char data[0x800]{};
    constexpr char record[]="QQT_ROOM_PREVIEW|1|1000001|1|1|1623|9|100|2";
    uint16_t size=sizeof(record)-1;
    uint32_t source=0,identity=0x4000;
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
    std::puts("PASS room preview: dedicated command, authenticated server source/identity, size, queue");
}
