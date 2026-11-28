#pragma once
#include "adapter.h"
#include "transport_observation.h"
#include "rendezvous_adapter.h"
#include "qqt4_crashguard_b_receive.h"
#include "../qqt-peer-transport/adapter.h"
#include "../qqt-peer-transport/relay_compression.h"
#include "../qqt-adventure-security/hooks.h"
#include "../qqt-peer-transport/npc_intent_adapter.h"
#include <cwchar>
#include <vector>
#include "mfc_socket_imports.h"
#include "socket_observation.h"
#include "socket_generation.h"
#include "socket_registration_imports.h"
#ifdef _MSC_VER
#pragma comment(lib, "Ws2_32.lib")
#endif

#include "../qqt-features/memory_patch_observer_win32_v2.h"

namespace QqtUDPRecovery {
class Hooks {
  public:
    using SocketToken = SocketGeneration::Token;
    SocketGeneration generations;

    using CreateFn = decltype(&::socket);
    using WSACreateAFn = decltype(&::WSASocketA);
    using WSACreateWFn = decltype(&::WSASocketW);
    static SOCKET WSAAPI Create(int af, int type, int protocol) {
        return CreateUsing(af, type, protocol, &::socket);
    }
    static SOCKET CreateUsing(int af, int type, int protocol, CreateFn nativeCreate) {
        const SOCKET result = nativeCreate(af, type, protocol);
        const auto errors = QqtSocketObservation::SocketErrors::Capture();
        RegisterCreation(result);
        errors.Restore();
        return result;
    }
    static SOCKET WSAAPI WSACreateA(int af, int type, int protocol, LPWSAPROTOCOL_INFOA info, GROUP group, DWORD flags) {
        return WSACreateAUsing(af, type, protocol, info, group, flags, &::WSASocketA);
    }
    static SOCKET WSACreateAUsing(int af, int type, int protocol, LPWSAPROTOCOL_INFOA info, GROUP group, DWORD flags, WSACreateAFn nativeCreate) {
        const SOCKET result = nativeCreate(af, type, protocol, info, group, flags);
        const auto errors = QqtSocketObservation::SocketErrors::Capture();
        RegisterCreation(result);
        errors.Restore();
        return result;
    }
    static SOCKET WSAAPI WSACreateW(int af, int type, int protocol, LPWSAPROTOCOL_INFOW info, GROUP group, DWORD flags) {
        return WSACreateWUsing(af, type, protocol, info, group, flags, &::WSASocketW);
    }
    static SOCKET WSACreateWUsing(int af, int type, int protocol, LPWSAPROTOCOL_INFOW info, GROUP group, DWORD flags, WSACreateWFn nativeCreate) {
        const SOCKET result = nativeCreate(af, type, protocol, info, group, flags);
        const auto errors = QqtSocketObservation::SocketErrors::Capture();
        RegisterCreation(result);
        errors.Restore();
        return result;
    }
    static SOCKET WSAAPI MfcCreate(int af, int type, int protocol) {
        return CreateUsing(af, type, protocol, MfcSocketAPI::Get().create);
    }
#ifdef QQT_SOCKET_GENERATION_TEST
    inline static thread_local void (*afterNativeSendForTest)(SOCKET) = nullptr;
    inline static thread_local void (*afterNativeCloseForTest)(SOCKET) = nullptr;
    inline static thread_local void (*beforeControlForTest)(SOCKET) = nullptr;
#endif

    Adapter adapter;
    QqtUDPRendezvous::Adapter rendezvous;
    QqtPeerTransport::Adapter directProbe;
    QqtNPCIntent::Adapter npcIntent;
    QqtRelayCompression::Adapter compression;
    // Local, reversible A/B diagnostic only. Default and unknown values keep
    // the ordinary byte preflight enabled. This never changes server rules,
    // startup module checks, UDP recovery, ACKs or the original payload.
    void ConfigureReceivePreflightFromEnvironment() {
        wchar_t option[4]{};
        const DWORD count = GetEnvironmentVariableW(L"QQT_RECEIVE_PREFLIGHT", option, 4);
        receivePreflightEnabled_.store(!(count == 1 && option[0] == L'0'));
    }
    bool SetSession(const QqtAdventureSecurity::SessionMaterial& material) {
        ConfigureReceivePreflightFromEnvironment();
        wchar_t enabled[4]{};
        const DWORD count = GetEnvironmentVariableW(L"QQT_PEER_DIRECT_PROBE", enabled, 4);
        const bool probe = count == 1 && enabled[0] == L'1';
        wchar_t compressionOption[4]{};
        const DWORD compressionCount = GetEnvironmentVariableW(L"QQT_RELAY_COMPRESSION", compressionOption, 4);
        const bool compress = !(compressionCount == 1 && compressionOption[0] == L'0');
        wchar_t intentOption[4]{};
        const DWORD intentCount=GetEnvironmentVariableW(L"QQT_NPC_INTENT",intentOption,4);
        const bool intent=intentCount==1 && intentOption[0]==L'1';
        const bool accepted = adapter.SetSession(material) && rendezvous.SetSession(material) && directProbe.SetSession(material, probe) &&
               compression.SetSession(material, compress) && npcIntent.SetSession(material,intent);
        if (accepted) QqtSocketObservation::ResetScope();
        return accepted;
    }
    static Hooks &Instance() {
        static Hooks hooks;
        return hooks;
    }
    bool Install() {
        AcquireSRWLockExclusive(&lock_);
        if (installed_) {
            ReleaseSRWLockExclusive(&lock_);
            return true;
        }
        ConfigureMfcSendObservationFromEnvironment();
        // Include the bundled MFC delayed path used by native async sockets.
        // Otherwise the two normal IATs can be patched while UDP bypasses them.
        // Patch imports only, never an OS module, code bytes or another process.
        std::vector<Slot> slots;
        const auto first = LocalModule(L"vqqsdl.dll");
        const bool ok = InspectModule(first, slots) &&
                        InspectModule(LocalModule(L"TenQQt.dll"), slots) &&
                        InspectMfc(LocalModule(L"MFC42.DLL"), first, slots) && Commit(slots);
        installed_ = ok;
        ReleaseSRWLockExclusive(&lock_);
        if (ok) QqtSocketObservation::ConfigureFromEnvironment({
            &Instance(), &TryRecoveryCapacity, &TryGenerationCapacity});
        if (ok) QqtReceiveProgress::ConfigureFromEnvironment();
        if (ok) ConfigureOptionalRegistration();
        return ok;
    }
    static bool TryRecoveryCapacity(void* context, uint64_t now, QqtTableCapacity::Snapshot& out) noexcept {
        return static_cast<Hooks*>(context)->adapter.TryCapacitySnapshot(now, out);
    }
    static bool TryGenerationCapacity(void* context, uint64_t now, QqtTableCapacity::Snapshot& out) noexcept {
        return static_cast<Hooks*>(context)->generations.TryCapacitySnapshot(now, out);
    }
#ifdef QQT_UDP_RECOVERY_TEST
    static bool TestInstall(HMODULE first, HMODULE second, int failAfter = -1) {
        std::vector<Slot> slots;
        return InspectModule(first, slots) && InspectModule(second, slots) && Commit(slots, failAfter);
    }
    static bool TestInstallWithMfc(HMODULE first, HMODULE second, HMODULE mfc, int failAfter = -1) {
        std::vector<Slot> slots;
        return InspectModule(first, slots) && InspectModule(second, slots) &&
            InspectMfc(mfc, first, slots) && Commit(slots, failAfter);
    }
    void TestConfigureMfcSendObservation() { ConfigureMfcSendObservationFromEnvironment(); }
    static bool TestAsyncImport(HMODULE module, int failAfter = -1) {
        std::vector<Slot> slots;
        return AppendWS2AsyncSelectImport(module, slots, reinterpret_cast<ULONG_PTR>(&AsyncSelect)) && Commit(slots, failAfter);
    }
    static bool TestMfcAsyncImport(HMODULE module, HMODULE sibling, int failAfter = -1) {
        std::vector<Slot> slots;
        const auto native = LegacyAsyncSelect();
        if (!native) return false;
        Instance().mfcAsyncSelect_.store(native, std::memory_order_release);
        return AppendMfcAsyncSelectImport(module, sibling, slots, reinterpret_cast<ULONG_PTR>(&MfcAsyncSelect)) && Commit(slots, failAfter);
    }
#endif
    using AsyncSelectFn = decltype(&::WSAAsyncSelect);
    static int AsyncSelectUsing(SOCKET socket, HWND window, unsigned message, long mask,
                                QqtSocketRegistration::Source source, AsyncSelectFn native) {
        return QqtSocketRegistrationObservation::Call(source, socket, window, message, mask, native);
    }
    static int WSAAPI AsyncSelect(SOCKET socket, HWND window, unsigned message, long mask) {
        return AsyncSelectUsing(socket, window, message, mask, QqtSocketRegistration::Source::TenQQt, &::WSAAsyncSelect);
    }
    static int WSAAPI MfcAsyncSelect(SOCKET socket, HWND window, unsigned message, long mask) {
        const auto native = Instance().mfcAsyncSelect_.load(std::memory_order_acquire);
        // Installation requires and publishes this exact legacy entry before
        // changing its slot. Never redirect a legacy call to another DLL.
        if (!native) { WSASetLastError(WSAEINVAL); return SOCKET_ERROR; }
        return AsyncSelectUsing(socket, window, message, mask, QqtSocketRegistration::Source::MFC, native);
    }
    static int WSAAPI Send(SOCKET socket, const char *buffer, int length, int flags, const sockaddr *to,
                           int tolen) {
        return SendUsing(socket, buffer, length, flags, to, tolen, &::sendto);
    }
    static int SendUsing(SOCKET socket, const char* buffer, int length, int flags, const sockaddr* to,
                         int tolen, MfcSocketAPI::SendToFn nativeSend) {
        const auto token = Instance().generations.Enter(socket);
        QQT_RECOVERY_DIAG_INC(sends);
        // Only a live datagram socket may select the recovery transport.
        // sendto also accepts connected streams; keep their bytes untouched.
        const bool datagram = IsDatagram(socket);
        const int result = nativeSend(socket, buffer, length, flags, to, tolen);
        const int previous = WSAGetLastError();

#ifdef QQT_SOCKET_GENERATION_TEST
        if (afterNativeSendForTest) afterNativeSendForTest(socket);
#endif
        // Observe only a complete datagram accepted by the native API. A live
        // UDP socket can fail without becoming the recovery transport.
        if (datagram && result >= 0 && result == length) {
            PrepareSend(token, buffer, length, to, tolen);
            PollCompression(token);
        }
        WSASetLastError(previous);
        return result;
    }
    static int WSAAPI SendConnected(SOCKET socket, const char *buffer, int length, int flags) {
        return SendConnectedUsing(socket, buffer, length, flags, &::send);
    }
    static int SendConnectedUsing(SOCKET socket, const char* buffer, int length, int flags, MfcSocketAPI::SendFn nativeSend) {
        const auto token = Instance().generations.Enter(socket);
        QQT_RECOVERY_DIAG_INC(connectedSends);
        sockaddr_in destination{};
        int size = sizeof(destination);
        const int previous = WSAGetLastError();
        const bool datagram = IsDatagram(socket);
        const bool haveDestination = datagram &&
            ::getpeername(socket, reinterpret_cast<sockaddr*>(&destination), &size) == 0 &&
            destination.sin_family == AF_INET;
        WSASetLastError(previous);
        const int result = nativeSend(socket, buffer, length, flags);
        const int nativeError = WSAGetLastError();
#ifdef QQT_SOCKET_GENERATION_TEST
        if (afterNativeSendForTest) afterNativeSendForTest(socket);
#endif
        if (datagram && result >= 0 && result == length) {
            if (haveDestination)
                PrepareSend(token, buffer, length, reinterpret_cast<const sockaddr*>(&destination), size);
            PollCompression(token);
        }
        WSASetLastError(nativeError);
        return result;
    }
    static int WSAAPI ReceiveConnected(SOCKET socket, char *buffer, int length, int flags) {
        QqtReceiveProgress::Trace progress(QqtReceiveProgress::Api::Recv,static_cast<uint64_t>(socket),length,flags);
        QqtReceiveProgress::Mark(QqtReceiveProgress::Phase::BeforeGeneration);
        const auto token = Instance().generations.Enter(socket);
        QqtReceiveProgress::Mark(QqtReceiveProgress::Phase::AfterGeneration);
        // UDP controls must be consumed here too; TCP always retains recv.
        return progress.Returned(QqtSocketObservation::ReceiveCall(QqtSocketObservation::Api::Recv, socket, buffer, length, flags,
            [&](const QqtSocketObservation::ReceiveObservation& observation, bool& datagram) {
                datagram = IsDatagram(socket);
                if (datagram) return ReceiveDatagramUsing(token, buffer, length, flags, nullptr, nullptr, &::recvfrom, observation);
                return QqtSocketObservation::RawCall(observation, &::recv, socket, buffer, length, flags);
            }));
    }
    static int WSAAPI MfcSend(SOCKET socket, const char* buffer, int length, int flags, const sockaddr* to, int tolen) {
        if (!Instance().mfcSendObservationEnabled_.load())
            return MfcSocketAPI::Get().sendTo(socket, buffer, length, flags, to, tolen);
        return SendUsing(socket, buffer, length, flags, to, tolen, MfcSocketAPI::Get().sendTo);
    }
    static int WSAAPI MfcSendConnected(SOCKET socket, const char* buffer, int length, int flags) {
        if (!Instance().mfcSendObservationEnabled_.load())
            return MfcSocketAPI::Get().send(socket, buffer, length, flags);
        return SendConnectedUsing(socket, buffer, length, flags, MfcSocketAPI::Get().send);
    }
    static int WSAAPI MfcReceive(SOCKET socket, char* buffer, int length, int flags, sockaddr* from, int* fromlen) {
        QqtReceiveProgress::Trace progress(QqtReceiveProgress::Api::MfcRecvFrom,static_cast<uint64_t>(socket),length,flags);
        return progress.Returned(ReceiveUsing(socket, buffer, length, flags, from, fromlen, MfcSocketAPI::Get().receiveFrom,
            QqtSocketObservation::Api::MfcRecvFrom));
    }
    static int WSAAPI MfcReceiveConnected(SOCKET socket, char* buffer, int length, int flags) {
        QqtReceiveProgress::Trace progress(QqtReceiveProgress::Api::MfcRecv,static_cast<uint64_t>(socket),length,flags);
        QqtReceiveProgress::Mark(QqtReceiveProgress::Phase::BeforeGeneration);
        const auto token = Instance().generations.Enter(socket);
        QqtReceiveProgress::Mark(QqtReceiveProgress::Phase::AfterGeneration);
        return progress.Returned(QqtSocketObservation::ReceiveCall(QqtSocketObservation::Api::MfcRecv, socket, buffer, length, flags,
            [&](const QqtSocketObservation::ReceiveObservation& observation, bool& datagram) {
                datagram = IsDatagram(socket);
                if (datagram) return ReceiveDatagramUsing(token, buffer, length, flags, nullptr, nullptr,
                    MfcSocketAPI::Get().receiveFrom, observation);
                return QqtSocketObservation::RawCall(observation, MfcSocketAPI::Get().receive, socket, buffer, length, flags);
            }));
    }
    static int WSAAPI MfcClose(SOCKET socket) { return CloseUsing(socket, MfcSocketAPI::Get().close); }
    static void PrepareSend(SocketToken token, const char* buffer, int length, const sockaddr* to, int tolen) {
        const int previous = WSAGetLastError();
        const SOCKET socket = token.socket;
        QqtUDPRendezvous::Packet peerProbe{};
        bool peerReady = false;
        Instance().generations.Commit(token, [&] {
            peerReady = Instance().rendezvous.Probe(socket, reinterpret_cast<const unsigned char*>(buffer), length,
                to, tolen, GetTickCount64(), peerProbe);
        });
        if (peerReady) EmitControl(token, peerProbe.data(), peerProbe.size(), to, tolen);
        const uint32_t stage = QqtAdventureSecurity::NativeHooks::Instance().adapter.Stage();
        Packet probe{};
        bool ready = false;
        Instance().generations.Commit(token, [&] {
            ready = ObserveRecoveryAndCompression(Instance().adapter, Instance().compression,
                socket, reinterpret_cast<const unsigned char*>(buffer), length, to, tolen,
                GetTickCount64(), probe, stage);
            if (Instance().directProbe.Enabled())
                Instance().directProbe.ObserveNative(socket, reinterpret_cast<const unsigned char*>(buffer), length, to, tolen, stage);
            if (Instance().npcIntent.Enabled())
                Instance().npcIntent.ObserveNative(socket,reinterpret_cast<const unsigned char*>(buffer),length,to,tolen,stage);
        });
        PollDirect(token);
        PollNPCIntent(token);
        if (ready) EmitControl(token, probe.data(), probe.size(), to, tolen);
        WSASetLastError(previous);
    }
    static int WSAAPI Close(SOCKET socket) {
        return CloseUsing(socket, &::closesocket);
    }
    static int CloseUsing(SOCKET socket, MfcSocketAPI::CloseFn nativeClose) {
        const auto token = Instance().generations.Enter(socket);
        const auto observation = QqtSocketObservation::BeforeClose(socket);
        const auto registration = QqtSocketRegistrationObservation::BeforeClose(socket);
        const int result = nativeClose(socket);
        const auto nativeErrors = QqtSocketObservation::SocketErrors::Capture();
#ifdef QQT_SOCKET_GENERATION_TEST
        if (afterNativeCloseForTest) afterNativeCloseForTest(socket);
#endif
        Instance().generations.Closed(token, result, &ForgetTransport);
        QqtSocketObservation::AfterClose(observation, result);
        QqtSocketRegistrationObservation::AfterClose(registration, result);
        nativeErrors.Restore();
        return result;
    }
    static int WSAAPI Select(int count, fd_set *read, fd_set *write, fd_set *except, const timeval *timeout) {
        // Some transport paths call recvfrom only after select reports data.
        // A stale NAT mapping must be probed before that readiness check too.
        std::array<SocketToken, FD_SETSIZE> tokens{};
        const u_int n = read ? (read->fd_count < FD_SETSIZE ? read->fd_count : FD_SETSIZE) : 0;
        for (u_int i = 0; i < n; ++i) tokens[i] = Instance().generations.Enter(read->fd_array[i]);
        for (u_int i = 0; i < n; ++i) Poll(tokens[i]);
        QqtSocketObservation::MaybePublish();
        return ::select(count, read, write, except, timeout);
    }
    static int WSAAPI Receive(SOCKET socket, char *buffer, int length, int flags, sockaddr *from, int *fromlen) {
        QqtReceiveProgress::Trace progress(QqtReceiveProgress::Api::RecvFrom,static_cast<uint64_t>(socket),length,flags);
        return progress.Returned(ReceiveUsing(socket, buffer, length, flags, from, fromlen, &::recvfrom));
    }
    static int ReceiveUsing(SOCKET socket, char* buffer, int length, int flags, sockaddr* from, int* fromlen,
                            MfcSocketAPI::ReceiveFromFn nativeReceive,
                            QqtSocketObservation::Api api = QqtSocketObservation::Api::RecvFrom) {
        QqtReceiveProgress::Mark(QqtReceiveProgress::Phase::BeforeGeneration);
        const auto token = Instance().generations.Enter(socket);
        QqtReceiveProgress::Mark(QqtReceiveProgress::Phase::AfterGeneration);
        // recvfrom also accepts stream sockets. Datagram staging must never
        // consume TCP bytes beyond the caller's requested stream prefix.
        return QqtSocketObservation::ReceiveCall(api, socket, buffer, length, flags,
            [&](const QqtSocketObservation::ReceiveObservation& observation, bool& datagram) {
                datagram = IsDatagram(socket);
                if (!datagram) return QqtSocketObservation::RawCall(observation, nativeReceive, socket, buffer, length, flags, from, fromlen);
                return ReceiveDatagramUsing(token, buffer, length, flags, from, fromlen, nativeReceive, observation);
            });
    }
    // Call only after SO_TYPE confirmed a datagram; connected entry points
    // already perform that check and must not query the same socket twice.
    static int ReceiveDatagramUsing(SocketToken token, char* buffer, int length, int flags, sockaddr* from, int* fromlen,
                                    MfcSocketAPI::ReceiveFromFn nativeReceive,
                                    const QqtSocketObservation::ReceiveObservation& observation = {}) {
        const SOCKET socket = token.socket;
        // Preserve Winsock's preflight failure (and queued datagram) for invalid
        // IPv4 output-address capacity. Internal control parsing must not consume
        // a packet that the original call would reject before receiving it.
        if (length < 0 || !buffer || (from && (!fromlen || *fromlen < static_cast<int>(sizeof(sockaddr_in)))))
            return QqtSocketObservation::RawCall(observation, nativeReceive, socket, buffer, length, flags, from, fromlen);
        QqtReceiveProgress::Mark(QqtReceiveProgress::Phase::BeforePoll);
        Poll(token);
        QqtReceiveProgress::Mark(QqtReceiveProgress::Phase::AfterPoll);
        // A compressed envelope may fit a caller's buffer while its native
        // datagram does not. Receive its complete bounded representation first,
        // then reproduce Winsock's original prefix + WSAEMSGSIZE semantics.
        std::array<char, QqtRelayCompression::MaxSize> staging{};
        char* receivedBuffer = length < static_cast<int>(staging.size()) ? staging.data() : buffer;
        const int receiveCapacity = length < static_cast<int>(staging.size()) ? static_cast<int>(staging.size()) : length;
        for (unsigned attempt = 0; attempt < 8; ++attempt) {
            if (attempt && !Instance().generations.Current(token)) break;
            sockaddr_storage source{};
            int sourceLength = sizeof(source);
            int received =
                QqtSocketObservation::RawCall(observation, nativeReceive, socket, receivedBuffer, receiveCapacity,
                    flags, reinterpret_cast<sockaddr *>(&source), &sourceLength);
            if (received == SOCKET_ERROR) {
                const int error = WSAGetLastError();
                if (error == WSAEMSGSIZE)
                    return CopyReceivedDatagram(receivedBuffer, receiveCapacity, true, buffer, length,
                        reinterpret_cast<const sockaddr*>(&source), sourceLength, from, fromlen);
                return received;
            }
            QqtReceiveProgress::PhaseScope codecProgress(QqtReceiveProgress::Phase::BeforeCodec,QqtReceiveProgress::Phase::AfterCodec);
            const char* deliveredBuffer = receivedBuffer;
            QqtRelayCompression::Bytes native;
            if (received >= 4 && (QqtRelayCompression::IsControl(reinterpret_cast<const unsigned char*>(receivedBuffer), received) ||
                                  QqtRelayCompression::IsData(reinterpret_cast<const unsigned char*>(receivedBuffer), received))) {
                if (QqtRelayCompression::IsControl(reinterpret_cast<const unsigned char*>(receivedBuffer), received))
                    QqtSocketObservation::Control(observation, QqtSocketObservation::ControlKind::QRC, !(flags & MSG_PEEK));
                QqtRelayCompression::Actions responses;
                auto result = QqtRelayCompression::ReceiveResult::Drop;
                Instance().generations.Commit(token, [&] {
                    if (source.ss_family == AF_INET) result = Instance().compression.Receive(socket,
                        reinterpret_cast<const unsigned char*>(receivedBuffer), static_cast<size_t>(received),
                        *reinterpret_cast<const sockaddr_in*>(&source), GetTickCount64(),
                        QqtAdventureSecurity::NativeHooks::Instance().adapter.Stage(), native, responses);
                });
                SendCompressionActions(token, responses);
                if (result == QqtRelayCompression::ReceiveResult::Data) {
                    QqtSocketObservation::Decompressed(observation);
                    deliveredBuffer = reinterpret_cast<const char*>(native.data());
                    received = static_cast<int>(native.size());
                } else {
                    if (flags & MSG_PEEK) break;
                    continue; // Never expose extension or invalid frames to QQTPPP.
                }
            }
            if (QqtNPCIntent::Is(reinterpret_cast<const unsigned char*>(deliveredBuffer),static_cast<size_t>(received))) {
                if (!(flags & MSG_PEEK) && source.ss_family==AF_INET) {
                    Instance().generations.Commit(token,[&] {
                        Instance().npcIntent.Receive(socket,reinterpret_cast<const unsigned char*>(deliveredBuffer),static_cast<size_t>(received),
                            *reinterpret_cast<const sockaddr_in*>(&source),GetTickCount64(),QqtAdventureSecurity::NativeHooks::Instance().adapter.Stage());
                    });
                }
                if (flags & MSG_PEEK) break;
                continue; // Never expose a new-protocol frame to the legacy decoder.
            }
            if (received >= 4 && std::memcmp(deliveredBuffer, "QDP1", 4) == 0) {
                QqtSocketObservation::Control(observation, QqtSocketObservation::ControlKind::QDP, !(flags & MSG_PEEK));
                if (source.ss_family == AF_INET) {
                    QqtPeerTransport::Actions actions;
                    Instance().generations.Commit(token, [&] {
                        Instance().directProbe.Receive(socket, reinterpret_cast<const unsigned char*>(deliveredBuffer), static_cast<size_t>(received),
                            *reinterpret_cast<const sockaddr_in*>(&source), GetTickCount64(), QqtPeerTransport::UnixSeconds(),
                            QqtAdventureSecurity::NativeHooks::Instance().adapter.Stage(), actions);
                    });
                    SendDirectActions(token, actions);
                }
                if (flags & MSG_PEEK) break;
                continue; // Never hand extension controls to the old receiver.
            }
            if (received >= 4 && std::memcmp(deliveredBuffer, "QRV1", 4) == 0) {
                QqtSocketObservation::Control(observation, QqtSocketObservation::ControlKind::QRV, !(flags & MSG_PEEK));
                if (received == static_cast<int>(QqtUDPRendezvous::Size) && source.ss_family == AF_INET) {
                    QqtUDPRendezvous::Packet input{}, response{};
                    std::memcpy(input.data(), deliveredBuffer, input.size());
                    bool ready = false;
                    Instance().generations.Commit(token, [&] {
                        if (input[14] == 4)
                            Instance().rendezvous.Acknowledge(socket, input, *reinterpret_cast<const sockaddr_in*>(&source), GetTickCount64());
                        else ready = Instance().rendezvous.Confirm(socket, input, *reinterpret_cast<const sockaddr_in*>(&source), GetTickCount64(), response);
                    });
                    if (ready) EmitControl(token, response.data(), response.size(), reinterpret_cast<const sockaddr*>(&source), sourceLength);
                }
                if (flags & MSG_PEEK) break;
                continue; // Separate control never occupies a native packet/ACK slot.
            }
            if (received < 4 || std::memcmp(deliveredBuffer, "QUR1", 4) != 0) {
                // Preflight a complete ordinary frame before successful delivery to QQTPPP.
                if (Instance().receivePreflightEnabled_.load() && Qqt4CrashguardB::InspectOrdinaryDatagram(
                        reinterpret_cast<const unsigned char*>(deliveredBuffer),
                        static_cast<size_t>(received)).Rejected()) {
                    QqtSocketObservation::Rejected(observation);
                    if (flags & MSG_PEEK) break;
                    continue;
                }
                return CopyReceivedDatagram(deliveredBuffer, received, false, buffer, length,
                    reinterpret_cast<const sockaddr*>(&source), sourceLength, from, fromlen);
            }
            QqtSocketObservation::Control(observation, QqtSocketObservation::ControlKind::QUR, !(flags & MSG_PEEK));
            if (received == static_cast<int>(Size) && source.ss_family == AF_INET) {
                Packet input{}, response{};
                std::memcpy(input.data(), deliveredBuffer, Size);
                bool ready = false;
                Instance().generations.Commit(token, [&] {
                    if (input[4] == 4)
                        Instance().adapter.Acknowledge(socket, input, *reinterpret_cast<const sockaddr_in*>(&source), GetTickCount64());
                    else ready = Instance().adapter.Confirm(socket, input, *reinterpret_cast<const sockaddr_in*>(&source), GetTickCount64(), response);
                });
                if (ready) EmitControl(token, response.data(), response.size(), reinterpret_cast<const sockaddr*>(&source), sourceLength);
            }
            // Native sockets are nonblocking. MSG_PEEK is not used by this transport;
            // do not spin forever should a caller introduce it in the future.
            if (flags & MSG_PEEK)
                break;
        }
        WSASetLastError(WSAEWOULDBLOCK);
        return SOCKET_ERROR;
    }

    // Ordinary buffer delivery only: independently testable without game stage,
    // any native provider or protected game state.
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

  private:
    std::atomic<bool> receivePreflightEnabled_{true};
    std::atomic<bool> mfcSendObservationEnabled_{true};
    void ConfigureMfcSendObservationFromEnvironment() {
        // C only isolates observation on the two added MFC send paths. Keep
        // receive/control decoding and successful-close cleanup installed: a
        // socket may also use the old imports and negotiate compression there.
        // Read before installation, never reconfigure an installed session.
        wchar_t option[4]{};
        const DWORD count = GetEnvironmentVariableW(L"QQT_MFC_SEND_OBSERVE", option, 4);
        mfcSendObservationEnabled_.store(!(count == 1 && option[0] == L'0'));
    }
    static bool IsDatagram(SOCKET socket) {
        const int previous = WSAGetLastError();
        int type = 0, size = sizeof(type);
        const bool result = ::getsockopt(socket, SOL_SOCKET, SO_TYPE, reinterpret_cast<char*>(&type), &size) == 0 &&
                            type == SOCK_DGRAM;
        WSASetLastError(previous);
        return result;
    }
    static void ForgetTransport(SOCKET socket) {
        Instance().adapter.ForgetSocket(socket);
        Instance().rendezvous.ForgetSocket(socket);
        Instance().directProbe.ForgetSocket(socket);
        Instance().npcIntent.ForgetSocket(socket);
        Instance().compression.ForgetSocket(socket);
    }
    static void RegisterCreation(SOCKET socket) {
        // Independent of the routing registry lock and its numeric generation.
        QqtSocketRegistrationObservation::Created(socket);
        Instance().generations.Created(socket, [](SOCKET created) {
            ForgetTransport(created);
            QqtSocketObservation::ObservedCreation(created);
        });
    }
    static void EmitControl(SocketToken token, const unsigned char* data, size_t size, const sockaddr* to, int tolen) {
#ifdef QQT_SOCKET_GENERATION_TEST
        if (beforeControlForTest) beforeControlForTest(token.socket);
#endif
        // Never reacquire a new token here. The action belongs to its original
        // entry even if this numeric handle now denotes a different socket.
        // Validation is not an OS lifetime pin: caller synchronization still
        // must exclude closesocket while any Winsock call uses this handle.
        if (!Instance().generations.Current(token)) return;
        ::sendto(token.socket, reinterpret_cast<const char*>(data), static_cast<int>(size), 0, to, tolen);
    }
    static void Poll(SocketToken token) {
        const int previous = WSAGetLastError();
        const SOCKET socket = token.socket;
        QqtUDPRendezvous::Packet peerProbe{}; sockaddr_in peerServer{}; bool peerReady = false;
        Instance().generations.Commit(token, [&] {
            peerReady = Instance().rendezvous.Poll(socket, GetTickCount64(), peerProbe, peerServer);
        });
        if (peerReady) EmitControl(token, peerProbe.data(), peerProbe.size(), reinterpret_cast<const sockaddr*>(&peerServer), sizeof(peerServer));
        Packet probe{}; sockaddr_in server{}; bool ready = false;
        Instance().generations.Commit(token, [&] {
            ready = Instance().adapter.Poll(socket, GetTickCount64(), probe, server,
                QqtAdventureSecurity::NativeHooks::Instance().adapter.Stage());
        });
        if (ready) EmitControl(token, probe.data(), probe.size(), reinterpret_cast<const sockaddr*>(&server), sizeof(server));
        PollDirect(token);
        PollNPCIntent(token);
        PollCompression(token);
        WSASetLastError(previous);
    }
    static void PollCompression(SocketToken token) {
        if (!Instance().compression.Enabled()) return;
        const int previous = WSAGetLastError();
        QqtRelayCompression::Actions actions;
        Instance().generations.Commit(token, [&] {
            Instance().compression.Poll(token.socket, GetTickCount64(),
                QqtAdventureSecurity::NativeHooks::Instance().adapter.Stage(), actions);
        });
        SendCompressionActions(token, actions);
        WSASetLastError(previous);
    }
    static void SendCompressionActions(SocketToken token, const QqtRelayCompression::Actions& actions) {
        const int previous = WSAGetLastError();
        for (const auto& action : actions)
            EmitControl(token, action.data.data(), action.data.size(), reinterpret_cast<const sockaddr*>(&action.address), sizeof(action.address));
        WSASetLastError(previous);
    }
    static void SendDirectActions(SocketToken token, const QqtPeerTransport::Actions& actions) {
        for (const auto& action : actions)
            EmitControl(token, action.data.data(), action.data.size(), reinterpret_cast<const sockaddr*>(&action.address), sizeof(action.address));
    }
    static void PollDirect(SocketToken token) {
        if (!Instance().directProbe.Enabled()) return;
        const int previous = WSAGetLastError();
        QqtPeerTransport::Actions actions;
        Instance().generations.Commit(token, [&] {
            Instance().directProbe.Poll(token.socket, GetTickCount64(), QqtPeerTransport::UnixSeconds(),
                QqtAdventureSecurity::NativeHooks::Instance().adapter.Stage(), actions);
        });
        SendDirectActions(token, actions);
        WSASetLastError(previous);
    }
    static void PollNPCIntent(SocketToken token) {
        if(!Instance().npcIntent.Enabled())return;
        const auto previous=QqtSocketObservation::SocketErrors::Capture();
        QqtPeerTransport::Actions actions;
        Instance().generations.Commit(token,[&] {
            Instance().npcIntent.Poll(token.socket,GetTickCount64(),QqtAdventureSecurity::NativeHooks::Instance().adapter.Stage(),actions);
        });
        SendDirectActions(token,actions);previous.Restore();
    }
    SRWLOCK lock_ = SRWLOCK_INIT;
    bool installed_ = false;
    std::atomic<bool> registrationAttempted_{false};
    std::atomic<AsyncSelectFn> mfcAsyncSelect_{nullptr};
    void ConfigureOptionalRegistration() {
        QqtSocketRegistrationObservation::PreserveErrors errors;
        if (registrationAttempted_.exchange(true, std::memory_order_acq_rel)) return;
        QqtSocketRegistrationObservation::ConfigureFromEnvironment();
        if (!QqtSocketRegistrationObservation::Active()) return;
        bool ten = false, mfc = false;
        // Two optional transactions. Failure never rolls back or changes the
        // result of the existing six-slot MFC / ordinary recovery installation.
        try {
            std::vector<Slot> slots;
            ten = AppendWS2AsyncSelectImport(LocalModule(L"TenQQt.dll"), slots,
                reinterpret_cast<ULONG_PTR>(&AsyncSelect)) && Commit(slots);
        } catch (...) { ten = false; }
        QqtSocketRegistrationObservation::Coverage(QqtSocketRegistrationObservation::TenQQtCoverage, ten);
        try {
            const auto native = LegacyAsyncSelect();
            if (native) {
                mfcAsyncSelect_.store(native, std::memory_order_release);
                std::vector<Slot> slots;
                mfc = AppendMfcAsyncSelectImport(LocalModule(L"MFC42.DLL"), LocalModule(L"vqqsdl.dll"), slots,
                    reinterpret_cast<ULONG_PTR>(&MfcAsyncSelect)) && Commit(slots);
            }
        } catch (...) { mfc = false; }
        QqtSocketRegistrationObservation::Coverage(QqtSocketRegistrationObservation::MfcCoverage, mfc);
    }
    static HMODULE LocalModule(const wchar_t *name) {
        if (auto loaded = GetModuleHandleW(name))
            return loaded;
        wchar_t path[MAX_PATH]{};
        const DWORD count = GetModuleFileNameW(nullptr, path, MAX_PATH);
        if (!count || count >= MAX_PATH)
            return nullptr;
        auto slash = std::wcsrchr(path, L'\\');
        if (!slash || static_cast<size_t>(slash + 1 - path) + std::wcslen(name) >= MAX_PATH)
            return nullptr;
        if (wcscpy_s(slash + 1, MAX_PATH - static_cast<size_t>(slash + 1 - path), name))
            return nullptr;
        return LoadLibraryExW(path, nullptr, LOAD_WITH_ALTERED_SEARCH_PATH);
    }
    struct Slot {
        ULONG_PTR *address;
        ULONG_PTR original, replacement;
        DWORD protection = 0;
        bool changed = false;
    };
    static bool InspectMfc(HMODULE module, HMODULE sibling, std::vector<Slot>& pending) {
        const std::array<ULONG_PTR,6> replacements = {reinterpret_cast<ULONG_PTR>(&MfcSend),
            reinterpret_cast<ULONG_PTR>(&MfcClose),reinterpret_cast<ULONG_PTR>(&MfcReceive),
            reinterpret_cast<ULONG_PTR>(&MfcSendConnected),reinterpret_cast<ULONG_PTR>(&MfcReceiveConnected),reinterpret_cast<ULONG_PTR>(&MfcCreate)};
        return AppendMfcSocketImports(module, sibling, pending, replacements);
    }
    static bool Commit(std::vector<Slot> &slots, int failAfter = -1) {
        // Make all pages writable first. Keep them writable through rollback,
        // then restore in reverse order (several slots can share one page).
        QqtMemoryPatchObservationV2::WriteGuard observations[128];
        const size_t observedCount = slots.size() < 128 ? slots.size() : 128;
        for (size_t i = 0; i < observedCount; ++i)
            observations[i].Begin(18, slots[i].address, &slots[i].replacement, sizeof(ULONG_PTR));
        if (slots.size() > observedCount) {
            QqtMemoryPatchObservationV2::WriteGuard overflow(18, nullptr, nullptr, 0);
        }
        bool observationProtectionRestored = true;
        size_t prepared = 0;
        for (; prepared < slots.size(); ++prepared)
            if (!VirtualProtect(slots[prepared].address, sizeof(ULONG_PTR), PAGE_READWRITE,
                                &slots[prepared].protection))
                break;
        bool ok = prepared == slots.size();
        if (ok) {
            for (size_t i = 0; i < slots.size(); ++i) {
                auto &slot = slots[i];
                if (static_cast<int>(i) == failAfter) {
                    ok = false;
                    break;
                }
                if (slot.original == slot.replacement)
                    continue;
                const auto previous = InterlockedCompareExchangePointer(
                    reinterpret_cast<PVOID volatile *>(slot.address),
                    reinterpret_cast<PVOID>(slot.replacement), reinterpret_cast<PVOID>(slot.original));
                if (reinterpret_cast<ULONG_PTR>(previous) != slot.original) {
                    ok = false;
                    break;
                }
                slot.changed = true;
            }
        }
        if (!ok)
            for (auto it = slots.rbegin(); it != slots.rend(); ++it)
                if (it->changed)
                    InterlockedCompareExchangePointer(reinterpret_cast<PVOID volatile *>(it->address),
                                                      reinterpret_cast<PVOID>(it->original),
                                                      reinterpret_cast<PVOID>(it->replacement));
        while (prepared) {
            auto &slot = slots[--prepared];
            DWORD unused = 0;
            const BOOL observationRestored = VirtualProtect(slot.address, sizeof(ULONG_PTR), slot.protection, &unused);
            observationProtectionRestored = observationRestored != FALSE && observationProtectionRestored;
        }
        for (size_t i = 0; i < observedCount; ++i)
            observations[i].Complete(ok && observationProtectionRestored);
        return ok;
    }
    static bool InspectModule(HMODULE module, std::vector<Slot> &pending) {
        if (!module)
            return false;
        auto base = reinterpret_cast<unsigned char *>(module);
        auto dos = reinterpret_cast<const IMAGE_DOS_HEADER *>(base);
        if (dos->e_magic != IMAGE_DOS_SIGNATURE || dos->e_lfanew <= 0 || dos->e_lfanew > 4096)
            return false;
        auto nt = reinterpret_cast<const IMAGE_NT_HEADERS *>(base + dos->e_lfanew);
        if (nt->Signature != IMAGE_NT_SIGNATURE || nt->OptionalHeader.Magic != IMAGE_NT_OPTIONAL_HDR32_MAGIC)
            return false;
        const auto size = nt->OptionalHeader.SizeOfImage;
        const auto dir = nt->OptionalHeader.DataDirectory[IMAGE_DIRECTORY_ENTRY_IMPORT];
        if (!dir.VirtualAddress || dir.VirtualAddress >= size || dir.Size > size - dir.VirtualAddress)
            return false;
        bool sent = false, received = false, closed = false, selected = false;
        auto descriptor = reinterpret_cast<const IMAGE_IMPORT_DESCRIPTOR *>(base + dir.VirtualAddress);
        for (size_t n = 0; n < dir.Size / sizeof(*descriptor) && descriptor[n].Name; ++n) {
            const auto &d = descriptor[n];
            if (d.Name >= size || !d.OriginalFirstThunk || d.OriginalFirstThunk >= size ||
                d.FirstThunk >= size)
                return false;
            if (_stricmp(reinterpret_cast<const char *>(base + d.Name), "WS2_32.dll"))
                continue;
            auto names = reinterpret_cast<const IMAGE_THUNK_DATA *>(base + d.OriginalFirstThunk);
            auto slots = reinterpret_cast<IMAGE_THUNK_DATA *>(base + d.FirstThunk);
            const size_t limit =
                (size - (d.FirstThunk > d.OriginalFirstThunk ? d.FirstThunk : d.OriginalFirstThunk)) /
                sizeof(*names);
            for (size_t i = 0; i < limit && names[i].u1.AddressOfData; ++i) {
                const auto value = names[i].u1.AddressOfData;
                const bool ordinal = IMAGE_SNAP_BY_ORDINAL(value) != 0;
                if (!ordinal && (value >= size || size - value < 3))
                    return false;
                const char *function = ordinal ? "" : reinterpret_cast<const char *>(base + value + 2);
                ULONG_PTR expected = 0, replacement = 0;
                if ((ordinal && IMAGE_ORDINAL(value) == 3) ||
                    (!ordinal && !std::strcmp(function, "closesocket"))) {
                    closed = true;
                    expected = reinterpret_cast<ULONG_PTR>(&::closesocket);
                    replacement = reinterpret_cast<ULONG_PTR>(&Close);
                }
                if ((ordinal && IMAGE_ORDINAL(value) == 20) ||
                    (!ordinal && !std::strcmp(function, "sendto"))) {
                    sent = true;
                    expected = reinterpret_cast<ULONG_PTR>(&::sendto);
                    replacement = reinterpret_cast<ULONG_PTR>(&Send);
                }
                if ((ordinal && IMAGE_ORDINAL(value) == 19) ||
                    (!ordinal && !std::strcmp(function, "send"))) {
                    expected = reinterpret_cast<ULONG_PTR>(&::send);
                    replacement = reinterpret_cast<ULONG_PTR>(&SendConnected);
                }
                if ((ordinal && IMAGE_ORDINAL(value) == 16) ||
                    (!ordinal && !std::strcmp(function, "recv"))) {
                    expected = reinterpret_cast<ULONG_PTR>(&::recv);
                    replacement = reinterpret_cast<ULONG_PTR>(&ReceiveConnected);
                }
                if ((ordinal && IMAGE_ORDINAL(value) == 17) ||
                    (!ordinal && !std::strcmp(function, "recvfrom"))) {
                    received = true;
                    expected = reinterpret_cast<ULONG_PTR>(&::recvfrom);
                    replacement = reinterpret_cast<ULONG_PTR>(&Receive);
                }
                if ((ordinal && IMAGE_ORDINAL(value) == 18) ||
                    (!ordinal && !std::strcmp(function, "select"))) {
                    selected = true;
                    expected = reinterpret_cast<ULONG_PTR>(&::select);
                    replacement = reinterpret_cast<ULONG_PTR>(&Select);
                }
                if ((ordinal && IMAGE_ORDINAL(value) == 23) || (!ordinal && !std::strcmp(function, "socket"))) {
                    expected = reinterpret_cast<ULONG_PTR>(&::socket);
                    replacement = reinterpret_cast<ULONG_PTR>(&Create);
                }
                if (!ordinal && !std::strcmp(function, "WSASocketA")) {
                    expected = reinterpret_cast<ULONG_PTR>(&::WSASocketA);
                    replacement = reinterpret_cast<ULONG_PTR>(&WSACreateA);
                }
                if (!ordinal && !std::strcmp(function, "WSASocketW")) {
                    expected = reinterpret_cast<ULONG_PTR>(&::WSASocketW);
                    replacement = reinterpret_cast<ULONG_PTR>(&WSACreateW);
                }
                if (expected) {
                    const auto current = slots[i].u1.Function;
                    if (current != expected && current != replacement)
                        return false;
                    pending.push_back({&slots[i].u1.Function, current, replacement});
                }
            }
        }
        return sent && received && closed && selected;
    }
};
} // namespace QqtUDPRecovery
