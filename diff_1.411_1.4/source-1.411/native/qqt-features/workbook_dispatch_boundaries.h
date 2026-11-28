#pragma once
#include <array>
#include <deque>
#include <utility>
#include <vector>
#include <map>
#include "workbook_delivery_protocol.h"
#include "scene_landing.h"
#include "box_pickup_schedule.h"
#include "overflow_supply.h"
#include "brawl_wave.h"
#include "boss_transform_supply.h"
#include "activity_pickups.h"
#include "bird_flight_progress.h"

// Pinned x86 Client.exe. All callbacks are on its scene/UI thread.
namespace qqt_workbook_dispatch {
static bool installed = false;
static unsigned queueFaults = 0;
static uint64_t nextGeneration = 0;
constexpr unsigned BodySize = 0x2c6, MaxSeen = 8192, MaxDeferred = 64;
struct Rect { int left, top, width, height; };
using Select = void* (__thiscall*)(void*, void*, int, Rect);
using Append = void (__thiscall*)(void*, uint32_t);
using Vector = void* (__thiscall*)(void*);
using Event = void (__thiscall*)(void*, int, void*, unsigned char*);
template<class T> inline T read(const void* p, unsigned offset) {
    T value{};
    std::memcpy(&value, static_cast<const unsigned char*>(p)+offset, sizeof(value));
    return value;
}
inline bool vectorEntries(void* v, uint32_t*& first, uint32_t*& last) {
    if (!v) return false;
    first = field<uint32_t*>(v, 4); last = field<uint32_t*>(v, 8);
    const auto start = uintptr_t(first), stop = uintptr_t(last), capacity = uintptr_t(field<void*>(v, 12));
    return stop >= start && capacity >= stop && (stop-start)%4 == 0 &&
        (capacity-start)%4 == 0 && (start || (!stop && !capacity)) && stop-start <= 4*8192;
}
inline bool workbookMap(void* game) {
    if (!game) return false;
    const unsigned map = field<unsigned>(game, 0x18);
    void* rule = field<void*>(game, 0x4ea4);
    if (!rule) return false;
    const int id = field<int>(rule, 8);
    if (id==5 || (id==8 && qqt_box_pickups::map(map))) return true;
    return ((map >= 901 && map <= 923) || map == 212 || map == 216) ? id == 1 :
        id == 4 && ((map >= 1001 && map <= 1026) || map == 4001 || map == 4002);
}
enum class Status { Pending, Queued, Flying, Falling, Landed, Cancelled };
enum class Source { Network, Replay, Practice };
struct Quota { uint32_t scene, due; Status status; };
struct Identity {
    uint64_t generation = 0;
    uint32_t game = 0, sequence = 0;
    uint16_t player = 0;
    Source source = Source::Network;
    bool valid = false;
    bool operator==(const Identity& b) const {
        return generation == b.generation && game == b.game && sequence == b.sequence &&
            player == b.player && source == b.source;
    }
};
struct Target {
    uint32_t scene = 0, ordinal = 0;
    unsigned char row = 0, col = 0;
    Status status = Status::Queued;
    void* object = nullptr;
    int transformSlot=-1;
    uint32_t transformGeneration=0;
};
struct Batch { Identity key; uint32_t at = 0; std::vector<Target> targets; };
struct Seen { Identity key; std::array<unsigned char, BodySize> body{}; };
struct ProducerPlan {
    uint64_t generation = 0;
    uint32_t game = 0, time = 0;
    uintptr_t callsite = 0;
    bool valid = false;
    const void* sentBody = nullptr;
    std::vector<uint32_t> ordinary, cells;
    std::vector<std::pair<uint32_t,uint32_t>> delayed;
};
struct Round {
    void* game = nullptr;
    void* dispatcher = nullptr;
    uint64_t generation = 0;
    uint32_t wireID = 0, itemSeed = 0, lastScene = 0;
    bool managed = false, ended = false, box = false;
    bool desert = false;
    uint32_t desertAttemptSlot = 0;
    std::array<bool,150> desertOpening{};
    std::vector<void*> desertBossDrops;
    qqt_boss_supply::Pool transforms;
    qqt_brawl::Wave brawl;
    struct EarlyTransform { void* object; uint32_t scene; bool consumed=false,destroyed=false; };
    std::vector<EarlyTransform> earlyTransforms;
    uint32_t offeredTransform=0;
    bool creatingBird=false, internalAppend=false;
    std::map<void*,uint32_t> boxVisible;
    std::vector<Quota> quotas;
    std::vector<Seen> seen;
    std::deque<Batch> deferred;
    Batch active;
    ProducerPlan producer;
};
static Round round;
static Identity incoming, localSent;
static const void* incomingBody = nullptr;
inline void deliveryReset();
inline void deliveryBegin();
inline bool coordinated();
inline bool deliveryReceive(const void* body);
inline bool deliveryReserved(unsigned row, unsigned col);
inline unsigned char deliveryReady();
inline void deliveryTick(int elapsed);
inline bool deliveryCanDrop(uint32_t scene,unsigned row,unsigned col);
inline void deliverySceneTick();
inline void deliveryMove(void* object, int row, int col);
inline bool deliveryLanding(void* object);
inline void deliveryDestroyed(void* object);
inline void deliveryCancel();
inline void deliveryReplay(const void* body);
inline void deliveryDrain();
inline unsigned deliveryLive();
inline void* world() { return round.game ? static_cast<unsigned char*>(round.game)+0x1310 : nullptr; }
inline bool current(void* game) {
    return installed && game && round.managed && round.game == game && field<void*>(clientLayer(), 0x7d4) == game;
}
inline bool missingRequiredBoundary(void* game) {
    if (!game || current(game) || field<void*>(clientLayer(),0x7d4)!=game) return false;
    void* rule=field<void*>(game,0x4ea4);
    const int id=rule ? field<int>(rule,8) : 0;
    // 5B64FB initializes world+3108 == game+4418. A failed hook install
    // must not silently fall back to the truncating legacy receiver/supply.
    return workbookMap(game) || id==1 || id==4;
}
inline bool managedTransformation(uint32_t id) {
    return current(round.game) && !round.ended && round.transforms.mask && qqt_boss_supply::transformation(id);
}
using SupplyFactory=void* (__thiscall*)(void*,uint32_t,uint32_t);
inline void excludeBossDropFromBird(void* game, void* object) {
    if(!current(game) || round.ended)return;
    const auto id=field<unsigned>(game,0x18);
    if(id!=310 && id!=311)return;
    auto& drops=round.desertBossDrops;
    if(std::find(drops.begin(),drops.end(),object)==drops.end())drops.push_back(object);
}
inline bool desertBird(void* game, void* exploded) {
    if(!current(game) || !round.desert || round.ended)return false;
    if(exploded && field<uint8_t>(exploded,0x18)==1 &&
       std::find(round.desertBossDrops.begin(),round.desertBossDrops.end(),exploded)==round.desertBossDrops.end()) {
        const auto scene=field<uint32_t>(exploded,0xc);
        if(scene<round.desertOpening.size() && round.desertOpening[scene] && !qqt_boss_supply::transformation(scene))
            native<Append>(0x5e2b40)(round.dispatcher,scene);
    }
    return true;
}
static SupplyFactory supplyOriginalFactory=nullptr;
static Append supplyOriginalAppend=nullptr;
static void* __fastcall supplyFactory(void* factory,void*,uint32_t id,uint32_t arg) {
    if(!supplyOriginalFactory)return nullptr;
    if(managedTransformation(id) && !round.transforms.allows(id))return nullptr;
    void* object=supplyOriginalFactory(factory,id,arg);
    if(object && managedTransformation(id) && !round.transforms.birth(object,id,round.creatingBird)) {
        // A native BOSS skill must not create extra copies outside the slots.
        native<void (__thiscall*)(void*,void*)>(0x5cc57e)(factory,object);return nullptr;
    }
    if(object && current(round.game) && !round.ended && !round.transforms.mask && qqt_boss_supply::transformation(id) && round.earlyTransforms.size()<195)
        round.earlyTransforms.push_back({object,id,false,false});
    return object;
}
static void __fastcall supplyAppend(void* dispatcher,void*,uint32_t id) {
    // The native explosion has two recycle paths. Neither owns an extra
    // transformation: the exact object's retirement owns that slot instead.
    if(managedTransformation(id) && dispatcher==round.dispatcher && !round.internalAppend)return;
    if(current(round.game) && round.brawl.enabled && dispatcher==round.dispatcher && !round.internalAppend)return;
    if(supplyOriginalAppend)supplyOriginalAppend(dispatcher,id);
}
inline bool pendingTransformation() {
    if(!round.transforms.periodic)return false;
    const auto now=field<uint32_t>(world(),0x3838);
    for(const auto& q:round.quotas)if(q.status==Status::Pending && q.due<=now && round.transforms.allows(q.scene))return true;
    return false;
}
inline void clearOfferedTransformation() {
    if(!round.offeredTransform)return;
    uint32_t* first=nullptr;uint32_t* last=nullptr;
    if(!vectorEntries(static_cast<unsigned char*>(round.dispatcher)+0x230,first,last)){++queueFaults;return;}
    for(auto* at=first;at!=last;++at)if(*at==round.offeredTransform){native<void* (__thiscall*)(void*,uint32_t*)>(0x5bd6a1)(static_cast<unsigned char*>(round.dispatcher)+0x230,at);break;}
    round.offeredTransform=0;
}
inline void cleanTransformationQueue() {
    if(!round.transforms.periodic && !round.desert)return;
    uint32_t* first=nullptr;uint32_t* last=nullptr;
    void* queue=static_cast<unsigned char*>(round.dispatcher)+0x230;
    if(!vectorEntries(queue,first,last)){++queueFaults;return;}
    bool kept=false;
    for(auto* at=first;at!=last;) {
        if(!qqt_boss_supply::transformation(*at)){++at;continue;}
        if(!kept && *at==round.offeredTransform){kept=true;++at;continue;}
        const auto index=at-first;
        native<void* (__thiscall*)(void*,uint32_t*)>(0x5bd6a1)(queue,at);
        if(!vectorEntries(queue,first,last)){++queueFaults;return;}
        at=first+index;
    }
    if(!kept)round.offeredTransform=0;
}
inline void prepareTransformation() {
    if(!round.transforms.mask)return;
    // Before the policy arrived, the original explosion code may have queued
    // a duplicate. Object retirement already owns that recycled lifetime.
    cleanTransformationQueue();
    // A destroyed kind overrides an unsent random proposal. Otherwise consume
    // an eligible initial reserve before manufacturing another new object.
    const uint32_t returned=round.transforms.recycled();
    if(!returned && pendingTransformation()){clearOfferedTransformation();return;}
    const uint32_t id=round.transforms.next();if(!id)return;
    if(round.offeredTransform==id)return;
    clearOfferedTransformation();if(round.offeredTransform)return;
    round.internalAppend=true;native<Append>(0x5e2b40)(round.dispatcher,id);round.internalAppend=false;
    round.offeredTransform=id;
}
inline void prepareBrawl(uint32_t now) {
    if(!round.brawl.enabled)return;
    uint32_t* first=nullptr;uint32_t* last=nullptr;
    void* queue=native<Vector>(0x5e2bec)(round.dispatcher);
    if(!vectorEntries(queue,first,last)){++queueFaults;return;}
    native<void* (__thiscall*)(void*,uint32_t*,uint32_t*)>(0x5e2c59)(queue,first,last);
    round.offeredTransform=0;round.internalAppend=true;
    for(int g=0;g<4;++g)if(round.brawl.available(g,now)) {
        const uint32_t scene=g?round.brawl.choiceFor(g):round.transforms.next();
        if(!scene)continue;
        native<Append>(0x5e2b40)(round.dispatcher,scene);
        if(!g)round.offeredTransform=scene;
    }
    round.internalAppend=false;
}
inline void rebuildDelayed() {
    unsigned count = 0;
    for (const auto& q : round.quotas) if (q.status == Status::Pending) {
        if(count==64)break; // native storage stays fixed; managed ordinals retain the tail
        field<uint32_t>(round.dispatcher, 0x2c+count*8) = q.scene;
        field<uint32_t>(round.dispatcher, 0x30+count*8) = q.due;
        ++count;
    }
    field<unsigned>(round.dispatcher, 0x22c) = count;
}
inline void cancel(void* game) {
    if (!current(game) || round.ended) return;
    round.ended = true;
    deliveryCancel();
    for (auto& q : round.quotas) if (q.status != Status::Landed) q.status = Status::Cancelled;
    for (auto& t : round.active.targets) if (t.status != Status::Landed) t.status = Status::Cancelled;
    round.deferred.clear();
    round.producer = {};
    field<unsigned char>(round.dispatcher, 4) = 0;
    field<int>(round.dispatcher, 0x240) = 0;
    rebuildDelayed();
    incoming = {}; localSent = {}; incomingBody = nullptr;
}
static void __fastcall begin(void* dispatcher, void*, const void* data) {
    // Actual GAME_BEGIN initialization is the generation boundary. Authority
    // changes never reinitialize this ledger or sample the quota again.
    incoming = {}; localSent = {}; incomingBody = nullptr; deliveryReset(); round = {};
    if (!data || !dispatcher) return;
    void* w = field<void*>(dispatcher, 0x14);
    void* game = w ? field<void*>(w, 0x37f8) : nullptr;
    void* rule = game ? field<void*>(game, 0x4ea4) : nullptr;
    const int nativeRule = rule ? field<int>(rule, 8) : 0;
    const unsigned types = read<unsigned char>(data, 0x25b);
    const bool managed = workbookMap(game) || nativeRule == 1 || nativeRule == 4;
    if (!managed) {
        native<void (__thiscall*)(void*, const void*)>(0x5e2975)(dispatcher, data);
        return;
    }
    round.game = game; round.dispatcher = dispatcher;
    round.wireID = read<uint32_t>(data, 0); round.itemSeed = read<uint32_t>(data, 0x0c);
    round.generation = ++nextGeneration;
    round.managed = true; round.ended = true; // invalid begin remains closed
    round.box = nativeRule==8 && qqt_box_pickups::map(field<unsigned>(game,0x18));
    field<unsigned char>(dispatcher, 4) = 0;
    const auto map=field<unsigned>(game,0x18);
    if(nativeRule==1 && map>=301 && map<=329) {
        // 5B6498 passes GAME_BEGIN.NewItems to the native wall generator.
        const unsigned types=read<uint8_t>(data,0x33d);
        for(unsigned i=0;i<std::min(types,32U);++i) {
            const auto scene=read<uint32_t>(data,6*i+0x33e);
            if(scene<round.desertOpening.size())round.desertOpening[scene]=true;
        }
    }
    field<int>(dispatcher, 0x240) = 0;
    field<int>(dispatcher, 0x22c) = 0;
    field<uint32_t>(dispatcher, 0x3c4) = 0;
    uint32_t* first = nullptr; uint32_t* last = nullptr;
    if (!vectorEntries(static_cast<unsigned char*>(dispatcher)+0x230, first, last)) { ++queueFaults; return; }
    void* ordinary = native<Vector>(0x5e2bec)(dispatcher);
    if (!vectorEntries(ordinary, first, last)) { ++queueFaults; return; }
    native<void* (__thiscall*)(void*, uint32_t*, uint32_t*)>(0x5e2c59)(ordinary, first, last);
    unsigned count = 0;
    if (types > 32) { ++queueFaults; return; }
    for (unsigned i = 0; i < types; ++i) {
        const auto quantity = read<int16_t>(data, 0x260+i*6);
        const auto id = read<uint32_t>(data, 0x25c+i*6);
        const unsigned limit=nativeRule==4?qqt_brawl::MaxPending:64;
        if (quantity <= 0 || !id || id > 149 || count+unsigned(quantity) > limit) { ++queueFaults; return; }
        count += unsigned(quantity);
    }
    if(nativeRule==4) {
        // GAME_BEGIN.Items may contain 67 authored overflow objects. Never let
        // the legacy initializer write them past its fixed 64-entry array.
        std::array<unsigned char,0x5ae> copy{};std::memcpy(copy.data(),data,copy.size());copy[0x25b]=0;
        native<void (__thiscall*)(void*, const void*)>(0x5e2975)(dispatcher,copy.data());
        uint32_t seed=round.itemSeed;
        for(unsigned i=0;i<types;++i)for(unsigned n=0;n<read<uint16_t>(data,0x260+i*6);++n)
            round.quotas.push_back({read<uint32_t>(data,0x25c+i*6),qqt_brawl::pendingDue(seed),Status::Pending});
        rebuildDelayed();
    } else {
        native<void (__thiscall*)(void*, const void*)>(0x5e2975)(dispatcher, data);
        for (unsigned i = 0; i < count; ++i)
            round.quotas.push_back({field<uint32_t>(dispatcher, 0x2c+i*8),
                field<uint32_t>(dispatcher, 0x30+i*8), Status::Pending});
    }
    if (round.box) {
        std::vector<uint32_t> scenes;
        for (const auto& q:round.quotas) { if (!qqt_box_pickups::scene(q.scene)) { ++queueFaults; return; } scenes.push_back(q.scene); }
        round.quotas.clear();
        // Pinned 5E298C reads the decoded GAME_BEGIN ItemSeed at +0x0c.
        for (const auto& q:qqt_box_pickups::expand(read<uint32_t>(data,0x0c),scenes))
            round.quotas.push_back({q.scene,q.due,Status::Pending});
        rebuildDelayed();
    }
    round.ended = false;
    // Practice uses the local queue for authored overflow and recycled items.
    // Only a server supply record enables the repeating brawl waves.
    deliveryBegin();
}
static void __fastcall destroyDispatcher(void* dispatcher, void*) {
    if (round.dispatcher == dispatcher) {
        // The layer may already have detached its game pointer. Destruction
        // is a definite lifetime boundary and needs no current-pointer guess.
        round.ended = true;
        deliveryCancel();
        for (auto& q : round.quotas) if (q.status != Status::Landed) q.status = Status::Cancelled;
        for (auto& t : round.active.targets) {
            if (t.status != Status::Landed) t.status = Status::Cancelled;
            t.object = nullptr;
        }
        round.deferred.clear(); round.producer = {}; round.managed = false;
        incoming = {}; localSent = {}; incomingBody = nullptr;
    }
    native<void (__thiscall*)(void*)>(0x5e2465)(dispatcher);
}
inline bool cellFree(unsigned row, unsigned col, void* except = nullptr, bool items = true) {
    if (row >= 13 || col >= 15 || !world()) return false;
    if (items && QqtSceneLanding::bossReserved && QqtSceneLanding::bossReserved(round.game,row,col)) return false;
    using At = void* (__thiscall*)(void*, int, int);
    for (unsigned offset : {0xe78U, 0xe2cU})
        if (native<At>(0x5d865c)(static_cast<unsigned char*>(world())+offset, int(row), int(col))) return false;
    const uintptr_t lookups[] = {0x5d3bd3, 0x5e59e5, 0x5d9b59};
    const unsigned offsets[] = {0xf40, 0xf8c, 0xf10};
    for (unsigned i = 0; i < (items?3U:2U); ++i) {
        void* v = native<At>(lookups[i])(static_cast<unsigned char*>(world())+offsets[i], int(row), int(col));
        uint32_t* first = nullptr; uint32_t* last = nullptr;
        if (!vectorEntries(v, first, last)) return false;
        for (auto at = first; at != last; ++at) {
            void* object=reinterpret_cast<void*>(uintptr_t(*at));
            if (object!=except && !(i==2 && QqtSceneLanding::waiting && QqtSceneLanding::waiting(object))) return false;
        }
    }
    return true;
}
inline bool reserved(unsigned row, unsigned col) {
    if (coordinated()) return deliveryReserved(row,col);
    const auto owns = [=](const Batch& batch) {
        for (const auto& t : batch.targets)
            if (t.row == row && t.col == col && t.status != Status::Pending &&
                t.status != Status::Landed && t.status != Status::Cancelled) return true;
        return false;
    };
    if (owns(round.active)) return true;
    for (const auto& b : round.deferred) if (owns(b)) return true;
    return false;
}
inline bool birdReserved(void* game,unsigned row,unsigned col) {
    return current(game) && !round.ended &&
        (reserved(row,col) || qqt_activity_pickups::carrierReserved(round.wireID,row,col));
}
inline unsigned boxLive() {
    if (coordinated()) return deliveryLive();
    unsigned live=unsigned(round.boxVisible.size());
    const auto count=[&](const Batch& batch) { for(const auto& t:batch.targets)
        if(t.status==Status::Queued || t.status==Status::Flying || t.status==Status::Falling) ++live; };
    count(round.active); for(const auto& batch:round.deferred) count(batch);
    return live;
}
inline void retry(Target& t) {
    if (t.status == Status::Pending || t.status == Status::Cancelled || t.status == Status::Landed) return;
    t.object = nullptr; t.status = round.ended ? Status::Cancelled : Status::Pending;
    if (t.ordinal) round.quotas[t.ordinal-1].status = t.status;
    else if (!round.ended && round.brawl.enabled) {
        round.brawl.result(t.scene,0,field<uint32_t>(world(),0x3838),false);
        if(t.transformSlot>=0)round.transforms.returned(t.transformSlot,t.transformGeneration);
    } else if (!round.ended) native<Append>(0x5e2b40)(round.dispatcher, t.scene);
}
inline bool materializeBirdTarget(uint32_t scene,unsigned row,unsigned col);
inline void pump() {
    if (!current(round.game) || round.ended || field<int>(round.game, 8) != 1 || field<unsigned char>(round.dispatcher, 4)) return;
    if (field<uint32_t>(world(), 0x3838) <= round.lastScene) return;
    for (const auto& t : round.active.targets) if (t.status == Status::Falling) return;
    for (auto& t : round.active.targets) if (t.status == Status::Flying && !materializeBirdTarget(t.scene,t.row,t.col)) retry(t);
    for (const auto& t : round.active.targets) if (t.status == Status::Falling) return;
    rebuildDelayed(); round.active = {};
    while (!round.deferred.empty()) {
        round.active = std::move(round.deferred.front()); round.deferred.pop_front();
        std::array<unsigned char, 64*6> targets{};
        unsigned count = 0;
        for (auto& t : round.active.targets) {
            if (!cellFree(t.row, t.col)) { retry(t); continue; }
            std::memcpy(targets.data()+count*6, &t.scene, 4);
            targets[count*6+4] = t.row; targets[count*6+5] = t.col;
            t.status = Status::Flying;
            if (t.ordinal) round.quotas[t.ordinal-1].status = Status::Flying;
            ++count;
        }
        rebuildDelayed();
        if (!count) { round.active = {}; continue; }
        native<void (__thiscall*)(void*, int, const void*)>(0x5e24b6)(round.dispatcher, int(count), targets.data());
        native<void (__thiscall*)(void*)>(0x5e24ef)(round.dispatcher);
        return;
    }
}
inline bool receive(void* receiver, int schema, const void* body) {
    void* game = receiver ? field<void*>(receiver, 4) : nullptr;
    if (schema != 0xfae || !current(game)) return false;
    if (coordinated()) return deliveryReceive(body);
    // Managed bodies cannot reach the original copy/start/consume separately.
    if (!body || body != incomingBody || round.ended || !incoming.valid || incoming.game != round.wireID ||
        incoming.generation != round.generation) { ++queueFaults; return true; }
    if (incoming.source == Source::Network) {
        void* host = field<void*>(world(), 0x3830);
        if (!host || field<uint16_t>(host, 0x328) != incoming.player) { ++queueFaults; return true; }
    }
    const auto* bytes = static_cast<const unsigned char*>(body);
    const unsigned ordinary = bytes[4], delayed = bytes[0x185];
    if (ordinary > 64 || delayed > 32 || ordinary+delayed > 64 || ordinary+delayed == 0) { ++queueFaults; return true; }
    // Unused TDR slots contain unspecified bytes; compare active content only.
    Seen record; record.key = incoming;
    std::memcpy(record.body.data(), bytes, 5+ordinary*6);
    record.body[0x185] = static_cast<unsigned char>(delayed);
    std::memcpy(record.body.data()+0x186, bytes+0x186, delayed*8);
    std::memcpy(record.body.data()+0x286, bytes+0x286, delayed);
    std::memcpy(record.body.data()+0x2a6, bytes+0x2a6, delayed);
    for (const auto& old : round.seen) if (old.key == incoming) {
        if (old.body != record.body) ++queueFaults;
        return true;
    }
    if (round.seen.size() >= MaxSeen || round.deferred.size() >= MaxDeferred) { ++queueFaults; return true; }
    Batch batch; batch.key = incoming; batch.at = read<uint32_t>(body, 0);
    std::array<bool, 195> cells{};
    std::array<bool, qqt_brawl::MaxPending> selected{};
    auto brawlNext=round.brawl;
    auto transformsNext=round.transforms;
    for (unsigned i = 0; i < ordinary+delayed; ++i) {
        Target t;
        if (i < ordinary) {
            t.scene = read<uint32_t>(body, 5+i*6); t.row = bytes[9+i*6]; t.col = bytes[10+i*6];
        } else {
            const unsigned j = i-ordinary;
            t.scene = read<uint32_t>(body, 0x186+j*8); t.row = bytes[0x286+j]; t.col = bytes[0x2a6+j];
            const uint32_t due = read<uint32_t>(body, 0x18a+j*8);
            if (due > batch.at) { ++queueFaults; return true; }
            for (unsigned q = 0; q < round.quotas.size(); ++q)
                if (!selected[q] && round.quotas[q].status == Status::Pending &&
                    round.quotas[q].scene == t.scene && round.quotas[q].due == due) {
                    selected[q] = true; t.ordinal = q+1; break;
                }
            if (!t.ordinal) { ++queueFaults; return true; }
        }
        if (!t.scene || t.scene > 149 || t.row >= 13 || t.col >= 15 || cells[t.row*15+t.col]) { ++queueFaults; return true; }
        if(brawlNext.enabled) {
            if(!brawlNext.admit(t.scene,t.ordinal,batch.at)){++queueFaults;return true;}
            if(qqt_brawl::group(t.scene)==0) {
                t.transformSlot=transformsNext.reserve(t.scene,t.ordinal!=0);
                if(t.transformSlot<0){++queueFaults;return true;}
                t.transformGeneration=transformsNext.generation(t.transformSlot);
            }
        }
        cells[t.row*15+t.col] = true; batch.targets.push_back(t);
    }
    uint32_t* first = nullptr; uint32_t* last = nullptr;
    if (!vectorEntries(static_cast<unsigned char*>(round.dispatcher)+0x230, first, last)) { ++queueFaults; return true; }
    void* vector = native<Vector>(0x5e2bec)(round.dispatcher); // native registered-ID check/repair
    if (!vectorEntries(vector, first, last)) { ++queueFaults; return true; }
    std::vector<uint32_t> retained;
    if (first) retained.assign(first, last);
    for (unsigned i = 0; i < ordinary; ++i) {
        const auto at = std::find(retained.begin(), retained.end(), batch.targets[i].scene);
        if (at == retained.end()) { ++queueFaults; return true; }
        retained.erase(at);
    }
    // Store the actual deferred body targets before mutating native queues.
    round.deferred.push_back(std::move(batch)); round.seen.push_back(std::move(record));
    round.brawl=brawlNext;round.transforms=std::move(transformsNext);
    native<void* (__thiscall*)(void*, uint32_t*, uint32_t*)>(0x5e2c59)(vector, first, last);
    round.internalAppend=true;
    for (uint32_t id : retained) native<Append>(0x5e2b40)(round.dispatcher, id);
    round.internalAppend=false;
    for (const auto& t : round.deferred.back().targets) if (t.ordinal) round.quotas[t.ordinal-1].status = Status::Queued;
    rebuildDelayed(); // only the next advancing scene tick may start a bird
    return true;
}
inline void* selectCells(void* w, void* result, int requested, Rect rect, uintptr_t callsite) {
    if (!current(round.game) || w != world()) return native<Select>(0x5b8574)(w, result, requested, rect);
    auto& plan = round.producer;
    plan = {}; plan.generation = round.generation; plan.game = round.wireID;
    plan.time = field<uint32_t>(w, 0x3838); plan.callsite = callsite;
    // 60E3A6 (actor rectangle) and 60E400 (whole map) are ALTERNATIVE
    // branches. Both pass ordinary.size + due.size and return a hidden vector,
    // not a count in EAX. Their common builder fills ordinary first and uses
    // the rest of that SAME vector for delayed entries (60E440..60E53E).
    uint32_t* first = nullptr; uint32_t* last = nullptr;
    bool valid = !round.ended && vectorEntries(static_cast<unsigned char*>(round.dispatcher)+0x230, first, last);
    const unsigned ordinaryAvailable = valid && first ? unsigned(last-first) : 0;
    if (valid && first) {
        unsigned ordinary=0,transform=0;
        // Put the one transform first so lack of cells cannot starve it.
        if(round.transforms.mask)for(auto* at=first;at!=last;++at)if(qqt_boss_supply::transformation(*at) && !transform && round.transforms.allows(*at)) { plan.ordinary.push_back(*at);++transform; }
        const unsigned limit=round.desert?64-transform:round.brawl.enabled?3:qqt_overflow_supply::perPass(round.itemSeed,plan.time);
        for(auto* at=first;at!=last && ordinary<limit;++at) {
            if(round.transforms.mask && qqt_boss_supply::transformation(*at))continue;
            plan.ordinary.push_back(*at);++ordinary;
        }
    }
    const unsigned pending = field<unsigned>(round.dispatcher, 0x22c);
    valid = valid && pending <= 64;
    std::vector<std::pair<uint32_t,uint32_t>> dueItems;
    if (valid) for (unsigned i = 0; i < pending; ++i) {
        const uint32_t scene = field<uint32_t>(round.dispatcher,0x2c+i*8);
        const uint32_t due = field<uint32_t>(round.dispatcher,0x30+i*8);
        if (due <= plan.time) dueItems.emplace_back(scene,due);
    }
    valid = valid && requested >= 0 && unsigned(requested) == ordinaryAvailable+dueItems.size();
    bool ordinaryTransform=false,pendingTransform=false;
    for(auto scene:plan.ordinary)ordinaryTransform|=round.transforms.mask && qqt_boss_supply::transformation(scene);
    // Initial reserved transformations share the single transform allowance.
    if(round.transforms.periodic && !ordinaryTransform)for(const auto& q:dueItems)if(round.transforms.allows(q.first)) {plan.delayed.push_back(q);pendingTransform=true;break;}
    for(const auto& q:dueItems)if(!round.transforms.periodic || !qqt_boss_supply::transformation(q.first))plan.delayed.push_back(q);
    for (const auto scene : plan.ordinary) valid = valid && scene && scene <= 149;
    for (const auto& item : plan.delayed) valid = valid && item.first && item.first <= 149;
    const unsigned ordinaryBudget = unsigned(plan.ordinary.size());
    unsigned normalCount=0;for(auto id:plan.ordinary)if(!round.transforms.mask || !qqt_boss_supply::transformation(id))++normalCount;
    const unsigned passLimit=qqt_overflow_supply::perPass(round.itemSeed,plan.time);
    const unsigned overflowLimit=round.desert?0:round.brawl.enabled?round.brawl.extra(plan.time):passLimit-std::min(passLimit,normalCount);
    const unsigned delayedBudget = std::min(unsigned(plan.delayed.size()), std::min(overflowLimit+unsigned(pendingTransform),64U-ordinaryBudget));
    unsigned budget = valid ? ordinaryBudget+delayedBudget : 0;
    if (round.box) budget=std::min(budget,qqt_box_pickups::LiveLimit-std::min(qqt_box_pickups::LiveLimit,boxLive()));
    if (!valid) ++queueFaults;

    // Enumerate first, then filter reservations before random reduction. Asking
    // the old selector for only 'budget' could randomly pick reserved cells and
    // then return an empty batch while usable cells still exist elsewhere.
    void* value = native<Select>(0x5b8574)(w, result, budget ? 195 : 0, rect);
    if (!vectorEntries(result, first, last)) { ++queueFaults; return value; }
    std::array<bool,195> cells{}; // shared by ordinary AND delayed allocations
    for (auto at = first; at != last;) {
        const unsigned row = *at & 0xffff, col = *at >> 16;
        if (row >= 13 || col >= 15 || cells[row*15+col] || birdReserved(round.game,row,col) ||
            (QqtSceneLanding::bossReserved && QqtSceneLanding::bossReserved(round.game,row,col))) {
            const auto index = at-first;
            native<void* (__thiscall*)(void*, uint32_t*)>(0x5bd6a1)(result, at);
            if (!vectorEntries(result, first, last)) { ++queueFaults; return value; }
            at = first+index;
        } else { cells[row*15+col] = true; ++at; }
    }
    unsigned available = first ? unsigned(last-first) : 0;
    while (available > budget) {
        // Same native scene RNG and vector erase as 5B8704..5B8719.
        const unsigned index = native<uint32_t (__thiscall*)(void*)>(0x40f722)(static_cast<unsigned char*>(round.game)+0x10)%available;
        native<void* (__thiscall*)(void*, uint32_t*)>(0x5bd6a1)(result, first+index);
        if (!vectorEntries(result, first, last)) { ++queueFaults; return value; }
        available = first ? unsigned(last-first) : 0;
    }
    plan.ordinary.resize(std::min(ordinaryBudget,available-unsigned(pendingTransform && available>0)));
    plan.delayed.resize(available-unsigned(plan.ordinary.size()));
    if (first) plan.cells.assign(first,last);
    plan.valid = valid && value == result && available != 0;
    // Source vectors and their index registrations stay untouched. Only
    // receipt admission may consume the prefix; shortages leave the tail for
    // a later batch, including no-cell, no-send and authority-change paths.
    return value;
}
static void* __fastcall selectActorCells(void* w, void*, void* result, int requested, Rect rect) {
    return selectCells(w,result,requested,rect,0x60e3a6);
}
static void* __fastcall selectWorldCells(void* w, void*, void* result, int requested, Rect rect) {
    return selectCells(w,result,requested,rect,0x60e400);
}
inline bool boundProducerBody(void* body) {
    const auto& p=round.producer;
    if(!body || !p.valid || p.generation!=round.generation || p.game!=round.wireID || round.ended)return false;
    auto* b=static_cast<unsigned char*>(body);std::memset(b+4,0,BodySize-4);
    std::memcpy(b,&p.time,4);b[4]=static_cast<unsigned char>(p.ordinary.size());b[0x185]=static_cast<unsigned char>(p.delayed.size());
    for(unsigned i=0;i<p.ordinary.size();++i) {
        std::memcpy(b+5+i*6,&p.ordinary[i],4);b[9+i*6]=static_cast<unsigned char>(p.cells[i]&0xffff);b[10+i*6]=static_cast<unsigned char>(p.cells[i]>>16);
    }
    for(unsigned i=0;i<p.delayed.size();++i) {
        std::memcpy(b+0x186+i*8,&p.delayed[i].first,4);std::memcpy(b+0x18a+i*8,&p.delayed[i].second,4);
        b[0x286+i]=static_cast<unsigned char>(p.cells[p.ordinary.size()+i]&0xffff);b[0x2a6+i]=static_cast<unsigned char>(p.cells[p.ordinary.size()+i]>>16);
    }
    return true;
}
inline bool producerBodyMatches(const void* body) {
    const auto& p = round.producer;
    if (!body || !p.valid || p.generation != round.generation || p.game != round.wireID || round.ended) return false;
    const auto* b = static_cast<const unsigned char*>(body);
    const unsigned ordinary = unsigned(p.ordinary.size()), delayed = unsigned(p.delayed.size());
    if (ordinary+delayed != p.cells.size() || ordinary+delayed > 64 || delayed > 32 ||
        b[4] != ordinary || b[0x185] != delayed || read<uint32_t>(body,0) != p.time) return false;
    for (unsigned i = 0; i < ordinary; ++i)
        if (read<uint32_t>(body,5+i*6) != p.ordinary[i] || b[9+i*6] != (p.cells[i]&0xffff) ||
            b[10+i*6] != (p.cells[i]>>16)) return false;
    for (unsigned i = 0; i < delayed; ++i)
        if (read<uint32_t>(body,0x186+i*8) != p.delayed[i].first || read<uint32_t>(body,0x18a+i*8) != p.delayed[i].second ||
            b[0x286+i] != (p.cells[ordinary+i]&0xffff) || b[0x2a6+i] != (p.cells[ordinary+i]>>16)) return false;
    return true;
}
inline unsigned char ready(void* dispatcher) {
    void* w = dispatcher ? field<void*>(dispatcher, 0x14) : nullptr;
    void* game = w ? field<void*>(w, 0x37f8) : nullptr;
    if (!current(game)) return native<unsigned char (__thiscall*)(void*)>(0x5e280c)(dispatcher);
    if (coordinated()) return deliveryReady();
    if (round.ended || field<int>(game, 8) != 1 || field<unsigned char>(dispatcher, 4) ||
        !round.active.targets.empty() || !round.deferred.empty() || field<void*>(w, 0x3824) != field<void*>(w, 0x3830)) return 0;
    const uint32_t now = field<uint32_t>(w, 0x3838), last = field<uint32_t>(dispatcher, 0x3c4);
    if (!round.brawl.enabled && (round.box ? !qqt_box_pickups::maySupply(now,last,boxLive()) : now < last || now-last < 30000)) return 0;
    uint32_t* first = nullptr; uint32_t* end = nullptr;
    if (!vectorEntries(static_cast<unsigned char*>(dispatcher)+0x230, first, end)) { ++queueFaults; return 0; }
    if(round.brawl.enabled)prepareBrawl(now);else prepareTransformation();
    if (!vectorEntries(static_cast<unsigned char*>(dispatcher)+0x230, first, end))return 0;
    if (first != end) return 1;
    for (const auto& q : round.quotas) if (q.status == Status::Pending && q.due <= now && (!round.brawl.enabled || round.brawl.extra(now))) return 1;
    return 0; // bypass rule-4 random append and its 15-second extra supply
}
// The native caller initializes only the low 16 bits of the coordinate slots.
static void __fastcall moveCreated(void* manager, void*, void* object, short row, short col, int duration, int flags) {
    native<void (__thiscall*)(void*, void*, short, short, int, int)>(0x5d9bbf)(manager, object, row, col, duration, flags);
    if (!current(round.game) || round.ended || manager != static_cast<unsigned char*>(world())+0xf10) return;
    if (coordinated()) { deliveryMove(object,row,col); return; }
    for (auto& t : round.active.targets)
        if (t.status == Status::Flying && t.row == row && t.col == col && field<uint32_t>(object, 0xc) == t.scene) {
            t.object = object; t.status = Status::Falling;
            if (t.ordinal) round.quotas[t.ordinal-1].status = Status::Falling;
            return;
        }
}
// This is a recovery for a positively completed native flight, never a
// timer/ACK guess. Both the factory and final landing callback are real.
inline bool materializeBirdTarget(uint32_t scene,unsigned row,unsigned col) {
    if(!current(round.game) || round.ended || !cellFree(row,col) || !supplyOriginalFactory)return false;
    const bool previous=round.creatingBird;round.creatingBird=true;
    void* object=supplyFactory(nullptr,nullptr,scene,12);
    round.creatingBird=previous;
    if(!object)return false;
    void* map=static_cast<unsigned char*>(world())+0xf10;
    native<void (__thiscall*)(void*,short,short)>(0x5cce0a)(object,short(row),short(col));
    native<void (__thiscall*)(void*,void*)>(0x5d9a79)(map,object);
    moveCreated(map,nullptr,object,short(row),short(col),400,0);
    return true;
}
static void __stdcall completeLanding(void* object) {
    if (coordinated() && deliveryLanding(object)) return;
    Target* owned = nullptr;
    if (current(round.game) && !round.ended)
        for (auto& t : round.active.targets) if (t.object == object && t.status == Status::Falling) { owned = &t; break; }
    if (owned && !cellFree(owned->row, owned->col, object)) {
        // The native motion helper has finished. This is the last virtual call
        // in 5CCFC0; its intact epilogue never dereferences a removed object.
        retry(*owned);
        native<void (__thiscall*)(void*, void*)>(0x5d9a97)(static_cast<unsigned char*>(world())+0xf10, object);
        return;
    }
    if (!owned && QqtSceneLanding::finishBossFlight && QqtSceneLanding::finishBossFlight(object)) return;
    void** methods = field<void**>(object, 0);
    reinterpret_cast<void (__thiscall*)(void*)>(methods[9])(object);
    if (owned) {
        if (round.box) round.boxVisible[object]=owned->scene;
        owned->object = nullptr; owned->status = Status::Landed;
        if (owned->ordinal) round.quotas[owned->ordinal-1].status = Status::Landed;
        if(round.brawl.enabled)round.brawl.result(owned->scene,owned->ordinal,field<uint32_t>(world(),0x3838),true);
        round.transforms.landed(object);
    }
}
static void __fastcall destroyObject(void* factory, void*, void* object) {
    if(QqtSceneLanding::retire)QqtSceneLanding::retire(object);
    auto& excluded=round.desertBossDrops;
    const auto drop=std::find(excluded.begin(),excluded.end(),object);
    if(drop!=excluded.end())excluded.erase(drop);
    if(current(round.game) && !round.ended && !round.transforms.mask && object)
        for(auto& early:round.earlyTransforms)if(early.object==object && !early.destroyed) { early.destroyed=true;early.consumed=field<void*>(object,0x2c)!=nullptr; }
    if (round.box) round.boxVisible.erase(object);
    if (coordinated()) deliveryDestroyed(object);
    if(object && managedTransformation(field<uint32_t>(object,0xc)))round.transforms.retire(object,field<void*>(object,0x2c)!=nullptr);
    if (current(round.game) && !round.ended)
        for (auto& t : round.active.targets) if (t.object == object && t.status == Status::Falling) retry(t);
    native<void (__thiscall*)(void*, void*)>(0x5cc57e)(factory, object);
}
static bool __stdcall birdCanDrop(const unsigned char* target) {
    if (!round.creatingBird) return true;
    const uint32_t scene = read<uint32_t>(target,0);
    const unsigned row = target[4], col = target[5];
    if (coordinated()) return deliveryCanDrop(scene,row,col);
    if (cellFree(row,col)) return true;
    for (auto& t : round.active.targets) {
        if (t.status == Status::Flying && t.scene == scene && t.row == row && t.col == col) {
            retry(t);
            break;
        }
    }
    return false;
}

static void __fastcall tickBird(void* dispatcher, void*, int elapsed) {
    using Tick = void (__thiscall*)(void*, int);
    if (!current(round.game) || dispatcher != round.dispatcher) { native<Tick>(0x5e259d)(dispatcher, elapsed); return; }
    if (field<int>(round.game, 8) == 2) { cancel(round.game); return; }
    if (round.ended || field<int>(round.game, 8) != 1 || elapsed <= 0) return;
    if (coordinated()) { deliveryTick(elapsed); return; }
    if (field<uint32_t>(world(), 0x3838) <= round.lastScene) return;
    while (elapsed > 0 && field<unsigned char>(dispatcher, 4)) {
        const int count = field<int>(dispatcher, 0x240);
        if (count < 0 || count > 64) { ++queueFaults; cancel(round.game); return; }
        const int step = std::min(elapsed, 100); // no skipped native columns
        round.creatingBird=true;native<Tick>(0x5e259d)(dispatcher, step);round.creatingBird=false; elapsed -= step;
    }
    pump();
    round.lastScene = field<uint32_t>(world(), 0x3838);
}
inline void sceneTick(void* game) {
    if (!current(game)) return;
    if (field<int>(game, 8) == 2) cancel(game);
    else if (coordinated()) deliverySceneTick();
}

// pushfd/pushad snapshot in processor-defined stack order.
struct Registers { uint32_t edi, esi, ebp, esp, ebx, edx, ecx, eax, flags; };
// At 5E25D9: EBX=dispatcher, [EBP+8]=this tick's int elapsed, and the
// just-completed CRT conversion is in EAX. 5E24EF initializes the owning
// scene at +14, its launch clock at +3C4, and integer progress at +10.
// This hook is inside the shared native flight, so ordinary competitive,
// workbook, adventure, practice and replay dispatch all take the same path.
static void __stdcall birdProgress(Registers* r) {
    void* dispatcher=reinterpret_cast<void*>(uintptr_t(r->ebx));
    if (!dispatcher || read<uint32_t>(dispatcher,0)!=qqt_bird_flight::kDispatcherVTable) return;
    void* scene=read<void*>(dispatcher,0x14);
    if (!scene || !read<unsigned char>(dispatcher,4)) return;
    const int elapsed=read<int>(reinterpret_cast<void*>(uintptr_t(r->ebp)),8);
    r->eax=static_cast<uint32_t>(qqt_bird_flight::progress(
        read<uint32_t>(scene,0x3838),read<uint32_t>(dispatcher,0x3c4),elapsed,
        read<int16_t>(dispatcher,0x10),static_cast<int32_t>(r->eax)));
}
inline bool readableContext(uintptr_t at, size_t length) {
    if (at < 0x10000 || !length || at > UINTPTR_MAX-length) return false;
    const uintptr_t end = at+length;
    while (at < end) {
        MEMORY_BASIC_INFORMATION region{};
        if (!VirtualQuery(reinterpret_cast<const void*>(at), &region, sizeof(region)) ||
            region.State != MEM_COMMIT || (region.Protect & (PAGE_GUARD | PAGE_NOACCESS))) return false;
        const DWORD access = region.Protect & 0xff;
        if (access != PAGE_READONLY && access != PAGE_READWRITE && access != PAGE_WRITECOPY &&
            access != PAGE_EXECUTE_READ && access != PAGE_EXECUTE_READWRITE && access != PAGE_EXECUTE_WRITECOPY) return false;
        const uintptr_t next = uintptr_t(region.BaseAddress)+region.RegionSize;
        if (next <= at) return false;
        at = next;
    }
    return true;
}
static void __stdcall peerContext(const Registers* r) {
    incoming = {}; incomingBody = nullptr;
    // 87B9CC is a shared native event dispatch, also reached by CREATE_NPC_BOSS.
    // In that route EBX is schema 0x1389, not a packet pointer. The pushfd/pushad
    // snapshot has return address at esp+4, schema at +8 and body at +12.
    const uintptr_t stack = uintptr_t(r->esp);
    if (!readableContext(stack, 16) || read<uint32_t>(reinterpret_cast<void*>(stack), 8) != 0xfae) return;
    if (!current(reinterpret_cast<void*>(uintptr_t(r->ecx)))) return;
    const void* packet = reinterpret_cast<void*>(uintptr_t(r->ebx));
    const uintptr_t indexSlot = uintptr_t(r->ebp)-8;
    if (!readableContext(uintptr_t(packet), 0xb) || !readableContext(indexSlot, sizeof(uintptr_t))) return;
    const auto indexPtr = read<uintptr_t>(reinterpret_cast<void*>(indexSlot), 0);
    const auto indexBase = uintptr_t(packet)+0xb;
    const unsigned count = read<unsigned char>(packet, 0xa);
    if (!count || count > 64 || indexPtr < indexBase || indexPtr-indexBase >= count*4 || (indexPtr-indexBase)%4) return;
    const unsigned index = unsigned((indexPtr-indexBase)/4);
    if (!readableContext(uintptr_t(packet), 0x113+index*0x336)) return;
    if (read<uint32_t>(packet, 0x10f+index*0x336) != 0xfae) return;
    incoming = {round.generation, read<uint32_t>(packet, 6), read<uint32_t>(packet, 0xb+index*4), read<uint16_t>(packet, 0), Source::Network, true};
    incomingBody = read<const void*>(reinterpret_cast<void*>(uintptr_t(r->esp)+12), 0);
}
static void __stdcall replayContext(const Registers* r) {
    incoming = {}; incomingBody = nullptr;
    if (!current(reinterpret_cast<void*>(uintptr_t(r->ecx)))) return;
    void* replay = field<void*>(clientLayer(), 0x56ed8);
    if (!replay) return;
    const auto first = uintptr_t(replay)+0xa090, at = uintptr_t(r->esi);
    const unsigned count = field<unsigned>(replay, 0xa08c);
    if (at < first || (at-first)%32 || (at-first)/32 >= count) return;
    incoming = {round.generation, round.wireID, uint32_t((at-first)/32+1), 0, Source::Replay, true};
    incomingBody = read<const void*>(reinterpret_cast<void*>(uintptr_t(r->esp)+12), 0);
}
static void __fastcall scopedEvent(void* game, void*, int schema, void* body, unsigned char* handled) {
    if (schema==int(qqt_delivery::Schema)) {
        // Only the structurally verified QBV callback may admit journal data
        // here. Peer bodies never gain server provenance by naming a schema.
        if (current(game) && incoming.valid && incoming.source==Source::Replay && body==incomingBody)
            deliveryReplay(body);
        if (handled) *handled=1;
        incoming={}; incomingBody=nullptr; return;
    }
    native<Event>(0x5c874f)(game, schema, body, handled);
    incoming = {}; incomingBody = nullptr; sceneTick(game);
}
static void __fastcall queuedMessage(void* queue, void*, uint32_t sequence, void* message) {
    if (current(round.game) && read<uint32_t>(message, 4) == 0xfae) {
        void* actor = field<void*>(round.game, 0x4b38);
        localSent = {round.generation, round.wireID, sequence, actor ? field<uint16_t>(actor, 0x328) : uint16_t(0), Source::Network, actor != nullptr};
    }
    native<void (__thiscall*)(void*, uint32_t, void*)>(0x5c5819)(queue, sequence, message);
}
static void __fastcall sendLocal(void* layer, void*, int schema, void* body) {
    localSent = {};
    if (schema == 0xfae && current(round.game)) {
        round.producer.sentBody = nullptr;
        if (!boundProducerBody(body) || !producerBodyMatches(body)) {
            if (round.producer.valid) ++queueFaults;
            return;
        }
        round.producer.sentBody = body;
    }
    native<void (__thiscall*)(void*, int, void*)>(0x5a2f4c)(layer, schema, body);
    // QPR1's offline source has a separate namespace and never authenticates
    // an incoming network body. It cannot reuse stale network metadata.
    if (current(round.game) && inPractice() && !localSent.valid)
        localSent = {round.generation, round.wireID, uint32_t(round.seen.size()+1), 0, Source::Practice, true};
}
static void __fastcall localEvent(void* bus, void*, int schema, void* body) {
    const bool managed = schema == 0xfae && current(round.game);
    if (managed && (round.producer.sentBody != body || !producerBodyMatches(body))) {
        localSent = {}; round.producer = {}; return;
    }
    const Identity saved = incoming;
    const void* savedBody = incomingBody;
    incoming = localSent; localSent = {}; incomingBody = body;
    native<void (__thiscall*)(void*, int, void*)>(0x87960b)(bus, schema, body);
    incoming = saved; incomingBody = savedBody;
    if (managed) round.producer = {};
}
inline void word(std::vector<unsigned char>& code, uintptr_t value) {
    for (unsigned i = 0; i < 4; ++i) code.push_back(static_cast<unsigned char>(value >> (i*8)));
}
inline void* makeStub(void* callback, bool landing) {
    auto* memory = static_cast<unsigned char*>(VirtualAlloc(nullptr, 64, MEM_COMMIT|MEM_RESERVE, PAGE_READWRITE));
    if (!memory) return nullptr;
    QqtMemoryPatchObservationV2::ObserveAllocation(memory, 64);
    std::vector<unsigned char> code;
    if (landing) code = {0x56,0xb8}; // ESI is the object at 5CD05B; callback(ESI)
    else code = {0x9c,0x60,0x54,0xb8}; // callback(saved registers)
    word(code, uintptr_t(callback)); code.insert(code.end(), {0xff,0xd0});
    if (landing) {
        // Return through two NOPs to the untouched 5CD062 epilogue. Both the
        // helper-null and unfinished-motion branches jump directly there;
        // overwriting it with a five-byte call would split those branches.
        code.push_back(0xc3);
    } else {
        code.insert(code.end(), {0x61,0x9d,0xe9});
        word(code, uintptr_t(&scopedEvent)-(uintptr_t(memory)+code.size()+4));
    }
    QqtMemoryPatchObservationV2::WriteGuard observedStub(27, memory, code.data(), code.size());
    std::memcpy(memory, code.data(), code.size());
    DWORD old = 0;
    if (!VirtualProtect(memory, 64, PAGE_EXECUTE_READ, &old)) { QqtMemoryPatchObservationV2::ObservedVirtualFree(memory, 0, MEM_RELEASE); return nullptr; }
    FlushInstructionCache(GetCurrentProcess(), memory, code.size());
    observedStub.Complete(true);
    return memory;
}
inline bool birdLayoutMatches() {
    const unsigned char input[]={0x8b,0x45,0x08,0x66,0x8b,0x4b,0x10,0x66,0x8b,0x73,0x06,0x8d,0x04,0x80};
    const unsigned char output[]={0x66,0x89,0x43,0x10,0x2b,0xf0};
    const unsigned char launch[]={0x8b,0x46,0x14,0x8b,0x88,0x38,0x38,0,0,0xc6,0x46,4,1,0x89,0x8e,0xc4,3,0,0};
    const unsigned char column[]={0x66,0x0f,0xb6,0x07,0x66,0x3b,0x45,0xf0,0x0f,0x85,0x9c,0,0,0};
    const unsigned char factoryArgs[]={0xff,0x70,0x08,0x8b,0x45,0x08,0xff,0x30,0xe8,0xcc,0x89,0xfe,0xff,0x8b,0xc8};
    const unsigned char remove[]={0x8b,0x83,0x40,0x02,0,0,0x8b,0x7d,0x08,0x83,0x6d,0xf4,0x06};
    return !std::memcmp(reinterpret_cast<void*>(0x5e25b2),input,sizeof(input)) &&
        !std::memcmp(reinterpret_cast<void*>(0x5e25de),output,sizeof(output)) &&
        !std::memcmp(reinterpret_cast<void*>(0x5e24f8),launch,sizeof(launch)) &&
        !std::memcmp(reinterpret_cast<void*>(0x5e2691),column,sizeof(column)) &&
        !std::memcmp(reinterpret_cast<void*>(0x5e26ae),factoryArgs,sizeof(factoryArgs)) &&
        !std::memcmp(reinterpret_cast<void*>(qqt_bird_flight::kDropRemove),remove,sizeof(remove)) &&
        read<uint32_t>(reinterpret_cast<void*>(0x7a1e08),0)==0x3d23d70a;
}
template<std::size_t N>
inline void* makeBirdStub(std::array<unsigned char,N> (*emit)(uint32_t,uint32_t),uintptr_t callback) {
    auto* memory=static_cast<unsigned char*>(VirtualAlloc(nullptr,64,MEM_COMMIT|MEM_RESERVE,PAGE_READWRITE));
    if (!memory) return nullptr;
    QqtMemoryPatchObservationV2::ObserveAllocation(memory,64);
    const auto code=emit(static_cast<uint32_t>(uintptr_t(memory)),static_cast<uint32_t>(callback));
    QqtMemoryPatchObservationV2::WriteGuard observedStub(27,memory,code.data(),code.size());
    std::memcpy(memory,code.data(),code.size());
    DWORD old=0;
    if (!VirtualProtect(memory,64,PAGE_EXECUTE_READ,&old)) {
        QqtMemoryPatchObservationV2::ObservedVirtualFree(memory,0,MEM_RELEASE); return nullptr;
    }
    FlushInstructionCache(GetCurrentProcess(),memory,code.size());
    observedStub.Complete(true); return memory;
}
#include "workbook_delivery_native.h"
inline bool producerLayoutMatches() {
    // Pin argument setup, the mutually exclusive branch and both count
    // calculations as well as the selector's hidden-result return convention.
    struct Pin { uintptr_t at; const char* bytes; unsigned length; };
    const Pin pins[] = {
        {0x60e391,"\x83\xec\x10\x8b\xf0\x8b\xfc\x03\xd1\xa5\xa5\x8b\x4d\xf0\x8d\x45\xbc\xa5\x52\x50\xa5",21},
        {0x60e3bf,"\xeb\x58",2},
        {0x60e3e8,"\x83\xec\x10\xbe\xa8\xda\x85\x00\x8b\xfc\x03\xc1\xa5\xa5\x8b\x4d\xf0\x50\xa5\x8d\x45\xbc\x50\xa5",24},
        {0x60e44a,"\x8b\xc2\x2b\xc7\xc1\xf8\x02\x3b\xc8\x73\x0c",11},
        {0x60e4cc,"\x2b\xc3\x8b\xc8\x85\xc9\x0f\x9e\xc0\x48\x23\xc1\x3c\x20",14},
        {0x5b8742,"\x8b\x45\x08",3},
        {0x5b8750,"\xc2\x18\x00",3},
    };
    for (const auto& p : pins)
        if (std::memcmp(reinterpret_cast<const void*>(p.at),p.bytes,p.length)) return false;
    return true;
}
inline bool installSupplyEntries(void* expectedFactory,void* expectedAppend) {
    struct Entry { uintptr_t at; void* expected; void* replacement; unsigned char original[5]; void* next=nullptr; void* bridge=nullptr; };
    Entry entries[]={{0x5cb79a,expectedFactory,reinterpret_cast<void*>(&supplyFactory),{}},
        {0x5e2b40,expectedAppend,reinterpret_cast<void*>(&supplyAppend),{}}};
    const unsigned char factoryBytes[]={0xb8,0x5c,0xa4,0x65,0x00},appendBytes[]={0x55,0x8b,0xec,0x51,0x51};
    for(unsigned i=0;i<2;++i) {
        auto& e=entries[i];auto* code=reinterpret_cast<unsigned char*>(e.at);std::memcpy(e.original,code,5);
        if(e.expected) {
            if(code[0]!=0xe9 || e.at+5+read<int32_t>(code,1)!=uintptr_t(e.expected))return false;
            e.next=e.expected;
        } else {
            if(std::memcmp(code,i?appendBytes:factoryBytes,5))return false;
        }
    }
    const auto freeBridges=[&]() {for(auto& e:entries)if(e.bridge)QqtMemoryPatchObservationV2::ObservedVirtualFree(e.bridge,0,MEM_RELEASE);};
    for(auto& e:entries)if(!e.next) {
        auto* b=static_cast<unsigned char*>(VirtualAlloc(nullptr,16,MEM_COMMIT|MEM_RESERVE,PAGE_READWRITE));
        if(!b){freeBridges();return false;}
        QqtMemoryPatchObservationV2::ObserveAllocation(b,16);
        unsigned char bytes[10];std::memcpy(bytes,e.original,5);bytes[5]=0xe9;
        const int32_t back=int32_t(e.at+5-uintptr_t(b+10));std::memcpy(bytes+6,&back,4);
        QqtMemoryPatchObservationV2::WriteGuard guard(27,b,bytes,10);std::memcpy(b,bytes,10);
        DWORD old=0;if(!VirtualProtect(b,16,PAGE_EXECUTE_READ,&old)){QqtMemoryPatchObservationV2::ObservedVirtualFree(b,0,MEM_RELEASE);freeBridges();return false;}
        FlushInstructionCache(GetCurrentProcess(),b,10);guard.Complete(true);e.bridge=b;e.next=b;
    }
    const auto oldFactory=supplyOriginalFactory;const auto oldAppend=supplyOriginalAppend;
    supplyOriginalFactory=reinterpret_cast<SupplyFactory>(entries[0].next);supplyOriginalAppend=reinterpret_cast<Append>(entries[1].next);
    for(unsigned i=0;i<2;++i) {
        auto& e=entries[i];unsigned char bytes[5]={0xe9,0,0,0,0};const int32_t to=int32_t(uintptr_t(e.replacement)-e.at-5);std::memcpy(bytes+1,&to,4);
        if(!writeCode(reinterpret_cast<void*>(e.at),bytes,5)) {
            bool restored=true;for(unsigned j=0;j<i;++j)restored=writeCode(reinterpret_cast<void*>(entries[j].at),entries[j].original,5) && restored;
            if(restored){supplyOriginalFactory=oldFactory;supplyOriginalAppend=oldAppend;freeBridges();}
            return false;
        }
    }
    return true;
}
inline bool install(void* producerReady,void* expectedFactory=nullptr,void* expectedAppend=nullptr) {
    if (installed) return true;
    if (!producerReady || !producerLayoutMatches() || !birdLayoutMatches()) return false;
    void* stubs[] = {makeStub(reinterpret_cast<void*>(&peerContext), false),
        makeStub(reinterpret_cast<void*>(&replayContext), false), makeStub(reinterpret_cast<void*>(&completeLanding), true),
        makeBirdStub(qqt_bird_flight::conversionStub,uintptr_t(&birdProgress)),
        makeBirdStub(qqt_bird_flight::dropStub,uintptr_t(&birdCanDrop))};
    const auto freeStubs = [&]() { for (void* p : stubs) if (p) QqtMemoryPatchObservationV2::ObservedVirtualFree(p, 0, MEM_RELEASE); };
    for (void* p : stubs) if (!p) { freeStubs(); return false; }
    struct Hook { uintptr_t call, target; void* replacement; unsigned char before[7]; unsigned length=5; };
    Hook hooks[] = {
        {0x5b6501,0x5e2975,reinterpret_cast<void*>(&begin),{}},
        {0x5b5e6b,0x5e2465,reinterpret_cast<void*>(&destroyDispatcher),{}},
        {0x5e244c,0x5e2465,reinterpret_cast<void*>(&destroyDispatcher),{}},
        {0x60e3a6,0x5b8574,reinterpret_cast<void*>(&selectActorCells),{}},
        {0x60e400,0x5b8574,reinterpret_cast<void*>(&selectWorldCells),{}},
        {0x5b8134,0x5e259d,reinterpret_cast<void*>(&tickBird),{}},
        {qqt_bird_flight::kConversionCall,qqt_bird_flight::kConversion,stubs[3],{}},
        {qqt_bird_flight::kDropCall,qqt_bird_flight::kDropFactory,stubs[4],{}},
        {0x60e2ea,0x5e280c,producerReady,{}},
        {0x5e2708,0x5d9bbf,reinterpret_cast<void*>(&moveCreated),{}},
        {0x5d9b43,0x5cc57e,reinterpret_cast<void*>(&destroyObject),{}},
        {0x87b9cc,0x5c874f,stubs[0],{}},
        {0x5a3b25,0x5c874f,stubs[1],{}},
        {0x5a30c9,0x5c5819,reinterpret_cast<void*>(&queuedMessage),{}},
        {0x60e554,0x5a2f4c,reinterpret_cast<void*>(&sendLocal),{}},
        {0x60e56e,0x87960b,reinterpret_cast<void*>(&localEvent),{}},
        {0x5cd05b,0,stubs[2],{},7},
    };
    const unsigned char landingBefore[] = {0x8b,0x06,0x8b,0xce,0xff,0x50,0x24};
    for (auto& h : hooks) {
        const auto* code = reinterpret_cast<const unsigned char*>(h.call);
        if (h.target ? (code[0] != 0xe8 || h.call+5+read<int32_t>(code,1) != h.target) :
            std::memcmp(code, landingBefore, h.length) != 0) { freeStubs(); return false; }
        std::memcpy(h.before, code, h.length);
    }
    unsigned applied = 0;
    for (auto& h : hooks) {
        unsigned char replacement[7] = {0xe8,0,0,0,0,0x90,0x90};
        const int32_t displacement = static_cast<int32_t>(uintptr_t(h.replacement)-h.call-5);
        std::memcpy(replacement+1, &displacement, 4);
        if (!writeCode(reinterpret_cast<void*>(h.call), replacement, h.length)) {
            bool restored = true;
            for (unsigned i = 0; i < applied; ++i) restored = writeCode(reinterpret_cast<void*>(hooks[i].call), hooks[i].before, hooks[i].length) && restored;
            if (restored) freeStubs(); // do not free a still-referenced stub
            return false;
        }
        ++applied;
    }
    if (!deliveryInstallBoundary()) {
        bool restored=true;
        for (auto& h:hooks) restored=writeCode(reinterpret_cast<void*>(h.call),h.before,h.length) && restored;
        if (restored) freeStubs();
        return false;
    }
    if(!installSupplyEntries(expectedFactory,expectedAppend)) {
        bool restored=true;for(auto& h:hooks)restored=writeCode(reinterpret_cast<void*>(h.call),h.before,h.length) && restored;
        if(restored)freeStubs();return false;
    }
    installed = true;
    return true;
}
} // namespace qqt_workbook_dispatch
