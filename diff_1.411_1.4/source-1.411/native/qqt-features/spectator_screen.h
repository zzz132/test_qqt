#pragma once
#include "spectator_cadence.h"
#include "screen_content_rect.h"
// Shared by both verified client variants. Only the battle viewport supplied
// by our D3D8 adapter is accepted; this module never captures a desktop/window.
#include <winsock2.h>
#include <iphlpapi.h>
#include <objidl.h>
#include <gdiplus.h>
#include <atomic>
#include <vector>
#include <string>
#include "spectator_frame_snapshot.h"
#include "spectator_roster.h"
#include "spectator_names.h"
#include "spectator_name_painter.h"
#include "contest_telemetry.h"
#include "scene_replay_receiver.h"
#include "spectator_replay_status.h"
#ifdef _MSC_VER
#pragma comment(lib, "Ws2_32.lib")
#pragma comment(lib, "Iphlpapi.lib")
#pragma comment(lib, "Gdiplus.lib")
#pragma comment(lib, "Ole32.lib")
#pragma comment(lib, "Gdi32.lib")
#endif

namespace QqtScenePublisher { inline void Reset(); }
namespace QqtScreen {
constexpr size_t Pixels = 600 * 520;
struct State {
    SRWLOCK lock = SRWLOCK_INIT;
    std::atomic<unsigned> generation{0}, mode{0}, status{0}, count{0};
    std::atomic<ULONGLONG> heartbeat{0}, frameAt{0};
    std::atomic<bool> wanted{false};
    std::atomic<bool> replayTerminal{false}, replayComplete{false};
    QqtReplayStatus::State replay; // guarded by lock, separate from live status
    std::atomic<SOCKET> socket{INVALID_SOCKET};
    std::string ticket;
    sockaddr_in endpoint{};
    std::vector<uint32_t> outgoing;
    QqtScreenFrameSnapshot::Pointer incoming;
    std::string outgoingRoster, incomingRoster;
    std::string outgoingNames, incomingNames;
    std::vector<QqtScreenNames::Name> pendingNames; // render thread only
    ULONGLONG outgoingAt = 0; // guarded by lock; idle buffers cannot prove readiness
    bool outgoingFullView = false; // guarded by lock, paired with outgoing pixels
    bool frameBoundaryAvailable = false;
    bool namesVisible = true, f8Down = true;
    unsigned rosterVersion = 0;
    unsigned incomingVersion = 0;
    HANDLE event = CreateEventW(nullptr, FALSE, FALSE, nullptr);
};
inline State& Get() { static auto* state = new State; return *state; }
inline void NameKey(State& s, bool focused, bool down) {
    if(s.mode==2 && focused && down && !s.f8Down){s.namesVisible=!s.namesVisible;++s.incomingVersion;}
    s.f8Down=down || !focused;
}
inline void Stop() {
    auto& s = Get();
    AcquireSRWLockExclusive(&s.lock);
    s.mode = 0; s.wanted = false; ++s.generation;
    s.replayTerminal = false; s.replayComplete = false; s.replay = {};
    SOCKET socket = s.socket.load();
    if (socket != INVALID_SOCKET) shutdown(socket, SD_BOTH);
    s.ticket.clear(); s.outgoing.clear(); s.incoming.reset();
    s.outgoingRoster.clear(); s.incomingRoster.clear(); ++s.rosterVersion;
    s.pendingNames.clear(); s.outgoingNames.clear(); s.incomingNames.clear();
    s.frameBoundaryAvailable = false;
    s.namesVisible = true; s.f8Down = true;
    ReleaseSRWLockExclusive(&s.lock);
    SetEvent(s.event);
    QqtScenePublisher::Reset();
    QqtSceneReplay::Reset();
}
inline bool Endpoint(int port, sockaddr_in& result) {
    // Resolve the existing authenticated game connection, including NAT.
    // No new address supplied by a chat message is ever trusted.
    DWORD size = 0;
    GetExtendedTcpTable(nullptr, &size, FALSE, AF_INET, TCP_TABLE_OWNER_PID_ALL, 0);
    if (!size || size > 8 * 1024 * 1024) return false;
    std::vector<unsigned char> bytes(size);
    if (GetExtendedTcpTable(bytes.data(), &size, FALSE, AF_INET, TCP_TABLE_OWNER_PID_ALL, 0) != NO_ERROR) return false;
    auto* table = reinterpret_cast<MIB_TCPTABLE_OWNER_PID*>(bytes.data());
    bool found = false;
    for (DWORD i = 0; i < table->dwNumEntries; ++i) {
        const auto& row = table->table[i];
        if (row.dwOwningPid != GetCurrentProcessId() || row.dwState != MIB_TCP_STATE_ESTAB || ntohs(WORD(row.dwRemotePort)) != port) continue;
        if (found && result.sin_addr.s_addr != row.dwRemoteAddr) return false;
        result.sin_family = AF_INET; result.sin_port = WORD(row.dwRemotePort);
        result.sin_addr.s_addr = row.dwRemoteAddr; found = true;
    }
    return found;
}
inline bool Transfer(SOCKET sock, void* buffer, int size, bool sendData) {
    auto* data = static_cast<char*>(buffer);
    while (size) {
        int n = sendData ? send(sock, data, size, 0) : recv(sock, data, size, 0);
        if (n <= 0) return false;
        data += n; size -= n;
    }
    return true;
}
inline std::vector<unsigned char> Encode(std::vector<uint32_t>& pixels, const CLSID& encoder, size_t extraReserve = 0) {
    if (pixels.size() != Pixels || extraReserve > QqtScreenContentRect::Reserve) return {};
    Gdiplus::Bitmap bitmap(600, 520, 600 * 4, PixelFormat32bppRGB, reinterpret_cast<BYTE*>(pixels.data()));
    for (ULONG quality : {80ul, 65ul, 45ul, 28ul, 15ul}) {
        IStream* stream = nullptr;
        if (FAILED(CreateStreamOnHGlobal(nullptr, TRUE, &stream))) return {};
        Gdiplus::EncoderParameters parameters{};
        parameters.Count = 1;
        parameters.Parameter[0].Guid = Gdiplus::EncoderQuality;
        parameters.Parameter[0].Type = Gdiplus::EncoderParameterValueTypeLong;
        parameters.Parameter[0].NumberOfValues = 1;
        parameters.Parameter[0].Value = &quality;
        std::vector<unsigned char> result;
        if (bitmap.Save(stream, &encoder, &parameters) == Gdiplus::Ok) {
            STATSTG stat{};
            if (SUCCEEDED(stream->Stat(&stat, STATFLAG_NONAME)) && !stat.cbSize.HighPart && stat.cbSize.LowPart <= 60000 - QqtScreenRoster::Reserve - QqtScreenNames::Reserve - extraReserve) {
                result.resize(stat.cbSize.LowPart);
                LARGE_INTEGER zero{}; ULONG read = 0;
                stream->Seek(zero, STREAM_SEEK_SET, nullptr);
                if (FAILED(stream->Read(result.data(), DWORD(result.size()), &read)) || read != result.size()) result.clear();
            }
        }
        stream->Release();
        if (!result.empty()) return result;
    }
    return {};
}
inline bool Decode(const unsigned char* data, size_t size, std::vector<uint32_t>& pixels) {
    if (size == 0 || size > 60000) return false;
    IStream* stream = nullptr;
    if (FAILED(CreateStreamOnHGlobal(nullptr, TRUE, &stream))) return false;
    ULONG written = 0; LARGE_INTEGER zero{};
    bool okay = SUCCEEDED(stream->Write(data, ULONG(size), &written)) && written == size;
    stream->Seek(zero, STREAM_SEEK_SET, nullptr);
    {
        Gdiplus::Bitmap bitmap(stream);
        okay = okay && bitmap.GetLastStatus() == Gdiplus::Ok && bitmap.GetWidth() == 600 && bitmap.GetHeight() == 520;
        Gdiplus::Rect rect(0, 0, 600, 520); Gdiplus::BitmapData bits{};
        if (okay && bitmap.LockBits(&rect, Gdiplus::ImageLockModeRead, PixelFormat32bppARGB, &bits) == Gdiplus::Ok) {
            pixels.resize(Pixels);
            for (int y = 0; y < 520; ++y) std::memcpy(pixels.data() + y * 600, static_cast<BYTE*>(bits.Scan0) + y * bits.Stride, 2400);
            bitmap.UnlockBits(&bits);
        } else okay = false;
    }
    stream->Release();
    return okay;
}
inline SOCKET Connect(const sockaddr_in& endpoint) {
    SOCKET sock = socket(AF_INET, SOCK_STREAM, IPPROTO_TCP);
    if (sock == INVALID_SOCKET) return sock;
    u_long nonblocking = 1; ioctlsocket(sock, FIONBIO, &nonblocking);
    int result = connect(sock, reinterpret_cast<const sockaddr*>(&endpoint), sizeof(endpoint));
    if (result != 0 && WSAGetLastError() == WSAEWOULDBLOCK) {
        fd_set writeSet, errorSet; FD_ZERO(&writeSet); FD_ZERO(&errorSet);
        FD_SET(sock, &writeSet); FD_SET(sock, &errorSet); timeval timeout{1, 0};
        result = select(0, nullptr, &writeSet, &errorSet, &timeout) > 0 && FD_ISSET(sock, &writeSet) && !FD_ISSET(sock, &errorSet) ? 0 : -1;
    }
    if (result) { closesocket(sock); return INVALID_SOCKET; }
    nonblocking = 0; ioctlsocket(sock, FIONBIO, &nonblocking);
    DWORD timeout = 1500;
    setsockopt(sock, SOL_SOCKET, SO_RCVTIMEO, reinterpret_cast<const char*>(&timeout), sizeof(timeout));
    setsockopt(sock, SOL_SOCKET, SO_SNDTIMEO, reinterpret_cast<const char*>(&timeout), sizeof(timeout));
    return sock;
}
inline uint64_t Microseconds() {
    static const uint64_t frequency = []() { LARGE_INTEGER v{}; QueryPerformanceFrequency(&v); return uint64_t(v.QuadPart); }();
    LARGE_INTEGER v{}; QueryPerformanceCounter(&v);
    const uint64_t counter = uint64_t(v.QuadPart);
    return counter / frequency * 1000000 + counter % frequency * 1000000 / frequency;
}
inline void WaitFrame(HANDLE event, HANDLE timer, uint64_t microseconds) {
    if (!microseconds) return;
    if (timer) {
        LARGE_INTEGER due{}; due.QuadPart = -LONGLONG(microseconds * 10);
        if (SetWaitableTimer(timer, &due, 0, nullptr, nullptr, FALSE)) {
            const HANDLE handles[]{event, timer};
            WaitForMultipleObjects(2, handles, FALSE, INFINITE); return;
        }
    }
    WaitForSingleObject(event, DWORD((microseconds + 999) / 1000));
}
}
#include "scene_publisher.h"
namespace QqtScreen {
inline DWORD WINAPI Worker(void*) {
    auto& s = Get();
    WSADATA sockets{}; WSAStartup(MAKEWORD(2, 2), &sockets);
    Gdiplus::GdiplusStartupInput input; ULONG_PTR gdiplus = 0;
    if (Gdiplus::GdiplusStartup(&gdiplus, &input, nullptr) != Gdiplus::Ok) return 0;
    CLSID jpeg{0x557cf401, 0x1a04, 0x11d3, {0x9a, 0x73, 0, 0, 0xf8, 0x1e, 0xf3, 0x2e}};
    // Per-worker high-resolution wait; no global Windows timer change.
    HANDLE frameTimer = CreateWaitableTimerExW(nullptr, nullptr, 0x2, TIMER_ALL_ACCESS);
    for (;;) {
        if (!s.mode.load() || s.replayTerminal.load()) { WaitForSingleObject(s.event, 1000); continue; }
        unsigned generation = s.generation.load(), mode = s.mode.load();
        AcquireSRWLockShared(&s.lock);
        std::string ticket = s.ticket; sockaddr_in endpoint = s.endpoint;
        ReleaseSRWLockShared(&s.lock);
        SOCKET sock = Connect(endpoint);
        AcquireSRWLockExclusive(&s.lock);
        if (generation != s.generation.load()) {
            if (sock != INVALID_SOCKET) closesocket(sock);
            ReleaseSRWLockExclusive(&s.lock); continue;
        }
        if (sock == INVALID_SOCKET) {
            if (mode == 2) s.replay.Fail();
            s.status = 3; s.mode = 0;
            ReleaseSRWLockExclusive(&s.lock); continue;
        }
        s.socket = sock; s.status = 1;
        ReleaseSRWLockExclusive(&s.lock);
        uint32_t sequence = 0;
        uint32_t sceneTransfer=0;
        uint32_t sceneSequence=0;
        const unsigned replayEpoch=QqtSceneReplay::Get().epoch.load();
        bool replayBurst=false;
        std::set<std::string> sceneSent;
        QqtScreenCadence::Clock cadence;
        while (generation == s.generation.load() && s.mode.load() == mode) {
            std::vector<unsigned char> payload;
            QqtContest::Hit hit{};
            const bool damage=mode==1 && QqtContest::Peek(hit);
            if (!replayBurst && !damage && (mode == 2 || s.wanted || QqtScenePublisher::Get().wanted)) {
                if (!cadence.Ready(Microseconds())) {
                    WaitFrame(s.event, frameTimer, cadence.WaitMicroseconds(Microseconds()));
                    continue;
                }
            }
            if(!damage && mode==1 && QqtScenePublisher::Get().wanted && GetTickCount64()-s.heartbeat.load()<250) {
                unsigned char answer='S';
                if(!QqtScenePublisher::Pump(sock,ticket,sceneSent,sceneTransfer,sceneSequence,answer))break;
            }
            if (!damage && mode == 1 && s.wanted && GetTickCount64() - s.heartbeat.load() < 250) {
                std::vector<uint32_t> pixels;
                std::string roster, names; bool fullView = false;
                AcquireSRWLockExclusive(&s.lock);
                if (QqtScreenCadence::FrameFresh(GetTickCount64(),s.outgoingAt)) pixels.swap(s.outgoing);
                else s.outgoing.clear();
                roster = s.outgoingRoster; names = s.outgoingNames; fullView = s.outgoingFullView; ReleaseSRWLockExclusive(&s.lock);
                payload = Encode(pixels, jpeg, fullView ? QqtScreenContentRect::Reserve : 0);
                if (!payload.empty() && (!QqtScreenRoster::Attach(payload, roster) || !QqtScreenNames::Attach(payload, names))) payload.clear();
                if (!payload.empty() && fullView && !QqtScreenContentRect::Attach(payload, QqtScreenContentRect::FullView())) payload.clear();
            }
            std::vector<unsigned char> request(9);
            std::memcpy(request.data() + 4, "QSV1", 4);
            request[8] = mode == 2 ? 'V' : damage ? 'D' : payload.empty() ? 'Q' : 'P';
            request.insert(request.end(), ticket.begin(), ticket.end());
            if (mode == 2) {
                uint32_t network = htonl(sequence | 0x80000000u);
                auto* p = reinterpret_cast<unsigned char*>(&network); request.insert(request.end(), p, p + 4);
            } else if(damage) {
                for(uint32_t value:{hit.sequence,hit.tick,hit.damage}) {value=htonl(value);auto* p=reinterpret_cast<unsigned char*>(&value);request.insert(request.end(),p,p+4);}
            } else request.insert(request.end(), payload.begin(), payload.end());
            uint32_t length = htonl(uint32_t(request.size())); std::memcpy(request.data(), &length, 4);
            if (!Transfer(sock, request.data(), int(request.size()), true) || !Transfer(sock, &length, 4, false)) break;
            length = ntohl(length);
            if (length < 5 || length > 60009) break;
            std::vector<unsigned char> response(length - 4);
            if (!Transfer(sock, response.data(), int(response.size()), false) || response[0] == 'E') break;
            if (generation != s.generation.load()) break;
            if (mode == 1) {
                if(!damage) {
                    s.wanted = response[0]=='A' || response[0]=='B';
                    if (!s.wanted.load()) {
                        AcquireSRWLockExclusive(&s.lock); s.outgoing.clear(); s.outgoingAt=0; ReleaseSRWLockExclusive(&s.lock);
                    }
                    QqtScenePublisher::Get().wanted=response[0]=='S' || response[0]=='B';
                }
                if(damage && response[0]=='A')QqtContest::Ack(hit.sequence);
            } else if (response[0]=='T') {
                AcquireSRWLockExclusive(&s.lock);
                const bool accepted = generation == s.generation.load() && s.replay.Accept(response.data(), response.size(), sequence);
                if (accepted && s.replay.Terminal()) {
                    s.replayTerminal = true;
                    s.replayComplete = s.replay.status == 2;
                }
                const bool terminal = s.replayTerminal.load();
                ReleaseSRWLockExclusive(&s.lock);
                if (!accepted || terminal) break;
                replayBurst = false;
            } else if (response[0]=='C') {
                bool published=false;
                if(!QqtSceneReplay::Receive(response.data(),response.size(),replayEpoch,published))break;
                replayBurst=response[2]==2;
                if(published) {
                    sequence=QqtSceneData::BE32(response.data()+3);
                    const std::string roster=QqtSceneReplay::Roster();
                    AcquireSRWLockExclusive(&s.lock);
                    if(generation==s.generation.load()) {
                        s.incoming.reset();s.incomingNames.clear();++s.incomingVersion;s.frameAt=GetTickCount64();++s.count;s.status=2;
                        if(s.incomingRoster!=roster){s.incomingRoster=roster;++s.rosterVersion;}
                    }
                    ReleaseSRWLockExclusive(&s.lock);
                }
            } else if (response[0] == 'F' && response.size() > 5) {
                std::vector<uint32_t> pixels;
                if (!Decode(response.data() + 5, response.size() - 5, pixels)) break;
                std::string roster = QqtScreenRoster::Read(response.data() + 5, response.size() - 5);
                auto frame = QqtScreenFrameSnapshot::Make(std::move(pixels),
                    QqtScreenNames::Read(response.data() + 5, response.size() - 5),response.data()+5,response.size()-5);
                if(!frame)break;
                std::memcpy(&sequence, response.data() + 1, 4); sequence = ntohl(sequence);
                (void)QqtScreenFrameSnapshot::Publish(s,generation,std::move(frame),std::move(roster),&GetTickCount64);
            }
            if(replayBurst)continue;
            if (damage) WaitForSingleObject(s.event, 1);
            else if (mode == 1 && request[8] == 'Q' && !QqtScenePublisher::Get().wanted.load()) WaitForSingleObject(s.event, 500);
            else WaitFrame(s.event, frameTimer, cadence.WaitMicroseconds(Microseconds()));
        }
        AcquireSRWLockExclusive(&s.lock);
        s.socket = INVALID_SOCKET; closesocket(sock);
        if (generation == s.generation.load()) {
            if (mode == 2 && !s.replayTerminal.load()) s.replay.Fail();
            // Keep the last verified frame visible after a confirmed finish;
            // the terminal flag prevents a new socket/replay from restarting.
            s.status = s.replayComplete.load() ? 2 : 3;
            s.mode = s.replayComplete.load() ? 2 : 0;
            s.wanted = false;
        }
        ReleaseSRWLockExclusive(&s.lock);
    }
}
inline PyObject* Start(PyObject*, PyObject* args) {
    const char* ticket = nullptr; int mode = 0, port = 0;
    if (!parse(args, "sii", &ticket, &mode, &port)) return nullptr;
    if (std::strlen(ticket) != 64 || (mode != 1 && mode != 2) || port < 1 || port > 65535) return integer(0);
    for (int i = 0; i < 64; ++i) if (!((ticket[i] >= '0' && ticket[i] <= '9') || (ticket[i] >= 'a' && ticket[i] <= 'f'))) return integer(0);
    sockaddr_in endpoint{};
    if (!Endpoint(port, endpoint)) return integer(0);
    Stop(); auto& s = Get();
    AcquireSRWLockExclusive(&s.lock); s.ticket = ticket; s.endpoint = endpoint; ReleaseSRWLockExclusive(&s.lock);
    s.count = 0; s.frameAt = 0; s.status = 1; s.mode = unsigned(mode);
    static HANDLE thread = CreateThread(nullptr, 0, Worker, nullptr, 0, nullptr);
    if (!thread) { Stop(); return integer(0); }
    SetEvent(s.event); return integer(1);
}
inline PyObject* Halt(PyObject*, PyObject*) { Stop(); return integer(1); }
inline PyObject* Tick(PyObject*, PyObject* args) {
    int active = 0;
    if (!parse(args, "i", &active)) return nullptr;
    Get().heartbeat = active ? GetTickCount64() : 0;
    if (!active) {
        AcquireSRWLockExclusive(&Get().lock); Get().outgoing.clear(); Get().outgoingNames.clear(); Get().pendingNames.clear(); ReleaseSRWLockExclusive(&Get().lock);
    }
    return integer(1);
}
inline PyObject* Status(PyObject*, PyObject*) {
    auto& s = Get(); ULONGLONG at = s.frameAt.load();
    return buildValue("(iiii)", int(s.mode.load()), int(s.status.load()), int(s.count.load()), at ? int(std::min<ULONGLONG>(60000, GetTickCount64() - at)) : 60000);
}
inline PyObject* ReplayStatus(PyObject*, PyObject*) {
    auto& s = Get();
    AcquireSRWLockShared(&s.lock);
    const auto replay = s.replay;
    ReleaseSRWLockShared(&s.lock);
    return buildValue("(iiiii)", replay.status, replay.format, int(replay.elapsed), int(replay.total), int(replay.sequence));
}
inline PyObject* SetRoster(PyObject*, PyObject* args) {
    const char* roster = nullptr; int size = 0;
    if (!parse(args, "s#", &roster, &size)) return nullptr;
    if (size < 0 || size > int(QqtScreenRoster::MaxSize)) return integer(0);
    const std::string value(roster, size_t(size));
    if (!QqtScreenRoster::Valid(value)) return integer(0);
    auto& s = Get();
    AcquireSRWLockExclusive(&s.lock);
    const bool allowed = s.mode == 1 && GetTickCount64() - s.heartbeat.load() < 250;
    if (allowed) s.outgoingRoster = value;
    ReleaseSRWLockExclusive(&s.lock);
    return integer(allowed ? 1 : 0);
}
inline PyObject* Roster(PyObject*, PyObject*) {
    auto& s = Get();
    AcquireSRWLockShared(&s.lock);
    const unsigned version = s.rosterVersion;
    const std::string roster = s.mode == 2 ? s.incomingRoster : std::string{};
    ReleaseSRWLockShared(&s.lock);
    return buildValue("(is)", int(version), roster.c_str());
}
}
extern "C" __declspec(dllexport) int __cdecl QqtScreenRequest() {
    auto& s = QqtScreen::Get();
    if (s.mode != 1 || !s.wanted || GetTickCount64() - s.heartbeat.load() >= 250) return 0;
    static QqtScreenCadence::Clock cadence;
    return cadence.Ready(QqtScreen::Microseconds()) ? 1 : 0;
}
extern "C" __declspec(dllexport) void __cdecl QqtScreenSubmit(const uint32_t* pixels) {
    auto& s = QqtScreen::Get();
    if (!pixels || s.mode != 1 || GetTickCount64() - s.heartbeat.load() >= 250) return;
    AcquireSRWLockExclusive(&s.lock);
    if (s.mode==1 && s.wanted && GetTickCount64()-s.heartbeat.load()<250) {
        s.outgoing.assign(pixels, pixels + QqtScreen::Pixels); s.outgoingAt=GetTickCount64(); s.outgoingFullView=false;
        s.outgoingNames = QqtScreenNames::Serialize(s.pendingNames);
    }
    ReleaseSRWLockExclusive(&s.lock);
}
extern "C" __declspec(dllexport) void __cdecl QqtScreenSubmitFullView(const uint32_t* pixels) {
    auto& s=QqtScreen::Get();
    if(!pixels || s.mode!=1 || GetTickCount64()-s.heartbeat.load()>=250)return;
    AcquireSRWLockExclusive(&s.lock);
    if(s.mode==1 && s.wanted && GetTickCount64()-s.heartbeat.load()<250) {
        s.outgoing.assign(pixels,pixels+QqtScreen::Pixels);s.outgoingAt=GetTickCount64();s.outgoingFullView=true;
        s.outgoingNames=QqtScreenNames::Serialize(QqtScreenNames::FullViewFit(s.pendingNames));
    }
    ReleaseSRWLockExclusive(&s.lock);
}
extern "C" __declspec(dllexport) void __cdecl QqtScreenEndFrame() {
    QqtScreen::Get().pendingNames.clear();
    QqtScreen::Get().frameBoundaryAvailable = true;
}
inline int QqtScreenReadSnapshot(uint32_t* pixels,unsigned* version,int* contentRect) {
    auto& s=QqtScreen::Get();bool focused=false,down=false;
    if(pixels && version && s.mode==2){
        DWORD foregroundPID=0;GetWindowThreadProcessId(GetForegroundWindow(),&foregroundPID);
        focused=foregroundPID==GetCurrentProcessId();down=(GetAsyncKeyState(VK_F8)&0x8000)!=0;
    }
    return QqtScreenFrameSnapshot::Read(s,pixels,version,contentRect,focused,down,
        &QqtScreen::NameKey,&QqtScreenNamePainter::Draw,&GetTickCount64);
}
extern "C" __declspec(dllexport) int __cdecl QqtScreenRead(uint32_t* pixels,unsigned* version) {
    return QqtScreenReadSnapshot(pixels,version,nullptr);
}
extern "C" __declspec(dllexport) int __cdecl QqtScreenReadEx(uint32_t* pixels,unsigned* version,int* contentRect) {
    if(!contentRect)return 0;
    return QqtScreenReadSnapshot(pixels,version,contentRect);
}

extern "C" __declspec(dllexport) unsigned __cdecl QqtSceneReplayRead(unsigned char* output,unsigned capacity,unsigned* version) {
    if(QqtScreen::Get().mode!=2)return 0;
    return QqtSceneReplay::Read(output,capacity,version,QqtScreen::Get().replayComplete.load());
}
extern "C" __declspec(dllexport) unsigned __cdecl QqtSceneReplayAsset(const unsigned char* hash,unsigned char* output,unsigned capacity) {
    if(QqtScreen::Get().mode!=2)return 0;
    return QqtSceneReplay::Asset(hash,output,capacity);
}
