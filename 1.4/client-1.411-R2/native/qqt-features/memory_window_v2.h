#pragma once
#include <array>
#include <cstddef>
#include <cstdint>
#include <cstring>
#include <limits>
#include <sstream>
#include <string>
#include <vector>
#include "memory_profile_v2.h"

namespace QqtMemoryWindowV2 {
inline constexpr size_t signedCommandLimit=500,windowCount=17,sampleBytes=58;
inline constexpr uint32_t fullMask=(1u<<windowCount)-1;
struct Window { uint8_t id,module;uint32_t rva;uint8_t width,offset; };
inline constexpr std::array<Window,windowCount> windows{{
    {1,1,0x2113a5,2,0},{2,1,0x1b7e25,2,2},{3,1,0x1b7e4e,2,4},{4,1,0x210c45,6,6},
    {5,1,0x1ad1c0,2,12},{6,1,0x20c1aa,6,14},{7,1,0x1bc949,2,20},{9,1,0x1a3cb0,2,22},
    {10,1,0x02ed61,6,24},{11,1,0x1aa0e4,5,30},{12,1,0x20468f,2,35},{13,1,0x1cccf6,6,37},
    {14,1,0x210cdf,6,43},{15,2,0x00aa6e,2,49},{16,1,0x210d82,2,51},{17,1,0x210d84,2,53},{18,1,0x210d86,3,55}
}};
inline constexpr std::array<uint32_t,2> imageSizes{{0x00d64000,0x00081000}};
inline constexpr std::array<uint8_t,sampleBytes> expected{{
    0x75,0x10,0x32,0xc0,0x74,0x4e,0x0f,0x84,0xba,0x02,0x00,0x00,0x7e,0x04,
    0x0f,0x84,0x47,0x01,0x00,0x00,0x32,0xc0,0x6a,0x03,0x2b,0x81,0x30,0x01,0x00,0x00,
    0xbe,0x34,0x12,0x00,0x00,0x74,0x30,0x0f,0x84,0x94,0x00,0x00,0x00,0x0f,0x84,0x20,0x02,0x00,0x00,
    0x7e,0x06,0x6a,0x01,0x8b,0xcf,0xff,0x50,0x1c
}};
struct Context {
    uint32_t uin=0,room=0,game=0,stage=0;uint64_t generation=0;
    bool online=false,offlineReplay=true,leaseValid=false;
    bool operator==(const Context& b)const{return uin==b.uin&&room==b.room&&game==b.game&&stage==b.stage&&generation==b.generation&&online==b.online&&offlineReplay==b.offlineReplay&&leaseValid==b.leaseValid;}
};
inline bool Live(const Context& c){return c.uin&&c.generation&&c.online&&!c.offlineReplay&&c.leaseValid&&((c.game==0)==(c.stage==0))&&(!c.game||c.room);}
struct Input { Context context;QualificationMeasurement measurement;QualificationToken qualification; };
enum class Status{Ok,ModuleUnknown,ProfileUnverified,WindowUnreadable};
inline const char* StatusName(Status s){switch(s){case Status::Ok:return "ok";case Status::ModuleUnknown:return "module_unknown";case Status::ProfileUnverified:return "profile_unverified";case Status::WindowUnreadable:return "window_unreadable";}return "";}
struct Snapshot {
    Context before,after;Status status=Status::ModuleUnknown;bool sealed=false;
    uint32_t readable=0,mask=0;std::array<uint8_t,sampleBytes> values{};
    std::string qualificationSHA256=zeroDigest;
    bool pending=false; // local scheduling only; appended, never a wire/status value
};
using Provider=Input(*)(void*);
using Reader=bool(*)(uintptr_t,void*,size_t,size_t&,void*);
struct PreparedSample { Input before;Snapshot sample;bool qualified=false; };
inline PreparedSample BeginSample(const Input& before,Reader reader,void* argument) {
    PreparedSample prepared;prepared.before=before;auto& out=prepared.sample;
    out.before=before.context;if(!Live(out.before))return prepared;
    bool known=true;
    for(size_t i=0;i<2;++i){const auto& m=before.measurement.modules[i];if(!m.verified||!m.base||uint64_t(m.base)+imageSizes[i]>(uint64_t(1)<<32))known=false;}
    if(before.measurement.modules[0].base!=0x00400000)known=false;
    const bool qualified=before.qualification.ValidFor(before.measurement);prepared.qualified=qualified;
    if(!known)out.status=Status::ModuleUnknown;
    else if(!qualified)out.status=Status::ProfileUnverified;
    else {
        out.qualificationSHA256=before.qualification.Digest();out.status=Status::WindowUnreadable;
        std::array<uint8_t,sampleBytes> first{},second{};uint32_t firstRead=0,secondRead=0;
        for(unsigned pass=0;pass<2;++pass)for(size_t i=0;i<windows.size();++i){
            const auto& w=windows[i];const auto base=before.measurement.modules[w.module-1].base;size_t count=0;auto& bytes=pass?second:first;
            if(reader&&uint64_t(w.rva)+w.width<=imageSizes[w.module-1]&&reader(base+w.rva,bytes.data()+w.offset,w.width,count,argument)&&count==w.width)
                (pass?secondRead:firstRead)|=uint32_t(1u<<i);
        }
        out.readable=firstRead&secondRead;
        for(size_t i=0;i<windows.size();++i){const auto& w=windows[i];if((out.readable&(1u<<i))&&std::memcmp(first.data()+w.offset,second.data()+w.offset,w.width)==0){out.mask|=uint32_t(1u<<i);std::memcpy(out.values.data()+w.offset,first.data()+w.offset,w.width);}}
        if(out.mask==fullMask)out.status=Status::Ok;
    }
    return prepared;
}
inline Snapshot FinishSample(const PreparedSample& prepared,const Input& after) {
    auto out=prepared.sample;const auto& before=prepared.before;const bool qualified=prepared.qualified;
    out.after=after.context;if(!Live(before.context))return out;
    if(!(before.context==after.context)||!Live(after.context)||before.measurement.modules!=after.measurement.modules||
        before.measurement.patchGeneration!=after.measurement.patchGeneration||before.measurement.patchRegistryStable!=after.measurement.patchRegistryStable||
        before.measurement.components!=after.measurement.components||before.measurement.patchCatalogSHA256!=after.measurement.patchCatalogSHA256||
        before.measurement.componentInventoryComplete!=after.measurement.componentInventoryComplete||qualified!=after.qualification.ValidFor(after.measurement)||
        // The second provider may issue a fresh token. It cannot renew the
        // first token across expiry, clock rollback or a revoked module lease.
        (qualified&&!before.qualification.ValidFor(after.measurement))||
        before.measurement.moduleLifetimesProved!=after.measurement.moduleLifetimesProved||
        before.qualification.Digest()!=after.qualification.Digest()){
        out.values={};out.readable=out.mask=0;out.qualificationSHA256=zeroDigest;return out;
    }
    out.sealed=true;return out;
}
inline Snapshot Sample(Provider provider,Reader reader,void* argument) {
    if(!provider)return {};
    auto before=provider(argument);auto prepared=BeginSample(before,reader,argument);
    if(!Live(before.context))return prepared.sample;
    return FinishSample(prepared,provider(argument));
}
inline bool Canonical(const Snapshot& s) {
    if(s.pending||!s.sealed||!Live(s.before)||!(s.before==s.after)||(s.mask&~fullMask)||(s.readable&~fullMask)||(s.mask&~s.readable)||!LowerHex(s.qualificationSHA256,64))return false;
    if(s.status==Status::Ok){if(s.mask!=fullMask||s.qualificationSHA256==zeroDigest)return false;}
    else if(s.status==Status::WindowUnreadable){if(s.mask==fullMask||s.qualificationSHA256==zeroDigest)return false;}
    else if(s.status==Status::ModuleUnknown||s.status==Status::ProfileUnverified){if(s.mask||s.readable||s.qualificationSHA256!=zeroDigest)return false;}
    else return false;
    for(size_t i=0;i<windows.size();++i)if(!(s.mask&(1u<<i)))for(unsigned j=0;j<windows[i].width;++j)if(s.values[windows[i].offset+j])return false;
    return true;
}
inline bool Hex(const std::string& s,size_t length) {
    if(s.size()!=length)return false;
    for(char c:s)if(!((c>='0'&&c<='9')||(c>='a'&&c<='f')))return false;
    return true;
}
inline bool Number(const std::string& s,uint32_t& value) {
    if(s.empty() || s.size()>10 || (s.size()>1 && s[0]=='0'))return false;
    uint64_t n=0;for(char c:s){if(c<'0'||c>'9')return false;n=n*10+unsigned(c-'0');if(n>UINT32_MAX)return false;}
    value=uint32_t(n);return true;
}
inline std::vector<std::string> Fields(const std::string& s) {
    std::vector<std::string> out;if(s.size()>500)return out;
    size_t start=0;for(;;){const size_t end=s.find('|',start);out.push_back(s.substr(start,end-start));
        if(out.size()>11){out.clear();break;}if(end==std::string::npos)break;start=end+1;}
    return out;
}
inline std::string Fingerprint(const Snapshot& s) {
    if(!Canonical(s))return {};
    constexpr char hex[]="0123456789abcdef";
    std::string out=StatusName(s.status);out+=' ';for(int n=4;n>=0;--n)out+=hex[(s.mask>>(4*n))&15];out+=' ';
    for(auto v:s.values){out+=hex[v>>4];out+=hex[v&15];}return out;
}
inline bool FitsSignedCommand(const std::string& s) {
    // Includes fixed /qqt prefix, separating space and the eventual 64-hex MAC.
    return !s.empty() && s.size()+1+64<=signedCommandLimit;
}

class Core {
public:
    bool SetLogin(uint32_t uin,const std::array<unsigned char,16>& identity) {
        bool nonzero=false;for(auto b:identity)nonzero|=b!=0;
        if(!uin || !nonzero){Close();return false;}
        if(uin!=loginUIN_ || identity!=loginIdentity_){Clear();loginUIN_=uin;loginIdentity_=identity;}
        return true;
    }
    void Clear() {
        context_={};bound_=sent_=false;sequence_=0;lastSend_=0;
        catalog_.clear();producer_.clear();challenge_.clear();pending_.clear();pendingFingerprint_.clear();lastFingerprint_.clear();pendingStatus_.clear();
    }
    void Close(){Clear();loginUIN_=0;loginIdentity_={};}
    bool NeedsNonce(const Context& c)const{return !bound_ || !(context_==c);}
    bool NeedsNonce(const Snapshot& s)const{return NeedsNonce(s.before)||catalog_!=s.qualificationSHA256;}
    std::string Next(const Snapshot& sample,uint64_t now,const std::string& producer) {
        const auto& c=sample.before;
        if(!loginUIN_ || c.uin!=loginUIN_ || !Canonical(sample)){Clear();return {};}
        if(!bound_ || !(context_==c) || catalog_!=sample.qualificationSHA256) {
            Clear();if(!Hex(producer,32))return {};bound_=true;context_=c;producer_=producer;catalog_=sample.qualificationSHA256;
        }
        if(sent_ && now<lastSend_){Clear();return {};}
        if(challenge_.empty()) {
            if(sent_ && now-lastSend_<3000)return {};
            // Declared supported baseline/profile; NOT a statement that the
            // current module or runtime component profile passed inspection.
            std::ostringstream text;text<<"/qqt memorywindow v2 ready "<<manifestSHA256<<' '<<profileSHA256<<' '<<catalog_<<' '<<producer_
                <<' '<<c.uin<<' '<<c.game<<' '<<c.stage;
            auto command=text.str();if(!FitsSignedCommand(command)){Clear();return {};}
            sent_=true;lastSend_=now;return command;
        }
        if(pending_.empty()) {
            auto fingerprint=Fingerprint(sample);if(fingerprint==lastFingerprint_)return {};
            if(sequence_==UINT32_MAX){Clear();return {};}
            ++sequence_;pendingFingerprint_=fingerprint;pendingStatus_=sample.status==Status::Ok?(sample.values==expected?"no_change":"monitor_recorded"):"monitor_health";
            std::ostringstream text;text<<"/qqt memorywindow v2 report "<<challenge_<<' '<<c.uin<<' '<<c.game<<' '<<c.stage
                <<' '<<sequence_<<' '<<fingerprint;
            pending_=text.str();if(!FitsSignedCommand(pending_)){Clear();return {};}sent_=false;
        }
        if(sent_ && now-lastSend_<3000)return {};
        sent_=true;lastSend_=now;return pending_;
    }
    bool Control(uint32_t source,uint32_t identity,const std::string& text) {
        if(source!=0 || identity!=0x4000 || !bound_)return false;
        const auto f=Fields(text);uint32_t uin=0;
        if(f.size()<3 || f[0]!="QQT_MW2" || !Number(f[1],uin) || uin!=context_.uin)return false;
        if(f[2]=="READY") {
            uint32_t game=0,stage=0,room=0;
            if(f.size()!=11 || !Hex(f[3],32) || !Number(f[4],game) || !Number(f[5],stage) ||
                f[6]!=manifestSHA256 || f[7]!=profileSHA256 || f[8]!=catalog_ || f[9]!=producer_ || !Number(f[10],room) ||
                game!=context_.game || stage!=context_.stage || room!=context_.room)return false;
            if(!challenge_.empty())return challenge_==f[3];
            challenge_=f[3];sent_=false;return true;
        }
        if(f[2]=="ACK") {
            uint32_t sequence=0;
            if(f.size()!=7 || challenge_.empty() || f[3]!=challenge_ || !Number(f[4],sequence) ||
                sequence!=sequence_ || pending_.empty() || f[5]!=pendingStatus_)return false;
            if(f[5]=="monitor_recorded" || f[5]=="monitor_health") {if(!Hex(f[6],64))return false;}
            else if(f[5]!="no_change" || !f[6].empty())return false;
            lastFingerprint_=pendingFingerprint_;pending_.clear();sent_=false;return true;
        }
        return false;
    }
    const Context& Scope()const{return context_;}
    const std::string& Producer()const{return producer_;}
private:
    uint32_t loginUIN_=0,sequence_=0;std::array<unsigned char,16> loginIdentity_{};
    Context context_;bool bound_=false,sent_=false;uint64_t lastSend_=0;
    std::string catalog_,producer_,challenge_,pending_,pendingFingerprint_,lastFingerprint_,pendingStatus_;
};

} // namespace QqtMemoryWindowV2
