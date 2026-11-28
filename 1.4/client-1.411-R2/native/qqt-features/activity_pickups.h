#pragma once
#include <windows.h>
#include <algorithm>
#include <array>
#include <cstdint>
#include <cstdio>
#include <cstring>
#include <deque>
#include <string>
#include <vector>
#include "pickup_diagnostics.h"

// Event materials use server-authorized batches; they never enter the retail
// recyclable inventory or the initial-wall-overflow quota.
namespace qqt_activity_pickups {
inline constexpr uint32_t adventureCoinID=34991;
inline constexpr uint32_t adventureGoldCoinID=34992;
inline bool adventureCoin(uint32_t id) {
    return id==adventureCoinID||id==adventureGoldCoinID;
}
inline uint32_t adventureCoinVisual(uint32_t id) {
    return id==adventureGoldCoinID?83:82;
}
template<class T> inline T read(const void* p, unsigned offset) {
    T v{}; std::memcpy(&v,static_cast<const unsigned char*>(p)+offset,sizeof(v)); return v;
}
struct Item { uint32_t id=0; uint8_t row=0,col=0; };
inline unsigned dropPriority(const Item& item) {
    if(item.id==34990||(item.id>=28001&&item.id<=28086))return 0;
    return adventureCoin(item.id)?1:2;
}
struct Batch {
    uint32_t game=0,time=0; DWORD received=0;
    bool consumed=false,started=false,ground=false,shortFlight=false;
    std::vector<Item> items;
    std::array<uint8_t,32> reports{};
    std::array<DWORD,32> lastReport{};
};
inline bool (*carrierReservation)(uint32_t,unsigned,unsigned)=nullptr;
inline bool carrierReserved(uint32_t game,unsigned row,unsigned col) {return carrierReservation&&carrierReservation(game,row,col);}
inline SRWLOCK lock=SRWLOCK_INIT;
inline std::deque<Batch> batches;
inline unsigned batchNotices=0,batchDispatches=0,preservedDuringClear=0;
inline bool materialsLoaded=false;
inline std::array<bool,1000> dynamicMaterials{};
inline bool number(const std::string& text,uint32_t& out,uint32_t max=0xffffffffU) {
    if(text.empty()||text.size()>10) return false;
    uint64_t v=0;
    for(char c:text) { if(c<'0'||c>'9') return false; v=v*10+unsigned(c-'0'); if(v>max)return false; }
    out=uint32_t(v); return true;
}
inline std::vector<std::string> split(const std::string& text,char separator) {
    std::vector<std::string> out; size_t first=0;
    for(size_t p=0;p<=text.size();++p) if(p==text.size()||text[p]==separator) {
        out.push_back(text.substr(first,p-first));first=p+1;
    }
    return out;
}
inline void loadMaterials() {
    if(materialsLoaded)return;
    materialsLoaded=true;
    wchar_t path[MAX_PATH]{};
    if(!GetModuleFileNameW(nullptr,path,MAX_PATH))return;
    wchar_t* slash=wcsrchr(path,L'\\'); if(!slash)return;
    *slash=0;
    const std::wstring file=std::wstring(path)+L"\\config\\activity-content\\items.tsv";
    FILE* input=_wfopen(file.c_str(),L"rb");if(!input)return;
    std::array<bool,1000> candidate{},seen{};
    char line[2304];unsigned count=0;bool valid=true;
    while(std::fgets(line,sizeof(line),input)) {
        size_t length=std::strlen(line);
        if(length==sizeof(line)-1||++count>1000){valid=false;break;}
        while(length&&(line[length-1]=='\n'||line[length-1]=='\r'))line[--length]=0;
        if(!length)continue;
        const auto fields=split(line,'\t');
        uint32_t id=0,resource=0;
        if(fields.size()!=5||!number(fields[0],id,33999)||id<33000||!number(fields[2],resource)||resource!=id||
            seen[id-33000]||(fields[1]!="platform"&&fields[1]!="bg"&&fields[1]!="bomb"&&fields[1]!="cap"&&fields[1]!="fhadorn"&&fields[1]!="bhadorn"&&fields[1]!="thadorn"&&fields[1]!="hair"&&fields[1]!="mask"&&fields[1]!="eye"&&fields[1]!="mouth"&&fields[1]!="ear"&&fields[1]!="cloth"&&fields[1]!="cladorn"&&fields[1]!="fpack"&&fields[1]!="npack"&&fields[1]!="leg"&&fields[1]!="foot"&&fields[1]!="huanying"&&fields[1]!="footprint"&&fields[1]!="frame"&&fields[1]!="enter"&&fields[1]!="namecard"&&fields[1]!="namecardbound"&&fields[1]!="petcard")||
            fields[3].size()>128||fields[4].size()>2048||fields[3].size()%2||fields[4].size()%2) {valid=false;break;}
        for(unsigned f:{3U,4U}) for(char c:fields[f]) if(!((c>='0'&&c<='9')||(c>='a'&&c<='f')||(c>='A'&&c<='F')))valid=false;
        if(!valid)break;
        seen[id-33000]=true;candidate[id-33000]=fields[1]=="platform";
    }
    if(std::ferror(input))valid=false;
    std::fclose(input);
    if(valid)dynamicMaterials=candidate;
}
inline bool material(uint32_t id) {
    if(id==32005||id==32006||id==32738||id==34990||adventureCoin(id))return true;
    loadMaterials();
    return id>=33000&&id<=33999&&dynamicMaterials[id-33000];
}
// The item manager's first object is the one the native walk callback
// picks up. Append only after any existing ordinary object has landed.
inline bool allowsActivityLanding(void** first,void** last) {
    for(auto** entry=first;entry!=last;++entry) {
        const auto* object=*entry;
        if(!object)return false;
        const uint32_t id=read<uint32_t>(object,0xc);
        if(!id||id>=402||read<uint8_t>(object,0x18)!=1)return false;
    }
    return true;
}
inline uint32_t managedPetWire=0;
inline void resetPetEggs() {
    AcquireSRWLockExclusive(&lock);
    managedPetWire=0;
    batches.erase(std::remove_if(batches.begin(),batches.end(),[](const Batch& batch){
        return std::any_of(batch.items.begin(),batch.items.end(),[](const Item& item){
            return item.id==34990||(item.id>=28001&&item.id<=28086);
        });
    }),batches.end());
    ReleaseSRWLockExclusive(&lock);
}
inline bool managedPetCard(uint32_t wire,uint32_t id) {
    if(!wire||id<28001||id>28086)return false;
    AcquireSRWLockShared(&lock);
    const bool managed=wire==managedPetWire;
    ReleaseSRWLockShared(&lock);
    return managed;
}
inline bool acceptNotice(const std::string& message) {
    if(message.compare(0,13,"QQT_PET_EGGS|")==0) {
        uint32_t wire=0;
        if(number(message.substr(13),wire)&&wire) {
            AcquireSRWLockExclusive(&lock);
            managedPetWire=wire;
            ReleaseSRWLockExclusive(&lock);
        }
        return true;
    }
    const bool nativePet=message.compare(0,12,"QQTACTDROP4|")==0;
    const bool carrier=message.compare(0,12,"QQTACTDROP3|")==0;
    const bool ground=message.compare(0,12,"QQTACTDROP2|")==0;
    if(!nativePet&&!carrier&&!ground&&message.compare(0,12,"QQTACTDROP1|")!=0)return false;
    if(message.size()>500)return true;
    const auto fields=split(message,'|');
    Batch batch;batch.ground=ground;
    batch.consumed=batch.started=nativePet;
    if(fields.size()!=(carrier?5U:4U)||!number(fields[1],batch.game)||!batch.game||!number(fields[2],batch.time))return true;
    if(carrier && fields[3]!="short" && fields[3]!="long")return true;
    batch.shortFlight=ground||(carrier&&fields[3]=="short");
    batch.received=GetTickCount();
    for(const auto& value:split(fields[carrier?4:3],';')) {
        const auto item=split(value,',');uint32_t id=0,row=0,col=0;
        if(item.size()!=3||!number(item[0],id)||(adventureCoin(id)&&!ground)||
            (nativePet?!managedPetCard(batch.game,id):!material(id))||
            !number(item[1],row,(ground||carrier||nativePet)?255:12)||!number(item[2],col,(ground||carrier||nativePet)?255:14))return true;
        for(const auto& old:batch.items)if(old.row==row&&old.col==col)return true;
        batch.items.push_back({id,uint8_t(row),uint8_t(col)});
    }
    if(batch.items.empty()||batch.items.size()>(nativePet?1U:32U))return true;
    AcquireSRWLockExclusive(&lock);
    bool duplicate=false;
    for(const auto& old:batches)if(old.game==batch.game&&old.time==batch.time&&old.ground==batch.ground)duplicate=true;
    if(!duplicate) {
        while(!batches.empty()&&DWORD(batch.received-batches.front().received)>180000)batches.pop_front();
        if(batches.size()<64){batches.push_back(batch);++batchNotices;}
    }
    ReleaseSRWLockExclusive(&lock);
    return true;
}
// Returns true for every activity-bearing FAE, including untrusted/replayed
// bodies. Only an exact, single-use private authorization queues a bird.
inline bool dispatch(uint32_t game,const void* body) {
    if(!body)return false;
    unsigned count=read<uint8_t>(body,4),delayed=read<uint8_t>(body,0x185);
    if(count>64||delayed>32)return false;
    bool activity=false;
    for(unsigned i=0;i<count;++i)activity=activity||material(read<uint32_t>(body,5+i*6));
    for(unsigned i=0;i<delayed;++i)activity=activity||material(read<uint32_t>(body,0x186+i*8));
    if(!activity)return false;
    if(delayed||!count||count>32)return true;
    const uint32_t at=read<uint32_t>(body,0);
    AcquireSRWLockExclusive(&lock);
    for(auto& batch:batches) if(batch.game==game&&batch.time==at&&!batch.consumed&&batch.items.size()==count) {
        bool equal=DWORD(GetTickCount()-batch.received)<30000;
        for(unsigned i=0;i<count&&equal;++i)
            equal=batch.items[i].id==read<uint32_t>(body,5+i*6)&&batch.items[i].row==read<uint8_t>(body,9+i*6)&&batch.items[i].col==read<uint8_t>(body,10+i*6);
        if(equal){batch.consumed=true;++batchDispatches;}
        break;
    }
    ReleaseSRWLockExclusive(&lock);
    return true;
}
inline bool take(uint32_t game,Batch& out,bool ground=false,unsigned priority=3) {
    bool found=false;
    AcquireSRWLockExclusive(&lock);
    for(auto& batch:batches) if(batch.game==game&&batch.ground==ground&&batch.consumed&&!batch.started) {
        unsigned rank=2;
        for(const auto& item:batch.items)rank=std::min(rank,dropPriority(item));
        if(priority<3&&rank!=priority)continue;
        batch.started=true;
        if(DWORD(GetTickCount()-batch.received)>=30000)continue;
        out=batch;
        // Authorization matched the original order in dispatch(). Sort only
        // this renderer copy, leaving the authenticated ledger unchanged.
        std::stable_sort(out.items.begin(),out.items.end(),[](const Item& a,const Item& b){return dropPriority(a)<dropPriority(b);});
        found=true;
        break;
    }
    ReleaseSRWLockExclusive(&lock);return found;
}
// Reliable rewards can arrive before a secondary applies native Boss death.
// Retain only an exact, dispatched instance from this round's authorization.
inline bool keepDuringBossClear(uint32_t game,uint32_t id,int row,int col) {
    if(!game||(!material(id)&&(id<28001||id>28086)))return false;
    bool keep=false;
    AcquireSRWLockExclusive(&lock);
    for(const auto& batch:batches)if(batch.game==game&&batch.consumed)
        for(const auto& item:batch.items)if(item.id==id&&item.row==row&&item.col==col){keep=true;break;}
    if(keep)++preservedDuringClear;
    ReleaseSRWLockExclusive(&lock);
    return keep;
}
// Poll all authorized target cells, including cells far from this player.
// Two accepted reliable sends share one identity; mere time passing is never
// evidence that a bird has actually produced a visible, pickable object.
inline bool validPlayer(uint16_t player) { return player != 0 && player < 20000; }

inline bool sendLanding(uint32_t game,uint16_t player,const Item& item,uint32_t instance,
    bool (*send)(int,const char*)) {
    char command[192]{};
    std::snprintf(command,sizeof(command),"/qqt activities %08x%08x%08x%08x landed %u %u %u %u %u",
        game,instance,item.id,(uint32_t(player)<<16)|(uint32_t(item.row)<<8)|item.col,
        game,item.id,unsigned(item.row),unsigned(item.col),instance);
    return send(1,command);
}

inline void reportLandings(uint32_t game,uint16_t player,DWORD now,
    bool (*visible)(uint32_t,uint8_t,uint8_t),bool (*send)(int,const char*)) {
    if(!validPlayer(player)||!visible||!send)return;
    AcquireSRWLockExclusive(&lock);
    for(auto& batch:batches) if(batch.game==game&&batch.started) {
        for(unsigned i=0;i<batch.items.size();++i) {
            const auto& item=batch.items[i];
            if(batch.reports[i]>=2||(batch.reports[i]&&DWORD(now-batch.lastReport[i])<1000)||!visible(item.id,item.row,item.col))continue;
            if(sendLanding(game,player,item,batch.time,send)){++batch.reports[i];batch.lastReport[i]=now;}
        }
    }
    ReleaseSRWLockExclusive(&lock);
}
struct Attempt {
    const void* object=nullptr;uint32_t game=0,id=0,time=0,instance=0;
    uint16_t player=0,x=0,y=0;DWORD seen=0,sent=0;
    std::string token;
    DWORD landingSent=0;
    bool landingAccepted=false;
};
inline std::array<Attempt,64> attempts{};
inline uint32_t serial=0;
inline constexpr DWORD pickupRetryMS=250;
inline bool instanceAt(uint32_t game,uint32_t id,uint8_t row,uint8_t col,uint32_t& instance) {
    bool found=false;
    AcquireSRWLockExclusive(&lock);
    for(auto batch=batches.rbegin();batch!=batches.rend()&&!found;++batch) if(batch->game==game&&batch->started)
        for(const auto& item:batch->items) if(item.id==id&&item.row==row&&item.col==col) {instance=batch->time;found=true;break;}
    ReleaseSRWLockExclusive(&lock);return found;
}
inline std::string request(const void* object,uint32_t game,uint16_t player,uint32_t id,uint16_t x,uint16_t y,uint32_t time,DWORD now,uint32_t instance) {
    if(!object||!game||!validPlayer(player)||(!material(id)&&!managedPetCard(game,id)))return {};
    Attempt* selected=nullptr;
    for(auto& a:attempts)if(a.object==object&&a.game==game&&a.player==player&&a.id==id&&a.instance==instance&&a.x/40==x/40&&a.y/40==y/40&&DWORD(now-a.seen)<5000){selected=&a;break;}
    if(!selected) {
        selected=&attempts[serial%attempts.size()];
        FILETIME clock{};GetSystemTimeAsFileTime(&clock);
        const uint64_t stamp=(uint64_t(clock.dwHighDateTime)<<32)|clock.dwLowDateTime;
        char token[33]{};std::snprintf(token,sizeof(token),"%016llx%08x%08x",static_cast<unsigned long long>(stamp),unsigned(GetCurrentProcessId()),++serial);
        *selected={object,game,id,time,instance,player,x,y,now,now-pickupRetryMS,token};
    }
    selected->seen=now;
    if(DWORD(now-selected->sent)<pickupRetryMS)return {};
    selected->sent=now;
    char command[192]{};
    std::snprintf(command,sizeof(command),"/qqt activities %s pickup %u %u %u %u %u %u",selected->token.c_str(),game,id,unsigned(selected->x),unsigned(selected->y),selected->time,instance);
    return command;
}
// A rejected local send has not entered the reliable transport. Preserve the
// identity but let the next world tick retry; successful sends remain bounded.
inline bool sendRequest(const void* object,uint32_t game,uint16_t player,uint32_t id,
    uint16_t x,uint16_t y,uint32_t time,DWORD now,uint32_t instance,bool (*send)(int,const char*)) {
    const auto command=request(object,game,player,id,x,y,time,now,instance);
    if(command.empty())return false;
    Attempt* selected=nullptr;
    for(auto& a:attempts)if(!a.token.empty()&&command.compare(16,a.token.size(),a.token)==0) {
        selected=&a;break;
    }
    if(!selected)return false;
    // Landing can enter the reliable queue even when the following pickup
    // cannot. Bound accepted landing traffic independently from pickup retry.
    if(!selected->landingAccepted||DWORD(now-selected->landingSent)>=pickupRetryMS) {
        if(!send||!sendLanding(game,player,{id,uint8_t(y/40),uint8_t(x/40)},instance,send)) {
            QqtPickupDiagnostics::add(QqtPickupDiagnostics::LandingRejected);
            selected->sent=now-pickupRetryMS;return false;
        }
        QqtPickupDiagnostics::add(QqtPickupDiagnostics::LandingAccepted);
        selected->landingSent=now;selected->landingAccepted=true;
    }
    const bool accepted=send&&send(1,command.c_str());
    QqtPickupDiagnostics::add(accepted?QqtPickupDiagnostics::PickupAccepted:QqtPickupDiagnostics::PickupRejected);
    if(!accepted)selected->sent=now-pickupRetryMS;
    return accepted;
}

}
