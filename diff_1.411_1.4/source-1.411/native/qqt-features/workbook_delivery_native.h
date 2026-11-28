#pragma once
// Included inside qqt_workbook_dispatch after the pinned native helpers.
// Server callbacks only enqueue opaque frames. The scene hooks apply the
// journal and mutate native objects, without assuming a network-thread ABI.
using DeliveryFrame = qqt_delivery::Frame;
enum class Physical { Waiting, Flying, Falling, Prepared, Visible, Destroyed };
struct DeliveryTarget {
    DeliveryFrame target, proof, retirement;
    Physical physical=Physical::Waiting;
    void* object=nullptr;
    int transformSlot=-1;
    uint32_t transformGeneration=0;
    bool consumed=false;
    unsigned char outcome=0;
    bool present=false, returned=false, destroyed=false, retired=false, retirementEvidence=false;
    uint32_t destroyedAt=0;
};
struct DeliveryBatch { std::vector<DeliveryTarget> targets; bool admitted=false; };
struct DeliveryState {
    bool enabled=false, replay=false, closed=false, fault=false, removing=false, recordingBlocked=false;
    uint32_t epoch=0, syncEpoch=0, syncCursor=0;
    uint16_t authority=0;
    DWORD sentAt=0;
    bool haveSent=false;
    uint32_t acknowledged=0;
    uint32_t lastAcceptedMS=0;
    uint32_t brawlAttemptSlot=0;
    qqt_delivery::Journal journal;
    std::map<qqt_delivery::Key,DeliveryBatch> batches;
    std::vector<DeliveryFrame> offer;
    std::map<uint32_t,unsigned> ordinaryDebt;
};
static DeliveryState delivery;
static bool deliveryBoundaryInstalled=false;
static bool deliveryInboxInitialized=false;
static CRITICAL_SECTION deliveryInboxLock;
static std::deque<DeliveryFrame> deliveryInbox;
static unsigned deliveryInboxDropped=0;
using CodecEncode = int (__stdcall*)(void*,uint32_t,void*,uint32_t*,const void*,int);
using CodecDecode = int (__stdcall*)(void*,uint32_t,void*,const void*,int,int);
static CodecEncode deliveryOriginalEncode=nullptr;
static CodecDecode deliveryOriginalDecode=nullptr;
static std::array<void*,7> deliveryCodecMethods{};
inline bool deliveryPinnedModule(const unsigned char* module,uint32_t stamp,uint32_t size) {
    if (!module || read<uint16_t>(module,0)!=IMAGE_DOS_SIGNATURE) return false;
    const uint32_t nt=read<uint32_t>(module,0x3c);
    if (nt<0x40 || nt>0x1000 || read<uint32_t>(module,nt)!=IMAGE_NT_SIGNATURE) return false;
    return read<uint16_t>(module,nt+4)==IMAGE_FILE_MACHINE_I386 &&
        read<uint32_t>(module,nt+8)==stamp && read<uint16_t>(module,nt+24)==IMAGE_NT_OPTIONAL_HDR32_MAGIC &&
        read<uint32_t>(module,nt+24+56)==size;
}
inline bool deliveryPinnedSection(const unsigned char* module) {
    if (deliveryPinnedModule(module,0x524d1bda,0x80000)) return true;
    if (!deliveryPinnedModule(module,0x524d1bda,0x81000)) return false;
    // The shipped staff-badge patch appends this exact section. Its original
    // sender, owner offsets and interface are still pinned below; arbitrary
    // larger DLLs must not be treated as compatible.
    const uint32_t nt=read<uint32_t>(module,0x3c);
    if (read<uint16_t>(module,nt+6)!=9 || read<uint16_t>(module,nt+20)!=0xe0) return false;
    const auto* extra=module+nt+24+0xe0+8*40;
    const char marker[]="QQT-STAFF-BADGES-1";
    return !std::memcmp(extra,".qqtrole",8) && read<uint32_t>(extra,8)==0x500 &&
        read<uint32_t>(extra,12)==0x80000 && read<uint32_t>(extra,16)==0x1000 &&
        read<uint32_t>(extra,36)==0x60000020 &&
        !std::memcmp(module+0x80000,marker,sizeof(marker)-1);
}
static int __stdcall deliveryEncode(void* codec,uint32_t schema,void* output,uint32_t* length,const void* input,int flags) {
    if (schema!=qqt_delivery::Schema) return deliveryOriginalEncode(codec,schema,output,length,input,flags);
    DeliveryFrame f;
    if (!output || !length || !qqt_delivery::decode(input,qqt_delivery::Size,f)) return -1;
    // Native QQTEncoder's encode length is output-only (5A302D starts at zero).
    std::memcpy(output,input,qqt_delivery::Size); *length=qqt_delivery::Size; return 0;
}
static int __stdcall deliveryDecode(void* codec,uint32_t schema,void* output,const void* input,int length,int flags) {
    if (schema!=qqt_delivery::Schema) return deliveryOriginalDecode(codec,schema,output,input,length,flags);
    DeliveryFrame f;
    if (!output || length!=int(qqt_delivery::Size) || !qqt_delivery::decode(input,unsigned(length),f)) return -1;
    std::memcpy(output,input,qqt_delivery::Size); return 0;
}
inline bool deliveryCodec() {
    void* codec=field<void*>(clientLayer(),0x7cc);
    auto* module=reinterpret_cast<unsigned char*>(GetModuleHandleW(L"QQTEncoder.dll"));
    if (!codec || !deliveryPinnedModule(module,0x4dab9d09,0x27000)) return false;
    void** methods=field<void**>(codec,0);
    if (methods==deliveryCodecMethods.data()) return true;
    const unsigned offsets[]={0x1041,0x1091,0x1019,0x1073,0x1082,0x1064,0x1050};
    if (methods!=reinterpret_cast<void**>(module+0x1a138)) return false;
    for (unsigned i=0;i<7;++i) if (methods[i]!=module+offsets[i]) return false;
    if (module[0x1082]!=0xe9 || module+0x1087+read<int32_t>(module,0x1083)!=module+0x144b ||
        module[0x1064]!=0xe9 || module+0x1069+read<int32_t>(module,0x1065)!=module+0x14e3) return false;
    std::copy(methods,methods+7,deliveryCodecMethods.begin());
    deliveryOriginalEncode=reinterpret_cast<CodecEncode>(methods[4]);
    deliveryOriginalDecode=reinterpret_cast<CodecDecode>(methods[5]);
    deliveryCodecMethods[4]=reinterpret_cast<void*>(&deliveryEncode);
    deliveryCodecMethods[5]=reinterpret_cast<void*>(&deliveryDecode);
    field<void**>(codec,0)=deliveryCodecMethods.data(); return true;
}
inline void deliveryReset() { delivery={}; }
inline bool coordinated() { return current(round.game) && delivery.enabled; }
inline void deliveryBegin() {
    const int mode=field<int>(clientLayer(),0x56ee0);
    delivery.enabled=!inPractice() && mode==1;
    delivery.replay=mode==3; delivery.journal.game=round.wireID;
    if ((delivery.enabled || delivery.replay) && (!deliveryBoundaryInstalled || !deliveryCodec() || !round.wireID)) {
        delivery.fault=true; ++queueFaults;
    }
}
inline uint16_t deliveryLocal() {
    void* actor=round.game ? field<void*>(round.game,0x4b38) : nullptr;
    return actor ? field<uint16_t>(actor,0x328) : 0;
}
inline bool deliverySynced() {
    return delivery.epoch && delivery.syncEpoch==delivery.epoch &&
        delivery.syncCursor<=delivery.journal.cursor() && delivery.journal.gaps.empty();
}
inline bool deliveryWriter() {
    void* w=world();
    return !delivery.replay && !delivery.closed && !delivery.fault && deliverySynced() &&
        delivery.authority==deliveryLocal() && w && field<void*>(w,0x3824)==field<void*>(w,0x3830);
}
// IQQTMsgMgr, GUID EC7BDCCD-D0CF-48AD-BA4E-13A3C84461AA, vtable+0xE4.
// NetCenter +0xEBD3 is stdcall(iface, REQUEST_PLAY*, section), ret 12; it
// delegates to the unchanged +0x19436 encoder/authenticated request path.
inline bool deliverySend(const DeliveryFrame& frame) {
    if (!frame.valid() || delivery.replay || !current(round.game) || inPractice()) return false;
    auto* section=reinterpret_cast<unsigned char*>(GetModuleHandleW(L"QQTSection.dll"));
    auto* net=reinterpret_cast<unsigned char*>(GetModuleHandleW(L"NetCenter.dll"));
    void* transport=field<void*>(clientLayer(),0x7d0);
    if (!deliveryPinnedSection(section) || !deliveryPinnedModule(net,0x524d1bd8,0x178d000) ||
        !transport || field<void*>(transport,0)!=section+0x5419c) return false;
    const unsigned char ownerMember[]={0x89,0xbe,0xdc,0x1f,0x01,0x00};
    const unsigned char sectionMember[]={0x66,0x8b,0x96,0x92,0x01,0x00,0x00};
    const unsigned char requestSchema[]={0x68,0xfb,0x03,0x00,0x00};
    const unsigned char senderReturn[]={0xc2,0x0c,0x00};
    if (std::memcmp(section+0xdd10,ownerMember,sizeof(ownerMember)) ||
        std::memcmp(section+0x20fd6,sectionMember,sizeof(sectionMember)) ||
        std::memcmp(net+0x19493,requestSchema,sizeof(requestSchema)) ||
        std::memcmp(net+0xec1b,senderReturn,sizeof(senderReturn))) return false;
    void* owner=field<void*>(transport,0x11fdc);
    void* factory=owner ? field<void*>(owner,0x2c) : nullptr;
    if (!factory) return false;
    const unsigned char guid[]={0xcd,0xdc,0x7b,0xec,0xcf,0xd0,0xad,0x48,0xba,0x4e,0x13,0xa3,0xc8,0x44,0x61,0xaa};
    if (std::memcmp(section+0x54340,guid,16) || std::memcmp(net+0x2f540,guid,16) ||
        net[0x10ff]!=0xe9 || net+0x1104+read<int32_t>(net,0x1100)!=net+0xebd3) return false;
    void* sender=nullptr;
    auto query=reinterpret_cast<int (__stdcall*)(void*,const void*,void**)>(field<void**>(factory,0)[5]);
    query(factory,guid,&sender);
    if (!sender || field<void*>(sender,0)!=net+0x2f764 || field<void**>(sender,0)[57]!=net+0x10ff) return false;
    const uint32_t uin=field<uint32_t>(owner,0x1a8);
    const uint16_t sectionID=field<uint16_t>(owner,0x192);
    if (!uin || !sectionID) return false;
    // Native TDR metadata: Uin@0, Time@4, uint16 length@8, 32768 bytes@10.
    // Only the declared 52-byte object is encoded. The whole native capacity
    // is allocated; neither TDR nor the new body can read past this buffer.
    std::vector<unsigned char> request(32778,0);
    std::memcpy(request.data(),&uin,4);
    const uint32_t tag=field<uint32_t>(round.game,0x4b48), schema=qqt_delivery::Schema;
    const uint16_t length=4+qqt_delivery::Size;
    std::memcpy(request.data()+4,&tag,4); std::memcpy(request.data()+8,&length,2);
    std::memcpy(request.data()+10,&schema,4);
    const auto body=qqt_delivery::encode(frame); std::memcpy(request.data()+14,body.data(),body.size());
    auto send=reinterpret_cast<int (__stdcall*)(void*,const void*,uint16_t)>(field<void**>(sender,0)[57]);
    return send(sender,request.data(),sectionID)==0;
}
inline bool deliveryRecord(const DeliveryFrame& f) {
    if (delivery.replay) return true;
    void* recorder=static_cast<unsigned char*>(clientLayer())+0x44e2c;
    const unsigned mode=field<unsigned>(recorder,0x12090);
    if (mode==2 || mode==3) return true; // original recorder is closed/disabled
    const uint32_t before=field<uint32_t>(recorder,0xa08c);
    std::array<unsigned char,0x336> raw{};
    const auto body=qqt_delivery::encode(f);
    const uint32_t at=field<uint32_t>(round.game,0x4b48), schema=qqt_delivery::Schema;
    const uint16_t length=qqt_delivery::Size;
    std::memcpy(raw.data(),&at,4); std::memcpy(raw.data()+4,&schema,4);
    std::memcpy(raw.data()+8,&length,2); std::memcpy(raw.data()+0xa,&f.cursor,4);
    std::memcpy(raw.data()+0xe,body.data(),body.size()); std::memcpy(raw.data()+0x32e,&f.time,4);
    native<void (__thiscall*)(void*,const void*)>(0x5c54f4)(recorder,raw.data());
    // 5C5545..5C5565 increments the write position only after copying into
    // the 1024-record native ring. A full ring leaves it unchanged. Retain
    // the journal gap and retry on a later scene tick before applying it.
    delivery.recordingBlocked=field<uint32_t>(recorder,0xa08c)!=before+1;
    return !delivery.recordingBlocked;
}
inline void deliveryRemove(DeliveryTarget& t) {
    if (!t.object) return;
    void* object=t.object; t.object=nullptr; delivery.removing=true;
    native<void (__thiscall*)(void*,void*)>(0x5d9a97)(static_cast<unsigned char*>(world())+0xf10,object);
    delivery.removing=false;
}
inline void deliveryReconcileOrdinary() {
    if (delivery.ordinaryDebt.empty()) return;
    uint32_t* first=nullptr; uint32_t* last=nullptr;
    void* v=native<Vector>(0x5e2bec)(round.dispatcher);
    if (!vectorEntries(v,first,last)) { delivery.fault=true; ++queueFaults; return; }
    std::vector<uint32_t> retained;
    for (auto at=first; at!=last; ++at) {
        auto owed=delivery.ordinaryDebt.find(*at);
        if (owed==delivery.ordinaryDebt.end()) retained.push_back(*at);
        else if (!--owed->second) delivery.ordinaryDebt.erase(owed);
    }
    native<void* (__thiscall*)(void*,uint32_t*,uint32_t*)>(0x5e2c59)(v,first,last);
    round.internalAppend=true;
    for (auto id:retained) native<Append>(0x5e2b40)(round.dispatcher,id);
    round.internalAppend=false;
}
inline void deliveryProof(DeliveryTarget& t,unsigned char outcome) {
    if (t.proof.kind || t.outcome || delivery.closed) return;
    t.proof=t.target; t.proof.kind=qqt_delivery::Prepared; t.proof.outcome=outcome;
    t.proof.cursor=0; t.proof.time=field<uint32_t>(world(),0x3838);
}
inline void deliveryRetirement(DeliveryTarget& t) {
    if (t.retirement.kind || t.retired || !t.retirementEvidence || !deliveryWriter() ||
        (t.outcome!=qqt_delivery::Created && t.proof.outcome!=qqt_delivery::Created)) return;
    t.retirement=t.target; t.retirement.kind=qqt_delivery::Retire; t.retirement.outcome=t.consumed?qqt_delivery::Consumed:qqt_delivery::Created;
    t.retirement.epoch=delivery.epoch; t.retirement.cursor=0; t.retirement.time=t.destroyedAt;
}
inline bool deliveryCellFree(const DeliveryTarget& target,void* except=nullptr) {
    const unsigned row=target.target.row,col=target.target.col;
    if(cellFree(row,col,except))return true;
    if(target.outcome!=qqt_delivery::Created || field<unsigned>(round.game,0x18)!=218 || !QqtSceneLanding::bossFlight ||
       !cellFree(row,col,nullptr,false))
        return false;

    // The owner already confirmed this landing. A peer can still have a
    // locally relocated item at that cell. Move that item through the same
    // reservation path so both clients can show the confirmed bird target.
    // Never move another journal-owned object, a tile, or a live hazard.
    auto* map=static_cast<unsigned char*>(world())+0xf10;
    void* v=native<void* (__thiscall*)(void*,int,int)>(0x5d9b59)(map,row,col);
    uint32_t* first=nullptr;uint32_t* last=nullptr;
    if(!vectorEntries(v,first,last))return false;
    std::vector<void*> displaced;
    for(auto at=first;at!=last;++at) {
        void* object=reinterpret_cast<void*>(uintptr_t(*at));
        if(object==except || field<uint32_t>(object,0xc)==44 ||
           (QqtSceneLanding::waiting && QqtSceneLanding::waiting(object)))continue;
        bool journalOwned=false;
        for(const auto& pair:delivery.batches)for(const auto& t:pair.second.targets)
            if(t.object==object)journalOwned=true;
        if(!journalOwned && std::find(displaced.begin(),displaced.end(),object)==displaced.end())
            displaced.push_back(object);
    }
    for(auto* object:displaced)QqtSceneLanding::bossFlight(round.game,object,short(row),short(col),400,0);
    return cellFree(row,col,except);
}
inline void deliveryMakeVisible(DeliveryTarget& t) {
    if (round.ended || field<int>(round.game,8)!=1 || delivery.closed || delivery.fault || !t.object || t.destroyed || t.physical!=Physical::Prepared || t.outcome!=qqt_delivery::Created ||
        !deliveryCellFree(t,t.object)) return;
    void** methods=field<void**>(t.object,0);
    t.physical=Physical::Visible;
    reinterpret_cast<void (__thiscall*)(void*)>(methods[9])(t.object);
    round.transforms.landed(t.object);
}
inline bool deliveryApply(const DeliveryFrame& f) {
    if (delivery.closed) return false;
    if(f.kind==qqt_delivery::Supply) {
        if(round.transforms.mask || round.brawl.enabled || round.desert)return false;
        if(f.scene&qqt_brawl::Policy) {
            void* rule=field<void*>(round.game,0x4ea4);
            if(!rule || field<int>(rule,8)!=4)return false;
            round.brawl.configure(round.itemSeed,f.scene==qqt_brawl::Policy);
        }
        round.desert=(f.scene&qqt_delivery::DesertSupply)!=0;
        round.transforms.configure(f.scene&~(qqt_brawl::Policy|qqt_delivery::DesertSupply),f.count,round.itemSeed,f.due==30000 && !round.desert);
        for(auto& early:round.earlyTransforms)if(round.transforms.birth(early.object,early.scene,false) && early.destroyed)
            round.transforms.retire(early.object,early.consumed);
        round.earlyTransforms.clear();return true;
    }
    if (f.kind==qqt_delivery::Epoch) {
        if (delivery.epoch==UINT32_MAX || f.epoch!=delivery.epoch+1) return false;
        for (const auto& pair:delivery.batches) if (!pair.second.admitted) return false;
        delivery.epoch=f.epoch; delivery.authority=f.author;
        delivery.syncEpoch=0; delivery.offer.clear(); return true;
    }
    if (!delivery.epoch || f.epoch!=delivery.epoch) return false;
    if (f.kind==qqt_delivery::Closed) { delivery.closed=true; return true; }
    auto found=delivery.batches.find(f.key());
    if (f.kind==qqt_delivery::Target) {
        if (f.author!=delivery.authority) return false;
        if (found==delivery.batches.end()) {
            if (delivery.batches.size()>=qqt_delivery::MaxRecords/2) return false;
            DeliveryBatch batch; batch.targets.resize(f.count);
            found=delivery.batches.emplace(f.key(),std::move(batch)).first;
        }
        auto& b=found->second;
        if (b.admitted || b.targets.size()!=f.count || b.targets[f.slot].present) return false;
        if (f.ordinal && (f.ordinal>round.quotas.size() || round.quotas[f.ordinal-1].scene!=f.scene ||
            round.quotas[f.ordinal-1].due!=f.due || f.due>f.time)) return false;
        for (const auto& t:b.targets) if (t.present && ((t.target.row==f.row && t.target.col==f.col) ||
            (f.ordinal && t.target.ordinal==f.ordinal))) return false;
        b.targets[f.slot].target=f; b.targets[f.slot].present=true; return true;
    }
    if (found==delivery.batches.end() || found->second.targets.size()!=f.count) return false;
    auto& b=found->second;
    if (f.kind==qqt_delivery::Accepted) {
        if (b.admitted) return false;
        for (const auto& t:b.targets) if (!t.present || (t.target.ordinal &&
            round.quotas[t.target.ordinal-1].status!=Status::Pending)) return false;
        unsigned unresolved=0;
        for (const auto& pair:delivery.batches) if (pair.second.admitted) for (const auto& old:pair.second.targets) if (!old.outcome) {
            ++unresolved;
            for (const auto& t:b.targets) if (t.target.row==old.target.row && t.target.col==old.target.col) return false;
        }
        if (unresolved+b.targets.size()>64) return false;
        auto brawlNext=round.brawl;
        if(brawlNext.fixed) {
            const uint32_t at=b.targets.front().target.time;
            if(unresolved || !brawlNext.tripReady(at))return false;
            brawlNext.lastTripMS=at;
        }
        if(brawlNext.enabled)for(const auto& t:b.targets)
            if(!brawlNext.admit(t.target.scene,t.target.ordinal,t.target.time))return false;
        round.brawl=brawlNext;
        b.admitted=true;
        // The ledger starts its supply interval at the admitted scene time, even if no bird takes off.
        delivery.lastAcceptedMS=b.targets.front().target.time;
        for (auto& t:b.targets) {
            if(managedTransformation(t.target.scene)) {
                t.transformSlot=round.transforms.reserve(t.target.scene,t.target.ordinal!=0);
                t.transformGeneration=round.transforms.generation(t.transformSlot);
                // Non-writers need no matching synthetic native queue entry.
                // The authenticated accepted batch owns the refill on peers.
                if(!t.target.ordinal && round.offeredTransform==t.target.scene) {
                    if(!round.brawl.enabled)++delivery.ordinaryDebt[t.target.scene];
                    round.offeredTransform=0;
                }
                if(t.target.ordinal)round.quotas[t.target.ordinal-1].status=Status::Queued;
            } else if (t.target.ordinal) round.quotas[t.target.ordinal-1].status=Status::Queued;
            else if(!round.brawl.enabled)++delivery.ordinaryDebt[t.target.scene];
        }
        if (!delivery.offer.empty() && delivery.offer.front().key()==f.key()) delivery.offer.clear();
        deliveryReconcileOrdinary(); rebuildDelayed(); return true;
    }
    if (f.kind==qqt_delivery::Retired) {
        auto& t=b.targets[f.slot];
        if (!b.admitted || !t.target.sameTarget(f) || t.outcome!=qqt_delivery::Created || t.retired) return false;
        t.consumed=f.outcome==qqt_delivery::Consumed;
        round.transforms.landed(t.object);
        round.transforms.retire(t.object,t.consumed);
        round.transforms.retireFlight(t.transformSlot,t.consumed,t.transformGeneration);
        t.retired=true; t.destroyed=true; deliveryRemove(t); t.physical=Physical::Destroyed; return true;
    }
    if (f.kind!=qqt_delivery::Committed || !b.admitted) return false;
    auto& t=b.targets[f.slot];
    if (t.outcome || !t.target.sameTarget(f)) return false;
    t.outcome=f.outcome;
    if(round.brawl.enabled)round.brawl.result(f.scene,f.ordinal,f.time,f.outcome==qqt_delivery::Created);
    if (f.outcome==qqt_delivery::Returned) {
        deliveryRemove(t); t.physical=Physical::Destroyed;
        if (!t.returned) {
            if(managedTransformation(f.scene)) {
                if(f.ordinal){round.transforms.returnInitial(t.transformSlot,t.transformGeneration);round.quotas[f.ordinal-1].status=Status::Pending;}
                else round.transforms.returned(t.transformSlot,t.transformGeneration);
            }
            else if (f.ordinal) round.quotas[f.ordinal-1].status=Status::Pending;
            else if(!round.brawl.enabled)native<Append>(0x5e2b40)(round.dispatcher,f.scene);
            t.returned=true;
        }
    } else {
        if (f.ordinal) round.quotas[f.ordinal-1].status=Status::Landed;
        // An old host's uncommitted prepared object may have disappeared
        // before the new host supplied this creation. That earlier epoch's
        // retirement does not retire the later authoritative creation.
        if (t.retirement.kind && t.retirement.epoch<f.epoch) {
            t.retirement={}; t.retirementEvidence=false;
        }
        // A native deletion stays final locally even if it preceded the
        // commit. Targets that never produced an object can still be recovered.
        deliveryRetirement(t);
        deliveryMakeVisible(t);
    }
    rebuildDelayed(); return true;
}
inline void deliveryApplyPending() {
    if (!coordinated() || delivery.fault) return;
    DeliveryFrame next;
    while (delivery.journal.next(next)) {
        if (!deliveryRecord(next)) return;
        if (!deliveryApply(next)) { delivery.fault=true; ++queueFaults; return; }
        delivery.journal.commit(next);
    }
}
inline void deliveryAccept(const DeliveryFrame& frame) {
    if (!coordinated() || delivery.fault || frame.game!=round.wireID) return;
    if (frame.kind==qqt_delivery::Synchronized) {
        if (frame.epoch<delivery.epoch || frame.cursor>qqt_delivery::MaxRecords) return;
        delivery.syncEpoch=frame.epoch; delivery.syncCursor=frame.cursor; return;
    }
    if (frame.cursor>delivery.journal.cursor() && frame.cursor-delivery.journal.cursor()>256) { ++queueFaults; return; }
    if (!delivery.journal.enqueue(frame)) { delivery.fault=true; ++queueFaults; return; }
    deliveryApplyPending();
}
inline void deliveryReplay(const void* body) {
    DeliveryFrame frame;
    if (!delivery.replay || !qqt_delivery::decode(body,qqt_delivery::Size,frame) || frame.game!=round.wireID) return;
    if (!delivery.enabled) {
        // Old QBV files retain the legacy scoped receiver. A new recording's
        // first journal entry precedes its first offer and opts into QDL1.
        if (frame.kind!=qqt_delivery::Epoch || frame.cursor!=1 || !round.seen.empty()) { ++queueFaults; return; }
        delivery.enabled=true;
    }
    deliveryAccept(frame);
}
static void __fastcall deliveryServer(void* layer,void*,int length,const void* bytes) {
    // Proven virtual slot 0x7A1A84 is GetDataFromServer(int, bytes), ret 8.
    // The distinct GetDataFromPlayer slot 0x7A1A88 cannot enter this boundary.
    if (length>=4 && bytes && read<uint32_t>(bytes,0)==qqt_delivery::Schema) {
        DeliveryFrame f;
        if (layer==clientLayer() && length==int(qqt_delivery::Size+4) &&
            qqt_delivery::decode(static_cast<const unsigned char*>(bytes)+4,qqt_delivery::Size,f)) {
            EnterCriticalSection(&deliveryInboxLock);
            if (deliveryInbox.size()<512) deliveryInbox.push_back(f); else ++deliveryInboxDropped;
            LeaveCriticalSection(&deliveryInboxLock);
        }
        return;
    }
    native<void (__thiscall*)(void*,int,const void*)>(0x5a23bc)(layer,length,bytes);
}
inline void deliveryDrain() {
    if (!deliveryInboxInitialized) return;
    std::deque<DeliveryFrame> pending;
    EnterCriticalSection(&deliveryInboxLock);
    pending.swap(deliveryInbox);
    const unsigned dropped=deliveryInboxDropped; deliveryInboxDropped=0;
    LeaveCriticalSection(&deliveryInboxLock);
    if (dropped) ++queueFaults; // Resume repairs the gap; never invent a result.
    if (!coordinated() || delivery.replay) return;
    for (const auto& frame:pending) deliveryAccept(frame);
    deliveryApplyPending();
}
inline bool deliveryInstallBoundary() {
    auto* slot=reinterpret_cast<void**>(0x7a1a84);
    if (*slot==reinterpret_cast<void*>(&deliveryServer)) return deliveryBoundaryInstalled;
    if (*slot!=reinterpret_cast<void*>(0x5a23bc) || *reinterpret_cast<void**>(0x7a1a88)!=reinterpret_cast<void*>(0x5a2544)) return false;
    if (!deliveryInboxInitialized) { InitializeCriticalSection(&deliveryInboxLock); deliveryInboxInitialized=true; }
    void* replacement=reinterpret_cast<void*>(&deliveryServer);
    if (!writeCode(slot,&replacement,sizeof(replacement))) return false;
    deliveryBoundaryInstalled=true; return true;
}
inline bool deliveryReceive(const void* body) {
    // Legacy peer/server copies are proposals, never new outcomes. Their
    // authoritative replacement is the server journal, with complete identity.
    if (!body || body!=incomingBody || !incoming.valid || incoming.source!=Source::Network ||
        incoming.game!=round.wireID || incoming.generation!=round.generation ||
        incoming.player!=deliveryLocal() || !deliveryWriter() || round.ended) return true;
    if (!delivery.offer.empty()) return true;
    const auto* b=static_cast<const unsigned char*>(body);
    const unsigned ordinary=b[4], delayed=b[0x185], count=ordinary+delayed;
    if (ordinary>64 || delayed>32 || !count || count>64 || !incoming.sequence) { ++queueFaults; return true; }
    const qqt_delivery::Key key{incoming.player,incoming.sequence};
    if (delivery.batches.find(key)!=delivery.batches.end()) return true;
    std::vector<DeliveryFrame> offer; std::array<bool,195> cells{}; std::array<bool,qqt_brawl::MaxPending> ordinals{};
    uint32_t* first=nullptr; uint32_t* last=nullptr;
    if (!vectorEntries(static_cast<unsigned char*>(round.dispatcher)+0x230,first,last)) { ++queueFaults; return true; }
    std::vector<uint32_t> available; if (first) available.assign(first,last);
    for (unsigned i=0;i<count;++i) {
        DeliveryFrame f; f.kind=qqt_delivery::Register; f.game=round.wireID; f.epoch=delivery.epoch;
        f.author=key.author; f.sequence=key.sequence; f.count=uint16_t(count); f.slot=uint16_t(i); f.time=read<uint32_t>(body,0);
        if (i<ordinary) {
            f.scene=read<uint32_t>(body,5+i*6); f.row=b[9+i*6]; f.col=b[10+i*6];
            auto at=std::find(available.begin(),available.end(),f.scene);
            if (at==available.end()) { ++queueFaults; return true; } available.erase(at);
        } else {
            const unsigned j=i-ordinary; f.scene=read<uint32_t>(body,0x186+j*8); f.due=read<uint32_t>(body,0x18a+j*8);
            f.row=b[0x286+j]; f.col=b[0x2a6+j];
            for (unsigned n=0;n<round.quotas.size();++n) if (!ordinals[n] && round.quotas[n].status==Status::Pending &&
                round.quotas[n].scene==f.scene && round.quotas[n].due==f.due) { ordinals[n]=true; f.ordinal=uint16_t(n+1); break; }
            if (!f.ordinal || f.due>f.time) { ++queueFaults; return true; }
        }
        if (!f.valid() || cells[f.row*15+f.col] || deliveryReserved(f.row,f.col)) { ++queueFaults; return true; }
        cells[f.row*15+f.col]=true; offer.push_back(f);
    }
    delivery.offer=std::move(offer); delivery.haveSent=false; return true;
}
inline bool deliveryReserved(unsigned row,unsigned col) {
    for (const auto& f:delivery.offer) if (f.row==row && f.col==col) return true;
    for (const auto& pair:delivery.batches) if (pair.second.admitted)
        for (const auto& t:pair.second.targets) if (t.target.row==row && t.target.col==col &&
            t.outcome!=qqt_delivery::Returned && t.physical!=Physical::Visible && !t.destroyed) return true;
    return false;
}
inline void deliveryFlush() {
    if (delivery.replay || delivery.closed || delivery.fault || round.ended) return;
    const DWORD now=GetTickCount();
    if (delivery.haveSent && now-delivery.sentAt<1000) return;
    delivery.sentAt=now; delivery.haveSent=true;
    // This timer only retransmits immutable facts and requests missing pages.
    // It never declares success/failure or changes physical/quota state.
    DeliveryFrame control; control.kind=qqt_delivery::Resume; control.game=round.wireID;
    control.epoch=delivery.epoch; control.cursor=delivery.journal.cursor();
    if (!deliverySend(control)) { ++queueFaults; return; }
    if (delivery.epoch && delivery.acknowledged<delivery.journal.cursor()) {
        control.kind=qqt_delivery::Ack;
        if (deliverySend(control)) delivery.acknowledged=control.cursor;
    }
    unsigned budget=64;
    // A submitted retirement remains an immutable positive fact from its
    // elected epoch even when the writer changes while its response is lost.
    for (auto& pair:delivery.batches) for (auto& t:pair.second.targets) {
        deliveryRetirement(t);
        if (!budget || t.retired || t.outcome!=qqt_delivery::Created || !t.retirement.kind) continue;
        deliverySend(t.retirement); --budget;
    }
    if (!deliveryWriter()) return;
    for (const auto& f:delivery.offer) { if (!budget) break; deliverySend(f); --budget; }
    for (auto& pair:delivery.batches) for (auto& t:pair.second.targets) {
        if (!budget || t.outcome || !t.proof.kind) continue;
        auto proof=t.proof; proof.epoch=delivery.epoch; deliverySend(proof); --budget;
    }
}
inline unsigned deliveryLive() {
    unsigned live=unsigned(delivery.offer.size());
    for(const auto& pair:delivery.batches) if(pair.second.admitted)
        for(const auto& t:pair.second.targets) if(!t.retired && t.outcome!=qqt_delivery::Returned) ++live;
    return live;
}
inline void deliveryBindTransformSlots() {
    // The authenticated journal may overtake a peer's native pickup event.
    // Legacy policies wait for a real slot. Periodic policies can reserve a
    // fresh lifetime without deleting a still-live object. Migration retains it.
    if(!round.transforms.mask)return;
    for(auto& pair:delivery.batches)if(pair.second.admitted)for(auto& t:pair.second.targets) {
        if(t.transformSlot>=0 || !managedTransformation(t.target.scene))continue;
        t.transformSlot=round.transforms.reserve(t.target.scene,t.target.ordinal!=0);
                t.transformGeneration=round.transforms.generation(t.transformSlot);
        if(t.transformSlot<0)continue;
        if(t.outcome==qqt_delivery::Returned) {if(t.target.ordinal)round.transforms.returnInitial(t.transformSlot,t.transformGeneration);else round.transforms.returned(t.transformSlot,t.transformGeneration);}
        else if(t.retired)round.transforms.retireFlight(t.transformSlot,t.consumed,t.transformGeneration);
    }
}
inline unsigned char deliveryReady() {
    deliveryDrain();
    deliveryBindTransformSlots();
    if (!deliveryWriter() || round.ended || field<int>(round.game,8)!=1 || !delivery.offer.empty() ||
        !delivery.ordinaryDebt.empty() || field<unsigned char>(round.dispatcher,4)) return 0;
    for (const auto& pair:delivery.batches) if (pair.second.admitted)
        for (const auto& t:pair.second.targets) if (!t.outcome || (managedTransformation(t.target.scene) && t.transformSlot<0)) return 0;
    const uint32_t now=field<uint32_t>(world(),0x3838);
    if(round.brawl.fixed && (!round.brawl.tripReady(now) || delivery.brawlAttemptSlot==now/30000))return 0;
    const auto* rule=field<void*>(round.game,0x4ea4);
    const uint32_t last=rule && read<int>(rule,8)==5 ?
        delivery.lastAcceptedMS : field<uint32_t>(round.dispatcher,0x3c4);
    if (round.desert) {
        const auto slot=now/30000;
        if(slot<=round.desertAttemptSlot || slot<=delivery.lastAcceptedMS/30000)return 0;
        round.desertAttemptSlot=slot;
    } else if (!round.brawl.enabled && (round.box ? !qqt_box_pickups::maySupply(now,last,deliveryLive()) : now<last || now-last<30000)) return 0;
    uint32_t* first=nullptr; uint32_t* end=nullptr;
    if (!vectorEntries(static_cast<unsigned char*>(round.dispatcher)+0x230,first,end)) { ++queueFaults; return 0; }
    if(round.brawl.enabled)prepareBrawl(now);else prepareTransformation();
    if(!vectorEntries(static_cast<unsigned char*>(round.dispatcher)+0x230,first,end))return 0;
    // A trip with no usable cells stays pending until the next scheduled slot.
    if(round.brawl.fixed)delivery.brawlAttemptSlot=now/30000;
    if (first!=end) return 1;
    for (const auto& q:round.quotas) if (q.status==Status::Pending && q.due<=now && (!round.brawl.enabled || round.brawl.extra(now))) return 1;
    return 0;
}
inline void deliveryMove(void* object,int row,int col) {
    for (auto& pair:delivery.batches) for (auto& t:pair.second.targets)
        if (t.physical==Physical::Flying && t.target.row==row && t.target.col==col && field<uint32_t>(object,0xc)==t.target.scene) {
            t.object=object; t.physical=Physical::Falling; return;
        }
}
inline bool deliveryLanding(void* object) {
    for (auto& pair:delivery.batches) for (auto& t:pair.second.targets) if (t.object==object && t.physical==Physical::Falling) {
        t.physical=Physical::Prepared;
        if (!t.outcome && deliveryWriter()) deliveryProof(t,cellFree(t.target.row,t.target.col,object)?qqt_delivery::Created:qqt_delivery::Returned);
        deliveryMakeVisible(t); return true;
    }
    return false;
}
inline void deliveryDestroyed(void* object) {
    if (delivery.removing) return;
    for (auto& pair:delivery.batches) for (auto& t:pair.second.targets) if (t.object==object) {
        t.retirementEvidence=t.physical==Physical::Visible || (deliveryWriter() && t.proof.outcome==qqt_delivery::Created);
        t.consumed=managedTransformation(t.target.scene) && field<void*>(object,0x2c)!=nullptr;
        if(t.retirementEvidence)round.transforms.landed(object);
        t.destroyedAt=world() ? field<uint32_t>(world(),0x3838) : 0;
        t.object=nullptr; t.destroyed=true; t.physical=Physical::Destroyed;
        // A previously submitted Created fact is immutable even if the object
        // is subsequently destroyed while the response is in flight.
        if (!t.outcome && deliveryWriter()) deliveryProof(t,qqt_delivery::Returned);
        deliveryRetirement(t);
    }
}
inline void deliveryCancel() { delivery.closed=true; delivery.offer.clear(); }
inline void deliverySceneTick() { deliveryDrain(); if (!round.ended) deliveryFlush(); }
inline bool deliveryCanDrop(uint32_t scene,unsigned row,unsigned col) {
    for (auto& pair : delivery.batches) for (auto& t : pair.second.targets) {
        if (t.physical != Physical::Flying || t.retired || t.outcome == qqt_delivery::Returned ||
            t.target.scene != scene || t.target.row != row || t.target.col != col) continue;
        if (deliveryCellFree(t)) return true;
        t.physical = Physical::Waiting;
        if (deliveryWriter()) deliveryProof(t,qqt_delivery::Returned);
        return false;
    }
    return false;
}
inline void deliveryTick(int elapsed) {
    deliveryDrain();
    if (delivery.closed || delivery.fault || field<uint32_t>(world(),0x3838)<=round.lastScene) return;
    deliveryReconcileOrdinary();
    deliveryBindTransformSlots();
    while (elapsed>0 && field<unsigned char>(round.dispatcher,4)) {
        const int count=field<int>(round.dispatcher,0x240);
        if (count<0 || count>64) { delivery.fault=true; ++queueFaults; return; }
        const int step=std::min(elapsed,100);
        round.creatingBird=true;native<void (__thiscall*)(void*,int)>(0x5e259d)(round.dispatcher,step);round.creatingBird=false; elapsed-=step;
    }
    if (!field<unsigned char>(round.dispatcher,4)) {
        for (auto& pair:delivery.batches) for (auto& t:pair.second.targets) if (t.physical==Physical::Flying) {
            // Native completion is positive evidence that its column-based
            // animation missed this target. Materialize the SAME authorized
            // target once through the map factory, with real landing callback.
            if(materializeBirdTarget(t.target.scene,t.target.row,t.target.col))continue;
            t.physical=Physical::Waiting;if(deliveryWriter())deliveryProof(t,qqt_delivery::Returned);
        }
        for (auto& pair:delivery.batches) for (auto& t:pair.second.targets) {
            // A host change may occur after this client's positive callback.
            // The new writer may reuse its retained fact, never a timeout.
            if (deliveryWriter() && !t.outcome && !t.proof.kind) {
                if (t.physical==Physical::Prepared)
                    deliveryProof(t,cellFree(t.target.row,t.target.col,t.object)?qqt_delivery::Created:qqt_delivery::Returned);
                else if (t.destroyed) deliveryProof(t,qqt_delivery::Returned);
            }
        }
        std::array<unsigned char,64*6> targets{}; std::array<bool,195> cells{}; unsigned count=0;
        for (auto& pair:delivery.batches) if (pair.second.admitted) for (auto& t:pair.second.targets) {
            if(managedTransformation(t.target.scene) && t.transformSlot<0)continue;
            deliveryMakeVisible(t);
            if (count==64 || t.destroyed || t.physical!=Physical::Waiting || t.outcome==qqt_delivery::Returned ||
                (!t.outcome && deliveryWriter() && t.proof.kind)) continue;
            if (!deliveryCellFree(t)) { if (deliveryWriter()) deliveryProof(t,qqt_delivery::Returned); continue; }
            if (cells[t.target.row*15+t.target.col]) continue;
            cells[t.target.row*15+t.target.col]=true;
            std::memcpy(targets.data()+count*6,&t.target.scene,4); targets[count*6+4]=t.target.row; targets[count*6+5]=t.target.col;
            ++count; t.physical=Physical::Flying;
        }
        if (count) {
            native<void (__thiscall*)(void*,int,const void*)>(0x5e24b6)(round.dispatcher,int(count),targets.data());
            native<void (__thiscall*)(void*)>(0x5e24ef)(round.dispatcher);
        }
    }
    round.lastScene=field<uint32_t>(world(),0x3838); deliveryFlush();
}

// Read on the UI thread only. No account/UIN, token, pointer or transport key
// is included; this does not flush, resend or advance the scene.
static PyObject* deliveryStatus(PyObject*,PyObject*) {
    unsigned unresolved=0, visible=0, retired=0, debt=0;
    for (const auto& pair:delivery.batches) if (pair.second.admitted) for (const auto& t:pair.second.targets) {
        if (!t.outcome) ++unresolved;
        if (t.physical==Physical::Visible && !t.destroyed) ++visible;
        if (t.retired) ++retired;
    }
    for (const auto& entry:delivery.ordinaryDebt) debt+=entry.second;
    char gameID[9]{}; wsprintfA(gameID,"%08lX",static_cast<unsigned long>(round.wireID));
    return buildValue("{s:s,s:i,s:i,s:i,s:i,s:i,s:i,s:i,s:i,s:i,s:i,s:i,s:i,s:i,s:i,s:i,s:i,s:i,s:i}",
        "game_hex",gameID,"installed",int(installed),"enabled",int(delivery.enabled),
        "replay",int(delivery.replay),"fault",int(delivery.fault),"closed",int(delivery.closed),
        "epoch",int(delivery.epoch),"cursor",int(delivery.journal.cursor()),"sync_epoch",int(delivery.syncEpoch),
        "sync_cursor",int(delivery.syncCursor),"authority",int(delivery.authority),"offer_slots",int(delivery.offer.size()),
        "unresolved",int(unresolved),"visible",int(visible),"retired",int(retired),"ordinary_debt",int(debt),
        "synced",int(deliverySynced()),"queue_faults",int(queueFaults),"recording_blocked",int(delivery.recordingBlocked));
}
