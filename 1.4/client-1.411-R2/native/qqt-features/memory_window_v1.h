#pragma once
#include <array>
#include <cstddef>
#include <cstdint>
#include <cstring>
#include <limits>
#include <sstream>
#include <string>
#include <vector>

// Isolated candidate. No hook, process enumeration, memory write or ban.
// This namespace and its sequence/MAC domains are independent of integrity15.
namespace QqtMemoryWindowV1 {
inline constexpr char manifestSHA256[] = "b739822a3cd26ff1392ad821a02bb2d5aeb111db705b029e5db65dbbc951cfbe";
inline constexpr char profileSHA256[] = "89d4b3715c7e9acbba6b9480a7c4aa029ddf5fceb6c887ad82b4d5aaad265de3";
inline constexpr char clientSHA256[] = "dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68";
inline constexpr uint32_t preferredBase = 0x00400000, imageSize = 0x00d64000;
inline constexpr uint32_t timestamp = 0x54d3554a;
inline constexpr size_t signedCommandLimit = 500;
struct Window { uint32_t rva; uint8_t width, offset; };
inline constexpr std::array<Window,4> windows{{
    {0x00210c45,6,0}, {0x00210d83,6,6}, {0x001b7e25,2,12}, {0x001b7e4e,2,14}
}};
inline constexpr std::array<uint8_t,16> expected{{
    0x0f,0x84,0xba,0x02,0x00,0x00,0x01,0x8b,0xcf,0xff,0x50,0x1c,0x32,0xc0,0x74,0x4e
}};

struct Context {
    uint32_t uin=0, room=0, game=0, stage=0;
    uint64_t generation=0; // Local authenticated-scope generation; never sent as an identity substitute.
    bool online=false, offlineReplay=true, leaseValid=false;
    bool operator==(const Context& b) const {
        return uin==b.uin && room==b.room && game==b.game && stage==b.stage &&
            generation==b.generation && online==b.online && offlineReplay==b.offlineReplay && leaseValid==b.leaseValid;
    }
};
inline bool Live(const Context& c) {
    return c.uin && c.generation && c.online && !c.offlineReplay && c.leaseValid &&
        ((c.game==0)==(c.stage==0)) && (!c.game || c.room);
}
struct Input {
    Context context;
    uintptr_t base=0;
    bool moduleVerified=false;
    // Default false. Caller must bind an independently approved exact component
    // profile to the fixed profileSHA256, not merely recognize Client.exe's file.
    // The static review hash alone does not establish runtime patch lifetimes.
    bool approvedProfile=false;
};
enum class Status { Ok, ModuleUnknown, ProfileUnverified, WindowUnreadable };
inline const char* StatusName(Status s) {
    switch(s) {
    case Status::Ok:return "ok";
    case Status::ModuleUnknown:return "module_unknown";
    case Status::ProfileUnverified:return "profile_unverified";
    case Status::WindowUnreadable:return "window_unreadable";
    }
    return "";
}
struct Snapshot {
    Context before, after;
    Status status=Status::ModuleUnknown;
    bool sealed=false;
    uint8_t readable=0, mask=0; // mask: both reads complete AND equal. Only mask is transmitted.
    std::array<uint8_t,16> values{}; // Unmasked windows are always canonical zero.
};
using Provider=Input(*)(void*);
using Reader=bool(*)(uintptr_t,void*,size_t,size_t&,void*);

// Four fixed windows, twice. Equality is a bounded consistency check, never an
// atomic snapshot, a proof of continuous monitoring, or trustworthy execution.
inline Snapshot Sample(Provider provider,Reader reader,void* argument) {
    Snapshot out;
    if(!provider)return out;
    const Input before=provider(argument);out.before=before.context;
    if(!Live(before.context))return out;
    if(!before.moduleVerified || before.base!=preferredBase ||
        uint64_t(before.base)+imageSize>(uint64_t(1)<<32))out.status=Status::ModuleUnknown;
    else if(!before.approvedProfile)out.status=Status::ProfileUnverified;
    else {
        out.status=Status::WindowUnreadable;
        std::array<uint8_t,16> first{},second{};
        uint8_t firstRead=0,secondRead=0;
        for(unsigned pass=0;pass<2;++pass)for(size_t i=0;i<windows.size();++i) {
            const auto& w=windows[i];size_t count=0;
            auto& bytes=pass?second:first;
            // No caller-selected addresses, lengths or scanning ranges.
            if(reader && uint64_t(w.rva)+w.width<=imageSize &&
                reader(before.base+w.rva,bytes.data()+w.offset,w.width,count,argument) && count==w.width)
                (pass?secondRead:firstRead)|=uint8_t(1u<<i);
        }
        out.readable=uint8_t(firstRead&secondRead);
        for(size_t i=0;i<windows.size();++i) {
            const auto& w=windows[i];
            if((out.readable&(1u<<i)) && std::memcmp(first.data()+w.offset,second.data()+w.offset,w.width)==0) {
                out.mask|=uint8_t(1u<<i);
                std::memcpy(out.values.data()+w.offset,first.data()+w.offset,w.width);
            }
        }
        if(out.mask==15)out.status=Status::Ok;
    }
    const Input after=provider(argument);out.after=after.context;
    if(!(before.context==after.context) || !Live(after.context) || before.base!=after.base ||
        before.moduleVerified!=after.moduleVerified || before.approvedProfile!=after.approvedProfile) {
        out.values={};out.readable=out.mask=0;return out;
    }
    out.sealed=true;return out;
}
inline bool Canonical(const Snapshot& s) {
    if(!s.sealed || !Live(s.before) || !(s.before==s.after) || (s.mask&0xf0) ||
        (s.readable&0xf0) || (s.mask&~s.readable))return false;
    if(s.status==Status::Ok) {if(s.mask!=15)return false;}
    else if(s.status==Status::WindowUnreadable) {if(s.mask==15)return false;}
    else if(s.status==Status::ModuleUnknown || s.status==Status::ProfileUnverified) {if(s.mask || s.readable)return false;}
    else return false;
    for(size_t i=0;i<windows.size();++i)if(!(s.mask&(1u<<i)))
        for(unsigned j=0;j<windows[i].width;++j)if(s.values[windows[i].offset+j])return false;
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
        if(out.size()>10){out.clear();break;}if(end==std::string::npos)break;start=end+1;}
    return out;
}
inline std::string Fingerprint(const Snapshot& s) {
    if(!Canonical(s))return {};
    constexpr char hex[]="0123456789abcdef";
    std::string out=StatusName(s.status);out+=' ';out+=hex[s.mask];out+=' ';
    for(auto v:s.values){out+=hex[v>>4];out+=hex[v&15];}return out;
}
inline bool FitsSignedCommand(const std::string& s) {
    // Includes fixed /qqt prefix, separating space and the eventual 64-hex MAC.
    return !s.empty() && s.size()+1+64<=signedCommandLimit;
}

// Pure unsigned codec/state. The native authenticated wrapper must validate
// the new domain MAC before Control and must never share I15 sequence/pending.
// A successful sender call does NOT acknowledge a report. Unknown profile or
// module may report health only while the authenticated live scope is valid.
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
        producer_.clear();challenge_.clear();pending_.clear();pendingFingerprint_.clear();lastFingerprint_.clear();
    }
    void Close(){Clear();loginUIN_=0;loginIdentity_={};}
    bool NeedsNonce(const Context& c)const{return !bound_ || !(context_==c);}
    std::string Next(const Snapshot& sample,uint64_t now,const std::string& producer) {
        const auto& c=sample.before;
        if(!loginUIN_ || c.uin!=loginUIN_ || !Canonical(sample)){Clear();return {};}
        if(!bound_ || !(context_==c)) {
            Clear();if(!Hex(producer,32))return {};bound_=true;context_=c;producer_=producer;
        }
        if(sent_ && now<lastSend_){Clear();return {};}
        if(challenge_.empty()) {
            if(sent_ && now-lastSend_<3000)return {};
            // Declared supported baseline/profile; NOT a statement that the
            // current module or runtime component profile passed inspection.
            std::ostringstream text;text<<"/qqt memorywindow v1 ready "<<manifestSHA256<<' '<<profileSHA256<<' '<<producer_
                <<' '<<c.uin<<' '<<c.game<<' '<<c.stage<<' '<<clientSHA256<<' '<<std::hex<<timestamp<<' '<<imageSize;
            auto command=text.str();if(!FitsSignedCommand(command)){Clear();return {};}
            sent_=true;lastSend_=now;return command;
        }
        if(pending_.empty()) {
            auto fingerprint=Fingerprint(sample);if(fingerprint==lastFingerprint_)return {};
            if(sequence_==UINT32_MAX){Clear();return {};}
            ++sequence_;pendingFingerprint_=fingerprint;
            std::ostringstream text;text<<"/qqt memorywindow v1 report "<<challenge_<<' '<<c.uin<<' '<<c.game<<' '<<c.stage
                <<' '<<sequence_<<' '<<fingerprint;
            pending_=text.str();if(!FitsSignedCommand(pending_)){Clear();return {};}sent_=false;
        }
        if(sent_ && now-lastSend_<3000)return {};
        sent_=true;lastSend_=now;return pending_;
    }
    bool Control(uint32_t source,uint32_t identity,const std::string& text) {
        if(source!=0 || identity!=0x4000 || !bound_)return false;
        const auto f=Fields(text);uint32_t uin=0;
        if(f.size()<3 || f[0]!="QQT_MW1" || !Number(f[1],uin) || uin!=context_.uin)return false;
        if(f[2]=="READY") {
            uint32_t game=0,stage=0,room=0;
            if(f.size()!=10 || !Hex(f[3],32) || !Number(f[4],game) || !Number(f[5],stage) ||
                f[6]!=manifestSHA256 || f[7]!=profileSHA256 || f[8]!=producer_ || !Number(f[9],room) ||
                game!=context_.game || stage!=context_.stage || room!=context_.room)return false;
            if(!challenge_.empty())return challenge_==f[3];
            challenge_=f[3];sent_=false;return true;
        }
        if(f[2]=="ACK") {
            uint32_t sequence=0;
            if(f.size()!=7 || challenge_.empty() || f[3]!=challenge_ || !Number(f[4],sequence) ||
                sequence!=sequence_ || pending_.empty())return false;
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
    std::string producer_,challenge_,pending_,pendingFingerprint_,lastFingerprint_;
};
} // namespace QqtMemoryWindowV1
