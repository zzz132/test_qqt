#pragma once
#include <windows.h>
#include <bcrypt.h>
#include <array>
#include <cstdint>

// Read-only, test-build fingerprint of the user-supplied dinput.dll
// SHA256 95b0f58a65c63601a7fe5248407a1e610439150214440e84846097d3a538e859.
// This proves that its known wall-hook pair is installed, not a TAB keypress.
// Do not classify a DLL name, a lone jump, or ordinary player movement.
namespace QqtTabDinputTest {
inline bool BodyDigestMatches(const std::array<uint8_t,78>& first,
                              const std::array<uint8_t,88>& second) {
    constexpr std::array<uint8_t,32> expected={
        0xf8,0x60,0x6f,0x67,0x2a,0x6a,0x87,0xd4,0xa0,0x81,0x34,0x12,0x5d,0xa8,0x26,0xbc,
        0x3d,0xf3,0x67,0x78,0xb3,0x06,0x28,0x73,0xc6,0x6e,0x96,0x75,0x1f,0x97,0x9a,0xc5};
    BCRYPT_ALG_HANDLE algorithm=nullptr;
    BCRYPT_HASH_HANDLE hash=nullptr;
    std::array<uint8_t,32> actual{};
    const bool ok=BCryptOpenAlgorithmProvider(&algorithm,BCRYPT_SHA256_ALGORITHM,nullptr,0)>=0 &&
        BCryptCreateHash(algorithm,&hash,nullptr,0,nullptr,0,0)>=0 &&
        BCryptHashData(hash,const_cast<PUCHAR>(first.data()),static_cast<ULONG>(first.size()),0)>=0 &&
        BCryptHashData(hash,const_cast<PUCHAR>(second.data()),static_cast<ULONG>(second.size()),0)>=0 &&
        BCryptFinishHash(hash,actual.data(),static_cast<ULONG>(actual.size()),0)>=0;
    if(hash) BCryptDestroyHash(hash);
    if(algorithm) BCryptCloseAlgorithmProvider(algorithm,0);
    return ok && actual==expected;
}
template<class Reader> inline bool InstalledWith(const Reader& read) {
    constexpr std::array<uint8_t,6> firstJump={0xe9,0x5a,0x80,0x13,0,0x90};
    constexpr std::array<uint8_t,6> secondJump={0xe9,0x67,0x2b,0x0f,0,0x90};
    std::array<uint8_t,6> first{},second{};
    if(!read(0x5c87e1,first)||first!=firstJump||!read(0x60dd47,second)||second!=secondJump)return false;
    std::array<uint8_t,78> bodyA{};std::array<uint8_t,88> bodyB{};
    if(!read(0x700840,bodyA)||!read(0x7008b3,bodyB)||!BodyDigestMatches(bodyA,bodyB))return false;
    // Restore/partial installation during the read must not become a hit.
    return read(0x5c87e1,first)&&first==firstJump&&read(0x60dd47,second)&&second==secondJump;
}
}
