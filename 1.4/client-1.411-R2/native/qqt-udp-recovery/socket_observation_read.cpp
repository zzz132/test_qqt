// Standalone, ordinary read-only consumer. No target discovery or game access.
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include "socket_receive_facts.h"
#include "socket_capacity_snapshot.h"
#include "socket_snapshot_channel.h"
#include "socket_registration_snapshot.h"
#include "receive_call_progress_core.h"
#include <algorithm>
#include <climits>
#include <cstddef>
#include <cstring>
#include <iostream>
#include <sstream>
#include <string>

namespace facts = QqtSocketObservation;
namespace channel = qqt_snapshot_channel;
namespace registration = QqtSocketRegistration;
namespace registrationWire = QqtSocketRegistrationObservation;
namespace progress = QqtReceiveProgress;
static_assert(facts::kSchema == 0x31565352 && facts::kSocketCapacity == 16, "RSV1 ABI");
static_assert(sizeof(facts::Snapshot) == 4032 && sizeof(facts::SocketFacts) == 248, "RSV1 size");
static_assert(facts::kCapacitySchema == 0x32565352 && sizeof(facts::CapacitySnapshot) == 4096, "RSV2 size");
static_assert(offsetof(facts::Snapshot, sockets) == 64 && offsetof(facts::Snapshot, sampledAt) == 48, "RSV1 header");
static_assert(channel::kMagic == 0x31534f51 && channel::kVersion == 1 && channel::kCapacity == 4096, "QOS1 ABI");
static_assert(offsetof(channel::SharedBlock, payload) == 96 && sizeof(channel::SharedBlock) == 4192, "QOS1 header");

namespace {
constexpr uint64_t kMaximumDurationMs = 120000;
constexpr uint64_t kMinimumPollMs = 50, kMaximumPollMs = 5000;
constexpr uint64_t kMinimumAgeMs = 1, kMaximumAgeMs = 60000;
struct Options {
    DWORD pid = 0;
    std::wstring image;
    uint64_t created = 0, durationMs = 0, pollMs = 1000, maxAgeMs = 15000;
    DWORD waitMs = 10;
    bool createdGiven = false, help = false, registration = false, progress = false;
};
struct Handle {
    HANDLE value = nullptr;
    ~Handle() { if (value) CloseHandle(value); }
    Handle() = default;
    Handle(const Handle&) = delete;
    Handle& operator=(const Handle&) = delete;
};
struct Json {
    std::ostringstream out;
    bool first = true;
    Json() { out << '{'; }
    static void Quote(std::ostream& out, const char* value) {
        out << '"';
        for (const unsigned char* p = reinterpret_cast<const unsigned char*>(value); *p; ++p) {
            switch (*p) {
            case '"': out << "\\\""; break;
            case '\\': out << "\\\\"; break;
            case '\n': out << "\\n"; break;
            case '\r': out << "\\r"; break;
            case '\t': out << "\\t"; break;
            default:
                if (*p < 32) {
                    const char hex[] = "0123456789abcdef";
                    out << "\\u00" << hex[*p >> 4] << hex[*p & 15];
                } else out << char(*p);
            }
        }
        out << '"';
    }
    void Key(const char* key) { if (!first) out << ','; first = false; Quote(out, key); out << ':'; }
    void Text(const char* key, const char* value) { Key(key); Quote(out, value); }
    void Number(const char* key, uint64_t value) { Key(key); out << value; }
    void Signed(const char* key, int32_t value) { Key(key); out << value; }
    // uint64 identities are decimal strings, avoiding loss through JSON doubles.
    void Identity(const char* key, uint64_t value) { Key(key); out << '"' << value << '"'; }
    void Bool(const char* key, bool value) { Key(key); out << (value ? "true" : "false"); }
    void Null(const char* key) { Key(key); out << "null"; }
    void Raw(const char* key, const std::string& value) { Key(key); out << value; }
    std::string Finish() { out << '}'; return out.str(); }
};
void Emit(Json& json) { std::cout << json.Finish() << '\n' << std::flush; }
bool Unsigned(const wchar_t* input, uint64_t& value) {
    if (!input || !*input) return false;
    uint64_t parsed = 0;
    for (const wchar_t* p = input; *p; ++p) {
        if (*p < L'0' || *p > L'9') return false;
        const uint64_t digit = uint64_t(*p - L'0');
        if (parsed > (UINT64_MAX - digit) / 10) return false;
        parsed = parsed * 10 + digit;
    }
    value = parsed;
    return true;
}
bool AbsoluteImage(const std::wstring& image) {
    if (image.size() < 3) return false;
    const bool drive = ((image[0] >= L'A' && image[0] <= L'Z') || (image[0] >= L'a' && image[0] <= L'z')) &&
        image[1] == L':' && (image[2] == L'\\' || image[2] == L'/');
    const bool unc = image.size() > 4 && image[0] == L'\\' && image[1] == L'\\';
    return drive || unc;
}
const char* Parse(int argc, wchar_t** argv, Options& options) {
    if (argc == 2 && std::wcscmp(argv[1], L"--help") == 0) { options.help = true; return nullptr; }
    unsigned seen = 0;
    for (int n = 1; n < argc; n += 2) {
        if (n + 1 >= argc) return "MissingOptionValue";
        const std::wstring name = argv[n];
        unsigned bit = 0;
        if (name == L"--pid") bit = 1;
        else if (name == L"--image") bit = 2;
        else if (name == L"--created") bit = 4;
        else if (name == L"--duration-ms") bit = 8;
        else if (name == L"--poll-ms") bit = 16;
        else if (name == L"--max-age-ms") bit = 32;
        else if (name == L"--wait-ms") bit = 64;
        else if (name == L"--channel") bit = 128;
        else return "UnknownOption";
        if (seen & bit) return "DuplicateOption";
        seen |= bit;
        if (bit == 2) { options.image = argv[n + 1]; continue; }
        if (bit == 128) {
            const std::wstring channelName = argv[n + 1];
            if (channelName != L"receive" && channelName != L"registration" && channelName != L"receive-progress") return "UnknownChannel";
            options.registration = channelName == L"registration";
            options.progress = channelName == L"receive-progress";
            continue;
        }
        uint64_t value = 0;
        if (!Unsigned(argv[n + 1], value)) return "ExpectedUnsignedDecimal";
        if (bit == 1) { if (!value || value > UINT32_MAX) return "PIDOutOfRange"; options.pid = DWORD(value); }
        else if (bit == 4) { if (!value) return "CreatedOutOfRange"; options.created = value; options.createdGiven = true; }
        else if (bit == 8) { if (value > kMaximumDurationMs) return "DurationOutOfRange"; options.durationMs = value; }
        else if (bit == 16) { if (value < kMinimumPollMs || value > kMaximumPollMs) return "PollOutOfRange"; options.pollMs = value; }
        else if (bit == 32) { if (value < kMinimumAgeMs || value > kMaximumAgeMs) return "AgeOutOfRange"; options.maxAgeMs = value; }
        else { if (value > channel::kMaximumReadWaitMs) return "WaitOutOfRange"; options.waitMs = DWORD(value); }
    }
    if ((seen & 3) != 3) return "ExplicitPIDAndImageRequired";
    if (!AbsoluteImage(options.image)) return "AbsoluteImageRequired";
    return nullptr;
}
void Common(Json& json, const char* event, const Options& options) {
    json.Text("event", event);
    json.Number("pid", options.pid);
    json.Number("observerTickMs", GetTickCount64());
    json.Text("gameApplication", "Unknown");
    json.Text("networkActivity", "Unknown");
    if (options.registration) json.Text("channel", "registration");
    if (options.progress) json.Text("channel", "receive-progress");
}
void ProcessLife(Json& json, DWORD result) {
    if (result == WAIT_OBJECT_0 || result == WAIT_TIMEOUT) json.Bool("processAlive", result == WAIT_TIMEOUT);
    else json.Null("processAlive");
}
void ProcessAlive(Json& json, HANDLE process) {
    ProcessLife(json, process ? WaitForSingleObject(process, 0) : WAIT_FAILED);
}
int Error(const Options& options, const char* event, const char* code, DWORD error, HANDLE process = nullptr,
          const char* readerOpenStage = nullptr) {
    Json json;
    Common(json, event, options);
    json.Text("status", code);
    json.Number("win32Error", error);
    if (readerOpenStage) json.Text("readerOpenStage", readerOpenStage); else json.Null("readerOpenStage");
    ProcessAlive(json, process);
    json.Null("stopped");
    json.Bool("countersPresented", false);
    if (options.progress) json.Raw("calls", "[]"); else json.Raw("sockets", "[]");
    Emit(json);
    return 1;
}
const char* Validate(const channel::Snapshot& wire, facts::Snapshot& payload, facts::CapacitySnapshot* extended = nullptr) {
    payload = {};
    if (extended) *extended = {};
    const bool hasCapacity = wire.schema == facts::kCapacitySchema;
    if (!hasCapacity && wire.schema != facts::kSchema) return "BadPayloadSchema";
    if (wire.size != (hasCapacity ? sizeof(facts::CapacitySnapshot) : sizeof(payload))) return "BadPayloadLength";
    std::memcpy(&payload, wire.bytes.data(), sizeof(payload));
    if (payload.schema != wire.schema) return "BadPayloadSchema";
    if (payload.version != (hasCapacity ? facts::kCapacityVersion : 1u)) return "BadPayloadVersion";
    if (payload.bytes != wire.size) return "BadPayloadDeclaredBytes";
    if (payload.capacity != facts::kSocketCapacity) return "BadPayloadCapacity";
    if (!payload.scope) return "BadPayloadScope";
    if (payload.sampledAt != wire.sourceSampleTick) return "BadPayloadSourceTick";
    if (payload.enabled > 1 || payload.incomplete > 1 || payload.overflow > 1) return "BadPayloadBoolean";
    if (payload.lastCallSerial >= facts::kCompletedBit) return "BadPayloadSerial";
    for (const auto& row : payload.sockets) {
        if (row.active > 1 || (row.active && !row.generation) || row.generation > payload.lastSlotGeneration)
            return "BadSocketGeneration";
        if (row.metadata.knownMask & ~(facts::KnownLocalPort | facts::KnownPeerPort | facts::KnownType))
            return "BadSocketMetadataMask";
        if ((row.latestBeginSerial && row.latestBeginApi >= 4) || row.latestBeginSerial > payload.lastCallSerial ||
            row.rawLastSerial > payload.lastCallSerial) return "BadSocketSerial";
        for (const auto& api : row.api)
            if (api.lastEnterSerial > payload.lastCallSerial || api.lastCompleteSerial > payload.lastCallSerial)
                return "BadAPISerial";
    }
    if (hasCapacity) {
        QqtTableCapacity::Snapshot tables[2]{};
        std::memcpy(tables, wire.bytes.data() + sizeof(payload), sizeof(tables));
        for (const auto& table : tables)
            if (const char* error = facts::ValidateTableCapacity(table, wire.publishedTick)) return error;
        if (extended) {
            extended->receive = payload;
            extended->recoveryHistory = tables[0];
            extended->socketGenerations = tables[1];
        }
    }
    return nullptr;
}
std::string CapacityTable(const char* name, const QqtTableCapacity::Snapshot& table, uint64_t now, uint64_t maxAgeMs, uint64_t publishedTick) {
    Json json;
    using namespace QqtTableCapacity;
    const bool known = (table.flags & Known) != 0;
    const bool valid = known && !(table.flags & (CounterSaturated | Inconsistent | TimeUncertain));
    const bool fresh = known && now >= table.sampledAt && now - table.sampledAt <= maxAgeMs;
    json.Text("table", name); json.Bool("known", known); json.Number("flags", table.flags);
    json.Bool("countsUsable", valid && fresh);
    if (known) {
        json.Identity("sampledAt", table.sampledAt); json.Number("capacity", table.capacity);
        json.Number("sampleToPublicationMs", publishedTick - table.sampledAt);
        if (now >= table.sampledAt) json.Number("sampleAgeMs", now - table.sampledAt); else json.Null("sampleAgeMs");
        json.Bool("fresh", fresh);
    } else {
        json.Null("sampledAt"); json.Null("capacity"); json.Null("sampleAgeMs"); json.Null("fresh"); json.Null("sampleToPublicationMs");
    }
    if (valid && fresh) {
        json.Number("occupancy", table.occupancy); json.Number("peak", table.peak);
        json.Number("releasedSlots", table.releasedSlots); json.Number("capacityRefusals", table.capacityRefusals);
        json.Number("logicalAdmissionsSinceConstruction", uint64_t(table.releasedSlots) + table.occupancy);
        json.Bool("firstFullSeen", (table.flags & FirstFullSeen) != 0);
        if (table.flags & FirstFullSeen) json.Identity("firstFullAt", table.firstFullAt); else json.Null("firstFullAt");
    } else {
        json.Null("occupancy"); json.Null("peak"); json.Null("releasedSlots"); json.Null("capacityRefusals");
        json.Null("logicalAdmissionsSinceConstruction"); json.Null("firstFullSeen"); json.Null("firstFullAt");
    }
    return json.Finish();
}
std::string Sockets(const facts::Snapshot& snapshot) {
    const char* names[] = {"RecvFrom", "Recv", "MfcRecvFrom", "MfcRecv"};
    std::ostringstream array;
    array << '[';
    bool first = true;
    for (uint32_t slot = 0; slot < facts::kSocketCapacity; ++slot) {
        const auto& row = snapshot.sockets[slot];
        if (!row.generation) continue;
        if (!first) array << ',';
        first = false;
        Json item;
        item.Number("slot", slot); item.Identity("socket", row.socket);
        item.Number("generation", row.generation); item.Bool("active", row.active != 0);
        item.Number("metadataKnownMask", row.metadata.knownMask);
        if (row.metadata.knownMask & facts::KnownLocalPort) item.Number("localPort", row.metadata.localPort); else item.Null("localPort");
        if (row.metadata.knownMask & facts::KnownPeerPort) item.Number("peerPort", row.metadata.peerPort); else item.Null("peerPort");
        if (row.metadata.knownMask & facts::KnownType) item.Signed("socketType", row.metadata.socketType); else item.Null("socketType");
        if (row.metadataAgeMs != UINT32_MAX) item.Number("metadataAgeMsAtSourceSample", row.metadataAgeMs); else item.Null("metadataAgeMsAtSourceSample");
        std::ostringstream apis; apis << '[';
        for (uint32_t n = 0; n < 4; ++n) {
            if (n) apis << ',';
            const auto& api = row.api[n];
            Json entry; entry.Text("api", names[n]);
            entry.Number("entered", api.entered); entry.Number("succeeded", api.succeeded); entry.Number("failed", api.failed);
            entry.Number("lastEnterSerial", api.lastEnterSerial); entry.Number("lastCompleteSerial", api.lastCompleteSerial);
            if (api.lastCompleteSerial) {
                entry.Signed("completedRequestLength", api.completedLength); entry.Signed("completedRequestFlags", api.completedFlags);
                entry.Signed("completedResult", api.completedResult); entry.Signed("completedError", api.completedError);
            } else {
                entry.Null("completedRequestLength"); entry.Null("completedRequestFlags");
                entry.Null("completedResult"); entry.Null("completedError");
            }
            apis << entry.Finish();
        }
        apis << ']'; item.Raw("apis", apis.str());
        item.Number("latestBeginSerial", row.latestBeginSerial);
        if (row.latestBeginSerial) {
            item.Text("latestBeginApi", names[row.latestBeginApi]);
            item.Signed("latestBeginRequestLength", row.latestBeginLength); item.Signed("latestBeginRequestFlags", row.latestBeginFlags);
        } else {
            item.Null("latestBeginApi"); item.Null("latestBeginRequestLength"); item.Null("latestBeginRequestFlags");
        }
        item.Number("rawSucceeded", row.rawSucceeded); item.Number("rawFailed", row.rawFailed); item.Number("rawLastSerial", row.rawLastSerial);
        if (row.rawLastSerial) { item.Signed("rawLastResult", row.rawLastResult); item.Signed("rawLastError", row.rawLastError); }
        else { item.Null("rawLastResult"); item.Null("rawLastError"); }
        Json controls; controls.Number("QUR", row.controlSeen[0]); controls.Number("QRV", row.controlSeen[1]);
        controls.Number("QRC", row.controlSeen[2]); controls.Number("QDP", row.controlSeen[3]);
        item.Raw("controlSeen", controls.Finish()); item.Number("controlConsumed", row.controlConsumed);
        item.Number("decompressed", row.decompressed); item.Number("rejected", row.rejected);
        item.Number("type2Returned", row.type2Returned); item.Number("failedClose", row.failedClose);
        array << item.Finish();
    }
    array << ']';
    return array.str();
}
const char* ValidateRegistration(const channel::Snapshot& wire, registrationWire::Snapshot& payload) {
    payload = {};
    const bool legacy = wire.schema == registrationWire::Legacy::kSchema;
    if (legacy) {
        if (wire.size != sizeof(registrationWire::Legacy::Snapshot)) return "BadRegistrationWireShape";
        registrationWire::Legacy::Snapshot old{};
        std::memcpy(&old, wire.bytes.data(), sizeof(old));
        // Exact legacy bytes remain subject to every original validator below.
        // Only the absent owner extension is zero-initialized as Unknown.
        std::memcpy(&payload, &old, offsetof(registrationWire::Snapshot, registration));
        std::memcpy(&payload.registration, &old.registration, offsetof(registration::Snapshot, sockets));
        for (uint32_t n = 0; n < registration::kSocketCapacity; ++n) {
            auto& row = payload.registration.sockets[n]; const auto& previous = old.registration.sockets[n];
            std::memcpy(&row, &previous, offsetof(registration::SocketFacts, lastAttempt));
            std::memcpy(&row.lastAttempt, &previous.lastAttempt, sizeof(previous.lastAttempt));
            std::memcpy(&row.lastObservedSuccessfulRegistration, &previous.lastObservedSuccessfulRegistration,
                        sizeof(previous.lastObservedSuccessfulRegistration));
        }
    } else {
        if (wire.schema != registrationWire::kSchema || wire.size != sizeof(payload)) return "BadRegistrationWireShape";
        std::memcpy(&payload, wire.bytes.data(), sizeof(payload));
    }
    const auto& data = payload.registration;
    if (payload.schema != (legacy ? registrationWire::Legacy::kSchema : registrationWire::kSchema) ||
        payload.version != (legacy ? registrationWire::Legacy::kVersion : registrationWire::kVersion) ||
        payload.bytes != (legacy ? sizeof(registrationWire::Legacy::Snapshot) : sizeof(payload)) ||
        payload.reserved) return "BadRegistrationWireHeader";
    if ((payload.coverageKnown & ~3u) || (payload.coverageInstalled & ~payload.coverageKnown)) return "BadRegistrationCoverage";
    if (data.schema != (legacy ? registration::Legacy::kSchema : registration::kSchema) ||
        data.version != (legacy ? registration::Legacy::kVersion : registration::kVersion) ||
        data.bytes != (legacy ? sizeof(registration::Legacy::Snapshot) : sizeof(data)) ||
        data.capacity != registration::kSocketCapacity || !data.scope) return "BadRegistrationHeader";
    if (data.sampledAt != wire.sourceSampleTick) return "BadRegistrationSampleTick";
    if (data.enabled > 1 || data.incomplete > 1 || data.overflow > 1 ||
        data.lastCallSerial >= registration::kCompletedBit) return "BadRegistrationHeaderValue";
    if (payload.coverageRecordedAt > wire.publishedTick) return "BadRegistrationCoverageTime";
    const bool globalIncomplete = data.incomplete || data.overflow || data.droppedContention ||
        data.droppedFull || data.staleTokens || data.invalidInputs;
    uint64_t inFlight = 0;
    for (const auto& row : data.sockets) {
        if (row.generation > data.lastSlotGeneration || row.active > 1 || row.lifetimeKnown > 1 ||
            row.closeSucceededKnown > 1 || row.orderUnknown > 1 || row.incomplete > 1 ||
            ((row.active || row.lifetimeKnown || row.closeSucceededKnown) && !row.generation) ||
            (row.active && row.closeSucceededKnown)) return "BadRegistrationSocketState";
        if (globalIncomplete && (row.lifetimeKnown || row.lastAttempt.known ||
                                 row.lastObservedSuccessfulRegistration.known)) return "BadRegistrationKnownAfterLoss";
        if (row.lifetimeKnown && row.lifetimeStartedAt > wire.publishedTick) return "BadRegistrationLifetimeTime";
        inFlight += row.inFlight;
        for (const auto* call : {&row.lastAttempt, &row.lastObservedSuccessfulRegistration}) {
            if (call->known > 1 || call->completionKnown > 1 || call->serial > data.lastCallSerial ||
                static_cast<uint32_t>(call->parameters.source) > static_cast<uint32_t>(registration::Source::Other) ||
                (call->known && !call->serial) || (call->completionKnown && !call->serial)) return "BadRegistrationCallState";
            if (call->known && call->completionKnown && call->completedAt < call->enteredAt) return "BadRegistrationCallTime";
            if (call->known && (call->enteredAt > wire.publishedTick ||
                (call->completionKnown && call->completedAt > wire.publishedTick))) return "BadRegistrationFutureCallTime";
            const auto& owner = call->windowOwner;
            if (owner.known > 1 || (owner.known && (!owner.threadId || !owner.processId || owner.queryError)) ||
                (!owner.known && (owner.threadId || owner.processId))) return "BadRegistrationOwnerState";
            if (call->known && owner.sampledAt > call->enteredAt) return "BadRegistrationOwnerSampleTime";
        }
        if (row.lastObservedSuccessfulRegistration.known &&
            (!row.lastObservedSuccessfulRegistration.completionKnown || row.lastObservedSuccessfulRegistration.result != 0 ||
             row.orderUnknown || row.incomplete)) return "BadRegistrationSuccessHistory";
        if (!data.overflow && (uint64_t(row.succeeded) + row.failed > row.attempts || row.successfulCancels > row.succeeded))
            return "BadRegistrationCounters";
    }
    if (!data.overflow && inFlight > registration::kCallCapacity) return "BadRegistrationInFlight";
    return nullptr;
}
std::string RegistrationCall(const registration::RegistrationFacts& call, bool ownerFieldsAvailable = true) {
    Json json;
    json.Bool("known", call.known != 0); json.Bool("completionKnown", call.known && call.completionKnown);
    json.Bool("historyRetainedButUnusable", call.serial && !call.known);
    if (call.known) {
        const char* sources[] = {"Unknown", "TenQQt", "MFC", "WS2_32", "WSOCK32", "Other"};
        json.Number("serial", call.serial); json.Identity("window", call.parameters.hwnd);
        json.Number("message", call.parameters.msg); json.Signed("mask", call.parameters.mask);
        json.Number("threadId", call.parameters.threadId); json.Text("source", sources[static_cast<uint32_t>(call.parameters.source)]);
        json.Identity("enteredAt", call.enteredAt);
    } else {
        for (const char* name : {"serial", "window", "message", "mask", "threadId", "source", "enteredAt"}) json.Null(name);
    }
    if (call.known && call.completionKnown) {
        json.Identity("completedAt", call.completedAt); json.Signed("result", call.result);
        json.Signed("wsaError", call.wsaError); json.Number("win32Error", call.win32Error);
        json.Bool("successfulCancellationCall", call.result == 0 && call.parameters.mask == 0);
    } else {
        for (const char* name : {"completedAt", "result", "wsaError", "win32Error", "successfulCancellationCall"}) json.Null(name);
    }
    Json owner;
    const bool ownerKnown = ownerFieldsAvailable && call.known && call.windowOwner.known;
    owner.Bool("fieldsAvailable", ownerFieldsAvailable); owner.Bool("known", ownerKnown);
    if (ownerKnown) {
        owner.Number("threadId", call.windowOwner.threadId); owner.Number("processId", call.windowOwner.processId);
        owner.Bool("callerMatchesSampledOwnerThread", call.parameters.threadId == call.windowOwner.threadId);
    } else {
        owner.Null("threadId"); owner.Null("processId"); owner.Null("callerMatchesSampledOwnerThread");
    }
    if (ownerFieldsAvailable && call.known && (call.windowOwner.sampledAt || ownerKnown)) {
        owner.Identity("sampledAt", call.windowOwner.sampledAt); owner.Number("queryError", call.windowOwner.queryError);
    } else { owner.Null("sampledAt"); owner.Null("queryError"); }
    owner.Text("currentWindowOwner", "Unknown");
    owner.Text("meaning", "BeforeCallSampleOnly;NoWindowLifetimeOrDispatchProof;CrossThreadRegistrationCanBeValid");
    json.Raw("windowOwner", owner.Finish());
    return json.Finish();
}
std::string RegistrationSockets(const registration::Snapshot& snapshot) {
    std::ostringstream array; array << '[';
    bool first = true;
    for (uint32_t slot = 0; slot < registration::kSocketCapacity; ++slot) {
        const auto& row = snapshot.sockets[slot];
        if (!row.generation) continue;
        if (!first) array << ',';
        first = false;
        Json json;
        json.Number("slot", slot); json.Identity("socket", row.socket);
        json.Number("observationGeneration", row.generation); json.Bool("retainedObservationRow", row.active != 0);
        json.Bool("lifetimeKnown", row.lifetimeKnown != 0); json.Bool("successfulCloseObserved", row.closeSucceededKnown != 0);
        if (row.lifetimeKnown) json.Identity("observedLifetimeStartedAt", row.lifetimeStartedAt); else json.Null("observedLifetimeStartedAt");
        json.Bool("orderUnknown", row.orderUnknown != 0); json.Bool("incomplete", row.incomplete != 0);
        json.Number("attempts", row.attempts); json.Number("succeeded", row.succeeded); json.Number("failed", row.failed);
        json.Number("successfulCancellationCalls", row.successfulCancels); json.Number("failedClose", row.failedClose);
        json.Number("observedInFlight", row.inFlight);
        json.Raw("lastAttempt", RegistrationCall(row.lastAttempt, snapshot.schema == registration::kSchema));
        json.Raw("lastObservedSuccessfulRegistration", RegistrationCall(row.lastObservedSuccessfulRegistration, snapshot.schema == registration::kSchema));
        json.Text("effectiveOperatingSystemRegistration", "Unknown");
        array << json.Finish();
    }
    array << ']'; return array.str();
}
void Stopped(Json& json, channel::Code code, const channel::ReadState& state) {
    if (code == channel::Code::Stopped || code == channel::Code::ProducerExited) json.Bool("stopped", state.producerClosed);
    else if (code == channel::Code::Win32Failure || code == channel::Code::Closed || code == channel::Code::InvalidArgument)
        json.Null("stopped");
    else json.Bool("stopped", false); // Reader's initial Life check succeeded for these codes.
}
const char* ProgressPhase(uint32_t value) {
    static const char* names[]={"Unknown","HookEntered","BeforeGeneration","AfterGeneration","BeforePoll","AfterPoll",
        "BeforeNative","AfterNative","BeforeCodec","AfterCodec","BeforeMetadata","AfterMetadata","BeforeReceivePublication",
        "AfterReceivePublication","BeforeRegistrationPublication","AfterRegistrationPublication","WrapperExitReached","Unwound","ExitResultUnknown"};
    return value<sizeof(names)/sizeof(names[0]) ? names[value] : "Unknown";
}
const char* ValidateProgress(const channel::Snapshot& wire,progress::Snapshot& payload) {
    payload={};
    if (wire.schema!=progress::kSchema) return "BadProgressSchema";
    if (wire.size!=sizeof(payload)) return "BadProgressLength";
    std::memcpy(&payload,wire.bytes.data(),sizeof(payload));
    if (!progress::Validate(payload)) return "BadProgressShape";
    const auto& h=payload.header;
    if (h.sampledTick!=wire.sourceSampleTick) return "BadProgressSourceTick";
    if (!h.sampledTick || (h.enabled && !h.scopeStartedTick) || h.scopeStartedTick>wire.publishedTick) return "BadProgressTimestamp";
    const progress::Row empty{};
    for (uint32_t i=0;i<progress::kSlots;++i) {
        const auto& r=payload.rows[i];
        if (!r.id) { if (std::memcmp(&r,&empty,sizeof(r))) return "BadProgressEmptyRow"; continue; }
        const bool lostEnd=(h.lossBits&progress::EndDetailsLost) && !r.active && r.outcome==3 && r.phase==18 && !r.phaseTick && !r.exitTick && !r.finalResult.known;
        if (!r.enteredTick || (!r.phaseTick && !lostEnd) || r.enteredTick>wire.publishedTick || r.phaseTick>wire.publishedTick || r.exitTick>wire.publishedTick)
            return "BadProgressTimestamp";
        if (!(h.lossBits&progress::TickOrderUnknown) && ((r.phaseTick && r.phaseTick<r.enteredTick) || (r.exitTick && r.exitTick<r.enteredTick))) return "BadProgressTimestamp";
        for (uint32_t j=0;j<i;++j) if (payload.rows[j].id==r.id) return "BadProgressIdentity";
    }
    return nullptr;
}
std::string ProgressCalls(const progress::Snapshot& s) {
    std::ostringstream array; array<<'['; bool first=true;
    for (uint32_t i=0;i<progress::kSlots;++i) {
        const auto& r=s.rows[i]; if (!r.id) continue;
        if (!first) array<<',';
        first=false;
        Json row; row.Number("slot",i); row.Identity("scope",r.scope); row.Identity("callId",r.id); row.Identity("socket",r.parameters.socket);
        row.Number("api",r.parameters.api); row.Number("threadId",r.parameters.threadId);
        row.Signed("requestedLength",r.parameters.capacity); row.Signed("requestedFlags",r.parameters.flags);
        row.Text("phase",ProgressPhase(r.phase)); row.Identity("enteredTick",r.enteredTick); if (r.phaseTick) row.Identity("phaseTick",r.phaseTick); else row.Null("phaseTick");
        if (r.exitTick) row.Identity("exitTick",r.exitTick); else row.Null("exitTick");
        row.Bool("observedActive",r.active!=0); row.Number("outcome",r.outcome);
        row.Number("nativeOrdinal",r.nativeOrdinal); row.Number("nativeStarted",r.nativeStarted); row.Number("nativeReturned",r.nativeReturned);
        if (r.lastNative.known) { row.Signed("lastNativeResult",r.lastNative.result); row.Signed("lastNativeWinsock",r.lastNative.winsock); row.Number("lastNativeWin32",r.lastNative.win32); }
        else { row.Null("lastNativeResult"); row.Null("lastNativeWinsock"); row.Null("lastNativeWin32"); }
        if (r.finalResult.known) { row.Signed("finalResult",r.finalResult.result); row.Signed("finalWinsock",r.finalResult.winsock); row.Number("finalWin32",r.finalResult.win32); }
        else { row.Null("finalResult"); row.Null("finalWinsock"); row.Null("finalWin32"); }
        row.Text("operatingSystemPendingState","Unknown"); array<<row.Finish();
    }
    array<<']'; return array.str();
}
int RunProgressReader(const Options& options,channel::Reader& reader,channel::Identity identity,HANDLE process) {
    Json attached; Common(attached,"reader_attached",options);
    attached.Identity("created",identity.created); attached.Bool("createdSupplied",options.createdGiven);
    attached.Number("durationMs",options.durationMs); attached.Number("pollMs",options.pollMs); attached.Number("maxAgeMs",options.maxAgeMs); attached.Number("waitMs",options.waitMs);
    attached.Text("schema","RCP1"); attached.Number("payloadBytes",sizeof(progress::Snapshot)); attached.Number("callCapacity",progress::kSlots);
    attached.Number("payloadHeaderBytes",sizeof(progress::Header)); attached.Number("transportHeaderBytes",96);
    attached.Text("processAccess","QUERY_LIMITED_INFORMATION|SYNCHRONIZE"); attached.Text("mappingAccess","FILE_MAP_READ"); Emit(attached);
    const uint64_t started=GetTickCount64(); uint64_t rows=0,newPublications=0,repeated=0,presented=0,previousScope=0;
    channel::Snapshot previous{}; bool havePrevious=false; int exitCode=3;
    for (;;) {
        const uint64_t before=GetTickCount64()-started;
        if (rows && options.durationMs && before>=options.durationMs) break;
        const DWORD wait=options.durationMs ? DWORD(std::min<uint64_t>(options.waitMs,options.durationMs-before)) : options.waitMs;
        channel::Snapshot wire{}; channel::ReadState state{};
        const auto result=reader.Read(wire,state,wait,options.maxAgeMs);
        const DWORD life=WaitForSingleObject(process,0);
        progress::Snapshot payload{};
        const char* error=state.snapshotValid ? ValidateProgress(wire,payload) : nullptr;
        bool isNew=false,newSample=false,scopeChanged=false; const char* sequence="Unavailable";
        if (state.snapshotValid && !error) {
            if (havePrevious && wire.sequence<previous.sequence) error="SequenceRegressed";
            else if (havePrevious && wire.sequence==previous.sequence) {
                sequence="Repeated";
                if (wire.sourceSampleTick!=previous.sourceSampleTick || wire.publishedTick!=previous.publishedTick ||
                    std::memcmp(wire.bytes.data(),previous.bytes.data(),wire.size)) error="SequenceConflict";
                else ++repeated;
            } else if (havePrevious && (payload.header.scope<previousScope || wire.sourceSampleTick<previous.sourceSampleTick)) error="ProgressSourceRegressed";
            else { isNew=true; sequence="New"; ++newPublications; newSample=!havePrevious || wire.sourceSampleTick>previous.sourceSampleTick;
                scopeChanged=havePrevious && payload.header.scope!=previousScope; previous=wire; previousScope=payload.header.scope; havePrevious=true; }
        }
        if (error) sequence="Rejected";
        const bool usable=result.ok() && state.snapshotValid && !error && isNew && state.processAlive && life==WAIT_TIMEOUT &&
            !state.producerClosed && state.sourceFresh && state.publicationFresh && payload.header.enabled;
        Json json; Common(json,"receive_call_progress_read",options); json.Identity("created",identity.created); json.Number("observation",++rows);
        json.Text("status",channel::Name(result.code)); json.Number("win32Error",result.error); ProcessLife(json,life); Stopped(json,result.code,state);
        json.Bool("transportSnapshotValid",state.snapshotValid);
        if (state.snapshotValid) {
            json.Number("sourceAgeMs",state.sourceAgeMs); json.Number("publicationAgeMs",state.publicationAgeMs);
            json.Bool("sourceFresh",state.sourceFresh); json.Bool("publicationFresh",state.publicationFresh);
            json.Identity("sequence",wire.sequence); json.Identity("sourceSampleTick",wire.sourceSampleTick); json.Identity("publishedTick",wire.publishedTick);
        } else { for (const char* key:{"sourceAgeMs","publicationAgeMs","sourceFresh","publicationFresh","sequence","sourceSampleTick","publishedTick"}) json.Null(key); }
        json.Text("payloadValidation",error ? error : (state.snapshotValid ? "ValidRCP1" : "Unavailable"));
        json.Text("sequenceState",sequence); json.Bool("isNewPublication",isNew && !error); json.Bool("isNewSourceSample",newSample && !error); json.Bool("scopeChanged",scopeChanged && !error);
        json.Bool("countersPresented",usable);
        json.Text("counterMeaning","PositiveObservedCumulativeFacts;IncompleteMayBeLowerBound;NotOSPending;NotFDREAD;NotNetworkDelta;NotGameApplication");
        json.Text("exitMeaning","WrapperExitReachedIsNormalExitBoundary;NotProofRETOrCallerDispatch");
        if (state.snapshotValid && !error) {
            const auto& h=payload.header; json.Identity("scope",h.scope); json.Bool("enabled",h.enabled!=0);
            json.Bool("incomplete",h.lossBits || h.droppedContentionLowerBound || h.droppedFull || h.resetInvalidatedActive || h.invalidInputs);
        } else { json.Null("scope"); json.Null("enabled"); json.Null("incomplete"); }
        if (usable) {
            ++presented; const auto& h=payload.header;
            json.Number("lossBits",h.lossBits); json.Number("droppedContentionLowerBound",h.droppedContentionLowerBound);
            json.Identity("droppedFull",h.droppedFull); json.Identity("invalidInputs",h.invalidInputs); json.Identity("staleOperations",h.staleOperations);
            json.Identity("lastCallId",h.lastCallId); json.Identity("acceptedBegins",h.acceptedBegins); json.Identity("normalExitBoundaries",h.normalExitBoundaries);
            json.Identity("unwinds",h.unwinds); json.Identity("resets",h.resets); json.Identity("retiredCompleted",h.retiredCompleted);
            json.Identity("resetInvalidatedActive",h.resetInvalidatedActive); json.Identity("phaseUpdates",h.phaseUpdates);
            json.Identity("nativeStarted",h.nativeStarted); json.Identity("nativeReturned",h.nativeReturned); json.Number("activeObserved",h.activeObserved);
            json.Raw("calls",ProgressCalls(payload)); exitCode=0;
        } else json.Raw("calls","[]");
        Emit(json);
        if (error) { exitCode=4; break; }
        if (result.code==channel::Code::ProducerExited || result.code==channel::Code::Stopped) { exitCode=5; break; }
        if (result.code==channel::Code::BadSchema || result.code==channel::Code::BadLength || result.code==channel::Code::BadTimestamp ||
            result.code==channel::Code::IdentityMismatch || result.code==channel::Code::Win32Failure || result.code==channel::Code::Closed || result.code==channel::Code::InvalidArgument) { exitCode=4; break; }
        const uint64_t elapsed=GetTickCount64()-started; if (!options.durationMs || elapsed>=options.durationMs) break;
        const DWORD waited=WaitForSingleObject(process,DWORD(std::min(options.pollMs,options.durationMs-elapsed)));
        if (waited==WAIT_FAILED) return Error(options,"process_wait_failed","Win32Failure",GetLastError(),process);
    }
    Json done; Common(done,"reader_complete",options); done.Identity("created",identity.created); done.Number("elapsedMs",GetTickCount64()-started);
    done.Number("observations",rows); done.Number("newPublications",newPublications); done.Number("repeatedPublications",repeated); done.Number("presentedPublications",presented);
    done.Number("exitCode",uint64_t(exitCode)); ProcessAlive(done,process); Emit(done); return exitCode;
}

} // namespace

int wmain(int argc, wchar_t** argv) {
    Options options;
    const char* parseError = Parse(argc, argv, options);
    if (parseError) { Error(options, "arguments_rejected", parseError, ERROR_INVALID_PARAMETER); return 2; }
    if (options.help) {
        Json json;
        json.Text("event", "usage");
        json.Text("command", "--pid PID --image ABSOLUTE_EXE_PATH [--created DECIMAL_FILETIME] [--duration-ms 0..120000] [--poll-ms 50..5000] [--max-age-ms 1..60000] [--wait-ms 0..50] [--channel receive|registration|receive-progress]");
        json.Text("defaults", "duration-ms=0 (one read), poll-ms=1000, max-age-ms=15000, wait-ms=10");
        json.Text("meaning", "Fresh refers to source/publication age only. Sequence identifies publication, not network activity. Game application is always Unknown.");
        json.Text("schemas", "Default receive: RSV2 with one strict RSV1 fallback. Explicit registration: RSO2/RSG2 owner samples with one strict RSO1/RSG1 fallback; never effective OS state.");
        Emit(json); return 0;
    }
    // Hold this FIRST process handle until after Reader destruction; deriving
    // creation time never leaves a PID-reuse gap between lookup and Reader.Open.
    Handle pinned;
    pinned.value = OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION | SYNCHRONIZE, FALSE, options.pid);
    if (!pinned.value) return Error(options, "process_pin_failed", "Win32Failure", GetLastError());
    channel::Identity identity{};
    if (!channel::ProcessIdentity(pinned.value, options.pid, identity))
        return Error(options, "identity_failed", "Win32Failure", GetLastError(), pinned.value);
    if (options.createdGiven && options.created != identity.created)
        return Error(options, "identity_rejected", "IdentityMismatch", 0, pinned.value);
    wchar_t image[32768]{}; DWORD count = 32768;
    if (!QueryFullProcessImageNameW(pinned.value, 0, image, &count))
        return Error(options, "image_failed", "Win32Failure", GetLastError(), pinned.value);
    if (!qqt_process_image_identity::Matches(image, options.image.c_str()))
        return Error(options, "image_rejected", "ImageMismatch", 0, pinned.value);
    const DWORD initialLife = WaitForSingleObject(pinned.value, 0);
    if (initialLife != WAIT_TIMEOUT)
        return Error(options, "process_pin_failed", initialLife == WAIT_OBJECT_0 ? "ProducerExited" : "Win32Failure",
                     initialLife == WAIT_FAILED ? GetLastError() : 0, pinned.value);
    channel::Reader reader;
    uint32_t selectedSchema = options.progress ? progress::kSchema : (options.registration ? registrationWire::kSchema : facts::kCapacitySchema);
    const auto selectedChannel = options.progress ? channel::Channel::ReceiveProgress : (options.registration ? channel::Channel::Registration : channel::Channel::Receive);
    const channel::Result opened = reader.Open(identity, selectedSchema, options.image.c_str(), selectedChannel);
    if (!opened.ok()) return Error(options, "reader_open_failed", channel::Name(opened.code), opened.error, pinned.value,
                                   channel::OpenStageName(reader.LastOpenStage()));
    if (options.progress) return RunProgressReader(options,reader,identity,pinned.value);
    Json attached; Common(attached, "reader_attached", options);
    attached.Identity("created", identity.created); attached.Bool("createdSupplied", options.createdGiven);
    attached.Number("durationMs", options.durationMs); attached.Number("pollMs", options.pollMs);
    attached.Number("maxAgeMs", options.maxAgeMs); attached.Number("waitMs", options.waitMs);
    attached.Text("schema", options.registration ? "AutoRSO2OrRSO1" : "AutoRSV2OrRSV1"); attached.Null("payloadBytes"); attached.Number("maximumPayloadBytes", 4096);
    attached.Number("socketCapacity", 16);
    attached.Number("payloadHeaderBytes", options.registration ? 96 : 64); attached.Number("transportHeaderBytes", 96);
    attached.Text("processAccess", "QUERY_LIMITED_INFORMATION|SYNCHRONIZE"); attached.Text("mappingAccess", "FILE_MAP_READ");
    Emit(attached);

    const uint64_t started = GetTickCount64();
    uint64_t rows = 0, newPublications = 0, repeatedPublications = 0, presented = 0;
    bool havePrevious = false;
    channel::Snapshot previous{};
    uint32_t previousScope = 0;
    int exitCode = 3; // No usable fresh observation during this invocation.
    for (;;) {
        const uint64_t beforeRead = GetTickCount64() - started;
        if (rows && options.durationMs && beforeRead >= options.durationMs) break;
        const DWORD readWait = options.durationMs ? DWORD(std::min<uint64_t>(options.waitMs,
            beforeRead < options.durationMs ? options.durationMs - beforeRead : 0)) : options.waitMs;
        channel::Snapshot wire{};
        channel::ReadState state{};
        const uint64_t readStarted = GetTickCount64();
        auto result = reader.Read(wire, state, readWait, options.maxAgeMs);
        if (!havePrevious && result.code == channel::Code::BadSchema &&
            ((options.registration && selectedSchema == registrationWire::kSchema) ||
             (!options.registration && selectedSchema == facts::kCapacitySchema))) {
            // Old producers retain the exact RSV1 ABI. Reopen once with its
            // strict schema while the original process handle remains pinned;
            // malformed headers/identities must still pass every old check.
            reader.Close();
            selectedSchema = options.registration ? registrationWire::Legacy::kSchema : facts::kSchema;
            const auto legacyOpen = reader.Open(identity, selectedSchema, options.image.c_str(), selectedChannel);
            if (!legacyOpen.ok()) return Error(options, "reader_legacy_open_failed", channel::Name(legacyOpen.code), legacyOpen.error, pinned.value,
                                               channel::OpenStageName(reader.LastOpenStage()));
            const uint64_t used = GetTickCount64() - readStarted;
            const DWORD remaining = used < readWait ? DWORD(readWait - used) : 0;
            result = reader.Read(wire, state, remaining, options.maxAgeMs);
        }
        const DWORD lifeAtRead = WaitForSingleObject(pinned.value, 0);
        facts::Snapshot payload{};
        facts::CapacitySnapshot capacityPayload{};
        registrationWire::Snapshot registrationPayload{};
        const char* abiError = state.snapshotValid ? (options.registration ?
            ValidateRegistration(wire, registrationPayload) : Validate(wire, payload, &capacityPayload)) : nullptr;
        const auto& registered = registrationPayload.registration;
        const uint32_t scope = options.registration ? registered.scope : payload.scope;
        const bool enabled = (options.registration ? registered.enabled : payload.enabled) != 0;
        bool isNew = false, newSample = false, scopeChanged = false;
        const char* sequenceState = "Unavailable";
        if (state.snapshotValid && !abiError) {
            if (havePrevious && wire.sequence < previous.sequence) abiError = "SequenceRegressed";
            else if (havePrevious && wire.sequence == previous.sequence) {
                sequenceState = "Repeated";
                if (wire.sourceSampleTick != previous.sourceSampleTick || wire.publishedTick != previous.publishedTick ||
                    std::memcmp(wire.bytes.data(), previous.bytes.data(), wire.size) != 0) abiError = "SequenceConflict";
                else ++repeatedPublications;
            } else if (havePrevious && (scope < previousScope || wire.sourceSampleTick < previous.sourceSampleTick)) {
                abiError = scope < previousScope ? "ScopeRegressed" : "SourceTickRegressed";
            } else {
                isNew = true; sequenceState = "New"; ++newPublications;
                newSample = !havePrevious || wire.sourceSampleTick > previous.sourceSampleTick;
                scopeChanged = havePrevious && scope != previousScope;
                previous = wire; previousScope = scope; havePrevious = true;
            }
        }
        if (abiError) sequenceState = "Rejected";
        const bool canPresent = result.ok() && state.snapshotValid && !abiError && isNew &&
            state.processAlive && lifeAtRead == WAIT_TIMEOUT && !state.producerClosed &&
            state.sourceFresh && state.publicationFresh && enabled;
        Json json; Common(json, options.registration ? "socket_registration_read" : "socket_observation_read", options);
        json.Identity("created", identity.created); json.Number("observation", ++rows);
        json.Text("status", channel::Name(result.code)); json.Number("win32Error", result.error);
        ProcessLife(json, lifeAtRead); Stopped(json, result.code, state);
        json.Bool("transportSnapshotValid", state.snapshotValid);
        if (state.snapshotValid) {
            json.Number("sourceAgeMs", state.sourceAgeMs); json.Number("publicationAgeMs", state.publicationAgeMs);
            json.Bool("sourceFresh", state.sourceFresh); json.Bool("publicationFresh", state.publicationFresh);
            json.Identity("sequence", wire.sequence); json.Identity("sourceSampleTick", wire.sourceSampleTick);
            json.Identity("publishedTick", wire.publishedTick);
        } else {
            json.Null("sourceAgeMs"); json.Null("publicationAgeMs"); json.Null("sourceFresh"); json.Null("publicationFresh");
            json.Null("sequence"); json.Null("sourceSampleTick"); json.Null("publishedTick");
        }
        json.Text("payloadValidation", abiError ? abiError : (state.snapshotValid ?
            (options.registration ? (wire.schema == registrationWire::kSchema ? "ValidRSO2" : "ValidRSO1") : (wire.schema == facts::kCapacitySchema ? "ValidRSV2" : "ValidRSV1")) : "Unavailable"));
        json.Text("sequenceState", sequenceState); json.Bool("isNewPublication", isNew && !abiError);
        json.Bool("isNewSourceSample", newSample && !abiError); json.Bool("scopeChanged", scopeChanged && !abiError);
        json.Bool("countersPresented", canPresent);
        json.Text("counterMeaning", options.registration ?
            "ObservedOriginalCallHistoryWithinScopeAndIndependentObservationGeneration;IncompleteMayBeLowerBound;NotEffectiveOSState;NotGameApplication" :
            "CumulativeWithinScopeAndSocketGeneration;IncompleteMayBeLowerBound;NotNetworkDelta;NotGameApplication");
        json.Text("tableCounterMeaning", "CumulativeWithinProducerTableLifetime;IndependentSamples;NotPendingPackets;NotNetworkActivity;NotGameApplication");
        json.Text("tableClockMeaning", "SampleTickBeforeTryLock;FirstFullTickBeforeMutationLock;NotExactMutationTime");
        if (state.snapshotValid && !abiError) {
            json.Number("scope", scope); json.Bool("enabled", enabled);
            const bool incomplete = options.registration ?
                (registered.incomplete || registered.overflow || registered.droppedContention || registered.droppedFull || registered.staleTokens || registered.invalidInputs) :
                (payload.incomplete || payload.overflow || payload.droppedContention || payload.droppedFull || payload.staleTokens || payload.invalidInputs);
            json.Bool("reportedIncomplete", (options.registration ? registered.incomplete : payload.incomplete) != 0);
            json.Bool("incomplete", incomplete); json.Bool("overflow", (options.registration ? registered.overflow : payload.overflow) != 0);
        } else {
            json.Null("scope"); json.Null("enabled"); json.Null("reportedIncomplete");
            json.Null("incomplete"); json.Null("overflow");
        }
        if (canPresent) {
            ++presented;
            json.Number("droppedContention", options.registration ? registered.droppedContention : payload.droppedContention);
            json.Number("droppedFull", options.registration ? registered.droppedFull : payload.droppedFull);
            json.Number("staleTokens", options.registration ? registered.staleTokens : payload.staleTokens);
            json.Number("invalidInputs", options.registration ? registered.invalidInputs : payload.invalidInputs);
            json.Number("lastCallSerial", options.registration ? registered.lastCallSerial : payload.lastCallSerial);
            json.Number("lastSlotGeneration", options.registration ? registered.lastSlotGeneration : payload.lastSlotGeneration);
            json.Raw("sockets", options.registration ? RegistrationSockets(registered) : Sockets(payload));
            if (options.registration) {
                json.Number("coverageKnownMask", registrationPayload.coverageKnown);
                json.Number("coverageInstalledMask", registrationPayload.coverageInstalled);
                json.Identity("coverageRecordedAt", registrationPayload.coverageRecordedAt);
                json.Text("coverageMeaning", "OnlyTenQQtWS2AndPinnedMFCWSOCK32Imports;OtherModulesAndNotificationAPIsUnknown");
                json.Text("registrationClockMeaning", "CallEntryAndCompletionAreObservedBounds;SourceSampleTickPrecedesTryLock;CoverageMetadataIsIndependent");
                json.Text("effectiveOperatingSystemRegistration", "Unknown");
            }
            if (wire.schema == facts::kCapacitySchema) {
                const auto now = GetTickCount64();
                json.Raw("capacityTables", "[" + CapacityTable("QURTransportHistory", capacityPayload.recoveryHistory, now, options.maxAgeMs, wire.publishedTick) + "," +
                    CapacityTable("SocketGenerations", capacityPayload.socketGenerations, now, options.maxAgeMs, wire.publishedTick) + "]");
            } else json.Raw("capacityTables", "[]");
            exitCode = 0;
        } else { json.Raw("sockets", "[]"); json.Raw("capacityTables", "[]"); }
        Emit(json);
        if (abiError) { exitCode = 4; break; }
        if (result.code == channel::Code::ProducerExited || result.code == channel::Code::Stopped) { exitCode = 5; break; }
        if (result.code == channel::Code::BadSchema || result.code == channel::Code::BadLength ||
            result.code == channel::Code::BadTimestamp || result.code == channel::Code::IdentityMismatch ||
            result.code == channel::Code::Win32Failure || result.code == channel::Code::Closed ||
            result.code == channel::Code::InvalidArgument) { exitCode = 4; break; }
        const uint64_t elapsed = GetTickCount64() - started;
        if (!options.durationMs || elapsed >= options.durationMs) break;
        const DWORD delay = DWORD(std::min(options.pollMs, options.durationMs - elapsed));
        // Wait on the already-pinned process, never rediscover a PID or open a target.
        const DWORD waited = WaitForSingleObject(pinned.value, delay);
        if (waited == WAIT_FAILED) { exitCode = Error(options, "process_wait_failed", "Win32Failure", GetLastError(), pinned.value); break; }
        // An exit wakes immediately; the next Reader call reports ProducerExited.
    }
    Json complete; Common(complete, "reader_complete", options);
    complete.Identity("created", identity.created); complete.Number("elapsedMs", GetTickCount64() - started);
    complete.Number("observations", rows); complete.Number("newPublications", newPublications);
    complete.Number("repeatedPublications", repeatedPublications); complete.Number("presentedPublications", presented);
    complete.Number("exitCode", uint64_t(exitCode)); ProcessAlive(complete, pinned.value);
    Emit(complete);
    return exitCode;
}
