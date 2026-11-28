#include "reliable.h"
#include <cassert>
#include <iostream>
#include <string>

using namespace QqtPeerTransport;
static Bytes Input() {
    std::string line; assert(std::getline(std::cin, line) && line.size()%2 == 0);
    Bytes out;
    for (size_t i = 0; i < line.size(); i += 2) out.push_back(static_cast<unsigned char>(std::stoul(line.substr(i, 2), nullptr, 16)));
    return out;
}
static Key ReadKey() { auto bytes = Input(); assert(bytes.size() == 32); Key key{}; std::copy(bytes.begin(), bytes.end(), key.begin()); return key; }
static std::string Hex(const Bytes& data) {
    const char* digits = "0123456789abcdef"; std::string result;
    for (auto byte : data) { result += digits[byte>>4]; result += digits[byte&15]; }
    return result;
}
int main() {
    const auto login = ReadKey(), link = ReadKey();
    const auto auditWire = Input(), shadowWire = Input(), committedWire = Input();
    Frame frame; assert(Open(auditWire.data(), auditWire.size(), login, frame));
    ReliableInput original; assert(DecodeReliableInput(frame, original));
    Bytes encoded; assert(EncodeReliableInput(original, encoded) && encoded == frame.payload);
    ReliableOutbox outbox(original.stream);
    ReliableInput enqueued; assert(outbox.Enqueue(original.payload, 1000, enqueued) == ReliableResult::OK && enqueued.instance == 1);
    assert(outbox.PeerReceipt(original.stream, 1) && outbox.Pending() == 1);
    assert(!outbox.CommitReceipt(original.stream, 1)); // not yet sent on server leg
    std::vector<ReliableInput> attempts;
    assert(outbox.Poll(1000, attempts) == ReliableResult::OK && attempts.size() == 1);
    // A zero/stale cumulative ACK must not move-assign a pending vector to itself.
    assert(outbox.CommitReceipt(original.stream, 0));
    assert(outbox.Poll(1100, attempts) == ReliableResult::OK && attempts.size() == 1 && attempts[0].payload == original.payload);
    assert(!ApplyReliableReceipt(shadowWire.data(), shadowWire.size(), login, outbox));
    assert(!ApplyReliableReceipt(committedWire.data(), committedWire.size(), link, outbox));
    assert(ApplyReliableReceipt(committedWire.data(), committedWire.size(), login, outbox));
    assert(outbox.Pending() == 0 && outbox.Committed() == 1);
    ReliableOutbox stalled(original.stream);
    for (size_t i = 0; i < ReliableWindow; ++i) assert(stalled.Enqueue(Bytes(ReliableMaxPayload, 1), 1000, enqueued) == ReliableResult::OK);
    assert(stalled.Enqueue(Bytes{1}, 1000, enqueued) == ReliableResult::Window && stalled.Pending() == ReliableWindow);
    assert(stalled.Recover(original.stream, 0, 1000) == ReliableResult::OK);
    assert(stalled.Poll(1000, attempts) == ReliableResult::OK && attempts.size() == 8);
    assert(stalled.Poll(16000, attempts) == ReliableResult::Expired && stalled.Pending() == ReliableWindow);
    ReliableReceiver commitFailure(original.stream); uint64_t high = 0;
    assert(commitFailure.Receive(original, [](const ReliableInput&) { return false; }, high) == ReliableResult::CommitFailed && high == 0);
    int applied = 0;
    assert(commitFailure.Receive(original, [&](const ReliableInput&) { ++applied; return true; }, high) == ReliableResult::OK && high == 1 && applied == 1);
    assert(commitFailure.Receive(original, [&](const ReliableInput&) { ++applied; return true; }, high) == ReliableResult::OK && applied == 1);
    assert(commitFailure.SettlementBarrier(1));

    std::string countLine; assert(std::getline(std::cin, countLine)); const auto count = std::stoul(countLine);
    for (size_t index = 0; index < count; ++index) {
        const auto native = Input(); std::vector<Bytes> delivered;
        std::array<Bytes, 4> wires; for (auto& wire : wires) wire = Input();
        Frame first; assert(Open(wires[0].data(), wires[0].size(), link, first));
        ReliableInput binding; assert(DecodeReliableInput(first, binding));
        ReliableReceiver receiver(binding.stream);
        auto commit = [&](const ReliableInput& in) { delivered.push_back(in.payload); return true; };
        for (const auto& wire : wires) {
            Frame packet; assert(Open(wire.data(), wire.size(), link, packet));
            ReliableInput input; assert(DecodeReliableInput(packet, input));
            assert(receiver.Receive(input, commit, high) == ReliableResult::OK);
        }
        assert(high == 2 && delivered.size() == 2 && delivered[0] == native && delivered[1] == native && receiver.SettlementBarrier(2));
        auto conflict = binding; conflict.payload[0] ^= 1;
        assert(receiver.Receive(conflict, commit, high) == ReliableResult::Conflict);
        auto stale = binding; ++stale.stream.game;
        assert(receiver.Receive(stale, commit, high) == ReliableResult::Binding);
        auto ahead = binding; ahead.instance = 1000;
        assert(receiver.Receive(ahead, commit, high) == ReliableResult::Window);
        std::cout << "{\"case\":" << index << ",\"inputs\":[\"" << Hex(delivered[0]) << "\",\"" << Hex(delivered[1]) << "\"]}\n";
    }
    return 0;
}
