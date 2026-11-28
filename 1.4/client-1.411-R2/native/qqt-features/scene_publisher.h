#pragma once
#include <map>
#include <set>
#include <memory>
#include "scene_codec.h"
#include "../common/scene_data.h"
namespace QqtScenePublisher {
using Bytes=std::vector<unsigned char>;
struct State {
    SRWLOCK lock=SRWLOCK_INIT;
    std::atomic<bool> wanted{false};
    std::map<std::string,std::shared_ptr<const Bytes>> assets;
    std::map<std::string,std::shared_ptr<const Bytes>> compressed;
    std::shared_ptr<const Bytes> frame;
    size_t bytes=0,encodedBytes=0;unsigned epoch=0;
};
inline State& Get() {static auto* state=new State;return *state;}
inline void Reset() {
    auto& state=Get();state.wanted=false;AcquireSRWLockExclusive(&state.lock);
    state.assets.clear();state.compressed.clear();state.frame.reset();state.bytes=0;state.encodedBytes=0;++state.epoch;ReleaseSRWLockExclusive(&state.lock);
}
inline bool SceneWanted(unsigned char response) { return response == 'S' || response == 'B'; }

// Requests remain individually framed and acknowledged. Group asset chunks so
// that entering a new stage does not wait one network round trip per texture.
struct UploadBatch {
    SOCKET socket;
    const std::string& ticket;
    unsigned char& response;
    Bytes requests;
    unsigned count = 0;

    bool Flush() {
        if (!count) return true;
        if (!QqtScreen::Transfer(socket, requests.data(), int(requests.size()), true)) return false;
        for (unsigned i = 0; i < count; ++i) {
            unsigned char ack[5];
            if (!QqtScreen::Transfer(socket, ack, sizeof(ack), false) ||
                QqtSceneData::BE32(ack) != sizeof(ack) || ack[4] == 'E' || ack[4] == 'R') return false;
            // Drain every ACK even if the server stopped requesting scenes.
            if (SceneWanted(response)) response = ack[4];
        }
        requests.clear();
        count = 0;
        return true;
    }

    bool Append(unsigned char kind, uint32_t id, const Bytes& encoded) {
        if (encoded.empty()) return false;
        for (size_t offset = 0; offset < encoded.size(); offset += 58000) {
            const size_t end = std::min(offset + 58000, encoded.size());
            const size_t length = 22 + ticket.size() + end - offset;
            if (count == 8 || requests.size() + length > 128 * 1024) {
                if (!Flush()) return false;
                if (!SceneWanted(response)) return true;
            }
            auto appendNetworkWord = [&](uint32_t value) {
                const uint32_t net = htonl(value);
                const auto* bytes = reinterpret_cast<const unsigned char*>(&net);
                requests.insert(requests.end(), bytes, bytes + 4);
            };
            appendNetworkWord(uint32_t(length));
            requests.insert(requests.end(), {'Q', 'S', 'V', '1', 'G'});
            requests.insert(requests.end(), ticket.begin(), ticket.end());
            requests.push_back(kind);
            appendNetworkWord(id);
            appendNetworkWord(uint32_t(encoded.size()));
            appendNetworkWord(uint32_t(offset));
            requests.insert(requests.end(), encoded.begin() + offset, encoded.begin() + end);
            ++count;
        }
        return true;
    }
};
inline bool Pump(SOCKET socket,const std::string& ticket,std::set<std::string>& sent,uint32_t& transfer,uint32_t& sequence,unsigned char& response) {
    auto& state=Get();std::shared_ptr<const Bytes> frame;
    std::vector<std::pair<std::string,std::shared_ptr<const Bytes>>> pending;
    std::vector<std::pair<std::string,std::shared_ptr<const Bytes>>> rawAssets;
    AcquireSRWLockShared(&state.lock);frame=state.frame;const unsigned epoch=state.epoch;
    if(frame) {for(const auto& item:state.assets)rawAssets.push_back(item);for(const auto& item:state.compressed)if(!sent.count(item.first))pending.push_back(item);}
    ReleaseSRWLockShared(&state.lock);
    if(!frame)return true;
    uint32_t current=0;std::memcpy(&current,frame->data()+4,4);if(current==sequence)return true;
    for(const auto& item:rawAssets) {
        auto encoded=std::make_shared<const Bytes>(QqtSceneCodec::Deflate(item.second->data(),item.second->size()));if(encoded->empty())return false;
        AcquireSRWLockExclusive(&state.lock);
        if(state.epoch!=epoch) {ReleaseSRWLockExclusive(&state.lock);return true;}
        if(state.encodedBytes+encoded->size()>16*1024*1024) {ReleaseSRWLockExclusive(&state.lock);return false;}
        state.compressed.emplace(item.first,encoded);state.encodedBytes+=encoded->size();state.bytes-=item.second->size();state.assets.erase(item.first);ReleaseSRWLockExclusive(&state.lock);
        if(!sent.count(item.first))pending.push_back({item.first,std::move(encoded)});
    }
    UploadBatch batch{socket, ticket, response, {}};
    for(const auto& item:pending) {
        if(!state.wanted)return true;
        if(!batch.Append('A',++transfer,*item.second))return false;
        if(!SceneWanted(response)) {state.wanted=false;return true;}
    }
    if(!batch.Flush())return false;
    if(!SceneWanted(response)) {state.wanted=false;return true;}
    for(const auto& item:pending)sent.insert(item.first);
    const auto encodedFrame=QqtSceneCodec::Deflate(frame->data(),frame->size());
    if(!batch.Append('S',++transfer,encodedFrame) || !batch.Flush())return false;
    sequence=current;
    state.wanted=SceneWanted(response);return true;
}
}
extern "C" __declspec(dllexport) int __cdecl QqtSceneRequest() {
    auto& s=QqtScreen::Get();
    if(s.mode!=1 || !QqtScenePublisher::Get().wanted || GetTickCount64()-s.heartbeat.load()>=250)return 0;
    static QqtScreenCadence::Clock clock;return clock.Ready(QqtScreen::Microseconds())?1:0;
}
extern "C" __declspec(dllexport) int __cdecl QqtSceneAsset(const unsigned char* hash,unsigned width,unsigned height,const unsigned char* rgba) {
    if(!hash || !rgba || !width || !height || width>1024 || height>1024 || !QqtScenePublisher::Get().wanted)return 0;
    auto& s=QqtScenePublisher::Get();std::string key(reinterpret_cast<const char*>(hash),32);
    AcquireSRWLockExclusive(&s.lock);
    if(s.assets.count(key) || s.compressed.count(key)) {ReleaseSRWLockExclusive(&s.lock);return 1;}
    size_t size=44+size_t(width)*height*4;
    if(s.assets.size()+s.compressed.size()>=4096 || s.bytes+size>32*1024*1024) {ReleaseSRWLockExclusive(&s.lock);return 0;}
    auto bytes=std::make_shared<QqtScenePublisher::Bytes>();bytes->reserve(size);bytes->insert(bytes->end(),{'Q','S','A','2'});bytes->insert(bytes->end(),hash,hash+32);
    QqtSceneCodec::U16(*bytes,width);QqtSceneCodec::U16(*bytes,height);bytes->insert(bytes->end(),{'R','G','B','A'});bytes->insert(bytes->end(),rgba,rgba+size_t(width)*height*4);
    s.assets.emplace(key,std::move(bytes));s.bytes+=size;ReleaseSRWLockExclusive(&s.lock);return 1;
}
extern "C" __declspec(dllexport) void __cdecl QqtSceneSubmit(const unsigned char* data,unsigned length) {
    if(!data || length<20 || length>2*1024*1024 || std::memcmp(data,"QSC2",4) || !QqtScenePublisher::Get().wanted)return;
    auto& screen=QqtScreen::Get();std::string roster,names;
    AcquireSRWLockShared(&screen.lock);roster=screen.outgoingRoster;names=QqtScreenNames::Serialize(screen.pendingNames);ReleaseSRWLockShared(&screen.lock);
    if(roster.size()>512 || names.size()>512)return;
    auto bytes=std::make_shared<QqtScenePublisher::Bytes>(data,data+length);
    (*bytes)[14]=static_cast<unsigned char>(names.size());(*bytes)[15]=static_cast<unsigned char>(names.size()>>8);
    (*bytes)[16]=static_cast<unsigned char>(roster.size());(*bytes)[17]=static_cast<unsigned char>(roster.size()>>8);
    bytes->insert(bytes->end(),names.begin(),names.end());bytes->insert(bytes->end(),roster.begin(),roster.end());
    auto& state=QqtScenePublisher::Get();AcquireSRWLockExclusive(&state.lock);state.frame=std::move(bytes);ReleaseSRWLockExclusive(&state.lock);
}
