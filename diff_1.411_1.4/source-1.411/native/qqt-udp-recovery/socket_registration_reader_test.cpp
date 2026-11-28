// Own-process producer plus the actual CLI Reader. No game process/module IO.
#define wmain QqtRegistrationReaderMain
#include "socket_observation_read.cpp"
#undef wmain
#include <vector>

namespace {
unsigned passed = 0, failed = 0;
void Check(bool condition, const char* name) {
    std::cout << (condition ? "PASS " : "FAIL ") << name << '\n';
    condition ? ++passed : ++failed;
}
registrationWire::Snapshot MakeRegistration() {
    registration::Core core;
    const uint64_t now = GetTickCount64();
    core.SetEnabled(true, now); core.Created(77, now);
    const registration::Parameters parameters{88, WM_USER + 99, 0x21, 99, registration::Source::MFC}; // FD_READ | FD_CLOSE
    const auto call = core.Begin(77, parameters, now);
    core.End(call, 0, 0, 0, now);
    registrationWire::Snapshot payload{};
    payload.schema = registrationWire::kSchema; payload.version = registrationWire::kVersion; payload.bytes = sizeof(payload);
    payload.coverageKnown = 3; payload.coverageInstalled = 2; payload.coverageRecordedAt = now;
    core.Snapshot(payload.registration, now);
    return payload;
}
channel::Snapshot Wire(const registrationWire::Snapshot& payload) {
    channel::Snapshot wire{};
    wire.schema = registrationWire::kSchema; wire.size = sizeof(payload);
    wire.sourceSampleTick = payload.registration.sampledAt;
    wire.publishedTick = wire.sourceSampleTick;
    std::memcpy(wire.bytes.data(), &payload, sizeof(payload));
    return wire;
}
const char* Valid(const registrationWire::Snapshot& payload) {
    registrationWire::Snapshot decoded{};
    return ValidateRegistration(Wire(payload), decoded);
}
std::pair<int, std::string> Run(const wchar_t* image, bool registrationChannel) {
    std::vector<std::wstring> strings = {L"reader", L"--pid", std::to_wstring(GetCurrentProcessId()), L"--image", image};
    if (registrationChannel) { strings.push_back(L"--channel"); strings.push_back(L"registration"); }
    std::vector<wchar_t*> argv;
    for (auto& string : strings) argv.push_back(&string[0]);
    std::ostringstream output;
    auto* previous = std::cout.rdbuf(output.rdbuf());
    const int result = QqtRegistrationReaderMain(static_cast<int>(argv.size()), argv.data());
    std::cout.rdbuf(previous);
    return {result, output.str()};
}
void Reject(const char* name, void (*mutate)(registrationWire::Snapshot&)) {
    auto payload = MakeRegistration(); mutate(payload); Check(Valid(payload) != nullptr, name);
}
} // namespace

int wmain() {
    auto payload = MakeRegistration();
    Check(!Valid(payload), "valid-registration-ABI");
    Reject("reserved-rejected", [](auto& p) { p.reserved = 1; });
    Reject("coverage-subset-rejected", [](auto& p) { p.coverageInstalled = 4; });
    Reject("inner-schema-rejected", [](auto& p) { p.registration.schema = 0; });
    Reject("inner-capacity-rejected", [](auto& p) { p.registration.capacity = 15; });
    Reject("inner-scope-rejected", [](auto& p) { p.registration.scope = 0; });
    Reject("invalid-boolean-rejected", [](auto& p) { p.registration.sockets[0].orderUnknown = 2; });
    Reject("source-enum-rejected", [](auto& p) { p.registration.sockets[0].lastAttempt.parameters.source = registration::Source(6); });
    Reject("success-cannot-be-failure", [](auto& p) { p.registration.sockets[0].lastObservedSuccessfulRegistration.result = -1; });
    Reject("close-cannot-remain-active", [](auto& p) { p.registration.sockets[0].closeSucceededKnown = 1; });
    Reject("inflight-budget-rejected", [](auto& p) { p.registration.sockets[0].inFlight = 65; });
    Reject("counter-shape-rejected", [](auto& p) { p.registration.sockets[0].failed = 2; });
    Reject("known-after-global-loss-rejected", [](auto& p) { p.registration.droppedContention = 1; p.registration.incomplete = 1; });
    Reject("future-call-rejected", [](auto& p) {
        auto& call = p.registration.sockets[0].lastAttempt;
        call.enteredAt = call.completedAt = p.registration.sampledAt + 1;
    });
    Reject("future-lifetime-rejected", [](auto& p) { p.registration.sockets[0].lifetimeStartedAt = p.registration.sampledAt + 1; });
    Reject("future-coverage-rejected", [](auto& p) { p.coverageRecordedAt = p.registration.sampledAt + 1; });
    auto unknown = payload;
    unknown.registration.incomplete = 1;
    auto& unknownRow = unknown.registration.sockets[0];
    unknownRow.incomplete = 1; unknownRow.lifetimeKnown = 0;
    unknownRow.lastAttempt.known = 0; unknownRow.lastObservedSuccessfulRegistration.known = 0;
    Check(!Valid(unknown), "unknown-keeps-historical-bytes-valid");
    const auto unknownJson = RegistrationSockets(unknown.registration);
    Check(unknownJson.find("\"mask\":null") != std::string::npos &&
          unknownJson.find("\"historyRetainedButUnusable\":true") != std::string::npos &&
          unknownJson.find("\"effectiveOperatingSystemRegistration\":\"Unknown\"") != std::string::npos,
          "unknown-is-not-mask-zero-or-effective-state");
    wchar_t image[32768]{};
    Check(GetModuleFileNameW(nullptr, image, 32768) != 0, "self-image");
    {
        channel::Publisher receive;
        Check(receive.Open(true, facts::kSchema).ok(), "own-receive-producer-open");
        facts::Core receiveCore; const auto now = GetTickCount64();
        receiveCore.SetEnabled(true, now); facts::Snapshot receiveSnapshot{};
        receiveCore.Snapshot(receiveSnapshot, now);
        Check(receive.Publish(&receiveSnapshot, sizeof(receiveSnapshot), now).ok(), "own-receive-publish");
        const auto missing = Run(image, true);
        Check(missing.first == 1 && missing.second.find("OpenPublicationMutex") != std::string::npos &&
              missing.second.find("\"countersPresented\":true") == std::string::npos,
              "missing-registration-does-not-read-receive");
        channel::Publisher registered;
        Check(registered.Open(true, registrationWire::kSchema, channel::Channel::Registration).ok(), "own-registration-producer-open");
        payload = MakeRegistration();
        Check(registered.Publish(&payload, sizeof(payload), payload.registration.sampledAt).ok(), "own-registration-publish");
        const auto registrationRead = Run(image, true);
        Check(registrationRead.first == 0 && registrationRead.second.find("\"payloadValidation\":\"ValidRSO2\"") != std::string::npos &&
              registrationRead.second.find("\"succeeded\":1") != std::string::npos &&
              registrationRead.second.find("\"coverageInstalledMask\":2") != std::string::npos,
              "actual-reader-explicit-registration");
        const auto receiveRead = Run(image, false);
        Check(receiveRead.first == 0 && receiveRead.second.find("\"payloadValidation\":\"ValidRSV1\"") != std::string::npos &&
              receiveRead.second.find("ValidRSO2") == std::string::npos, "default-reader-remains-receive-legacy-fallback");
        payload.reserved = 1;
        Check(registered.Publish(&payload, sizeof(payload), payload.registration.sampledAt).ok(), "publish-bad-test-payload");
        const auto bad = Run(image, true);
        Check(bad.first == 4 && bad.second.find("BadRegistrationWireHeader") != std::string::npos &&
              bad.second.find("\"countersPresented\":true") == std::string::npos, "actual-reader-rejects-bad-payload");
    }
    Options options;
    wchar_t a0[] = L"reader", a1[] = L"--pid", a2[] = L"1", a3[] = L"--image", a4[] = L"C:\\test.exe";
    wchar_t a5[] = L"--channel", a6[] = L"unknown";
    wchar_t* unknownArgs[] = {a0, a1, a2, a3, a4, a5, a6};
    Check(std::strcmp(Parse(7, unknownArgs, options), "UnknownChannel") == 0, "unknown-channel-CLI-rejected");
    std::cout << "REGISTRATION_READER_SUMMARY pass=" << passed << " fail=" << failed << " skip=0 real_game_matches=0\n";
    return failed ? 1 : 0;
}
