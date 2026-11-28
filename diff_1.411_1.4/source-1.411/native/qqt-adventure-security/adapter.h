#pragma once
#include "secure_next_map.h"
#include <limits>

namespace QqtAdventureSecurity {
// Only this transient material crosses the local launcher/client boundary.
// Its wire layout is fixed for the 64-bit helper writing the 32-bit client.
#pragma pack(push, 1)
struct SessionMaterial {
    uint32_t magic;
    uint32_t uin;
    unsigned char key[32];
    unsigned char identity[16];
};
#pragma pack(pop)
static_assert(sizeof(SessionMaterial) == 56, "local session bridge layout changed");

class Adapter {
public:
    bool SetSession(const SessionMaterial& material) {
        if (material.magic != 0x31415351 || !material.uin) return false; // QSA1
        Context candidate;
        candidate.uin = material.uin;
        std::memcpy(candidate.session.data(), material.identity, candidate.session.size());
        unsigned char nonzero = 0;
        for (const auto value : candidate.session) nonzero |= value;
        if (!nonzero) return false;
        std::array<unsigned char, 32> key;
        std::memcpy(key.data(), material.key, key.size());
        AESGCM probe;
        if (!probe.Init(key)) { SecureZeroMemory(key.data(), key.size()); return false; }
        AcquireSRWLockExclusive(&lock_);
        if (active_ && context_.session == candidate.session) {
            // Repeated installation is idempotent. Resetting this counter
            // with the same key would reuse an AES-GCM nonce.
            const bool same = context_.uin == candidate.uin && key_ == key;
            ReleaseSRWLockExclusive(&lock_);
            SecureZeroMemory(key.data(), key.size());
            return same;
        }
        if (active_ && key_ == key) {
            ReleaseSRWLockExclusive(&lock_);
            SecureZeroMemory(key.data(), key.size());
            return false; // A different label cannot make key/nonce reuse safe.
        }
        SecureZeroMemory(key_.data(), key_.size());
        key_ = key;
        context_ = candidate;
        counter_ = 0;
        active_ = true;
        ReleaseSRWLockExclusive(&lock_);
        SecureZeroMemory(key.data(), key.size());
        return true;
    }
    void BeginFirst(uint32_t game, uint32_t map) {
        if (!game || !map) return;
        AcquireSRWLockExclusive(&lock_);
        context_.game = context_.stage = game;
        context_.map = map;
        ReleaseSRWLockExclusive(&lock_);
    }
    void Begin(uint32_t game, uint32_t map) {
        if (!game || !map) return;
        AcquireSRWLockExclusive(&lock_);
        if (context_.game == 0) context_.game = game;
        context_.stage = game;
        context_.map = map;
        ReleaseSRWLockExclusive(&lock_);
    }
    void End() {
        AcquireSRWLockExclusive(&lock_);
        context_.game = context_.stage = context_.map = 0;
        context_.room = 0;
        // Do not reset the nonce counter when a match ends. A key remains
        // unique to a login, so counters span all stages and all matches.
        ReleaseSRWLockExclusive(&lock_);
    }
    uint32_t Stage() {
        AcquireSRWLockShared(&lock_);
        const uint32_t stage = active_ ? context_.stage : 0;
        ReleaseSRWLockShared(&lock_);
        return stage;
    }
    void Close() {
        AcquireSRWLockExclusive(&lock_);
        SecureZeroMemory(key_.data(), key_.size());
        context_ = Context{};
        active_ = false;
        ReleaseSRWLockExclusive(&lock_);
    }
    // Called at NetCenter's post-REQUEST_PLAY-TDR boundary. Other schemas and
    // legacy, unnegotiated logins pass through unchanged. The production
    // login helper must negotiate/activate the secure adapter before login.
    bool Rewrite(unsigned char* payload, uint32_t* length, uint16_t room) {
        if (!payload || !length || *length < 14 || *length > 0x800) return true;
        if (payload[10] != 0x78 || payload[11] != 0x11 || payload[12] || payload[13]) return true;
        AcquireSRWLockExclusive(&lock_);
        ExclusiveLockRelease release(lock_);
        if (!active_) { release.Release(); return true; }
        const auto fail = [&]() { *length = 0; release.Release(); return false; };
        if (*length != 28 || payload[8] != 0 || payload[9] != 18 || counter_ == std::numeric_limits<uint64_t>::max()) return fail();
        const auto read32 = [](const unsigned char* value) {
            return (static_cast<uint32_t>(value[0]) << 24) | (static_cast<uint32_t>(value[1]) << 16) |
                (static_cast<uint32_t>(value[2]) << 8) | static_cast<uint32_t>(value[3]);
        };
        if (read32(payload) != context_.uin) return fail();
        auto context = context_;
        context.room = room;
        context.clientTag = read32(payload + 4);
        std::array<unsigned char, PayloadSize> body;
        std::memcpy(body.data(), payload + 14, body.size());
        std::vector<unsigned char> sealed;
        if (!Seal(context, ++counter_, key_, body, sealed)) return fail();
        payload[8] = 0;
        payload[9] = static_cast<unsigned char>(4 + sealed.size());
        payload[10] = static_cast<unsigned char>(Schema);
        payload[11] = static_cast<unsigned char>(Schema >> 8);
        std::memcpy(payload + 14, sealed.data(), sealed.size());
        *length = static_cast<uint32_t>(14 + sealed.size());
        release.Release();
        return true;
    }
private:
    // Adopt an already-held lock. Keep normal releases at their original
    // points, while also releasing if a Seal allocation unwinds.
    class ExclusiveLockRelease final {
    public:
        explicit ExclusiveLockRelease(SRWLOCK& lock) noexcept : lock_(&lock) {}
        ~ExclusiveLockRelease() noexcept { Release(); }
        ExclusiveLockRelease(const ExclusiveLockRelease&) = delete;
        ExclusiveLockRelease& operator=(const ExclusiveLockRelease&) = delete;
        void Release() noexcept {
            if (lock_) { ReleaseSRWLockExclusive(lock_); lock_ = nullptr; }
        }
    private:
        SRWLOCK* lock_;
    };
    SRWLOCK lock_ = SRWLOCK_INIT;
    std::array<unsigned char, 32> key_{};
    Context context_{};
    uint64_t counter_ = 0;
    bool active_ = false;
};
} // namespace QqtAdventureSecurity
