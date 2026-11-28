// L1 only. Exact source-extracted CopyReceivedDatagram, with local sockaddr
// and WSA error substitutes. No whole Hooks::Receive, socket, DLL or gameplay.
// Fixture constructors are reused from the candidate unit suite. This is a
// production COPY handoff counterexample, not an independent native parser.
#include "qqt4_crashguard_b_receive.h"
#include <algorithm>
#include <array>
#include <cstring>
#include <iomanip>
#include <iostream>
#include <stdexcept>
#include <string>
#include <vector>
#ifndef QQT4_B_GUARD
#define QQT4_B_GUARD 1
#endif
struct sockaddr { unsigned char bytes[16]; };
constexpr int SOCKET_ERROR = -1, WSAEFAULT = 10014, WSAEMSGSIZE = 10040;
int error_substitute = 0;
void WSASetLastError(int value) { error_substitute = value; }
struct OriginalHandoff {
    static int CopyReceivedDatagram(const char* data, int size, bool truncated, char* buffer, int length,
                                   const sockaddr* source, int sourceLength, sockaddr* from, int* fromlen) {
        if (from && (!fromlen || *fromlen < sourceLength)) {
            WSASetLastError(WSAEFAULT);
            return SOCKET_ERROR;
        }
        if (from && fromlen) {
            std::memcpy(from, source, static_cast<size_t>(sourceLength));
            *fromlen = sourceLength;
        }
        const int copied = size < length ? size : length;
        if (copied > 0) std::memmove(buffer, data, static_cast<size_t>(copied));
        if (truncated || size > length) {
            WSASetLastError(WSAEMSGSIZE);
            return SOCKET_ERROR;
        }
        return size;
    }
};
using Bytes = QqtRelayCodec::Bytes;
namespace {
void Check(bool value, const char* message) {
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

struct Fixture { const char* id; const char* description; Bytes data; bool reject; };
std::vector<Fixture> MakeFixtures() {
    auto move = Waiting(0x0bb8, 17); Put16(move, 6, 0xffff);
    auto seat = Waiting(0x0bb8, 17); seat[12] = 8;
    auto split = Batch({Compact()}); split[0] = 2; split.push_back(0);
    const Bytes ack{0, 77, 0, 1, 0, 7, 0x93};
    const Bytes entropy{0, 0, 1, 0x73, 0x97, 0, 0, 0, 0, 0};
    return {
        {"B-HANDOFF-001", "S1-shape move DataLength FFFF; synthetic", Wrap(move), true},
        {"B-HANDOFF-002", "S3-related bomb Data17; sample ABI remains unknown", Wrap(Waiting(0x0bb9, 17)), true},
        {"B-HANDOFF-003", "same-length move seat index8", Wrap(seat), true},
        {"B-HANDOFF-004", "valid first compact and truncated second outer header", Wrap(Encrypt(split)), true},
        {"B-HANDOFF-005", "valid move Data17", Wrap(Waiting(0x0bb8, 17)), false},
        {"B-HANDOFF-006", "valid bomb Data9", Wrap(Waiting(0x0bb9, 9)), false},
        {"B-HANDOFF-007", "valid encrypted ACK collides with raw0BB9", Wrap(Encrypt(ack, entropy)), false},
        {"B-HANDOFF-008", "complete encrypted indexed batch", Wrap(Encrypt(Batch({Compact()}))), false},
        {"B-HANDOFF-009", "complete first compact plus complete opaque later entry", Wrap(Encrypt(Batch({Compact(), Bytes{1,2,3}}))), false},
        {"B-HANDOFF-010", "unknown schema retains original byte contract", Wrap(Waiting(0x1234, 5)), false},
    };
}
constexpr int Dropped = -2;
int Deliver(const Bytes& data, char* output, int capacity) {
    if (QQT4_B_GUARD && Qqt4CrashguardB::InspectOrdinaryDatagram(data.data(), data.size()).Rejected())
        return Dropped;
    return OriginalHandoff::CopyReceivedDatagram(reinterpret_cast<const char*>(data.data()),
        static_cast<int>(data.size()), false, output, capacity, nullptr, 0, nullptr, nullptr);
}
bool IsExact(const std::array<char, 2048>& output, int size, const Bytes& input) {
    return size == static_cast<int>(input.size()) && std::memcmp(output.data(), input.data(), input.size()) == 0;
}
std::string Hex(const Bytes& input) {
    constexpr char digits[] = "0123456789abcdef";
    std::string out; out.reserve(input.size() * 2);
    for (const auto value : input) { out.push_back(digits[value >> 4]); out.push_back(digits[value & 15]); }
    return out;
}
} // namespace
int main(int argc, char** argv) {
    const auto fixtures = MakeFixtures();
    if (argc == 2 && std::string(argv[1]) == "--corpus") {
        std::cout << "{\"scope\":\"synthetic bytes only; no sockets or original samples\",\"fixtures\":[";
        for (size_t i = 0; i < fixtures.size(); ++i) {
            const auto& f = fixtures[i];
            if (i) std::cout << ",";
            std::cout << "{\"case_id\":\"" << f.id << "\",\"description\":\"" << f.description
                << "\",\"bytes\":" << f.data.size() << ",\"reject_before_handoff\":" << (f.reject ? "true" : "false")
                << ",\"hex\":\"" << Hex(f.data) << "\"}";
        }
        std::cout << "]}\n"; return 0;
    }
    size_t passed = 0, failed = 0, continued = 0, unexpected_exposures = 0;
    const auto good = Wrap(Waiting(0x0bb8, 17));
    for (const auto& f : fixtures) {
        std::array<char, 2048> output{}; output.fill(static_cast<char>(0x55));
        const auto before = output;
        const int result = Deliver(f.data, output.data(), static_cast<int>(output.size()));
        const bool exposed = IsExact(output, result, f.data);
        const bool verdict = f.reject ? result == Dropped && output == before : exposed;
        if (f.reject && exposed) ++unexpected_exposures;
        output.fill(0);
        const bool next_ok = IsExact(output, Deliver(good, output.data(), static_cast<int>(output.size())), good);
        if (next_ok) ++continued;
        const bool ok = verdict && next_ok;
        if (ok) ++passed; else ++failed;
        std::cout << "{\"case_id\":\"" << f.id << "\",\"guard_enabled\":" << (QQT4_B_GUARD ? "true" : "false")
            << ",\"passed\":" << (ok ? "true" : "false") << ",\"ordinary_copy_exposed_input\":" << (exposed ? "true" : "false")
            << ",\"following_valid_copy_exact\":" << (next_ok ? "true" : "false") << "}\n";
    }
    std::cout << "{\"summary\":true,\"level\":\"L1\",\"guard_enabled\":" << (QQT4_B_GUARD ? "true" : "false")
        << ",\"passed\":" << passed << ",\"failed\":" << failed << ",\"skip\":0,\"unexpected_exposures\":" << unexpected_exposures
        << ",\"following_valid_copies\":" << continued << ",\"whole_receive_or_native_executed\":false}\n";
    return failed ? 1 : 0;
}
