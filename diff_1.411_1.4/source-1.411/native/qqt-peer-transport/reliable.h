#pragma once
#include "wire.h"
#include <algorithm>
#include <functional>
#include <limits>

namespace QqtPeerTransport {
constexpr size_t ReliableWindow = 64, ReliableMaxPayload = 1024;
enum class ReliableResult { OK, Binding, Window, Conflict, Expired, CommitFailed };
struct Stream {
    Identity identity{};
    uint32_t uin = 0, game = 0;
    uint16_t player = 0, room = 0;
    uint64_t epoch = 0;
    bool Valid() const { return Nonzero(identity) && uin && game && player && room && epoch; }
    bool operator==(const Stream& other) const {
        return identity == other.identity && uin == other.uin && game == other.game && player == other.player && room == other.room && epoch == other.epoch;
    }
};
struct ReliableInput { Stream stream{}; uint64_t instance = 0; Bytes payload; };

inline bool EncodeReliableInput(const ReliableInput& in, Bytes& body) {
    if (!in.stream.Valid() || !in.instance || in.payload.empty() || in.payload.size() > ReliableMaxPayload ||
        in.payload.size()+16+HeaderSize+MACSize > MaxSize) return false;
    body.assign(16, 0);
    QqtUDPRecovery::Put(body.data(), in.stream.epoch, 8);
    QqtUDPRecovery::Put(body.data()+8, in.instance, 8);
    body.insert(body.end(), in.payload.begin(), in.payload.end());
    return true;
}
inline bool DecodeReliableInput(const Frame& frame, ReliableInput& out) {
    if ((frame.kind != Audit && frame.kind != Data && frame.kind != RelayData) || frame.payload.size() <= 16 || frame.payload.size()-16 > ReliableMaxPayload) return false;
    ReliableInput in;
    in.stream = {frame.identity, frame.uin, frame.game, frame.player, frame.room, Read(frame.payload.data(), 8)};
    in.instance = Read(frame.payload.data()+8, 8);
    in.payload.assign(frame.payload.begin()+16, frame.payload.end());
    if (!in.stream.Valid() || !in.instance) return false;
    out = std::move(in); return true;
}

struct ReliableLock {
    SRWLOCK& lock;
    explicit ReliableLock(SRWLOCK& value) : lock(value) { AcquireSRWLockExclusive(&lock); }
    ~ReliableLock() { ReleaseSRWLockExclusive(&lock); }
    ReliableLock(const ReliableLock&) = delete;
    ReliableLock& operator=(const ReliableLock&) = delete;
};

// No production route invokes this outbox yet: complete native baseline and
// transactional audit sink remain mandatory. It never truncates old events.
class ReliableOutbox {
public:
    explicit ReliableOutbox(Stream stream) : stream_(stream) { if (!stream.Valid()) failed_ = ReliableResult::Binding; }
    ReliableResult Enqueue(const Bytes& payload, uint64_t now, ReliableInput& out) {
        ReliableLock held(lock_);
        if (failed_ != ReliableResult::OK) return failed_;
        if (payload.empty() || payload.size() > ReliableMaxPayload) return ReliableResult::Binding;
        if (count_ == ReliableWindow || next_ == std::numeric_limits<uint64_t>::max()) return failed_ = ReliableResult::Window;
        auto& item = pending_[count_++];
        item.input = {stream_, ++next_, payload}; item.created = item.due = now; item.attempts = 0;
        out = item.input; return ReliableResult::OK;
    }
    ReliableResult Poll(uint64_t now, std::vector<ReliableInput>& out) {
        ReliableLock held(lock_); out.clear();
        if (failed_ != ReliableResult::OK) return failed_;
        for (size_t i = 0; i < count_; ++i) {
            const auto& p = pending_[i];
            if (now < p.created || now-p.created >= 15000 || (p.attempts >= 16 && now >= p.due)) return failed_ = ReliableResult::Expired;
        }
        for (size_t i = 0; i < count_ && out.size() < 8; ++i) {
            auto& p = pending_[i]; if (now < p.due) continue;
            ++p.attempts;
            p.due = now+static_cast<uint64_t>(100u << std::min(p.attempts-1, 3u));
            out.push_back(p.input);
        }
        return ReliableResult::OK;
    }
    bool PeerReceipt(const Stream& stream, uint64_t instance) {
        ReliableLock held(lock_);
        if (!(stream == stream_)) return false;
        for (size_t i = 0; i < count_; ++i) if (pending_[i].input.instance == instance) return true;
        return false; // Diagnostic; cannot retire the server leg.
    }
    bool CommitReceipt(const Stream& stream, uint64_t highWater) {
        ReliableLock held(lock_); return CommitLocked(stream, highWater);
    }
    ReliableResult Recover(const Stream& stream, uint64_t committed, uint64_t now) {
        ReliableLock held(lock_);
        if (!CommitLocked(stream, committed)) return ReliableResult::Binding;
        for (size_t i = 0; i < count_; ++i) { pending_[i].created = pending_[i].due = now; pending_[i].attempts = 0; }
        return failed_ = ReliableResult::OK;
    }
    size_t Pending() { ReliableLock held(lock_); return count_; }
    uint64_t Committed() { ReliableLock held(lock_); return acknowledged_; }
private:
    struct PendingInput { ReliableInput input; uint64_t created = 0, due = 0; unsigned attempts = 0; };
    bool CommitLocked(const Stream& stream, uint64_t highWater) {
        if (!(stream == stream_) || highWater < acknowledged_ || highWater > next_) return false;
        for (size_t i = 0; i < count_ && pending_[i].input.instance <= highWater; ++i) if (!pending_[i].attempts) return false;
        size_t retired = 0;
        while (retired < count_ && pending_[retired].input.instance <= highWater) ++retired;
        for (size_t i = 0; i < retired; ++i) if (!pending_[i].input.payload.empty()) SecureZeroMemory(pending_[i].input.payload.data(), pending_[i].input.payload.size());
        if (retired) for (size_t i = retired; i < count_; ++i) pending_[i-retired] = std::move(pending_[i]);
        for (size_t i = count_-retired; i < count_; ++i) pending_[i] = {};
        count_ -= retired; acknowledged_ = highWater; return true;
    }
    SRWLOCK lock_ = SRWLOCK_INIT;
    Stream stream_{};
    uint64_t next_ = 0, acknowledged_ = 0;
    size_t count_ = 0;
    ReliableResult failed_ = ReliableResult::OK;
    std::array<PendingInput, ReliableWindow> pending_{};
};

// Call only after verifying the pinned server endpoint. The owning login MAC
// is verified here so a per-link MAC cannot accidentally retire server inputs.
// Status 1 is shadow receipt; only status 2 represents committed audit input.
inline bool ApplyReliableReceipt(const unsigned char* input, size_t size, const Key& loginKey, ReliableOutbox& outbox) {
    Frame frame;
    if (!Open(input, size, loginKey, frame)) return false;
    if (frame.kind != AuditAck || frame.payload.size() != 17 || frame.payload[0] != 2) return false;
    const Stream stream{frame.identity, frame.uin, frame.game, frame.player, frame.room, Read(frame.payload.data()+1, 8)};
    return outbox.CommitReceipt(stream, Read(frame.payload.data()+9, 8));
}

inline bool PayloadDigest(const Bytes& body, Key& out) {
    BCRYPT_ALG_HANDLE alg = nullptr; BCRYPT_HASH_HANDLE hash = nullptr;
    const bool ok = BCryptOpenAlgorithmProvider(&alg, BCRYPT_SHA256_ALGORITHM, nullptr, 0) >= 0 &&
        BCryptCreateHash(alg, &hash, nullptr, 0, nullptr, 0, 0) >= 0 &&
        BCryptHashData(hash, const_cast<PUCHAR>(body.data()), static_cast<ULONG>(body.size()), 0) >= 0 &&
        BCryptFinishHash(hash, out.data(), static_cast<ULONG>(out.size()), 0) >= 0;
    if (hash) BCryptDestroyHash(hash);
    if (alg) BCryptCloseAlgorithmProvider(alg, 0);
    if (!ok) SecureZeroMemory(out.data(), out.size());
    return ok;
}

class ReliableReceiver {
public:
    explicit ReliableReceiver(Stream stream) : stream_(stream) {}
    // commit must be idempotent/transactional and must not re-enter this object.
    ReliableResult Receive(const ReliableInput& in, const std::function<bool(const ReliableInput&)>& commit, uint64_t& highWater) {
        ReliableLock held(lock_); highWater = committed_;
        if (!stream_.Valid() || !(in.stream == stream_) || !in.instance || in.payload.empty() || in.payload.size() > ReliableMaxPayload || !commit) return ReliableResult::Binding;
        Key digest{}; if (!PayloadDigest(in.payload, digest)) return ReliableResult::CommitFailed;
        if (in.instance <= committed_) {
            const auto& old = recent_[in.instance%ReliableWindow];
            return old.instance == in.instance && old.digest != digest ? ReliableResult::Conflict : ReliableResult::OK;
        }
        if (in.instance-committed_ > ReliableWindow) return ReliableResult::Window;
        auto& slot = pending_[in.instance%ReliableWindow];
        if (slot.instance && (slot.instance != in.instance || slot.payload != in.payload)) return ReliableResult::Conflict;
        if (!slot.instance) slot = in;
        while (committed_ != std::numeric_limits<uint64_t>::max()) {
            auto& next = pending_[(committed_+1)%ReliableWindow];
            if (next.instance != committed_+1) break;
            Key nextDigest{};
            if (!PayloadDigest(next.payload, nextDigest) || !commit(next)) return ReliableResult::CommitFailed;
            ++committed_; highWater = committed_;
            recent_[next.instance%ReliableWindow] = {next.instance, nextDigest};
            SecureZeroMemory(next.payload.data(), next.payload.size()); next = {};
        }
        return ReliableResult::OK;
    }
    bool SettlementBarrier(uint64_t finalInstance) {
        ReliableLock held(lock_);
        if (finalInstance != committed_) return false;
        for (const auto& in : pending_) if (in.instance) return false;
        return true;
    }
private:
    struct Recent { uint64_t instance = 0; Key digest{}; };
    SRWLOCK lock_ = SRWLOCK_INIT;
    Stream stream_{};
    uint64_t committed_ = 0;
    std::array<ReliableInput, ReliableWindow> pending_{};
    std::array<Recent, ReliableWindow> recent_{};
};
}
