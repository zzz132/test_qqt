#pragma once
#include "wire.h"
#include "relay_codec.h"
#include <atomic>
#include <limits>

// Ordinary relay receive wrapper only. No native hooks, direct transport or
// gameplay decisions. Stage and native socket observations come from caller.
namespace QqtRelayCompression {
using QqtPeerTransport::Bytes;
using QqtPeerTransport::Key;
using QqtPeerTransport::Identity;
using QqtPeerTransport::Read;
using QqtPeerTransport::Nonzero;
constexpr size_t ControlSize = 87, Overhead = 34, MaxSize = 1024;
constexpr unsigned char Hello = 1, Ack = 2, Confirm = 3;
struct Control {
    unsigned char kind = 0;
    Identity identity{}, nonce{};
    uint32_t uin = 0, game = 0;
    uint16_t player = 0;
    uint64_t counter = 0;
};
struct Outgoing { sockaddr_in address{}; Bytes data; };
using Actions = std::vector<Outgoing>;
enum class ReceiveResult { Pass, Control, Data, Drop };

inline bool IsControl(const unsigned char* data, size_t size) {
    return data && size >= 4 && !std::memcmp(data, "QRC1", 4);
}
inline bool IsData(const unsigned char* data, size_t size) {
    return data && size >= 4 && !std::memcmp(data, "QRZ1", 4);
}
inline bool Valid(const Control& p) {
    return (p.kind == Hello || p.kind == Ack || p.kind == Confirm) && Nonzero(p.identity) && Nonzero(p.nonce) &&
        p.uin && p.player && p.game && p.counter;
}
inline bool SealControl(const Control& p, const Key& key, Bytes& out) {
    out.clear();
    if (!Valid(p)) return false;
    Bytes wire(ControlSize);
    std::memcpy(wire.data(), "QRC1", 4); wire[4] = p.kind;
    std::memcpy(wire.data()+5, p.identity.data(), 16);
    QqtUDPRecovery::Put(wire.data()+21, p.uin, 4);
    QqtUDPRecovery::Put(wire.data()+25, p.player, 2);
    QqtUDPRecovery::Put(wire.data()+27, p.game, 4);
    QqtUDPRecovery::Put(wire.data()+31, p.counter, 8);
    std::memcpy(wire.data()+39, p.nonce.data(), 16);
    constexpr char domain[] = "QQTang relay codec control v1";
    Key mac{};
    const bool ok = QqtPeerTransport::HMAC(key, reinterpret_cast<const unsigned char*>(domain), sizeof(domain), wire.data(), 55, mac);
    if (ok) { std::memcpy(wire.data()+55, mac.data(), 32); out = std::move(wire); }
    SecureZeroMemory(mac.data(), mac.size());
    return ok;
}
inline bool OpenControl(const unsigned char* data, size_t size, const Key& key, Control& out) {
    out = {};
    if (size != ControlSize || !IsControl(data, size)) return false;
    constexpr char domain[] = "QQTang relay codec control v1";
    Key mac{};
    const bool authenticated = QqtPeerTransport::HMAC(key, reinterpret_cast<const unsigned char*>(domain), sizeof(domain), data, 55, mac) &&
        QqtPeerTransport::Equal(mac.data(), data+55, 32);
    SecureZeroMemory(mac.data(), mac.size());
    if (!authenticated) return false;
    Control p;
    p.kind = data[4]; std::memcpy(p.identity.data(), data+5, 16);
    p.uin = static_cast<uint32_t>(Read(data+21, 4));
    p.player = static_cast<uint16_t>(Read(data+25, 2));
    p.game = static_cast<uint32_t>(Read(data+27, 4)); p.counter = Read(data+31, 8);
    std::memcpy(p.nonce.data(), data+39, 16);
    if (!Valid(p)) return false;
    out = p; return true;
}
inline bool DeriveDataKey(const Control& p, const Key& loginKey, Key& out) {
    SecureZeroMemory(out.data(), out.size());
    if (!Valid(p) || p.kind != Hello) return false;
    std::array<unsigned char, 42> context{};
    std::memcpy(context.data(), p.identity.data(), 16);
    QqtUDPRecovery::Put(context.data()+16, p.uin, 4);
    QqtUDPRecovery::Put(context.data()+20, p.player, 2);
    QqtUDPRecovery::Put(context.data()+22, p.game, 4);
    std::memcpy(context.data()+26, p.nonce.data(), 16);
    constexpr char domain[] = "QQTang relay codec data key v1";
    return QqtPeerTransport::HMAC(loginKey, reinterpret_cast<const unsigned char*>(domain), sizeof(domain), context.data(), context.size(), out);
}
inline bool OpenData(const unsigned char* data, size_t size, const Key& derived, Bytes& out, BCRYPT_KEY_HANDLE cachedKey = nullptr) {
    out.clear();
    if (!IsData(data, size) || size <= Overhead || size > MaxSize) return false;
    const size_t original = static_cast<size_t>(Read(data+4, 2));
    if (original > MaxSize || original <= size) return false;
    constexpr char domain[] = "QQTang relay codec data v1";
    Bytes aad(reinterpret_cast<const unsigned char*>(domain), reinterpret_cast<const unsigned char*>(domain)+sizeof(domain));
    aad.insert(aad.end(), data, data+6);
    const size_t encodedSize = size-Overhead;
    Bytes plaintext(encodedSize);
    std::array<unsigned char, 16> tag{};
    std::memcpy(tag.data(), data+size-16, 16);
    BCRYPT_ALG_HANDLE alg = nullptr;
    BCRYPT_KEY_HANDLE key = cachedKey;
    bool ok = cachedKey || (BCryptOpenAlgorithmProvider(&alg, BCRYPT_AES_ALGORITHM, nullptr, 0) >= 0 &&
        BCryptSetProperty(alg, BCRYPT_CHAINING_MODE, reinterpret_cast<PUCHAR>(const_cast<wchar_t*>(BCRYPT_CHAIN_MODE_GCM)), sizeof(BCRYPT_CHAIN_MODE_GCM), 0) >= 0 &&
        BCryptGenerateSymmetricKey(alg, &key, nullptr, 0, const_cast<PUCHAR>(derived.data()), static_cast<ULONG>(derived.size()), 0) >= 0);
    if (ok) {
        BCRYPT_AUTHENTICATED_CIPHER_MODE_INFO auth;
        BCRYPT_INIT_AUTH_MODE_INFO(auth);
        auth.pbNonce = const_cast<PUCHAR>(data+6); auth.cbNonce = 12;
        auth.pbAuthData = aad.data(); auth.cbAuthData = static_cast<ULONG>(aad.size());
        auth.pbTag = tag.data(); auth.cbTag = 16;
        ULONG written = 0;
        ok = BCryptDecrypt(key, const_cast<PUCHAR>(data+18), static_cast<ULONG>(encodedSize), &auth, nullptr, 0,
            plaintext.data(), static_cast<ULONG>(plaintext.size()), &written, 0) >= 0 && written == encodedSize;
    }
    if (key && !cachedKey) BCryptDestroyKey(key);
    if (alg) BCryptCloseAlgorithmProvider(alg, 0);
    // No decoder invocation until GCM verifies every byte and the header.
    if (ok) ok = QqtRelayCodec::DecodeRelayCodec(plaintext.data(), plaintext.size(), original, out);
    SecureZeroMemory(plaintext.data(), plaintext.size());
    if (!ok) out.clear();
    return ok;
}

class Adapter {
public:
    ~Adapter() { ResetContext(); SecureZeroMemory(key_.data(), key_.size()); }
    bool Enabled() const { return enabled_.load(); }
    bool SetSession(const QqtAdventureSecurity::SessionMaterial& material, bool enabled, uint64_t now = GetTickCount64()) {
        Identity identity{}; Key key{};
        std::memcpy(identity.data(), material.identity, identity.size());
        std::memcpy(key.data(), material.key, key.size());
        if (material.magic != 0x31415351 || !material.uin || !Nonzero(identity) || !Nonzero(key)) {
            SecureZeroMemory(key.data(), key.size()); return false;
        }
        AcquireSRWLockExclusive(&lock_);
        bool ok = true;
        if (active_ && identity_ == identity) {
            ok = uin_ == material.uin && key_ == key;
        } else if (active_ && key_ == key) {
            ok = false;
        } else {
            ResetContext(); SecureZeroMemory(key_.data(), key_.size());
            identity_ = identity; key_ = key; uin_ = material.uin;
            active_ = true; counter_ = 0; socket_ = INVALID_SOCKET;
            player_ = 0; stage_ = 0; haveServer_ = false; server_ = {};
        }
        if (ok) {
            if (!enabled && enabled_.load() && armed_) {
                // Disable negotiation immediately, but drain the server's
                // already-issued 30-second lease with this exact context key.
                disabledGrace_ = true; disabledAt_ = now;
            } else if (enabled && !enabled_.load()) {
                if (disabledGrace_ && now >= disabledAt_ && now-disabledAt_ < 30000) {
                    disabledGrace_ = false; acknowledged_ = haveHello_ = false;
                } else ResetContext();
            }
            enabled_.store(enabled);
        }
        ReleaseSRWLockExclusive(&lock_);
        SecureZeroMemory(key.data(), key.size()); return ok;
    }
    void ObserveNative(SOCKET socket, const unsigned char* data, int size, const sockaddr* to, int tolen, uint32_t stage) {
        if (socket == INVALID_SOCKET || !data || size < 18 || size > static_cast<int>(MaxSize) ||
            !to || tolen < static_cast<int>(sizeof(sockaddr_in)) || to->sa_family != AF_INET || Read(data, 2) != static_cast<uint64_t>(size)) return;
        const auto kind = Read(data+13, 2);
        if ((kind != 1 && kind != 2) || (kind == 1 && size != 24)) return;
        const auto& server = *reinterpret_cast<const sockaddr_in*>(to);
        if (!server.sin_port || !server.sin_addr.s_addr) return;
        AcquireSRWLockExclusive(&lock_);
        if ((!enabled_.load() && !disabledGrace_) || !active_ || Read(data+9, 4) != uin_ || !Read(data+7, 2) ||
            (!haveServer_ && kind != 1)) {
            ReleaseSRWLockExclusive(&lock_); return;
        }
        if (haveServer_ && !QqtUDPRecovery::SameAddress(server_, server)) {
            // Type2 is data, not relay registration. Observing another
            // destination must not retire this relay's confirmed decoder.
            // Type1 retains the existing login-wide relay-switch fallback.
            if (kind == 1) {
                ResetContext(); socket_ = INVALID_SOCKET; player_ = 0; stage_ = 0;
            }
            ReleaseSRWLockExclusive(&lock_); return;
        }
        const auto player = static_cast<uint16_t>(Read(data+7, 2));
        if (socket_ != socket || player_ != player || stage_ != stage) ResetContext();
        socket_ = socket; player_ = player; stage_ = stage; server_ = server; haveServer_ = true;
        ReleaseSRWLockExclusive(&lock_);
    }
    void ForgetSocket(SOCKET socket) {
        AcquireSRWLockExclusive(&lock_);
        if (socket_ == socket) { ResetContext(); socket_ = INVALID_SOCKET; player_ = 0; stage_ = 0; }
        ReleaseSRWLockExclusive(&lock_);
    }
    void Poll(SOCKET socket, uint64_t now, uint32_t stage, Actions& actions) {
        if (!Enabled()) return;
        AcquireSRWLockExclusive(&lock_);
        ExclusiveLockRelease guard(lock_);
        if (!enabled_.load() || !Ready(socket, stage) || actions.size() >= 16 || counter_ == std::numeric_limits<uint64_t>::max()) {
            guard.Release(); return;
        }
        const uint64_t interval = acknowledged_ ? 10000 : 3000;
        if (haveHello_ && now >= lastHello_ && now-lastHello_ < interval) { guard.Release(); return; }
        Control p = Own(); p.counter = ++counter_;
        if (!armed_) {
            if (BCryptGenRandom(nullptr, nonce_.data(), static_cast<ULONG>(nonce_.size()), BCRYPT_USE_SYSTEM_PREFERRED_RNG) < 0 || !Nonzero(nonce_)) {
                ResetContext(); guard.Release(); return;
            }
            p.nonce = nonce_;
            armed_ = DeriveDataKey(p, key_, dataKey_) &&
                BCryptOpenAlgorithmProvider(&cipherAlg_, BCRYPT_AES_ALGORITHM, nullptr, 0) >= 0 &&
                BCryptSetProperty(cipherAlg_, BCRYPT_CHAINING_MODE, reinterpret_cast<PUCHAR>(const_cast<wchar_t*>(BCRYPT_CHAIN_MODE_GCM)), sizeof(BCRYPT_CHAIN_MODE_GCM), 0) >= 0 &&
                BCryptGenerateSymmetricKey(cipherAlg_, &cipherKey_, nullptr, 0, dataKey_.data(), static_cast<ULONG>(dataKey_.size()), 0) >= 0;
            if (!armed_) ResetContext();
        }
        Bytes wire;
        if (armed_ && SealControl(p, key_, wire)) {
            // The decoder is ready before HELLO and therefore before CONFIRM.
            // ACK.Nonce is a server challenge, never a replacement data key.
            actions.push_back({server_, std::move(wire)});
            haveHello_ = true; lastHello_ = now; helloCounter_ = p.counter;
        }
        guard.Release();
    }
    ReceiveResult Receive(SOCKET socket, const unsigned char* data, size_t size, const sockaddr_in& from,
                          uint64_t now, uint32_t stage, Bytes& native, Actions& responses) {
        native.clear();
        const bool control = IsControl(data, size), compressed = IsData(data, size);
        if (!control && !compressed) return ReceiveResult::Pass;
        AcquireSRWLockExclusive(&lock_);
        ExclusiveLockRelease guard(lock_);
        if (disabledGrace_ && (now < disabledAt_ || now-disabledAt_ >= 30000)) ResetContext();
        if ((!enabled_.load() && !disabledGrace_) || !Ready(socket, stage) || !armed_ || !QqtUDPRecovery::SameAddress(server_, from)) {
            guard.Release(); return ReceiveResult::Drop;
        }
        ReceiveResult result = ReceiveResult::Drop;
        if (control) {
            Control p;
            // One login-wide counter identifies exactly one emitted HELLO,
            // including its client nonce. ACK.Nonce instead carries a fresh
            // server challenge. Only the latest live context can confirm it.
            if (enabled_.load() && haveHello_ && responses.size() < 16 &&
                OpenControl(data, size, key_, p) && p.kind == Ack && p.identity == identity_ && p.uin == uin_ &&
                p.player == player_ && p.game == stage_ && p.counter == helloCounter_ && p.counter > ackCounter_) {
                p.kind = Confirm;
                Bytes confirm;
                if (SealControl(p, key_, confirm)) {
                    responses.push_back({server_, std::move(confirm)});
                    ackCounter_ = p.counter; acknowledged_ = true; result = ReceiveResult::Control;
                }
            }
        } else if (OpenData(data, size, dataKey_, native, cipherKey_)) {
            // Deliberately no replay/sequence filter: native retransmissions and
            // duplicate ACK/event semantics remain the native protocol's job.
            result = ReceiveResult::Data;
        }
        guard.Release(); return result;
    }
private:
    // Adopts an already-held lock. Keep normal releases at their old points;
    // the destructor adds only the exceptional-unwind release.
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
    bool Ready(SOCKET socket, uint32_t stage) {
        if (!active_ || !haveServer_ || socket_ != socket || socket == INVALID_SOCKET || !player_) return false;
        if (stage_ != stage) { ResetContext(); stage_ = stage; }
        return stage_ != 0;
    }
    Control Own() const {
        Control p; p.kind = Hello; p.identity = identity_; p.nonce = nonce_; p.uin = uin_;
        p.player = player_; p.game = stage_; p.counter = counter_; return p;
    }
    void ResetContext() {
        if (cipherKey_) { BCryptDestroyKey(cipherKey_); cipherKey_ = nullptr; }
        if (cipherAlg_) { BCryptCloseAlgorithmProvider(cipherAlg_, 0); cipherAlg_ = nullptr; }
        SecureZeroMemory(dataKey_.data(), dataKey_.size());
        SecureZeroMemory(nonce_.data(), nonce_.size());
        armed_ = acknowledged_ = haveHello_ = disabledGrace_ = false; lastHello_ = helloCounter_ = ackCounter_ = disabledAt_ = 0;
    }
    BCRYPT_ALG_HANDLE cipherAlg_ = nullptr;
    BCRYPT_KEY_HANDLE cipherKey_ = nullptr;
    SRWLOCK lock_ = SRWLOCK_INIT;
    std::atomic<bool> enabled_{false};
    bool active_ = false, haveServer_ = false, armed_ = false, acknowledged_ = false, haveHello_ = false, disabledGrace_ = false;
    SOCKET socket_ = INVALID_SOCKET;
    sockaddr_in server_{};
    Identity identity_{}, nonce_{};
    Key key_{}, dataKey_{};
    uint32_t uin_ = 0, stage_ = 0;
    uint16_t player_ = 0;
    uint64_t counter_ = 0, lastHello_ = 0, helloCounter_ = 0, ackCounter_ = 0, disabledAt_ = 0;
};
} // namespace QqtRelayCompression
