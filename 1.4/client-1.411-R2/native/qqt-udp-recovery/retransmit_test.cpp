#define QQT_UDP_RETRANSMIT_TEST
#include "retransmit.h"
#include <cassert>
#include <cstdio>
#include <fstream>
#include <thread>
#include <atomic>
using namespace QqtUDPRecovery;

int main(int argc, char** argv) {
    static_assert(sizeof(void*) == 4, "QQTPPP x86 ABI");
    RetryPolicy policy;
    assert(!policy.Due(0x1000, 2999, 2999));
    assert(policy.Due(0x1000, 3000, 3000));
    policy.Observe(true, 1, 1, 100);
    assert(!policy.Due(0x1000, 249, 349));
    assert(policy.Due(0x1000, 250, 350));
    assert(!policy.Due(0x1000, 250, 400));
    assert(!policy.Due(0x2000, 250, 400)); // Hash collision: retain the native rate.
    assert(policy.Due(0x1010, 250, 400)); // Another pending packet is independent.
    assert(!policy.Due(0x1020, 250, 600)); // Stale scene observation expires.
    policy.Observe(true, 1, 1, 650);
    assert(!policy.Due(0x1000, 250, 700)); // Normal frames cannot clear cooldown.
    assert(policy.Due(0x1000, 3000, 3350)); // Persistent loss uses original retry.
    policy.Observe(false, 1, 1, 700);
    assert(!policy.Due(0x1030, 250, 750)); // Competitive and practice unaffected.
    policy.Observe(true, 2, 2, 800);
    assert(policy.Due(0x1000, 250, 850)); // New match clears former queue tickets.
    policy.Observe(true, 2, 3, 900);
    assert(policy.Due(0x1000, 250, 950)); // Same pointer, new round epoch.
    policy.Observe(true, 3, 1, 0xffffff00U);
    assert(policy.Due(0x1000, 250, 0xfffffffaU));
    assert(!policy.Due(0x1000, 250, 20));
    assert(!policy.Due(0x1010, 250, 244)); // Lease boundary across DWORD wrap.
    uint32_t lastSend = 0, lastEarly = 0;
    unsigned sends = 0, early = 0;
    for (uint32_t now = 25; now <= 12000; now += 25) {
        policy.Observe(true, 99, 1, now);
        const uint32_t elapsed = now - lastSend;
        if (!policy.Due(0x4000, elapsed, now)) continue;
        if (elapsed < RetryPolicy::OriginalDelay) {
            assert(!early || now - lastEarly >= RetryPolicy::OriginalDelay);
            lastEarly = now;
            ++early;
        }
        lastSend = now;
        ++sends;
    }
    assert(sends == 7 && early == 4); // Twelve seconds of 100% loss stays bounded.

    auto& retry = Retransmit::Instance();
    retry.Observe(true, 4, 1, 1000);
    std::atomic<unsigned> accelerated{0};
    std::vector<std::thread> workers;
    for (int i = 0; i < 8; ++i) workers.emplace_back([&] { accelerated += Retransmit::Due(0x3000, 250, 1250); });
    for (auto& worker : workers) worker.join();
    assert(accelerated == 1);

    if (argc == 2 && !std::strcmp(argv[1], "--policy-only")) {
        std::puts("PASS: bounded adventure retry policy, stale lease, scene/epoch/wrap and concurrency");
        return 0;
    }

    assert(argc == 3);
    // Map the actual file without running its initializer or opening sockets.
    HMODULE module = LoadLibraryExA(argv[1], nullptr, DONT_RESOLVE_DLL_REFERENCES);
    assert(module);
    auto* site = reinterpret_cast<unsigned char*>(module) + 0x547d;
    unsigned char before[12];
    std::memcpy(before, site, sizeof(before));
    for (unsigned stage = 1; stage <= 3; ++stage) {
        Retransmit failed;
        failed.FailProtection(stage);
        assert(!failed.Install() && !failed.Installed());
        assert(!std::memcmp(before, site, sizeof(before)));
        MEMORY_BASIC_INFORMATION failedInfo{};
        assert(VirtualQuery(site, &failedInfo, sizeof(failedInfo)));
        assert(!(failedInfo.Protect & (PAGE_EXECUTE_READWRITE | PAGE_READWRITE)));
    }
    const auto alter = [&](unsigned char value) {
        DWORD old = 0, unused = 0;
        assert(VirtualProtect(site, sizeof(before), PAGE_EXECUTE_READWRITE, &old));
        site[0] = value;
        assert(VirtualProtect(site, sizeof(before), old, &unused));
    };
    alter(0xcc);
    assert(!retry.Install() && site[0] == 0xcc); // Foreign code is not overwritten.
    alter(before[0]);
    assert(retry.Install() && retry.Installed());
    assert(site[0] == 0xe9);
    for (unsigned i = 5; i < sizeof(before); ++i) assert(site[i] == 0x90);
    unsigned char installed[12];
    std::memcpy(installed, site, sizeof(installed));
    assert(retry.Install() && !std::memcmp(installed, site, sizeof(installed)));
    MEMORY_BASIC_INFORMATION info{};
    assert(VirtualQuery(site, &info, sizeof(info)));
    assert(!(info.Protect & (PAGE_EXECUTE_READWRITE | PAGE_READWRITE)));
    const auto stub = Retransmit::Stub(0x03006000, 0x03007000, 0x10005489, 0x10005538);
    std::ofstream output(argv[2], std::ios::binary);
    output.write(reinterpret_cast<const char*>(stub.data()), stub.size());
    assert(output.good());
    std::puts("PASS: bounded adventure first retry, lease/epoch/wrap, concurrency and pinned native install");
}
