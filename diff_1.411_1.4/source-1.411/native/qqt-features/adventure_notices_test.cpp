#include "adventure_notices.h"
#include <cassert>

static void IntegrityControlsNeverReachChat() {
    auto& monitor=QqtIntegrity15::Instance();
    std::array<unsigned char,16> identity{};
    std::array<unsigned char,32> key{};
    identity.fill(1);key.fill(2);
    assert(monitor.SetSession(1000001,identity.data(),identity.size(),key.data(),key.size()));
    const auto capture=[](const std::string& text,uint32_t source=0,uint32_t flag=0x4000) {
        unsigned char record[0x800]{};const uint16_t size=uint16_t(text.size());
        std::memcpy(record+4,&size,2);std::memcpy(record+6,text.data(),size);
        std::memcpy(record+0x406,&source,4);std::memcpy(record+0x40a,&flag,4);
        return QqtAdventureNotices::Capture(record);
    };
    // Late, malformed and invalid-MAC controls remain private even when the
    // monitor cannot accept them. They must never enter the Python UI queue.
    for(const auto& prefix:{"QQT_I15|","QQT_MW1|","QQT_MW2|"}) {
        const auto text=std::string(prefix)+"1000001|SCOPE|late-or-invalid-control";
        assert(capture(text));assert(QqtAdventureNotices::Pop().empty());
        assert(!capture(text,1000001));assert(!capture(text,0,0));
        assert(monitor.HasSession());
    }
    // An authenticated control must still execute its native handler; hiding
    // a string without routing it would leave the handshake/session broken.
    const std::string content="QQT_I15|1000001|REVOKED|logout";
    assert(capture(content+"|"+QqtIntegrity15::NoticeMAC(key,identity,content)));
    assert(!monitor.HasSession());assert(QqtAdventureNotices::Pop().empty());
}

static int ordinaryChats=0;
static int __stdcall OriginalChat(void*,const unsigned char*){++ordinaryChats;return 17;}
static void PrivateControlsAndReadiness() {
 QqtAdventureNotices::BindReceiver();
 assert(QqtFeatureCommands::receiveReady==&QqtAdventureNotices::Install);
 const auto ready=QqtFeatureCommands::receiveReady;
 QqtFeatureCommands::receiveReady=nullptr;
 assert(!QqtFeatureCommands::Send(0,"/qqt adventure-icons ready"));
 QqtFeatureCommands::receiveReady=+[](){return false;};
 assert(!QqtFeatureCommands::Send(0,"/qqt adventure-icons ready"));
 QqtFeatureCommands::receiveReady=ready;
 QqtAdventureNotices::original=&OriginalChat;
 for(const auto* prefix:{"QQT_I15|","QQT_MW1|","QQT_MW2|"}) {
  for(uint16_t size:{uint16_t(8),uint16_t(500),uint16_t(1023),uint16_t(65535)}) {
   unsigned char data[0x800]{};uint32_t identity=0x4000;
   std::memcpy(data+4,&size,2);std::memcpy(data+6,prefix,8);std::memcpy(data+0x40a,&identity,4);
   assert(QqtAdventureNotices::Receive(nullptr,data)==0);assert(ordinaryChats==0);
  }
 }
 unsigned char chat[0x800]{};uint16_t size=8;uint32_t source=1000001,identity=0x4000;
 std::memcpy(chat+4,&size,2);std::memcpy(chat+6,"QQT_I15|",8);std::memcpy(chat+0x406,&source,4);std::memcpy(chat+0x40a,&identity,4);
 assert(QqtAdventureNotices::Receive(nullptr,chat)==17);assert(ordinaryChats==1);
}
static void ServerInventoryPatch() {
 auto* section=static_cast<unsigned char*>(VirtualAlloc(nullptr,0x30000,MEM_COMMIT|MEM_RESERVE,PAGE_READWRITE));assert(section);
 QqtMemoryPatchObservationV2::ObserveAllocation(section,0x30000);
 auto* target=section+QqtServerInventory::responseRVA;
 assert(!QqtServerInventory::Install(section)); // unknown version: no writes
 std::memcpy(target,QqtServerInventory::original,sizeof(QqtServerInventory::original));
 std::memcpy(section+QqtInventoryUpdates::callRVA,QqtInventoryUpdates::callOriginal,sizeof(QqtInventoryUpdates::callOriginal));
 std::memcpy(section+QqtInventoryUpdates::limitRVA,QqtInventoryUpdates::limitOriginal,sizeof(QqtInventoryUpdates::limitOriginal));
 std::memcpy(section+QqtInventoryUpdates::updateRVA,QqtInventoryUpdates::updateOriginal,sizeof(QqtInventoryUpdates::updateOriginal));
 assert(QqtServerInventory::Install(section));assert(QqtServerInventory::Ready(section));
 assert(QqtServerInventory::Install(section));
 assert(!std::memcmp(target,QqtServerInventory::patched,sizeof(QqtServerInventory::patched)));
 assert(QqtMemoryPatchObservationV2::ObservedVirtualFree(section,0,MEM_RELEASE));
}
int main() {
    PrivateControlsAndReadiness();ServerInventoryPatch();
    IntegrityControlsNeverReachChat();
    {
        unsigned char receipt[0x800]{};
        const char* text="QQT_INVENTORY|1000001|0123456789abcdef|ok|1|3|1000|1000";
        const auto length=uint16_t(std::strlen(text));uint32_t flag=0x4000,source=0;
        std::memcpy(receipt+4,&length,2);std::memcpy(receipt+6,text,length);
        std::memcpy(receipt+0x40a,&flag,4);
        assert(QqtAdventureNotices::Capture(receipt));assert(QqtAdventureNotices::Pop()==text);
        source=1000001;std::memcpy(receipt+0x406,&source,4);
        assert(!QqtAdventureNotices::Capture(receipt));assert(QqtAdventureNotices::Pop().empty());
        source=0;flag=0;std::memcpy(receipt+0x406,&source,4);std::memcpy(receipt+0x40a,&flag,4);
        assert(!QqtAdventureNotices::Capture(receipt));
    }
    unsigned char data[0x800]{};
    constexpr char completion[]="QQT_ROOM_PET|1000001|73|6|501|27001|0";
    uint16_t completionSize=sizeof(completion)-1;uint32_t completionIdentity=0x4000;
    std::memcpy(data+4,&completionSize,2);std::memcpy(data+6,completion,completionSize);
    std::memcpy(data+0x40a,&completionIdentity,4);
    assert(QqtAdventureNotices::Capture(data));assert(QqtAdventureNotices::Pop()==completion);
    uint32_t fakeSource=1000001;std::memcpy(data+0x406,&fakeSource,4);
    assert(!QqtAdventureNotices::Capture(data));
    std::memset(data,0,sizeof(data));
    constexpr char pet[]="QQT_ROOM_PET_APPEARANCE|1|3|1000001|1|157|25914|7";
    uint16_t petSize=sizeof(pet)-1; uint32_t petIdentity=0x4000,petSource=0;
    std::memcpy(data+4,&petSize,2);std::memcpy(data+6,pet,petSize);std::memcpy(data+0x40a,&petIdentity,4);
    assert(QqtAdventureNotices::Capture(data));assert(QqtAdventureNotices::Pop()==pet);
    petSource=1000001;std::memcpy(data+0x406,&petSource,4);
    assert(!QqtAdventureNotices::Capture(data));
    petSource=0;std::memcpy(data+0x406,&petSource,4);
    constexpr char batch[]="QQT_COMBINE|1000001|00000000000000000000000000000001|ok|20003|10";
    uint16_t batchSize=sizeof(batch)-1;
    uint32_t batchIdentity=0x4000;
    std::memcpy(data+4,&batchSize,2); std::memcpy(data+6,batch,batchSize);
    std::memcpy(data+0x40a,&batchIdentity,4);
    assert(QqtAdventureNotices::Capture(data));
    assert(QqtAdventureNotices::Pop()==batch);
    uint32_t batchSource=1000002;
    std::memcpy(data+0x406,&batchSource,4);
    assert(!QqtAdventureNotices::Capture(data));
    batchSource=0; std::memcpy(data+0x406,&batchSource,4);
    batchIdentity=0; std::memcpy(data+0x40a,&batchIdentity,4);
    assert(!QqtAdventureNotices::Capture(data));
    constexpr char record[] = "QQT_ADVENTURE_TODAY|1|20261004|3|1791090000|1791129600";
    uint16_t size=sizeof(record)-1;
    uint32_t identity=0x4000;
    std::memcpy(data+4,&size,2);
    std::memcpy(data+6,record,size);
    std::memcpy(data+0x40a,&identity,4);
    assert(QqtAdventureNotices::Capture(data));
    assert(QqtAdventureNotices::Pop()==record);
    assert(QqtAdventureNotices::Pop().empty());
    // Codex uses the same reserved source/identity gate as courage records.
    constexpr char codex[]="QQT_PET_CODEX|codex-fixture-state";
    size=sizeof(codex)-1;
    std::memcpy(data+4,&size,2);
    std::memcpy(data+6,codex,size);
    assert(QqtAdventureNotices::Capture(data));
    assert(QqtAdventureNotices::Pop()==codex);
    uint32_t forged=1000001;
    std::memcpy(data+0x406,&forged,4);
    assert(!QqtAdventureNotices::Capture(data));
    forged=0;std::memcpy(data+0x406,&forged,4);
    std::memcpy(data+0x40a,&forged,4);
    assert(!QqtAdventureNotices::Capture(data));
    std::memcpy(data+0x40a,&identity,4);
    size=sizeof(record)-1;
    std::memcpy(data+4,&size,2);
    std::memcpy(data+6,record,size);
    uint32_t source=123;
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
    assert(!QqtAdventureNotices::Capture(nullptr));
    size=sizeof(record)-1;
    std::memcpy(data+4,&size,2);
    data[6]='X';
    assert(!QqtAdventureNotices::Capture(data));
    data[6]='Q';
    for (int i=0;i<140;i++) assert(QqtAdventureNotices::Capture(data));
    for (int i=0;i<128;i++) assert(QqtAdventureNotices::Pop()==record);
    assert(QqtAdventureNotices::Pop().empty());
}
