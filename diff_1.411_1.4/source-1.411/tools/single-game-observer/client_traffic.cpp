#define WIN32_LEAN_AND_MEAN
#define _WIN32_WINNT 0x0601
#include <winsock2.h>
#include <ws2tcpip.h>
#include <windows.h>
#include <evntrace.h>
#include <evntcons.h>
#include <tdh.h>
#include <objbase.h>
#include <iphlpapi.h>
#include <netioapi.h>
#include <array>
#include <map>
#include <set>
#include <deque>
#include <mutex>
#include <thread>
#include <atomic>
#include <sstream>
#include <string>
#include <vector>
#include <cstdio>
#include <climits>
#include <algorithm>
#include <exception>

// Metadata provider only. Never enables packet capture or records application data.
static const GUID provider = {
    0x7dd42a49, 0x5329, 0x4832, {0x8d, 0xfd, 0x43, 0xd9, 0x79, 0x15, 0x3a, 0x88}};
static volatile LONG interrupted = 0;
struct Failure {
  const char *stage;
  ULONG code;
};
static void check(ULONG code, const char *stage) {
  if (code)
    throw Failure{stage, code};
}
static BOOL WINAPI control(DWORD c) {
  if (c == CTRL_C_EVENT || c == CTRL_BREAK_EVENT || c == CTRL_CLOSE_EVENT) {
    InterlockedExchange(&interrupted, 1);
    return TRUE;
  }
  return FALSE;
}
static ULONGLONG now() {
  FILETIME f;
  GetSystemTimeAsFileTime(&f);
  ULARGE_INTEGER v;
  v.LowPart = f.dwLowDateTime;
  v.HighPart = f.dwHighDateTime;
  return v.QuadPart;
}
static std::string utc(ULONGLONG t) {
  ULARGE_INTEGER v;
  v.QuadPart = t;
  FILETIME f = {v.LowPart, v.HighPart};
  SYSTEMTIME s;
  FileTimeToSystemTime(&f, &s);
  char b[64];
  sprintf(b, "%04u-%02u-%02uT%02u:%02u:%02u.%03uZ", s.wYear, s.wMonth, s.wDay, s.wHour, s.wMinute,
          s.wSecond, s.wMilliseconds);
  return b;
}
static std::string ip(const BYTE *data, int family) {
  char b[INET6_ADDRSTRLEN] = {};
  if (family == 6 && IN6_IS_ADDR_V4MAPPED(reinterpret_cast<const IN6_ADDR *>(data))) {
    data += 12;
    family = 4;
  }
  if (!InetNtopA(family == 4 ? AF_INET : AF_INET6, const_cast<BYTE *>(data), b, sizeof(b)))
    return "";
  return b;
}
static std::string parseIP(const std::wstring &text) {
  BYTE b[16] = {};
  if (InetPtonW(AF_INET, text.c_str(), b) == 1)
    return ip(b, 4);
  if (InetPtonW(AF_INET6, text.c_str(), b) == 1)
    return ip(b, 6);
  throw Failure{"server_numeric_ip_required", ERROR_INVALID_PARAMETER};
}
static ULONG number(const wchar_t *text) {
  wchar_t *end = nullptr;
  unsigned long n = wcstoul(text, &end, 10);
  if (!*text || *end || !n)
    throw Failure{"invalid_number", ERROR_INVALID_PARAMETER};
  return n;
}
struct AutoHandle {
  HANDLE h = nullptr;
  ~AutoHandle() {
    if (h && h != INVALID_HANDLE_VALUE)
      CloseHandle(h);
  }
};
struct Writer {
  HANDLE file = INVALID_HANDLE_VALUE;
  unsigned long long seq = 0;
  ~Writer() {
    if (file != INVALID_HANDLE_VALUE) {
      FlushFileBuffers(file);
      CloseHandle(file);
    }
  }
  void open(const std::wstring &path) {
    file = CreateFileW(path.c_str(), GENERIC_WRITE, FILE_SHARE_READ, nullptr, CREATE_NEW,
                       FILE_ATTRIBUTE_NORMAL, nullptr);
    if (file == INVALID_HANDLE_VALUE)
      throw Failure{"create_new_output", GetLastError()};
  }
  void emit(const std::string &fields) {
    std::ostringstream b;
    b << "{\"schema\":\"qqt-client-traffic-v1\",\"record_sequence\":" << ++seq << "," << fields
      << "}\n";
    auto s = b.str();
    if (file != INVALID_HANDLE_VALUE) {
      DWORD n = 0;
      if (!WriteFile(file, s.data(), static_cast<DWORD>(s.size()), &n, nullptr) || n != s.size())
        throw Failure{"write_output", GetLastError()};
    }
    fwrite(s.data(), 1, s.size(), stdout);
    fflush(stdout);
  }
};
struct Counter {
  unsigned long long events = 0, bytes = 0;
};
using Counts = std::array<Counter, 64>; // 4 scopes x 2 protocol x 2 family x 2 direction x 2 kind
static int indexOf(int scope, int protocol, int family, int direction, int kind) {
  return ((((scope * 2 + protocol) * 2 + family) * 2 + direction) * 2 + kind);
}
static std::string countsJSON(const Counts &counts) {
  const char *scopes[] = {"server_game", "server_other", "peer_explicit", "client_other"};
  std::ostringstream o;
  o << "[";
  bool first = true;
  for (int s = 0; s < 4; ++s)
    for (int p = 0; p < 2; ++p)
      for (int f = 0; f < 2; ++f)
        for (int d = 0; d < 2; ++d)
          for (int k = 0; k < 2; ++k) {
            auto &c = counts[indexOf(s, p, f, d, k)];
            if (!c.events)
              continue;
            if (!first)
              o << ",";
            first = false;
            o << "{\"scope\":\"" << scopes[s] << "\",\"protocol\":\"" << (p ? "udp" : "tcp")
              << "\",\"ip_version\":" << (f ? 6 : 4) << ",\"direction\":\""
              << (d ? "receive" : "send") << "\",\"kind\":\"" << (k ? "retransmit" : "data")
              << "\",\"events\":" << c.events << ",\"bytes\":" << c.bytes << "}";
          }
  o << "]";
  return o.str();
}
struct Capture {
  DWORD pid = 0;
  HANDLE process = nullptr;
  ULONGLONG begin = 0, end = ULLONG_MAX, nextSecond = 0;
  std::string server;
  USHORT serverPort = 18000;
  std::set<std::string> peers;
  std::mutex mutex;
  std::map<ULONGLONG, Counts> pending;
  Counts totals = {};
  std::set<std::string> tcpFlows, udpLocals, localAddresses;
  unsigned long long unknownSize = 0, unknownEndpoint = 0, late = 0, duplicates = 0, outside = 0;
  bool pidFailure = false;
  std::set<std::string> recent;
  std::deque<std::string> fifo;
  static std::string endpoint(const std::string &address, USHORT port) {
    return address + "|" + std::to_string(port);
  }
  static std::string flow(const std::string &local, USHORT localPort, const std::string &remote,
                          USHORT remotePort) {
    return endpoint(local, localPort) + ">" + endpoint(remote, remotePort);
  }
  bool ownedUdp(const std::string &address, USHORT port) {
    return udpLocals.count(endpoint(address, port)) ||
           (localAddresses.count(address) &&
            (udpLocals.count(endpoint("0.0.0.0", port)) || udpLocals.count(endpoint("::", port))));
  }
  void add(ULONGLONG stamp, int id, ULONG size, bool sizeOK, const std::string &source,
           USHORT sourcePort, const std::string &destination, USHORT destinationPort,
           bool endpointOK, const std::string &signature) {
    bool udp = id == 42 || id == 43 || id == 58 || id == 59;
    bool receive = id == 11 || id == 27 || id == 43 || id == 59;
    bool v6 = id == 26 || id == 27 || id == 30 || id == 58 || id == 59;
    bool retrans = id == 14 || id == 30;
    std::lock_guard<std::mutex> lock(mutex);
    if (stamp < begin || stamp > end) {
      ++outside;
      return;
    }
    if (!sizeOK)
      ++unknownSize;
    // Kernel-Network receive schemas do not consistently use wire-direction
    // saddr/daddr roles. Resolve BOTH complete endpoints using this PID's OS
    // socket ownership. A local endpoint matching the server IP is never enough.
    bool sourceLocal = false, destinationLocal = false;
    if (endpointOK) {
      if (udp) {
        sourceLocal = ownedUdp(source, sourcePort);
        destinationLocal = ownedUdp(destination, destinationPort);
      } else {
        sourceLocal = tcpFlows.count(flow(source, sourcePort, destination, destinationPort));
        destinationLocal = tcpFlows.count(flow(destination, destinationPort, source, sourcePort));
      }
    }
    bool rolesKnown = endpointOK && (sourceLocal != destinationLocal);
    std::string remote;
    USHORT remotePort = 0;
    if (rolesKnown) {
      remote = sourceLocal ? destination : source;
      remotePort = sourceLocal ? destinationPort : sourcePort;
    } else
      ++unknownEndpoint;
    int scope = 3;
    if (rolesKnown) {
      if (remote == server)
        scope = remotePort == serverPort ? 0 : 1;
      else if (peers.count(remote))
        scope = 2;
    }
    if (!signature.empty()) {
      if (!recent.insert(signature).second)
        ++duplicates;
      else {
        fifo.push_back(signature);
        if (fifo.size() > 4096) {
          recent.erase(fifo.front());
          fifo.pop_front();
        }
      }
    }
    ULONGLONG second = stamp / 10000000;
    if (second < nextSecond)
      ++late;
    int i = indexOf(scope, udp, v6, receive, retrans);
    auto &bucket = pending[second][i];
    ++bucket.events;
    if (sizeOK)
      bucket.bytes += size;
    ++totals[i].events;
    if (sizeOK)
      totals[i].bytes += size;
  }
};
static bool tableBytes(bool udp, ULONG family, std::vector<BYTE> &bytes) {
  ULONG size = 0;
  ULONG status =
      udp ? GetExtendedUdpTable(nullptr, &size, FALSE, family, UDP_TABLE_OWNER_PID, 0)
          : GetExtendedTcpTable(nullptr, &size, FALSE, family, TCP_TABLE_OWNER_PID_ALL, 0);
  if (status != ERROR_INSUFFICIENT_BUFFER && status != 0)
    return false;
  for (int attempt = 0; attempt < 3; ++attempt) {
    bytes.resize(size);
    status =
        udp ? GetExtendedUdpTable(bytes.data(), &size, FALSE, family, UDP_TABLE_OWNER_PID, 0)
            : GetExtendedTcpTable(bytes.data(), &size, FALSE, family, TCP_TABLE_OWNER_PID_ALL, 0);
    if (status == ERROR_INSUFFICIENT_BUFFER)
      continue;
    return status == 0;
  }
  return false;
}
static void refreshOwnership(Capture &c) {
  std::set<std::string> tcp, udp;
  std::set<std::string> locals = {"127.0.0.1", "::1"};
  MIB_UNICASTIPADDRESS_TABLE *unicast = nullptr;
  if (GetUnicastIpAddressTable(AF_UNSPEC, &unicast) == NO_ERROR) {
    for (ULONG i = 0; i < unicast->NumEntries; ++i) {
      const auto &address = unicast->Table[i].Address;
      if (address.si_family == AF_INET)
        locals.insert(ip(reinterpret_cast<const BYTE *>(&address.Ipv4.sin_addr), 4));
      else if (address.si_family == AF_INET6)
        locals.insert(ip(reinterpret_cast<const BYTE *>(&address.Ipv6.sin6_addr), 6));
    }
    FreeMibTable(unicast);
  }
  std::vector<BYTE> bytes;
  if (tableBytes(false, AF_INET, bytes)) {
    auto table = reinterpret_cast<MIB_TCPTABLE_OWNER_PID *>(bytes.data());
    for (DWORD i = 0; i < table->dwNumEntries; ++i) {
      auto &row = table->table[i];
      if (row.dwOwningPid == c.pid && row.dwState == 5)
        tcp.insert(Capture::flow(ip(reinterpret_cast<const BYTE *>(&row.dwLocalAddr), 4),
                                 ntohs(static_cast<USHORT>(row.dwLocalPort)),
                                 ip(reinterpret_cast<const BYTE *>(&row.dwRemoteAddr), 4),
                                 ntohs(static_cast<USHORT>(row.dwRemotePort))));
    }
  }
  if (tableBytes(false, AF_INET6, bytes)) {
    auto table = reinterpret_cast<MIB_TCP6TABLE_OWNER_PID *>(bytes.data());
    for (DWORD i = 0; i < table->dwNumEntries; ++i) {
      auto &row = table->table[i];
      if (row.dwOwningPid == c.pid && row.dwState == 5)
        tcp.insert(
            Capture::flow(ip(row.ucLocalAddr, 6), ntohs(static_cast<USHORT>(row.dwLocalPort)),
                          ip(row.ucRemoteAddr, 6), ntohs(static_cast<USHORT>(row.dwRemotePort))));
    }
  }
  if (tableBytes(true, AF_INET, bytes)) {
    auto table = reinterpret_cast<MIB_UDPTABLE_OWNER_PID *>(bytes.data());
    for (DWORD i = 0; i < table->dwNumEntries; ++i) {
      auto &row = table->table[i];
      if (row.dwOwningPid == c.pid)
        udp.insert(Capture::endpoint(ip(reinterpret_cast<const BYTE *>(&row.dwLocalAddr), 4),
                                     ntohs(static_cast<USHORT>(row.dwLocalPort))));
    }
  }
  if (tableBytes(true, AF_INET6, bytes)) {
    auto table = reinterpret_cast<MIB_UDP6TABLE_OWNER_PID *>(bytes.data());
    for (DWORD i = 0; i < table->dwNumEntries; ++i) {
      auto &row = table->table[i];
      if (row.dwOwningPid == c.pid)
        udp.insert(
            Capture::endpoint(ip(row.ucLocalAddr, 6), ntohs(static_cast<USHORT>(row.dwLocalPort))));
    }
  }
  // Retain historical owned tuples for delayed ETW delivery after socket close.
  std::lock_guard<std::mutex> lock(c.mutex);
  c.tcpFlows.insert(tcp.begin(), tcp.end());
  c.udpLocals.insert(udp.begin(), udp.end());
  c.localAddresses.insert(locals.begin(), locals.end());
}
static bool property(EVENT_RECORD *e, const wchar_t *name, void *value, ULONG bytes) {
  PROPERTY_DATA_DESCRIPTOR d = {};
  d.PropertyName = reinterpret_cast<ULONGLONG>(name);
  d.ArrayIndex = ULONG_MAX;
  ULONG n = 0;
  return TdhGetPropertySize(e, 0, nullptr, 1, &d, &n) == ERROR_SUCCESS && n == bytes &&
         TdhGetProperty(e, 0, nullptr, 1, &d, bytes, static_cast<BYTE *>(value)) == ERROR_SUCCESS;
}
static void WINAPI event(EVENT_RECORD *e) {
  auto c = static_cast<Capture *>(e->UserContext);
  if (!IsEqualGUID(e->EventHeader.ProviderId, provider))
    return;
  int id = e->EventHeader.EventDescriptor.Id;
  if (id != 10 && id != 11 && id != 14 && id != 26 && id != 27 && id != 30 && id != 42 &&
      id != 43 && id != 58 && id != 59)
    return;
  ULONG pid = 0;
  if (!property(e, L"PID", &pid, 4)) {
    std::lock_guard<std::mutex> lock(c->mutex);
    c->pidFailure = true;
    return;
  }
  if (pid != c->pid)
    return;
  // PID is taken from provider metadata, not the kernel callback thread's PID.
  if (c->process && WaitForSingleObject(c->process, 0) != WAIT_TIMEOUT)
    return;
  bool v6 = id == 26 || id == 27 || id == 30 || id == 58 || id == 59;
  bool receive = id == 11 || id == 27 || id == 43 || id == 59;
  ULONG size = 0;
  bool sizeOK = property(e, L"size", &size, 4);
  BYTE src[16] = {}, dst[16] = {};
  USHORT sport = 0, dport = 0;
  bool endpointOK = property(e, L"saddr", src, v6 ? 16 : 4) &&
                    property(e, L"daddr", dst, v6 ? 16 : 4) && property(e, L"sport", &sport, 2) &&
                    property(e, L"dport", &dport, 2);
  std::string source = endpointOK ? ip(src, v6 ? 6 : 4) : "",
              dest = endpointOK ? ip(dst, v6 ? 6 : 4) : "";
  endpointOK = endpointOK && !source.empty() && !dest.empty();
  sport = ntohs(sport);
  dport = ntohs(dport);
  ULONG sequence = 0;
  property(e, L"seqnum", &sequence, 4);
  ULONGLONG connection = 0;
  if (!property(e, L"connid", &connection, 8)) {
    ULONG shortConnection = 0;
    if (property(e, L"connid", &shortConnection, 4))
      connection = shortConnection;
  }
  std::ostringstream signature;
  signature << e->EventHeader.TimeStamp.QuadPart << ":" << id << ":" << size << ":" << source << ":"
            << dest << ":" << sport << ":" << dport << ":" << sequence << ":" << connection;
  c->add(static_cast<ULONGLONG>(e->EventHeader.TimeStamp.QuadPart), id, size, sizeOK, source, sport,
         dest, dport, endpointOK, signature.str());
}
struct Session {
  std::wstring name;
  std::vector<BYTE> memory;
  TRACEHANDLE handle = 0;
  bool owned = false;
  ULONG lost = 0, bufferLost = 0;
  EVENT_TRACE_PROPERTIES *props() {
    return reinterpret_cast<EVENT_TRACE_PROPERTIES *>(memory.data());
  }
  Session() {
    GUID id;
    check(CoCreateGuid(&id), "unique_session_guid");
    wchar_t text[48];
    StringFromGUID2(id, text, 48);
    name = L"QQTClientTraffic-" + std::wstring(text);
    memory.resize(sizeof(EVENT_TRACE_PROPERTIES) + (name.size() + 1) * sizeof(wchar_t));
    auto p = props();
    p->Wnode.BufferSize = static_cast<ULONG>(memory.size());
    p->Wnode.Guid = id;
    p->Wnode.Flags = WNODE_FLAG_TRACED_GUID;
    p->Wnode.ClientContext = 2;
    p->BufferSize = 64;
    p->MinimumBuffers = 16;
    p->MaximumBuffers = 128;
    p->FlushTimer = 1;
    p->LogFileMode = EVENT_TRACE_REAL_TIME_MODE;
    p->LoggerNameOffset = sizeof(EVENT_TRACE_PROPERTIES);
    wcscpy(reinterpret_cast<wchar_t *>(memory.data() + p->LoggerNameOffset), name.c_str());
  }
  void start() {
    check(StartTraceW(&handle, name.c_str(), props()), "start_own_realtime_trace");
    owned = true;
    check(EnableTraceEx2(handle, &provider, EVENT_CONTROL_CODE_ENABLE_PROVIDER,
                         TRACE_LEVEL_INFORMATION, 0x30, 0, 0, nullptr),
          "enable_kernel_network_metadata");
  }
  ULONG stop() {
    if (!owned)
      return 0;
    props()->Wnode.BufferSize = static_cast<ULONG>(memory.size());
    ULONG status = ControlTraceW(handle, name.c_str(), props(), EVENT_TRACE_CONTROL_STOP);
    if (!status) {
      owned = false;
      lost = props()->EventsLost;
      bufferLost = props()->LogBuffersLost + props()->RealTimeBuffersLost;
    }
    return status;
  }
  ~Session() { stop(); }
};
static void bucket(Writer &w, const char *type, ULONGLONG second, const Counts &c) {
  std::ostringstream s;
  s << "\"type\":\"" << type << "\",\"bucket_start_utc\":\"" << utc(second * 10000000)
    << "\",\"duration_seconds\":1,\"counts\":" << countsJSON(c);
  w.emit(s.str());
}
static void flush(Capture &c, Writer &writer, ULONGLONG through) {
  std::vector<std::pair<ULONGLONG, Counts>> late;
  {
    std::lock_guard<std::mutex> lock(c.mutex);
    while (!c.pending.empty() && c.pending.begin()->first < c.nextSecond) {
      late.push_back(*c.pending.begin());
      c.pending.erase(c.pending.begin());
    }
  }
  for (auto &item : late)
    bucket(writer, "late_bucket_delta", item.first, item.second);
  while (c.nextSecond <= through) {
    Counts counts = {};
    ULONGLONG second;
    {
      std::lock_guard<std::mutex> lock(c.mutex);
      second = c.nextSecond++;
      auto i = c.pending.find(second);
      if (i != c.pending.end()) {
        counts = i->second;
        c.pending.erase(i);
      }
    }
    bucket(writer, "bucket", second, counts);
  }
}
static void selfTest() {
  Capture c;
  c.pid = 123;
  c.server = "192.0.2.42";
  c.begin = 100000000;
  c.nextSecond = 10;
  c.peers.insert("2001:db8::2");
  c.localAddresses.insert("2001:db8::1");
  c.tcpFlows.insert(Capture::flow("192.0.2.1", 50000, c.server, 18000));
  c.udpLocals.insert(Capture::endpoint("::", 50001));
  c.add(100000010, 10, 100, true, "192.0.2.1", 50000, c.server, 18000, true, "one");
  c.add(100000020, 59, 80, true, "2001:db8::2", 19000, "2001:db8::1", 50001, true, "two");
  c.add(100000030, 14, 50, true, c.server, 18000, "192.0.2.1", 50000, true, "three");
  c.add(100000030, 14, 50, true, c.server, 18000, "192.0.2.1", 50000, true, "three");
  c.add(100000040, 11, 70, true, "192.0.2.1", 50000, c.server, 18000, true, "recv-swapped");
  c.add(100000050, 11, 90, true, c.server, 18000, "192.0.2.1", 50000, true, "recv-wire");
  c.add(100000060, 59, 81, true, "2001:db8::1", 50001, "2001:db8::2", 19000, true,
        "peer-recv-swapped");
  c.add(100000070, 59, 82, true, "2001:db8::2", 50001, "2001:db8::1", 50001, true,
        "peer-same-port");
  c.tcpFlows.insert(Capture::flow(c.server, 18000, "192.0.2.99", 50002));
  c.add(100000080, 11, 123, true, c.server, 18000, "192.0.2.99", 50002, true,
        "local-endpoint-is-not-server");
  if (c.totals[indexOf(0, 0, 0, 0, 0)].bytes != 100 ||
      c.totals[indexOf(2, 1, 1, 1, 0)].bytes != 243 ||
      c.totals[indexOf(0, 0, 0, 1, 0)].bytes != 160 || c.duplicates != 1 ||
      c.totals[indexOf(0, 0, 0, 0, 1)].events != 2 || c.totals[indexOf(3, 0, 0, 1, 0)].bytes != 123)
    throw Failure{"synthetic_aggregation", ERROR_INVALID_DATA};
  Writer w;
  w.emit("\"type\":\"self_test\",\"status\":\"passed_synthetic_only\",\"etw_started\":false,"
         "\"totals\":" +
         countsJSON(c.totals));
}
// Test helper only: a real loopback client in a separate owned process. It never
// selects a game PID or accepts a remote address and never starts ETW itself.
static int probeClient(USHORT port, const wchar_t *go, const wchar_t *finish) {
  WSADATA ws;
  check(WSAStartup(MAKEWORD(2, 2), &ws), "probe_winsock");
  SOCKET tcp = socket(AF_INET, SOCK_STREAM, IPPROTO_TCP);
  SOCKET udp = socket(AF_INET, SOCK_DGRAM, IPPROTO_UDP);
  if (tcp == INVALID_SOCKET || udp == INVALID_SOCKET)
    throw Failure{"probe_socket", static_cast<ULONG>(WSAGetLastError())};
  sockaddr_in server = {};
  server.sin_family = AF_INET;
  server.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
  server.sin_port = htons(port);
  sockaddr_in local = server;
  local.sin_port = 0;
  if (bind(udp, reinterpret_cast<sockaddr *>(&local), sizeof(local)) ||
      connect(tcp, reinterpret_cast<sockaddr *>(&server), sizeof(server)))
    throw Failure{"probe_loopback_connect", static_cast<ULONG>(WSAGetLastError())};
  DWORD timeout = 2000;
  setsockopt(tcp, SOL_SOCKET, SO_RCVTIMEO, reinterpret_cast<char *>(&timeout), sizeof(timeout));
  setsockopt(udp, SOL_SOCKET, SO_RCVTIMEO, reinterpret_cast<char *>(&timeout), sizeof(timeout));
  printf("{\"probe\":\"ready\",\"loopback_only\":true}\n");
  fflush(stdout);
  ULONGLONG deadline = GetTickCount64() + 30000;
  while (GetFileAttributesW(go) == INVALID_FILE_ATTRIBUTES && GetTickCount64() < deadline)
    Sleep(20);
  if (GetFileAttributesW(go) == INVALID_FILE_ATTRIBUTES)
    throw Failure{"probe_go_timeout", WAIT_TIMEOUT};
  char data[96] = {};
  for (int round = 0; round < 20; ++round) {
    if (send(tcp, data, 64, 0) != 64)
      throw Failure{"probe_tcp_send", static_cast<ULONG>(WSAGetLastError())};
    int received = 0;
    while (received < 64) {
      int n = recv(tcp, data + received, 64 - received, 0);
      if (n <= 0)
        throw Failure{"probe_tcp_receive", static_cast<ULONG>(WSAGetLastError())};
      received += n;
    }
    if (sendto(udp, data, 96, 0, reinterpret_cast<sockaddr *>(&server), sizeof(server)) != 96 ||
        recv(udp, data, sizeof(data), 0) != 96)
      throw Failure{"probe_udp_echo", static_cast<ULONG>(WSAGetLastError())};
    Sleep(50);
  }
  printf("{\"probe\":\"finished\",\"tcp_send_payload_bytes\":1280,"
         "\"tcp_receive_payload_bytes\":1280,\"udp_send_payload_bytes\":1920,"
         "\"udp_receive_payload_bytes\":1920,\"udp_datagrams_each_way\":20}\n");
  fflush(stdout);
  while (GetFileAttributesW(finish) == INVALID_FILE_ATTRIBUTES && GetTickCount64() < deadline)
    Sleep(20);
  closesocket(tcp);
  closesocket(udp);
  WSACleanup();
  return 0;
}

int wmain(int argc, wchar_t **argv) {
  try {
    if (argc == 5 && std::wstring(argv[1]) == L"--probe-client") {
      ULONG port = number(argv[2]);
      if (port > 65535 || port < 1024)
        throw Failure{"probe_port", ERROR_INVALID_PARAMETER};
      return probeClient(static_cast<USHORT>(port), argv[3], argv[4]);
    }
    DWORD pid = 0;
    std::wstring expected, out, stop, server;
    std::vector<std::wstring> peers;
    USHORT port = 18000;
    bool self = false;
    for (int i = 1; i < argc; ++i) {
      std::wstring a = argv[i];
      if (a == L"--self-test")
        self = true;
      else if (a == L"--pid" && i + 1 < argc)
        pid = number(argv[++i]);
      else if (a == L"--expected-exe" && i + 1 < argc)
        expected = argv[++i];
      else if (a == L"--server" && i + 1 < argc)
        server = argv[++i];
      else if (a == L"--server-port" && i + 1 < argc) {
        ULONG p = number(argv[++i]);
        if (p > 65535)
          throw Failure{"invalid_port", 87};
        port = static_cast<USHORT>(p);
      } else if (a == L"--peer" && i + 1 < argc)
        peers.push_back(argv[++i]);
      else if (a == L"--out" && i + 1 < argc)
        out = argv[++i];
      else if (a == L"--stop-file" && i + 1 < argc)
        stop = argv[++i];
      else
        throw Failure{"arguments", 87};
    }
    if (self) {
      if (argc != 2)
        throw Failure{"self_test_arguments", 87};
      selfTest();
      return 0;
    }
    if (!pid || expected.empty() || server.empty() || out.empty() || stop.empty())
      throw Failure{"pid_expected_exe_server_out_stop_file_required", 87};
    if (GetFileAttributesW(stop.c_str()) != INVALID_FILE_ATTRIBUTES)
      throw Failure{"stop_file_already_exists", ERROR_FILE_EXISTS};
    AutoHandle target;
    target.h = OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION | SYNCHRONIZE, FALSE, pid);
    if (!target.h)
      throw Failure{"open_target_readonly", GetLastError()};
    wchar_t actual[32768];
    DWORD length = 32768;
    if (!QueryFullProcessImageNameW(target.h, 0, actual, &length))
      throw Failure{"query_target_image", GetLastError()};
    wchar_t full[32768];
    DWORD n = GetFullPathNameW(expected.c_str(), 32768, full, nullptr);
    if (!n || n >= 32768 || _wcsicmp(actual, full))
      throw Failure{"expected_exe_mismatch", ERROR_INVALID_DATA};
    const wchar_t *base = wcsrchr(actual, L'\\');
    if (!base || _wcsicmp(base + 1, L"Client.exe"))
      throw Failure{"target_must_be_Client_exe", ERROR_INVALID_DATA};
    if (WaitForSingleObject(target.h, 0) != WAIT_TIMEOUT)
      throw Failure{"target_exited", ERROR_PROCESS_ABORTED};
    Capture c;
    c.pid = pid;
    c.process = target.h;
    c.server = parseIP(server);
    c.serverPort = port;
    for (auto &peer : peers)
      c.peers.insert(parseIP(peer));
    refreshOwnership(c);
    Writer writer;
    writer.open(out);
    Session session;
    c.begin = now();
    c.nextSecond = c.begin / 10000000;
    session.start();
    EVENT_TRACE_LOGFILEW logfile = {};
    logfile.LoggerName = const_cast<wchar_t *>(session.name.c_str());
    logfile.ProcessTraceMode = PROCESS_TRACE_MODE_REAL_TIME | PROCESS_TRACE_MODE_EVENT_RECORD;
    logfile.EventRecordCallback = event;
    logfile.Context = &c;
    TRACEHANDLE reader = OpenTraceW(&logfile);
    if (reader == INVALID_PROCESSTRACE_HANDLE)
      throw Failure{"open_own_realtime_trace", GetLastError()};
    std::atomic<ULONG> processResult{ERROR_IO_PENDING};
    std::thread consumer([&] { processResult = ProcessTrace(&reader, 1, nullptr, nullptr); });
    SetConsoleCtrlHandler(control, TRUE);
    ULONG stopResult = 0, closeResult = 0;
    bool targetExited = false;
    std::exception_ptr error;
    try {
      std::ostringstream ready;
      ready
          << "\"type\":\"ready\",\"ready\":true,\"pid\":" << pid << ",\"start_utc\":\""
          << utc(c.begin) << "\",\"server_ip\":\"" << c.server << "\",\"server_port\":" << port
          << ",\"clock\":\"UTC_FILETIME\",\"measurement\":\"kernel_network_size_bytes_and_events\","
             "\"etl_written\":false,\"other_processes_accounted\":false,\"payload_captured\":false";
      writer.emit(ready.str());
      ULONGLONG ownershipAt = GetTickCount64();
      while (!interrupted && GetFileAttributesW(stop.c_str()) == INVALID_FILE_ATTRIBUTES) {
        if (WaitForSingleObject(target.h, 50) != WAIT_TIMEOUT) {
          targetExited = true;
          break;
        }
        if (processResult.load() != ERROR_IO_PENDING)
          break;
        if (GetTickCount64() - ownershipAt >= 250) {
          refreshOwnership(c);
          ownershipAt = GetTickCount64();
        }
        ULONGLONG second = now() / 10000000;
        if (second > 1 && second - 2 >= c.nextSecond)
          flush(c, writer, second - 2);
      }
    } catch (...) {
      error = std::current_exception();
    }
    {
      std::lock_guard<std::mutex> lock(c.mutex);
      c.end = now();
    }
    stopResult = session.stop();
    if (stopResult)
      closeResult = CloseTrace(reader);
    consumer.join();
    if (!stopResult)
      closeResult = CloseTrace(reader);
    if (error)
      std::rethrow_exception(error);
    check(stopResult, "stop_own_trace");
    flush(c, writer, c.end / 10000000);
    unsigned long long observed = 0;
    for (auto &item : c.totals)
      observed += item.events;
    bool complete = observed > 0 && session.lost == 0 && session.bufferLost == 0 &&
                    c.unknownSize == 0 && c.unknownEndpoint == 0 && !c.pidFailure &&
                    c.duplicates == 0 && processResult == 0 && closeResult == 0;
    std::ostringstream final;
    final << "\"type\":\"final\",\"start_utc\":\"" << utc(c.begin) << "\",\"end_utc\":\""
          << utc(c.end) << "\",\"totals\":" << countsJSON(c.totals)
          << ",\"events_lost\":" << session.lost << ",\"buffers_lost\":" << session.bufferLost
          << ",\"unknown_size_target\":" << c.unknownSize
          << ",\"unknown_endpoint_target\":" << c.unknownEndpoint
          << ",\"pid_decode_failure_seen\":" << (c.pidFailure ? "true" : "false")
          << ",\"late_events\":" << c.late << ",\"duplicate_candidates\":" << c.duplicates
          << ",\"duplicate_policy\":\"fingerprint_candidates_not_deduplicated\",\"own_session_"
             "stopped\":true,\"consumer_status\":"
          << processResult << ",\"close_status\":" << closeResult
          << ",\"target_exited\":" << (targetExited ? "true" : "false")
          << ",\"coverage\":{\"complete\":" << (complete ? "true" : "false") << ",\"reason\":\""
          << (complete ? "no_observed_loss_decode_or_duplicate_candidates"
                       : "loss_decode_duplicates_or_consumer_error")
          << "\"},\"limits\":\"ETW size/event accounting, not guaranteed physical wire packets; "
             "retransmit separate; unknown peers remain client_other; no remote content\"";
    writer.emit(final.str());
    return complete ? 0 : 2;
  } catch (const Failure &f) {
    printf("{\"schema\":\"qqt-client-traffic-v1\",\"type\":\"error\",\"stage\":\"%s\",\"win32_"
           "code\":%lu}\n",
           f.stage, f.code);
    return 1;
  } catch (...) {
    printf("{\"schema\":\"qqt-client-traffic-v1\",\"type\":\"error\",\"stage\":\"unexpected_"
           "exception\"}\n");
    return 1;
  }
}
