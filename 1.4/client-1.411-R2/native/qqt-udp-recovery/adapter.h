#pragma once
#ifndef WIN32_LEAN_AND_MEAN
#define WIN32_LEAN_AND_MEAN
#endif
#ifndef NOMINMAX
#define NOMINMAX
#endif
#include <winsock2.h>
#include <windows.h>
#include <bcrypt.h>
#include <array>
#include <cstdint>
#include <cstring>
#include <limits>
#include "../qqt-adventure-security/adapter.h"
#include "diagnostics.h"
#include "table_capacity.h"

namespace QqtUDPRecovery {
constexpr size_t Size = 83;
using Packet = std::array<unsigned char, Size>;
inline uint32_t Read32(const unsigned char *p) {
    return (uint32_t(p[0]) << 24) | (uint32_t(p[1]) << 16) | (uint32_t(p[2]) << 8) | p[3];
}
inline void Put(unsigned char *p, uint64_t n, size_t count) {
    for (size_t i = count; i; --i) {
        p[i - 1] = static_cast<unsigned char>(n);
        n >>= 8;
    }
}
inline bool SameAddress(const sockaddr_in &a, const sockaddr_in &b) {
    return a.sin_family == AF_INET && b.sin_family == AF_INET && a.sin_addr.s_addr == b.sin_addr.s_addr &&
           a.sin_port == b.sin_port;
}
inline bool Sign(Packet &p, const std::array<unsigned char, 32> &key) {
    BCRYPT_ALG_HANDLE alg = nullptr;
    BCRYPT_HASH_HANDLE hash = nullptr;
    if (BCryptOpenAlgorithmProvider(&alg, BCRYPT_SHA256_ALGORITHM, nullptr, BCRYPT_ALG_HANDLE_HMAC_FLAG) < 0)
        return false;
    bool ok = BCryptCreateHash(alg, &hash, nullptr, 0, const_cast<PUCHAR>(key.data()), 32, 0) >= 0;
    constexpr char domain[] = "QQTang UDP endpoint recovery v1";
    if (ok)
        ok = BCryptHashData(hash, reinterpret_cast<PUCHAR>(const_cast<char *>(domain)), sizeof(domain), 0) >= 0 &&
             BCryptHashData(hash, p.data(), 51, 0) >= 0 && BCryptFinishHash(hash, p.data() + 51, 32, 0) >= 0;
    if (hash)
        BCryptDestroyHash(hash);
    BCryptCloseAlgorithmProvider(alg, 0);
    return ok;
}
inline bool Verify(const Packet &p, const std::array<unsigned char, 32> &key) {
    Packet expected = p;
    if (!Sign(expected, key))
        return false;
    unsigned char diff = 0;
    for (size_t i = 51; i < Size; ++i)
        diff |= p[i] ^ expected[i];
    return diff == 0;
}

class Adapter {
  public:
    bool SetSession(const QqtAdventureSecurity::SessionMaterial &m) {
        if (m.magic != 0x31415351 || !m.uin)
            return false;
        unsigned char nonzero = 0;
        for (auto b : m.identity)
            nonzero |= b;
        if (!nonzero)
            return false;
        AcquireSRWLockExclusive(&lock_);
        if (active_ && std::memcmp(identity_.data(), m.identity, 16) == 0) {
            const bool same = uin_ == m.uin && std::memcmp(key_.data(), m.key, 32) == 0;
            ReleaseSRWLockExclusive(&lock_);
            return same;
        }
        if (active_ && std::memcmp(key_.data(), m.key, 32) == 0) {
            ReleaseSRWLockExclusive(&lock_);
            return false;
        }
        // Inactive construction has a zero-filled backing array, not 64
        // occupied sockets. Count only the active table being cleared.
        const uint16_t released = ActiveTransportCountLocked();
        SecureZeroMemory(key_.data(), key_.size());
        std::memcpy(key_.data(), m.key, 32);
        std::memcpy(identity_.data(), m.identity, 16);
        uin_ = m.uin;
        counter_ = 0;
        transport_ = 0;
        socket_ = INVALID_SOCKET;
        player_ = 0;
        server_ = {};
        haveServer_ = false;
        active_ = true;
        sentAt_ = 0;
        startedAt_ = 0;
        awaiting_ = haveChallenge_ = false;
        stage_ = 0;
        refreshDue_ = false;
        transports_.fill(INVALID_SOCKET);
        capacityFacts_.Released(released);
        challenge_ = {};
        ReleaseSRWLockExclusive(&lock_);
        return true;
    }
    // Only a newly initialized independent rendezvous child uses this. A
    // bounded wrapper may recreate that child, but must never roll its counter
    // or socket epoch below an earlier incarnation retained by the server.
    // Gameplay recovery never calls this method; used children cannot be reset.
    bool SeedRecoveryCounters(uint64_t counterFloor, uint64_t transportFloor) {
        AcquireSRWLockExclusive(&lock_);
        const bool allowed = active_ && !counter_ && !transport_ && socket_ == INVALID_SOCKET &&
            !haveServer_ && !awaiting_ && !haveChallenge_ && counterFloor && transportFloor &&
            counterFloor != std::numeric_limits<uint64_t>::max() &&
            transportFloor != std::numeric_limits<uint64_t>::max();
        if (allowed) { counter_ = counterFloor; transport_ = transportFloor; }
        ReleaseSRWLockExclusive(&lock_);
        return allowed;
    }
    // Observe exactly the datagrams sent by the native transport. Registration
    // or a validated room rendezvous can identify the relay, never Type-2 alone.
    bool Probe(SOCKET socket, const unsigned char *data, int length, const sockaddr *to, int tolen, ULONGLONG now,
               Packet &out, uint32_t stage = 0, bool *retiredObservation = nullptr) {
        // The return value only says whether a probe should be emitted. Keep
        // an explicit rejected-role veto separate from throttling or inactive QUR.
        if (retiredObservation) *retiredObservation = false;
        QQT_RECOVERY_DIAG_INC(probes);
        QQT_RECOVERY_DIAG_SET(lastLength, length);
        QQT_RECOVERY_DIAG_SET(lastAddressLength, tolen);
        if (socket == INVALID_SOCKET || !data || length < 18 || !to || tolen < static_cast<int>(sizeof(sockaddr_in))) {
            QQT_RECOVERY_DIAG_INC(badArguments);
            return false;
        }
        QQT_RECOVERY_DIAG_SET(lastFamily, to->sa_family);
        if (to->sa_family != AF_INET) { QQT_RECOVERY_DIAG_INC(badFamily); return false; }
        QQT_RECOVERY_DIAG_SET(lastDeclared, int(data[0]) * 256 + data[1]);
        if ((int(data[0]) * 256 + data[1]) != length) { QQT_RECOVERY_DIAG_INC(badLength); return false; }
        const unsigned type = unsigned(data[13]) * 256 + data[14];
        QQT_RECOVERY_DIAG_SET(lastType, type);
        if (type != 1 && type != 2 && type != 3) {
            QQT_RECOVERY_DIAG_INC(badType);
            return false;
        }
        if (type == 1 && length != 24) {
            QQT_RECOVERY_DIAG_INC(badPresenceLength);
            return false;
        }
        const auto address = *reinterpret_cast<const sockaddr_in *>(to);
        const uint16_t player = static_cast<uint16_t>(unsigned(data[7]) * 256 + data[8]);
        AcquireSRWLockExclusive(&lock_);
        const auto finish = [&](bool result) {
            ReleaseSRWLockExclusive(&lock_);
            return result;
        };
        if (!active_ || !player || Read32(data + 9) != uin_) {
            QQT_RECOVERY_DIAG_INC(badIdentity);
            return finish(false);
        }
        // Recovery may miss the native one-shot Type-1 exchange. Type-3 room
        // rendezvous still goes to the configured relay, on a separate socket.
        // Learn only that destination. The next Type-2 selects gameplay and
        // starts the unchanged authenticated challenge on its actual socket.
        if (type == 3) {
            QQT_RECOVERY_DIAG_INC(roomSeen);
            if (length != 30 || data[17] != 12) {
                QQT_RECOVERY_DIAG_INC(badRoomShape);
                return finish(false);
            }
            const uint16_t targetPlayer = static_cast<uint16_t>(unsigned(data[18]) * 256 + data[19]);
            const uint32_t targetUIN = Read32(data + 20);
            if (!targetPlayer || targetPlayer == player || !targetUIN || targetUIN == uin_ ||
                (!data[28] && !data[29])) {
                QQT_RECOVERY_DIAG_INC(badRoomPeer);
                return finish(false);
            }
            uint32_t sum = 0;
            for (int i = 0; i < length; i += 2)
                sum += uint32_t(data[i]) | (uint32_t(data[i + 1]) << 8);
            sum = (sum & 0xffff) + (sum >> 16);
            sum = (sum & 0xffff) + (sum >> 16);
            if (static_cast<uint16_t>(~sum) != 0) {
                QQT_RECOVERY_DIAG_INC(badRoomChecksum);
                return finish(false);
            }
            if (!haveServer_) {
                // Retain the observed rendezvous handle without selecting it.
                // Once a different gameplay socket starts, a later Type-1 from
                // this old handle must not be mistaken for a fresh transport.
                if (!RememberTransportLocked(socket, now))
                    return finish(false);
                server_ = address;
                haveServer_ = true;
                QQT_RECOVERY_DIAG_INC(learnedServer);
            }
            return finish(false);
        }
        const bool serverChanged = !haveServer_ || !SameAddress(server_, address);
        // A new socket may bootstrap with Type1 before sending gameplay. Once
        // superseded, old rendezvous AND gameplay sockets cannot steal its QUR
        // flight, even while the old native transport still sends/retries.
        // This only selects recovery control; hooks still send every native byte.
        if (!serverChanged && socket_ != INVALID_SOCKET && socket_ != socket &&
            KnownTransportLocked(socket)) {
            if (retiredObservation) *retiredObservation = true;
            return finish(false);
        }
        if (type == 1) {
            if (serverChanged) {
                const uint16_t released = ActiveTransportCountLocked();
                transports_.fill(INVALID_SOCKET);
                capacityFacts_.Released(released);
            }
            server_ = address;
            haveServer_ = true;
        }
        if (!haveServer_ || !SameAddress(server_, address))
            return finish(false);
        if (!RememberTransportLocked(socket, now)) {
            // Capacity refusal cannot move a companion codec off the role
            // that recovery still owns. Native sends remain unchanged.
            if (retiredObservation) *retiredObservation = true;
            return finish(false);
        }
        ObserveStageLocked(stage);
        const bool changed = serverChanged || socket_ != socket || player_ != player;
        if (!changed && !refreshDue_ && counter_ && now - sentAt_ < 3000)
            return finish(false);
        if (counter_ == std::numeric_limits<uint64_t>::max())
            return finish(false);
        if (socket_ != socket) {
            if (transport_ == std::numeric_limits<uint64_t>::max())
                return finish(false);
            ++transport_;
        }
        socket_ = socket;
        player_ = player;
        const bool result = BuildProbeLocked(now, out, changed);
        if (result) QQT_RECOVERY_DIAG_INC(emittedProbe);
        if (result) refreshDue_ = false;
        return finish(result);
    }
    // Native receive/select polling continues for a stationary player. Only
    // the transport observed sending its own registration may refresh a lease;
    // unrelated TCP/UDP sockets cannot acquire it from incoming traffic.
    bool Poll(SOCKET socket, ULONGLONG now, Packet &out, sockaddr_in &to, uint32_t stage = 0) {
        AcquireSRWLockExclusive(&lock_);
        bool result = false;
        if (active_ && haveServer_ && socket != INVALID_SOCKET && socket == socket_ && player_ && counter_ &&
            counter_ != std::numeric_limits<uint64_t>::max()) {
            ObserveStageLocked(stage);
            if (!refreshDue_ && now - sentAt_ < 3000) {
                ReleaseSRWLockExclusive(&lock_);
                return false;
            }
            to = server_;
            result = BuildProbeLocked(now, out);
            if (result) refreshDue_ = false;
        }
        ReleaseSRWLockExclusive(&lock_);
        return result;
    }
    void ForgetSocket(SOCKET socket) {
        AcquireSRWLockExclusive(&lock_);
        for (auto &known : transports_)
            if (known == socket) {
                const bool occupied = active_ && known != INVALID_SOCKET;
                known = INVALID_SOCKET;
                if (occupied) capacityFacts_.Released(1);
            }
        if (socket_ == socket) {
            socket_ = INVALID_SOCKET;
        }
        ReleaseSRWLockExclusive(&lock_);
    }
    // Called only for our separate control magic. Neither the challenge nor ACK
    // is delivered to native QQTPPP, so native receiver sequencing is untouched.
    bool Confirm(SOCKET socket, const Packet &input, const sockaddr_in &from, ULONGLONG now, Packet &output) {
        AcquireSRWLockExclusive(&lock_);
        const auto finish = [&](bool result) {
            ReleaseSRWLockExclusive(&lock_);
            return result;
        };
        if (!active_ || !awaiting_ || socket_ != socket || !SameAddress(server_, from) || now - startedAt_ >= 8000 ||
            input[4] != 2 || std::memcmp(input.data(), "QUR1", 4) ||
            std::memcmp(input.data() + 5, identity_.data(), 16) || Read32(input.data() + 21) != uin_ ||
            (unsigned(input[25]) * 256 + input[26]) != player_)
            return finish(false);
        unsigned char expected[8];
        Put(expected, counter_, 8);
        if (std::memcmp(expected, input.data() + 27, 8) || !Verify(input, key_))
            return finish(false);
        output = input;
        output[4] = 3;
        const bool signedReply = Sign(output, key_);
        if (signedReply) {
            challenge_ = input;
            haveChallenge_ = true;
        }
        return finish(signedReply);
    }
    bool Acknowledge(SOCKET socket, const Packet &input, const sockaddr_in &from, ULONGLONG now) {
        AcquireSRWLockExclusive(&lock_);
        Packet expected = challenge_;
        expected[4] = 4;
        const bool accepted = active_ && awaiting_ && haveChallenge_ && socket_ == socket &&
            SameAddress(server_, from) && now - startedAt_ < 8000 &&
            std::memcmp(input.data(), expected.data(), 51) == 0 && Verify(input, key_);
        if (accepted) {
            awaiting_ = haveChallenge_ = false;
            challenge_ = {};
        }
        ReleaseSRWLockExclusive(&lock_);
        return accepted;
    }

    // A failed nonblocking sample is Unknown; never return an older snapshot
    // with a new timestamp. This method does not obtain any other table lock.
    bool TryCapacitySnapshot(uint64_t now, QqtTableCapacity::Snapshot& out) {
        out = {};
        if (!TryAcquireSRWLockExclusive(&lock_)) return false;
        capacityFacts_.Copy(now, ActiveTransportCountLocked(), out);
        ReleaseSRWLockExclusive(&lock_);
        return true;
    }

  private:
#ifdef QQT_TABLE_CAPACITY_TEST
    friend struct TableCapacityTestAccess;
#endif
    uint16_t ActiveTransportCountLocked() const {
        if (!active_) return 0;
        uint16_t count = 0;
        for (auto known : transports_) if (known != INVALID_SOCKET) ++count;
        return count;
    }
    bool KnownTransportLocked(SOCKET socket) const {
        for (auto known : transports_) if (known == socket) return true;
        return false;
    }
    bool RememberTransportLocked(SOCKET socket, uint64_t now) {
        if (KnownTransportLocked(socket)) return true;
        for (auto &known : transports_) {
            if (known == INVALID_SOCKET) {
                known = socket;
                capacityFacts_.Added(now);
                return true;
            }
        }
        capacityFacts_.CapacityRefused();
        return false; // Bounded live-socket history; closing a handle frees it.
    }
    void ObserveStageLocked(uint32_t stage) {
        if (stage && stage_ != stage) {
            stage_ = stage;
            refreshDue_ = true;
        }
    }
    bool BuildProbeLocked(ULONGLONG now, Packet &out, bool changed = false) {
        // A three-second retry must not retire a delayed eight-second flight.
        // Retry identical probes until ACK/deadline; only a new flight, socket,
        // player or relay advances the counter and invalidates its challenge.
        if (changed || !awaiting_ || now - startedAt_ >= 8000) {
            if (counter_ == std::numeric_limits<uint64_t>::max())
                return false;
            ++counter_;
            startedAt_ = now;
            awaiting_ = true;
            haveChallenge_ = false;
            challenge_ = {};
        }
        sentAt_ = now;
        out = {};
        std::memcpy(out.data(), "QUR1", 4);
        out[4] = 1;
        std::memcpy(out.data() + 5, identity_.data(), 16);
        Put(out.data() + 21, uin_, 4);
        Put(out.data() + 25, player_, 2);
        Put(out.data() + 27, counter_, 8);
        Put(out.data() + 35, transport_, 8);
        return Sign(out, key_);
    }
    SRWLOCK lock_ = SRWLOCK_INIT;
    std::array<unsigned char, 32> key_{};
    std::array<unsigned char, 16> identity_{};
    uint32_t uin_ = 0;
    uint16_t player_ = 0;
    uint64_t counter_ = 0, transport_ = 0;
    ULONGLONG sentAt_ = 0, startedAt_ = 0;
    Packet challenge_{};
    SOCKET socket_ = INVALID_SOCKET;
    std::array<SOCKET, FD_SETSIZE> transports_{};
    static_assert(FD_SETSIZE > 0 && FD_SETSIZE <= 65535, "bounded telemetry capacity");
    QqtTableCapacity::Counter capacityFacts_{static_cast<uint16_t>(FD_SETSIZE)};
    sockaddr_in server_{};
    bool active_ = false, haveServer_ = false;
    bool awaiting_ = false, haveChallenge_ = false;
    uint32_t stage_ = 0;
    bool refreshDue_ = false;
};
} // namespace QqtUDPRecovery
