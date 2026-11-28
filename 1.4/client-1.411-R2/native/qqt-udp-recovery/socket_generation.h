#pragma once
#include <winsock2.h>
#include <windows.h>
#include <array>
#include <cstdint>
#include <limits>
#include "table_capacity.h"

namespace QqtUDPRecovery {
// A successful observed creation is the only positive evidence of a new OS
// instance. Enter merely assigns an identity to an already existing handle;
// it never clears adapter history. Neither ports nor time establish a lifetime.
// No Winsock call, user callback or asynchronous action is run under this lock.
class SocketGeneration {
  public:
    struct Token {
        SOCKET socket = INVALID_SOCKET;
        uint64_t generation = 0;
    };
    static constexpr size_t Capacity = 256;

    Token Enter(SOCKET socket) { return EnterImpl(socket, false, 0); }
    // cleanup performs only synchronous shim-state changes. It must not call
    // back into this registry, invoke Winsock, or retain a deferred callback.
    template<class Cleanup> Token Created(SOCKET socket, Cleanup cleanup) {
        if (socket == INVALID_SOCKET) return {}; // Failed creation is inert.
        return CreatedAt(socket, CaptureTickPreservingErrors(), cleanup);
    }
    template<class Function> bool Commit(Token token, Function function) {
        Guard guard(lock_);
        if (!CurrentLocked(token)) return false;
        function();
        return true;
    }
    template<class Cleanup> bool Closed(Token token, int result, Cleanup cleanup) {
        Guard guard(lock_);
        if (result != 0 || !CurrentLocked(token)) return false;
        cleanup(token.socket);
        *Find(token.socket) = {};
        capacityFacts_.Released(1);
        return true;
    }
    bool Current(Token token) {
        Guard guard(lock_);
        return CurrentLocked(token);
    }
    bool TryCapacitySnapshot(uint64_t now, QqtTableCapacity::Snapshot& out) {
        out = {};
        if (!TryAcquireSRWLockExclusive(&lock_)) return false;
        uint16_t occupied = 0;
        for (const auto& slot : slots_) if (slot.generation) ++occupied;
        capacityFacts_.Copy(now, occupied, out);
        ReleaseSRWLockExclusive(&lock_);
        return true;
    }
  private:
#ifdef QQT_TABLE_CAPACITY_TEST
    friend struct TableCapacityTestAccess;
#endif
    static uint64_t CaptureTickPreservingErrors() {
        const int winsock = WSAGetLastError();
        const DWORD win32 = GetLastError();
        const uint64_t now = GetTickCount64();
        SetLastError(win32);
        WSASetLastError(winsock);
        return now;
    }
    Token EnterAt(SOCKET socket, uint64_t now) { return EnterImpl(socket, true, now); }
    Token EnterImpl(SOCKET socket, bool suppliedTick, uint64_t now) {
        if (socket == INVALID_SOCKET) return {};
        {
            Guard guard(lock_);
            if (auto slot = Find(socket)) return *slot;
        }
        // Preserve the existing unknown-handle validity check and its errors.
        const int previous = WSAGetLastError();
        int type = 0, size = sizeof(type);
        const int result = ::getsockopt(socket, SOL_SOCKET, SO_TYPE,
            reinterpret_cast<char*>(&type), &size);
        WSASetLastError(previous);
        if (result != 0) return {socket, 0};
        // Only the unknown, valid-handle allocation path reads the OS clock.
        // Known Enter and invalid Enter add no clock call. Never under lock.
        if (!suppliedTick) now = CaptureTickPreservingErrors();
        Guard guard(lock_);
        if (auto slot = Find(socket)) return *slot;
        return Allocate(socket, now);
    }
    template<class Cleanup> Token CreatedAt(SOCKET socket, uint64_t now, Cleanup cleanup) {
        if (socket == INVALID_SOCKET) return {};
        Guard guard(lock_);
        Token* slot = Find(socket);
        if (!slot) slot = Free();
        if (!slot || serial_ == (std::numeric_limits<uint64_t>::max)()) {
            if (!slot) capacityFacts_.CapacityRefused();
            if (slot) {
                if (slot->generation) capacityFacts_.Released(1);
                *slot = {};
            }
            cleanup(socket);
            return {socket, 0};
        }
        if (slot->generation) capacityFacts_.Released(1);
        *slot = {socket, ++serial_};
        capacityFacts_.Added(now);
        cleanup(socket);
        return *slot;
    }
    struct Guard {
        SRWLOCK& lock;
        explicit Guard(SRWLOCK& value) : lock(value) { AcquireSRWLockExclusive(&lock); }
        ~Guard() { ReleaseSRWLockExclusive(&lock); }
        Guard(const Guard&) = delete;
        Guard& operator=(const Guard&) = delete;
    };
    Token* Find(SOCKET socket) {
        for (auto& slot : slots_) if (slot.generation && slot.socket == socket) return &slot;
        return nullptr;
    }
    Token* Free() {
        for (auto& slot : slots_) if (!slot.generation) return &slot;
        return nullptr;
    }
    Token Allocate(SOCKET socket, uint64_t now) {
        auto slot = Free();
        if (!slot || serial_ == (std::numeric_limits<uint64_t>::max)()) {
            if (!slot) capacityFacts_.CapacityRefused();
            return {socket, 0};
        }
        *slot = {socket, ++serial_};
        capacityFacts_.Added(now);
        return *slot;
    }
    bool CurrentLocked(Token token) {
        const auto slot = token.generation ? Find(token.socket) : nullptr;
        return slot && slot->generation == token.generation;
    }
    SRWLOCK lock_ = SRWLOCK_INIT;
    std::array<Token, Capacity> slots_{};
    static_assert(Capacity > 0 && Capacity <= 65535, "bounded telemetry capacity");
    QqtTableCapacity::Counter capacityFacts_{static_cast<uint16_t>(Capacity)};
    // Never reset on session changes. Old in-flight tokens remain obsolete.
    uint64_t serial_ = 0;
};
} // namespace QqtUDPRecovery
