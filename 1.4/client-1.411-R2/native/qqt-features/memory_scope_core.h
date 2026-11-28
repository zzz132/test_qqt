#pragma once
#include "integrity15_core.h"
#include <array>
#include <cstdint>
#include <limits>
#include <sstream>
#include <string>
#include <vector>

namespace QqtIntegrity15 {
// A source-verified read of this process. Nonzero fields do not authenticate
// a connection. The signed, fresh server scope remains mandatory.
struct NativeView {
    bool known=false, practice=false, viewing=false;
    uint32_t nativeUIN=0;
    uint16_t sectionId=0;
    uintptr_t transportOwner=0, gamePtr=0;
    uint32_t mode=0, nativeStage=0;
    uint64_t noticeGeneration=0;
    bool operator==(const NativeView& b) const {
        return known==b.known && practice==b.practice && viewing==b.viewing &&
            nativeUIN==b.nativeUIN && sectionId==b.sectionId &&
            transportOwner==b.transportOwner && gamePtr==b.gamePtr &&
            mode==b.mode && nativeStage==b.nativeStage &&
            noticeGeneration==b.noticeGeneration;
    }
};

// Pure lease state. The caller serializes every method. This object never
// receives a key, verifies a MAC, reads native memory, sends, or calls a game.
// Accept is only for content whose outer NoticeMAC was already verified by
// the current Monitor session. No Python/public-chat route may invoke it.
class ScopeCore {
public:
    static constexpr uint64_t LeaseMs=1500, RefreshMs=1000, DisabledProbeMs=60000;

    bool SetLogin(uint32_t uin,const std::array<unsigned char,16>& identity) {
        bool nonzero=false;
        for(auto b:identity)nonzero=nonzero||b!=0;
        if(!uin||!nonzero||exhausted_) {Close();return false;}
        if(loginUIN_==uin&&identity_==identity)return true;
        Invalidate();loginUIN_=uin;identity_=identity;clockSeen_=false;
        return !exhausted_;
    }
    void Close() {
        Invalidate();loginUIN_=0;identity_={};clockSeen_=false;
    }
    // Unknown/disconnected/transition invalidates eligibility without
    // revoking login identity. A subsequent Observe plus new server reply is
    // required; this never restores an old lease by inspecting native fields.
    void Invalidate() {ResetScope();hasView_=false;}

    void Observe(const NativeView& view,uint64_t now) {
        if(!Advance(now))return;
        if(!hasView_||!(view_==view)) {
            ResetScope();view_=view;hasView_=true;
        }
    }
    bool NeedsRequest(uint64_t now) {
        if(!Advance(now)||!NativeEligible())return false;
        if(disabledBackoff_&&now-disabledAt_<DisabledProbeMs)return false;
        return !dispatched_||now-lastDispatch_>=RefreshMs;
    }
    std::string Request(uint64_t now,const std::string& nonce) {
        if(!NeedsRequest(now))return {};
        // Retry an outstanding nonce without moving its original deadline.
        // Otherwise a 1000..1499 ms RTT would lose every response forever.
        const bool fresh=!pending_;
        if(fresh&&!Hex(nonce,32))return {};
        const std::string& selected=fresh?nonce:pendingNonce_;
        std::ostringstream stream;
        stream<<"/qqt integrity15 scope "<<loginUIN_<<' '<<selected;
        const auto command=stream.str();
        if(fresh) {
            pendingNonce_=selected;pendingAt_=now;
            pendingNativeGeneration_=nativeGeneration_;pending_=true;
        }
        // Once the 60-second disabled probe is dispatched, normal unacked
        // 1000ms retry/1500ms expiry resumes until another signed answer.
        disabledBackoff_=false;lastDispatch_=now;dispatched_=true;
        return command;
    }
    bool Accept(const std::string& content,uint64_t now) {
        if(!Advance(now)||!pending_||!NativeEligible()||
           pendingNativeGeneration_!=nativeGeneration_)return false;
        const auto fields=ScopeFields(content);
        uint32_t uin=0,room=0,game=0,stage=0,capabilities=0;
        if(fields.size()!=10||fields[0]!="QQT_I15"||fields[2]!="SCOPE"||
           !Number(fields[1],uin)||uin!=loginUIN_||fields[3]!=pendingNonce_||
           !Number(fields[4],room)||room>65535||!Number(fields[5],game)||
           !Number(fields[6],stage)||fields[7]!="1500"||
           !Number(fields[9],capabilities)||(capabilities&~uint32_t(15))||
           (capabilities&3)==3)return false;
        if(fields[8]=="lobby") {
            if(room||game||stage||view_.gamePtr)return false;
        } else if(fields[8]=="room") {
            if(!room||game||stage||view_.gamePtr)return false;
        } else if(fields[8]=="playing") {
            if(!room||!game||!stage||view_.mode!=1||!view_.gamePtr||
               view_.nativeStage!=stage)return false;
        } else return false;
        const bool changed=!lease_||scope_.uin!=uin||scope_.room!=room||
            scope_.game!=game||scope_.stage!=stage||capabilities_!=capabilities;
        if(changed&&!Bump(generation_))return false;
        scope_={};scope_.uin=uin;scope_.room=room;scope_.game=game;scope_.stage=stage;
        capabilities_=capabilities;scope_.online=capabilities!=0;
        scope_.offlineReplay=capabilities==0;scope_.generation=generation_;
        // A zero mask is an authenticated disabled answer, never an online
        // sampling lease. Its backoff survives the short scope lease expiry.
        disabledBackoff_=capabilities==0;disabledAt_=pendingAt_;
        // Deadline belongs to the request, never to response arrival.
        leaseAt_=pendingAt_;lease_=true;pending_=false;pendingNonce_.clear();
        return true;
    }
    Context Current(uint64_t now) {
        const bool clockOK=Advance(now);
        Context unavailable;unavailable.generation=generation_;
        if(!clockOK||!lease_||!capabilities_||!NativeEligible())return unavailable;
        Context result=scope_;result.generation=generation_;return result;
    }
    uint32_t Capabilities(uint64_t now) {
        if(!Advance(now)||!lease_||!NativeEligible())return 0;
        return capabilities_;
    }
    uint64_t Generation() const {return generation_;}
private:
    // SCOPE is an explicit ten-field revision. Keep old Core::Fields and all
    // READY/report/ACK wire shapes unchanged.
    static std::vector<std::string> ScopeFields(const std::string& text) {
        std::vector<std::string> fields;
        if(text.size()>500)return fields;
        size_t start=0;
        for(;;) {
            if(fields.size()==10)return {};
            const auto end=text.find('|',start);
            fields.push_back(text.substr(start,end-start));
            if(end==std::string::npos)return fields;
            start=end+1;
        }
    }
    bool NativeEligible() const {
        return !exhausted_&&loginUIN_&&hasView_&&view_.known&&!view_.practice&&
            !view_.viewing&&view_.mode!=3&&view_.nativeUIN==loginUIN_&&
            view_.sectionId&&view_.transportOwner&&view_.noticeGeneration;
    }
    bool Bump(uint64_t& value) {
        if(value==std::numeric_limits<uint64_t>::max()) {
            exhausted_=true;lease_=pending_=disabledBackoff_=false;
            capabilities_=0;scope_={};pendingNonce_.clear();
            return false;
        }
        ++value;return true;
    }
    void ResetScope() {
        lease_=pending_=dispatched_=disabledBackoff_=false;
        capabilities_=0;scope_={};pendingNonce_.clear();
        (void)Bump(generation_);(void)Bump(nativeGeneration_);
    }
    bool Advance(uint64_t now) {
        if(clockSeen_&&now<lastNow_) {
            ResetScope();hasView_=false;lastNow_=now;return false;
        }
        clockSeen_=true;lastNow_=now;
        if(lease_&&now-leaseAt_>=LeaseMs) {
            lease_=false;capabilities_=0;scope_={};(void)Bump(generation_);
        }
        if(pending_&&now-pendingAt_>=LeaseMs) {
            pending_=false;pendingNonce_.clear();
        }
        return !exhausted_;
    }
    uint32_t loginUIN_=0,capabilities_=0;
    std::array<unsigned char,16> identity_{};
    NativeView view_{};
    Context scope_{};
    std::string pendingNonce_;
    uint64_t generation_=0,nativeGeneration_=0,pendingNativeGeneration_=0;
    uint64_t lastNow_=0,lastDispatch_=0,pendingAt_=0,leaseAt_=0,disabledAt_=0;
    bool hasView_=false,lease_=false,pending_=false,dispatched_=false;
    bool clockSeen_=false,exhausted_=false,disabledBackoff_=false;
};
} // namespace QqtIntegrity15
