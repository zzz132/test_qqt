#pragma once
#include "integrity15_baseline.h"
#include <limits>
#include <sstream>
#include <string>
#include <vector>

namespace QqtIntegrity15 {
struct Context {
    uint32_t uin=0, room=0, game=0, stage=0;
    bool online=false, offlineReplay=true;
    uint64_t generation=0; // Local lifetime only; not an I15 wire field.
    bool operator==(const Context& other) const {
        return uin==other.uin && room==other.room && game==other.game && stage==other.stage &&
            online==other.online && offlineReplay==other.offlineReplay && generation==other.generation;
    }
};
struct Snapshot {
    Context before, after;
    bool knownModules=false;
    uint16_t readable=0;
    std::array<unsigned char,15> bytes{};
};
inline bool Hex(const std::string& text,size_t length) {
    if(text.size()!=length)return false;
    for(char c:text)if(!((c>='0'&&c<='9')||(c>='a'&&c<='f')))return false;
    return true;
}
inline bool Number(const std::string& text,uint32_t& value) {
    if(text.empty()||text.size()>10)return false;
    uint64_t n=0;
    for(char c:text){if(c<'0'||c>'9')return false;n=n*10+unsigned(c-'0');if(n>UINT32_MAX)return false;}
    value=uint32_t(n);return true;
}
inline std::vector<std::string> Fields(const std::string& text) {
    std::vector<std::string> out;
    if(text.size()>500)return out;
    size_t start=0;
    for(;;){auto end=text.find('|',start);out.push_back(text.substr(start,end-start));if(end==std::string::npos)break;
        if(out.size()>9){out.clear();break;}start=end+1;}
    return out;
}
inline std::string Fingerprint(const Snapshot& sample) {
    constexpr char hex[]="0123456789abcdef";
    std::string text;
    for(int shift=12;shift>=0;shift-=4)text.push_back(hex[(sample.readable>>shift)&15]);
    text.push_back(' ');
    for(size_t i=0;i<sample.bytes.size();++i){auto value=(sample.readable&(1u<<i))?sample.bytes[i]:0;
        text.push_back(hex[value>>4]);text.push_back(hex[value&15]);}
    return text;
}

// Pure producer state: callers serialize it and provide a current before/after
// game context. A local send result never acknowledges or advances a report.
class Core {
public:
    bool SetLogin(uint32_t uin,const std::array<unsigned char,16>& identity) {
        bool nonzero=false;for(auto b:identity)nonzero|=b!=0;
        if(!uin||!nonzero)return false;
        if(loginUIN_!=uin||loginIdentity_!=identity){Clear();loginUIN_=uin;loginIdentity_=identity;}
        return true;
    }
    void Close(){Clear();loginUIN_=0;loginIdentity_={};}
    void Clear(){bound_=false;context_={};producer_.clear();challenge_.clear();pending_.clear();lastFingerprint_.clear();
        pendingFingerprint_.clear();sequence_=0;sent_=false;lastSend_=0;}
    bool NeedsNonce(const Context& context) const{return !bound_||!(context_==context);}
    std::string Next(const Snapshot& sample,uint64_t now,const std::string& nonce) {
        const auto& context=sample.before;
        if(!loginUIN_||context.uin!=loginUIN_||!context.online||context.offlineReplay||!(context==sample.after)||
            !sample.knownModules||(sample.readable&0x8000)||((context.game==0)!=(context.stage==0))||
            (context.game!=0&&context.room==0)){Clear();return {};}
        if(!bound_||!(context_==context)){
            Clear();if(!Hex(nonce,32))return {};bound_=true;context_=context;producer_=nonce;
        }
        if(sent_&&now<lastSend_) {Clear();return {};}
        if(challenge_.empty()){
            if(sent_&&now-lastSend_<3000)return {};
            std::ostringstream text;text<<"/qqt integrity15 ready "<<manifestSHA256<<' '<<producer_<<' '<<context.uin<<' '<<context.game<<' '<<context.stage;
            for(const auto& module:moduleSpecs)text<<' '<<module.sha256<<' '<<std::hex<<module.timestamp<<' '<<module.imageSize;
            sent_=true;lastSend_=now;return text.str();
        }
        if(pending_.empty()){
            auto fingerprint=Fingerprint(sample);
            if(fingerprint==lastFingerprint_)return {};
            if(sequence_==UINT32_MAX){Clear();return {};}
            ++sequence_;pendingFingerprint_=fingerprint;
            std::ostringstream text;text<<"/qqt integrity15 report "<<challenge_<<' '<<context.uin<<' '<<context.game<<' '<<context.stage<<' '<<sequence_<<' '<<fingerprint;
            pending_=text.str();sent_=false;
        }
        if(sent_&&now-lastSend_<3000)return {};
        sent_=true;lastSend_=now;return pending_;
    }
    bool Control(uint32_t sourceUIN,uint32_t identity,const std::string& text) {
        if(sourceUIN!=0||identity!=0x4000||!bound_)return false;
        const auto fields=Fields(text);
        uint32_t uin=0;
        if(fields.size()<3||fields[0]!="QQT_I15"||!Number(fields[1],uin)||uin!=context_.uin)return false;
        if(fields[2]=="READY"){
            uint32_t game=0,stage=0,room=0;
            if(fields.size()!=9||!Hex(fields[3],32)||!Number(fields[4],game)||!Number(fields[5],stage)||
                fields[6]!=manifestSHA256||fields[7]!=producer_||!Number(fields[8],room)||game!=context_.game||stage!=context_.stage||room!=context_.room)return false;
            if(!challenge_.empty())return challenge_==fields[3]; // Late duplicate READY must not reset report sequence.
            challenge_=fields[3];sent_=false;return true;
        }
        if(fields[2]=="ACK"){
            uint32_t sequence=0;
            if(fields.size()!=7||challenge_.empty()||fields[3]!=challenge_||!Number(fields[4],sequence)||sequence!=sequence_||pending_.empty())return false;
            if(fields[5]=="ban_recorded"||fields[5]=="monitor_recorded") {if(!Hex(fields[6],64))return false;}
            else if(fields[5]!="no_confirmed_change"||!fields[6].empty())return false;
            lastFingerprint_=pendingFingerprint_;pending_.clear();sent_=false;return true;
        }
        return false;
    }
    const Context& Scope() const{return context_;}
    const std::string& Producer() const{return producer_;}
private:
    uint32_t loginUIN_=0,sequence_=0;
    std::array<unsigned char,16> loginIdentity_{};
    Context context_;
    bool bound_=false,sent_=false;
    uint64_t lastSend_=0;
    std::string producer_,challenge_,pending_,lastFingerprint_,pendingFingerprint_;
};
} // namespace QqtIntegrity15
