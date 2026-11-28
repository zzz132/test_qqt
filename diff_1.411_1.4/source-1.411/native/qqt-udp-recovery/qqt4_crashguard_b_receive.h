#pragma once
#include "../qqt-peer-transport/relay_codec.h"
#include <cstddef>
#include <cstdint>

// Ordinary byte preflight, before QQTPPP receives a complete Type-2 datagram.
// It never rewrites data, changes an ACK/index, decides sender authority, or
// invokes a game/OS callback. The caller retains its existing source checks.
//
// Scope is deliberately narrow because the compact 0x0FBD object has no
// embedded schema tag. Unknown plaintext/encrypted objects retain the native
// contract. A complete first gameplay object is required before checking the
// outer bounds of an encrypted indexed batch. Later complete opaque objects
// are retained; their entity/schema semantics are outside this preflight.
namespace Qqt4CrashguardB {

enum class Decision { PassUnchanged, Reject };
enum class Reason {
    Opaque,
    WaitingMove,
    WaitingBomb,
    NativeAck,
    IndexedBatch,
    WaitingHeaderTruncated,
    WaitingLengthMismatch,
    WaitingSchemaLength,
    WaitingSeatIndex,
    BatchEntryHeaderTruncated,
    BatchEntryLength,
    BatchTrailingBytes
};
struct Result {
    Decision decision = Decision::PassUnchanged;
    Reason reason = Reason::Opaque;
    bool Rejected() const { return decision == Decision::Reject; }
};

namespace Detail {
inline uint16_t Read16(const unsigned char* p) {
    return static_cast<uint16_t>((uint16_t(p[0]) << 8) | p[1]);
}
inline uint32_t Read32(const unsigned char* p) {
    return (uint32_t(p[0]) << 24) | (uint32_t(p[1]) << 16) |
           (uint32_t(p[2]) << 8) | p[3];
}
inline Result Pass(Reason reason = Reason::Opaque) {
    return {Decision::PassUnchanged, reason};
}
inline Result Reject(Reason reason) { return {Decision::Reject, reason}; }

// Fixed-field and length evidence from movement_transport.go's complete
// ParseGameplayDataPackage. This is a classifier, not an authorization rule.
// No DataID allowlist or shortened 16-bit DataID interpretation is introduced.
inline bool CompleteFirstGameplayObject(const unsigned char* p, size_t size,
                                        unsigned char gameToken) {
    if (!p || size < 11 || !Read16(p) || !Read32(p + 6) || p[9] != gameToken)
        return false;
    const size_t count = p[10];
    if (!count || count > 64 || count > (size - 11) / 4) return false;
    size_t at = 11 + 4 * count;
    for (size_t i = 0; i < count; ++i) {
        if (size - at < 22) return false;
        const size_t length = Read16(p + at + 8);
        if (length > 800 || length > size - at - 22) return false;
        at += 22 + length;
    }
    return at == size;
}

inline Result InspectIndexedPlaintext(const unsigned char* p, size_t size) {
    // The native ACK-only form is a seven-byte header with zero entries.
    // Other undecidable encrypted forms keep their previous opaque contract.
    if (size < 7) return Pass();
    const size_t count = p[0];
    if (!count) return Pass(size == 7 ? Reason::NativeAck : Reason::Opaque);
    if (size - 7 < 4) return Pass();
    const size_t firstLength = Read16(p + 9);
    if (!firstLength || firstLength > size - 11 ||
        !CompleteFirstGameplayObject(p + 11, firstLength, p[1])) return Pass();

    // Once the first full object establishes the indexed-batch layout, scan
    // every outer record before the caller can forward any byte to QQTPPP.
    // Index/ACK values and complete unknown later payloads are left untouched.
    // The sender's current ten-entry batching policy is not a new receive cap.
    size_t at = 7;
    for (size_t i = 0; i < count; ++i) {
        if (size - at < 4) return Reject(Reason::BatchEntryHeaderTruncated);
        const size_t length = Read16(p + at + 2);
        at += 4;
        if (!length || length > size - at) return Reject(Reason::BatchEntryLength);
        at += length;
    }
    return at == size ? Pass(Reason::IndexedBatch) : Reject(Reason::BatchTrailingBytes);
}

inline Result InspectWaitingPlaintext(const unsigned char* p, size_t size) {
    if (size < 6) return Pass();
    const uint16_t schema = Read16(p + 4);
    if (schema != 0x0bb8 && schema != 0x0bb9) return Pass();
    if (size < 12) return Reject(Reason::WaitingHeaderTruncated);
    const size_t declared = Read16(p + 6);
    if (declared != size - 12) return Reject(Reason::WaitingLengthMismatch);
    const size_t expected = schema == 0x0bb8 ? 17 : 9;
    if (declared != expected) return Reject(Reason::WaitingSchemaLength);
    // RoomSeatCount is eight; these two waiting-room schemas encode a
    // zero-based seat. This checks only the array range, not sender ownership.
    if (p[12] >= 8) return Reject(Reason::WaitingSeatIndex);
    return Pass(schema == 0x0bb8 ? Reason::WaitingMove : Reason::WaitingBomb);
}
} // namespace Detail

inline Result InspectOrdinaryDatagram(const unsigned char* data, size_t size) {
    // Classification requires an intact ordinary Type-2 envelope. Existing
    // checksum/identity/source rejection and other transport families remain
    // the original receiver's responsibility. No new nonzero-UIN/route-ID rule.
    constexpr size_t HeaderSize = 18;
    if (!data || size < HeaderSize || size > QqtRelayCodec::MaxSize ||
        Detail::Read16(data) != size || Detail::Read16(data + 13) != 2)
        return Detail::Pass();
    const size_t routes = data[17];
    if (routes < 6 || routes % 6 || routes / 6 > 8 || routes >= size - HeaderSize)
        return Detail::Pass();
    if (QqtRelayCodec::Detail::Checksum(QqtRelayCodec::Bytes(data, data + size)) != 0)
        return Detail::Pass();
    const auto* payload = data + HeaderSize + routes;
    const size_t payloadSize = size - HeaderSize - routes;

    // Reuse the existing ordinary fixed-key QQ-TEA transform unchanged. A
    // valid QQ-TEA format is only a discriminator, never authentication.
    // Decrypt before looking at bytes 4..5: a genuine native ACK can collide
    // there with 0x0BB9, as the existing Go regression explicitly demonstrates.
    QqtRelayCodec::Bytes formatted;
    if (QqtRelayCodec::Detail::Transform(payload, payloadSize, false, formatted)) {
        const size_t start = 3 + (formatted[0] & 7);
        return Detail::InspectIndexedPlaintext(formatted.data() + start,
                                               formatted.size() - start - 7);
    }
    return Detail::InspectWaitingPlaintext(payload, payloadSize);
}
} // namespace Qqt4CrashguardB
