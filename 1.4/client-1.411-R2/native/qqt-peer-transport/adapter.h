#pragma once
#include "wire.h"
#include <atomic>
#include <limits>

namespace QqtPeerTransport {
enum class RouteState { RELAY, PROBING, READY, DIRECT, RECOVERING };
struct Outgoing { sockaddr_in address{}; Bytes data; };
using Actions = std::vector<Outgoing>;

inline uint64_t UnixSeconds() {
    FILETIME time{};
    GetSystemTimeAsFileTime(&time);
    ULARGE_INTEGER value{};
    value.LowPart = time.dwLowDateTime; value.HighPart = time.dwHighDateTime;
    return (value.QuadPart-116444736000000000ULL)/10000000;
}

// Candidate reachability only. The adapter NEVER changes a native send,
// source, packet number, ACK or retransmission, even after bilateral READY.
// DIRECT/RECOVERING transitions need the later audit/baseline gates.
class Adapter {
public:
    bool SetSession(const QqtAdventureSecurity::SessionMaterial& material, bool enabled) {
        Identity identity{}; Key key{};
        std::memcpy(identity.data(), material.identity, identity.size());
        std::memcpy(key.data(), material.key, key.size());
        if (material.magic != 0x31415351 || !material.uin || !Nonzero(identity)) return false;
        AcquireSRWLockExclusive(&lock_);
        bool ok = true;
        if (active_ && identity_ == identity) {
            ok = uin_ == material.uin && key_ == key;
            if (ok) enabled_.store(enabled);
        } else if (active_ && key_ == key) {
            ok = false;
        } else {
            ClearLinks();
            SecureZeroMemory(key_.data(), key_.size());
            identity_ = identity; key_ = key; uin_ = material.uin;
            counter_ = 0; active_ = true; socket_ = INVALID_SOCKET;
            player_ = 0; stage_ = 0; haveServer_ = false; lastHello_ = 0;
            enabled_.store(enabled);
        }
        if (ok && !enabled) ClearLinks();
        ReleaseSRWLockExclusive(&lock_);
        SecureZeroMemory(key.data(), key.size());
        return ok;
    }
    bool Enabled() const { return enabled_.load(); }
    void ObserveNative(SOCKET socket, const unsigned char* data, int length, const sockaddr* to, int tolen,
                       uint32_t stage) {
        if (!Enabled() || !data || length < 18 || length > 1024 || !to || tolen < static_cast<int>(sizeof(sockaddr_in)) || to->sa_family != AF_INET ||
            Read(data, 2) != static_cast<uint64_t>(length)) return;
        const auto kind = Read(data+13, 2);
        if (kind != 1 && kind != 2) return;
        if (kind == 1 && length != 24) return;
        const auto& address = *reinterpret_cast<const sockaddr_in*>(to);
        AcquireSRWLockExclusive(&lock_);
        if (!active_ || Read(data+9, 4) != uin_ || !Read(data+7, 2) ||
            (haveServer_ && !QqtUDPRecovery::SameAddress(server_, address))) {
            ReleaseSRWLockExclusive(&lock_); return;
        }
        if (!haveServer_ && kind != 1) { ReleaseSRWLockExclusive(&lock_); return; }
        const auto player = static_cast<uint16_t>(Read(data+7, 2));
        if (socket_ != socket || player_ != player || stage_ != stage) {
            ClearLinks(); lastHello_ = 0;
        }
        server_ = address; haveServer_ = true; socket_ = socket; player_ = player; stage_ = stage;
        ReleaseSRWLockExclusive(&lock_);
    }
    void ForgetSocket(SOCKET socket) {
        if (!Enabled()) return;
        AcquireSRWLockExclusive(&lock_);
        if (socket_ == socket) { socket_ = INVALID_SOCKET; ClearLinks(); lastHello_ = 0; }
        ReleaseSRWLockExclusive(&lock_);
    }
    void Poll(SOCKET socket, uint64_t now, uint64_t unixNow, uint32_t stage, Actions& actions) {
        if (!Enabled()) return;
        AcquireSRWLockExclusive(&lock_);
        if (!active_ || !haveServer_ || socket_ != socket || !player_) { ReleaseSRWLockExclusive(&lock_); return; }
        if (stage_ != stage) { stage_ = stage; ClearLinks(); lastHello_ = 0; }
        if (!lastHello_ || now-lastHello_ >= 3000) {
            Frame hello = Own(Hello, 0, 0, 0, stage_);
            hello.payload = {ProbeOnly};
            Emit(hello, key_, server_, actions);
            lastHello_ = now;
        }
        for (auto& link : links_) {
            if (!link.peer) continue;
            if (unixNow >= link.offer.expires) { link.Reset(); continue; }
            if (link.state == RouteState::READY) continue;
            if (!link.lastProbe || now-link.lastProbe >= 500) {
                Frame probe = Own(Probe, link.peer, link.room, link.generation, link.game);
                probe.payload.assign(link.offer.localNonce.begin(), link.offer.localNonce.end());
                Emit(probe, link.offer.key, link.offer.endpoint, actions);
                link.lastProbe = now;
            }
            if (!link.proof.empty() && (!link.lastProof || now-link.lastProof >= 1000)) {
                Frame proof = Own(Proof, link.peer, link.room, link.generation, link.game);
                proof.payload = link.proof;
                Emit(proof, key_, server_, actions);
                link.lastProof = now;
            }
        }
        ReleaseSRWLockExclusive(&lock_);
    }
    bool Receive(SOCKET socket, const unsigned char* data, size_t size, const sockaddr_in& from,
                 uint64_t now, uint64_t unixNow, uint32_t stage, Actions& actions) {
        if (!Enabled() || !data || size < HeaderSize+MACSize || size > MaxSize || std::memcmp(data, "QDP1", 4)) return false;
        AcquireSRWLockExclusive(&lock_);
        const bool accepted = ReceiveLocked(socket, data, size, from, now, unixNow, stage, actions);
        ReleaseSRWLockExclusive(&lock_);
        return accepted;
    }
    RouteState State(uint32_t peer) {
        AcquireSRWLockShared(&lock_);
        RouteState state = RouteState::RELAY;
        for (const auto& link : links_) if (link.peer == peer) state = link.state;
        ReleaseSRWLockShared(&lock_);
        return state;
    }
private:
    struct Link {
        PeerOffer offer{};
        uint32_t peer = 0, game = 0;
        uint16_t room = 0;
        uint64_t generation = 0, replyCounter = 0, lastProbe = 0, lastProof = 0, lastAck = 0;
        RouteState state = RouteState::RELAY;
        Bytes proof;
        void Reset() {
            SecureZeroMemory(&offer, sizeof(offer));
            peer = game = 0; room = 0;
            generation = replyCounter = lastProbe = lastProof = lastAck = 0;
            state = RouteState::RELAY;
            if (!proof.empty()) SecureZeroMemory(proof.data(), proof.size());
            proof.clear();
        }
    };
    Frame Own(unsigned char kind, uint32_t peer, uint16_t room, uint64_t generation, uint32_t game) {
        Frame frame;
        frame.kind = kind; frame.identity = identity_; frame.uin = uin_; frame.peer = peer;
        frame.player = player_; frame.room = room; frame.game = game; frame.generation = generation;
        if (counter_ < std::numeric_limits<uint64_t>::max()) frame.counter = ++counter_;
        return frame;
    }
    static void Emit(const Frame& frame, const Key& key, const sockaddr_in& target, Actions& actions) {
        Bytes wire;
        if (actions.size() < 16 && frame.counter && Seal(frame, key, wire)) actions.push_back({target, std::move(wire)});
    }
    void ClearLinks() { for (auto& link : links_) link.Reset(); }
    bool ReceiveLocked(SOCKET socket, const unsigned char* data, size_t size, const sockaddr_in& from,
                       uint64_t now, uint64_t unixNow, uint32_t stage, Actions& actions) {
        if (!active_ || !haveServer_ || socket_ != socket || !player_) return false;
        if (stage_ != stage) { stage_ = stage; ClearLinks(); }
        Frame frame;
        if (QqtUDPRecovery::SameAddress(server_, from)) {
            if (!Open(data, size, key_, frame) || frame.identity != identity_ || frame.uin != uin_ || frame.player != player_ ||
                !frame.peer || frame.peer == uin_ || (stage_ && frame.game != stage_)) return false;
            Link* slot = nullptr;
            for (auto& link : links_) if (link.peer == frame.peer) slot = &link;
            if (frame.kind == Offer) {
                PeerOffer offer{};
                if (!DecryptOffer(data, size, key_, frame, offer) || offer.expires <= unixNow || offer.expires > unixNow+30 || offer.player == player_) return false;
                if (slot && frame.counter <= slot->replyCounter) { SecureZeroMemory(&offer, sizeof(offer)); return false; }
                if (!slot) for (auto& link : links_) if (!link.peer) { slot = &link; break; }
                if (!slot) { SecureZeroMemory(&offer, sizeof(offer)); return false; }
                const bool same = slot->generation == frame.generation && slot->room == frame.room && slot->game == frame.game &&
                    QqtUDPRecovery::SameAddress(slot->offer.endpoint, offer.endpoint) && slot->offer.key == offer.key &&
                    slot->offer.identity == offer.identity && slot->offer.player == offer.player &&
                    slot->offer.localNonce == offer.localNonce && slot->offer.remoteNonce == offer.remoteNonce && slot->offer.mode == offer.mode;
                if (!same) slot->Reset();
                slot->offer = offer; slot->peer = frame.peer; slot->room = frame.room; slot->game = frame.game;
                slot->generation = frame.generation; slot->replyCounter = frame.counter;
                if (!same) slot->state = RouteState::PROBING;
                SecureZeroMemory(&offer, sizeof(offer));
                return true;
            }
            if (frame.kind != Ready || !slot || frame.generation != slot->generation || frame.room != slot->room || frame.game != slot->game ||
                frame.counter <= slot->replyCounter || unixNow >= slot->offer.expires || frame.payload != Bytes{ProbeOnly} || slot->proof.empty()) return false;
            slot->replyCounter = frame.counter; slot->state = RouteState::READY;
            return true;
        }
        for (auto& link : links_) {
            if (!link.peer || unixNow >= link.offer.expires || !QqtUDPRecovery::SameAddress(link.offer.endpoint, from)) continue;
            if (!Open(data, size, link.offer.key, frame) || frame.uin != link.peer || frame.peer != uin_ || frame.identity != link.offer.identity ||
                frame.player != link.offer.player || frame.room != link.room || frame.game != link.game || frame.generation != link.generation) continue;
            if (frame.kind == Probe && frame.payload.size() == 16 && Equal(frame.payload.data(), link.offer.remoteNonce.data(), 16)) {
                // Bounded authenticated replies; identical retry probes still
                // receive an ACK after its loss without reviving an old lease.
                if (link.lastAck && now-link.lastAck < 100) return false;
                Frame ack = Own(ProbeAck, link.peer, link.room, link.generation, link.game);
                ack.payload = frame.payload;
                ack.payload.insert(ack.payload.end(), link.offer.localNonce.begin(), link.offer.localNonce.end());
                Emit(ack, link.offer.key, from, actions); link.lastAck = now;
                return true;
            }
            if (frame.kind == ProbeAck && frame.payload.size() == 32 && Equal(frame.payload.data(), link.offer.localNonce.data(), 16) &&
                Equal(frame.payload.data()+16, link.offer.remoteNonce.data(), 16)) {
                link.proof.assign(data, data+size); link.lastProof = 0;
                return true;
            }
        }
        return false;
    }
    SRWLOCK lock_ = SRWLOCK_INIT;
    std::atomic<bool> enabled_{false};
    bool active_ = false, haveServer_ = false;
    uint32_t uin_ = 0, stage_ = 0;
    uint16_t player_ = 0;
    uint64_t counter_ = 0, lastHello_ = 0;
    SOCKET socket_ = INVALID_SOCKET;
    sockaddr_in server_{};
    Identity identity_{};
    Key key_{};
    std::array<Link, 7> links_{};
};
}
