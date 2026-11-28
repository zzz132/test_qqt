// Linux/portable L1 test of the candidate ordinary byte helper plus the exact
// existing relay_codec.h transform. No DLL, socket, ACK state or game scene.
#include "qqt4_crashguard_b_receive.h"
#include <algorithm>
#include <chrono>
#include <cstdint>
#include <functional>
#include <iostream>
#include <stdexcept>
#include <string>
#include <vector>

using Bytes = QqtRelayCodec::Bytes;
using Qqt4CrashguardB::Reason;
using Qqt4CrashguardB::Result;
namespace {
size_t assertions = 0, passed = 0, failed = 0;
void Check(bool value, const char* message) {
    ++assertions;
    if (!value) throw std::runtime_error(message);
}
void Put16(Bytes& b, size_t at, uint16_t value) {
    b.at(at) = static_cast<unsigned char>(value >> 8);
    b.at(at + 1) = static_cast<unsigned char>(value);
}
void Put32(Bytes& b, size_t at, uint32_t value) {
    for (size_t i = 0; i < 4; ++i) b.at(at + i) = static_cast<unsigned char>(value >> (24 - 8 * i));
}
void Append16(Bytes& b, uint16_t value) {
    b.push_back(static_cast<unsigned char>(value >> 8)); b.push_back(static_cast<unsigned char>(value));
}
void Append32(Bytes& b, uint32_t value) {
    const size_t at = b.size(); b.resize(at + 4); Put32(b, at, value);
}
Bytes Wrap(const Bytes& payload, size_t routes = 1, uint16_t sender = 2) {
    Check(routes >= 1 && routes <= 8, "fixture routes");
    Bytes data(18 + routes * 6, 0);
    Put32(data, 3, 31); Put16(data, 7, sender); Put32(data, 9, 1000000 + sender);
    Put16(data, 13, 2); data[17] = static_cast<unsigned char>(routes * 6);
    for (size_t i = 0; i < routes; ++i) {
        Put16(data, 18 + i * 6, static_cast<uint16_t>(i + 1));
        Put32(data, 20 + i * 6, static_cast<uint32_t>(1000001 + i));
    }
    data.insert(data.end(), payload.begin(), payload.end());
    Put16(data, 0, static_cast<uint16_t>(data.size()));
    Put16(data, 15, QqtRelayCodec::Detail::Checksum(data));
    Check(QqtRelayCodec::Detail::Checksum(data) == 0, "fixture checksum");
    return data;
}
Bytes Waiting(uint16_t schema, size_t size) {
    Bytes payload(12 + size, 0);
    Put32(payload, 0, 123456); Put16(payload, 4, schema);
    Put16(payload, 6, static_cast<uint16_t>(size)); Put32(payload, 8, 991);
    if (size) payload[12] = 1;
    return payload;
}
Bytes Compact(uint32_t game = 77, uint32_t schema = 0x00000fbe, size_t bodySize = 4,
              uint16_t player = 2) {
    Bytes compact(11, 0);
    Put16(compact, 0, player); Put32(compact, 2, 123456); Put32(compact, 6, game); compact[10] = 1;
    Append32(compact, 79); // one message index
    Append32(compact, 123450); Append32(compact, schema); Append16(compact, static_cast<uint16_t>(bodySize));
    Append32(compact, 801); compact.insert(compact.end(), bodySize, 0x2a);
    Append32(compact, 123450); Append32(compact, 0);
    return compact;
}
Bytes Batch(const std::vector<Bytes>& entries, unsigned char token = 77) {
    Check(entries.size() <= 255, "fixture count");
    Bytes plain{static_cast<unsigned char>(entries.size()), token, 0, 1, 0, 7, 0x93};
    for (size_t i = 0; i < entries.size(); ++i) {
        Append16(plain, static_cast<uint16_t>(i + 1));
        Append16(plain, static_cast<uint16_t>(entries[i].size()));
        plain.insert(plain.end(), entries[i].begin(), entries[i].end());
    }
    return plain;
}
Bytes Encrypt(const Bytes& plaintext, const Bytes& entropy = {}) {
    // Exact QQ-TEA formatting: pad flag, pad bytes, two salt bytes, payload,
    // seven zero tail bytes. The production Transform performs the cipher.
    const size_t padding = (8 - (plaintext.size() + 10) % 8) % 8;
    const size_t prefix = padding + 3;
    Bytes formatted(prefix, 0);
    if (!entropy.empty()) {
        Check(entropy.size() == prefix, "fixture entropy size");
        std::copy(entropy.begin(), entropy.end(), formatted.begin());
    }
    formatted[0] = static_cast<unsigned char>((formatted[0] & 0xf8) | padding);
    formatted.insert(formatted.end(), plaintext.begin(), plaintext.end());
    formatted.insert(formatted.end(), 7, 0);
    Bytes encrypted;
    Check(QqtRelayCodec::Detail::Transform(formatted.data(), formatted.size(), true, encrypted), "fixture encryption");
    return encrypted;
}
Result Inspect(const Bytes& bytes) {
    const Bytes before = bytes;
    const Result r = Qqt4CrashguardB::InspectOrdinaryDatagram(bytes.data(), bytes.size());
    Check(bytes == before, "helper changed input bytes");
    return r;
}
void Expect(const Bytes& bytes, bool reject, Reason reason) {
    const auto r = Inspect(bytes);
    Check(r.Rejected() == reject, "unexpected pass/reject result");
    Check(r.reason == reason, "unexpected reason");
}
void BadThenGood(const Bytes& bad, const Bytes& good) {
    // A byte-recording sink is an explicit substitute. This checks only that
    // rejected bytes are not forwarded and the next call remains usable.
    std::vector<Bytes> delivered;
    const auto deliver = [&](const Bytes& b) {
        if (!Inspect(b).Rejected()) delivered.push_back(b);
    };
    deliver(bad);
    Check(delivered.empty(), "rejected bytes reached substitute byte sink");
    deliver(good);
    Check(delivered.size() == 1 && delivered[0] == good, "next legal bytes did not continue unchanged");
}
void Run(const char* id, const std::function<void()>& test) {
    const size_t before = assertions;
    try {
        test(); ++passed;
        std::cout << "{\"case_id\":\"" << id << "\",\"passed\":true,\"assertions\":" << assertions - before << "}\n";
    } catch (const std::exception& e) {
        ++failed;
        std::cout << "{\"case_id\":\"" << id << "\",\"passed\":false,\"error\":\"" << e.what() << "\"}\n";
    }
}
} // namespace

int main() {
    Run("B-NATIVE-001-waiting-move-valid", [] {
        Expect(Wrap(Waiting(0x0bb8, 17)), false, Reason::WaitingMove);
    });
    Run("B-NATIVE-002-waiting-bomb-valid", [] {
        Expect(Wrap(Waiting(0x0bb9, 9)), false, Reason::WaitingBomb);
    });
    Run("B-NATIVE-003-move-declared-ffff", [] {
        auto payload = Waiting(0x0bb8, 17); Put16(payload, 6, 0xffff);
        const auto bad = Wrap(payload); Expect(bad, true, Reason::WaitingLengthMismatch);
        BadThenGood(bad, Wrap(Waiting(0x0bb8, 17)));
    });
    Run("B-NATIVE-004-bomb-declared-ffff", [] {
        auto payload = Waiting(0x0bb9, 9); Put16(payload, 6, 0xffff);
        const auto bad = Wrap(payload); Expect(bad, true, Reason::WaitingLengthMismatch);
        BadThenGood(bad, Wrap(Waiting(0x0bb9, 9)));
    });
    Run("B-NATIVE-005-known-short-header", [] {
        for (size_t size = 6; size < 12; ++size) {
            auto payload = Waiting(0x0bb9, 9); payload.resize(size);
            const auto bad = Wrap(payload); Expect(bad, true, Reason::WaitingHeaderTruncated);
            BadThenGood(bad, Wrap(Waiting(0x0bb9, 9)));
        }
    });
    Run("B-NATIVE-006-too-short-to-identify-remains-opaque", [] {
        for (size_t size = 1; size < 6; ++size) Expect(Wrap(Bytes(size, 0x7e)), false, Reason::Opaque);
    });
    Run("B-NATIVE-007-move-schema-fixed-size", [] {
        const auto bad = Wrap(Waiting(0x0bb8, 9)); Expect(bad, true, Reason::WaitingSchemaLength);
        BadThenGood(bad, Wrap(Waiting(0x0bb8, 17)));
    });
    Run("B-NATIVE-008-bomb-schema-fixed-size", [] {
        const auto bad = Wrap(Waiting(0x0bb9, 17)); Expect(bad, true, Reason::WaitingSchemaLength);
        BadThenGood(bad, Wrap(Waiting(0x0bb9, 9)));
    });
    Run("B-NATIVE-009-waiting-trailing-byte", [] {
        auto payload = Waiting(0x0bb8, 17); payload.push_back(0);
        const auto bad = Wrap(payload); Expect(bad, true, Reason::WaitingLengthMismatch);
        BadThenGood(bad, Wrap(Waiting(0x0bb8, 17)));
    });
    Run("B-NATIVE-010-same-size-normal-role-and-route-controls", [] {
        for (const uint16_t sender : {uint16_t(1), uint16_t(2), uint16_t(777)})
            for (const size_t routes : {size_t(1), size_t(2), size_t(4), size_t(8)}) {
                auto move = Waiting(0x0bb8, 17); move[12] = static_cast<unsigned char>(sender & 7);
                Expect(Wrap(move, routes, sender), false, Reason::WaitingMove);
                Expect(Wrap(Waiting(0x0bb9, 9), routes, sender), false, Reason::WaitingBomb);
            }
    });
    Run("B-NATIVE-011-unknown-waiting-schema-preserved", [] {
        auto payload = Waiting(0x1000, 17); Put16(payload, 6, 0xffff);
        Expect(Wrap(payload), false, Reason::Opaque);
    });
    Run("B-NATIVE-012-system-leave-not-schema-blocked", [] {
        Expect(Wrap(Waiting(0x10ec, 9)), false, Reason::Opaque);
        Expect(Wrap(Encrypt(Batch({Compact(77, 0x000010ec)}))), false, Reason::IndexedBatch);
    });
    Run("B-NATIVE-013-native-ack-encrypted-waiting-collision", [] {
        const Bytes plain{0, 77, 0, 1, 0, 7, 0x93};
        const Bytes entropy{0, 0, 1, 0x73, 0x97, 0, 0, 0, 0, 0};
        const Bytes cipher = Encrypt(plain, entropy);
        Check(cipher.size() == 24 && cipher[4] == 0x0b && cipher[5] == 0xb9, "Go ACK collision was not reproduced exactly");
        Expect(Wrap(cipher), false, Reason::NativeAck);
    });
    Run("B-NATIVE-014-complete-indexed-batch", [] {
        const auto native = Wrap(Encrypt(Batch({Compact(), Compact(77, 0x800010ec)})));
        Expect(native, false, Reason::IndexedBatch);
        Expect(native, false, Reason::IndexedBatch); // identical native retry
    });
    Run("B-NATIVE-015-valid-first-truncated-second-header", [] {
        auto plain = Batch({Compact()}); plain[0] = 2; plain.push_back(0);
        const auto bad = Wrap(Encrypt(plain)); Expect(bad, true, Reason::BatchEntryHeaderTruncated);
        BadThenGood(bad, Wrap(Encrypt(Batch({Compact()}))));
    });
    Run("B-NATIVE-016-valid-first-second-length-ffff", [] {
        auto plain = Batch({Compact()}); plain[0] = 2; Append16(plain, 2); Append16(plain, 0xffff);
        const auto bad = Wrap(Encrypt(plain)); Expect(bad, true, Reason::BatchEntryLength);
        BadThenGood(bad, Wrap(Encrypt(Batch({Compact()}))));
    });
    Run("B-NATIVE-017-valid-first-second-empty-length", [] {
        auto plain = Batch({Compact()}); plain[0] = 2; Append16(plain, 2); Append16(plain, 0);
        const auto bad = Wrap(Encrypt(plain)); Expect(bad, true, Reason::BatchEntryLength);
        BadThenGood(bad, Wrap(Encrypt(Batch({Compact()}))));
    });
    Run("B-NATIVE-018-complete-first-with-trailing-bytes", [] {
        auto plain = Batch({Compact()}); plain.push_back(0x55);
        const auto bad = Wrap(Encrypt(plain)); Expect(bad, true, Reason::BatchTrailingBytes);
        BadThenGood(bad, Wrap(Encrypt(Batch({Compact()}))));
    });
    Run("B-NATIVE-019-complete-later-opaque-object-preserved", [] {
        Expect(Wrap(Encrypt(Batch({Compact(), Bytes{0xa1, 0xb2, 0xc3}}))), false, Reason::IndexedBatch);
    });
    Run("B-NATIVE-020-first-unknown-object-preserved", [] {
        Expect(Wrap(Encrypt(Batch({Bytes{0xa1, 0xb2, 0xc3}}))), false, Reason::Opaque);
    });
    Run("B-NATIVE-021-first-malformed-compact-explicitly-uncovered", [] {
        auto compact = Compact(); Put16(compact, 23, 0xffff);
        Expect(Wrap(Encrypt(Batch({compact}))), false, Reason::Opaque);
    });
    Run("B-NATIVE-022-token-mismatch-keeps-original-filter", [] {
        Expect(Wrap(Encrypt(Batch({Compact(78)}, 77))), false, Reason::Opaque);
    });
    Run("B-NATIVE-023-high-data-id-bits-preserved", [] {
        Expect(Wrap(Encrypt(Batch({Compact(77, 0xffff10ec), Compact(77, 0x12340bb9)}))), false, Reason::IndexedBatch);
    });
    Run("B-NATIVE-024-host-proxy-and-new-game-controls", [] {
        for (const uint16_t player : {uint16_t(1), uint16_t(2), uint16_t(700)})
            for (const uint32_t game : {uint32_t(77), uint32_t(333), uint32_t(0x1234004d)})
                Expect(Wrap(Encrypt(Batch({Compact(game, 0x0fbe, 4, player)}, static_cast<unsigned char>(game)))), false, Reason::IndexedBatch);
    });
    Run("B-NATIVE-025-no-new-ten-entry-policy", [] {
        std::vector<Bytes> entries{Compact()};
        for (size_t i = 0; i < 10; ++i) entries.push_back(Bytes{1});
        Expect(Wrap(Encrypt(Batch(entries))), false, Reason::IndexedBatch);
    });
    Run("B-NATIVE-026-maximum-existing-message-data", [] {
        const auto data = Wrap(Encrypt(Batch({Compact(77, 0x800010ec, 800)})));
        Check(data.size() <= 1024, "max fixture outside ordinary datagram bound");
        Expect(data, false, Reason::IndexedBatch);
    });
    Run("B-NATIVE-027-outer-and-other-families-unchanged", [] {
        Expect(Bytes{0x20, 0x21, 0x22}, false, Reason::Opaque);
        for (const uint16_t type : {uint16_t(1), uint16_t(3), uint16_t(500)}) {
            auto frame = Wrap(Waiting(0x0bb9, 9)); Put16(frame, 13, type);
            Expect(frame, false, Reason::Opaque);
        }
        auto wrongLength = Wrap(Waiting(0x0bb9, 9)); Put16(wrongLength, 0, 0xffff);
        Expect(wrongLength, false, Reason::Opaque);
        for (const unsigned char routes : {static_cast<unsigned char>(0), static_cast<unsigned char>(1), static_cast<unsigned char>(255)}) {
            auto frame = Wrap(Waiting(0x0bb9, 9)); frame[17] = routes;
            Expect(frame, false, Reason::Opaque);
        }
        auto oversized = Wrap(Waiting(0x0bb9, 1001));
        Expect(oversized, false, Reason::Opaque);
        const auto empty = Qqt4CrashguardB::InspectOrdinaryDatagram(nullptr, 0);
        Check(!empty.Rejected(), "null outside-scope input");
    });
    Run("B-NATIVE-028-bounded-bad-good-sequence", [] {
        auto badPayload = Waiting(0x0bb9, 9); Put16(badPayload, 6, 0xffff);
        const auto bad = Wrap(badPayload), good = Wrap(Encrypt(Batch({Compact()})));
        for (size_t i = 0; i < 32; ++i) BadThenGood(bad, good);
    });
    Run("B-NATIVE-029-1024-byte-limit-structural-work", [] {
        auto plain = Batch({Compact()}); plain[0] = 2; Append16(plain, 2);
        const size_t unknownLength = 1007 - plain.size() - 2;
        Append16(plain, static_cast<uint16_t>(unknownLength)); plain.insert(plain.end(), unknownLength, 0x7e);
        // 1007+QQTEA overhead -> 1024 ciphertext, plus envelope is out-of-scope.
        // Keep the full datagram <=1024: 24-byte envelope, 1000-byte ciphertext.
        plain.resize(plain.size() - 24);
        Put16(plain, 7 + 4 + Compact().size() + 2, static_cast<uint16_t>(unknownLength - 24));
        const auto data = Wrap(Encrypt(plain));
        Check(data.size() <= 1024 && data.size() >= 1000, "near-bound fixture wrong size");
        Expect(data, false, Reason::IndexedBatch);
    });
    Run("B-NATIVE-030-waiting-all-eight-seats", [] {
        for (const uint16_t schema : {uint16_t(0x0bb8), uint16_t(0x0bb9)})
            for (unsigned char seat = 0; seat < 8; ++seat) {
                auto payload = Waiting(schema, schema == 0x0bb8 ? 17 : 9); payload[12] = seat;
                Expect(Wrap(payload), false, schema == 0x0bb8 ? Reason::WaitingMove : Reason::WaitingBomb);
            }
    });
    Run("B-NATIVE-031-waiting-same-size-invalid-seat", [] {
        for (const uint16_t schema : {uint16_t(0x0bb8), uint16_t(0x0bb9)})
            for (const unsigned char seat : {static_cast<unsigned char>(8), static_cast<unsigned char>(255)}) {
                auto payload = Waiting(schema, schema == 0x0bb8 ? 17 : 9); payload[12] = seat;
                const auto bad = Wrap(payload); Expect(bad, true, Reason::WaitingSeatIndex);
                payload[12] = 7; BadThenGood(bad, Wrap(payload));
            }
    });
    Run("B-NATIVE-032-invalid-checksum-keeps-original-rejection", [] {
        auto payload = Waiting(0x0bb9, 9); Put16(payload, 6, 0xffff);
        auto frame = Wrap(payload); frame[15] ^= 1;
        Expect(frame, false, Reason::Opaque);
    });
    if (!failed) {
        const auto legal = Wrap(Encrypt(Batch({Compact(77, 0x00000fbe, 800)})));
        auto malformed = Waiting(0x0bb8, 17); Put16(malformed, 6, 0xffff);
        const auto bad = Wrap(malformed);
        constexpr size_t iterations = 10000;
        volatile size_t observations = 0;
        for (const auto& sample : {legal, bad}) {
            const auto start = std::chrono::steady_clock::now();
            for (size_t i = 0; i < iterations; ++i) observations += Qqt4CrashguardB::InspectOrdinaryDatagram(sample.data(), sample.size()).Rejected() ? 1 : 0;
            const double seconds = std::chrono::duration<double>(std::chrono::steady_clock::now() - start).count();
            std::cout << "{\"benchmark\":\"L1_Linux_byte_preflight\",\"iterations\":" << iterations
                      << ",\"datagram_bytes\":" << sample.size() << ",\"wall_seconds\":" << seconds
                      << ",\"microseconds_per_datagram\":" << seconds * 1000000.0 / iterations << ",\"new_network_bytes\":0}\n";
        }
        (void)observations;
    }
    std::cout << "{\"summary\":true,\"level\":\"L1\",\"scope\":\"candidate helper and exact existing ordinary codec; byte sink substitute; no game or socket\",\"passed\":" << passed
              << ",\"failed\":" << failed << ",\"assertions\":" << assertions << "}\n";
    return failed ? 1 : 0;
}
