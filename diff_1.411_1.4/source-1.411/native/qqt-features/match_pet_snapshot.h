#pragma once
#include "team_steps.h"

namespace QqtMatchPets {
template <class T> inline T Read(const void *p, size_t offset) {
  T v{};
  std::memcpy(&v, static_cast<const unsigned char *>(p) + offset, sizeof(v));
  return v;
}
struct Record {
  uint32_t game = 0, uin = 0;
  uint16_t player = 0;
  std::array<unsigned char, 58> pet{};
};
inline SRWLOCK lock = SRWLOCK_INIT;
inline std::array<Record, 64> records{};
inline unsigned next = 0;
inline uint32_t BE(const unsigned char *p, unsigned n) {
  uint32_t v = 0;
  while (n--)
    v = (v << 8) | *p++;
  return v;
}
inline bool Parse(const std::string &text, Record &row) {
  const auto f = QqtTeamSteps::Split(text, '|');
  uint32_t id = 0;
  Record candidate;
  if (f.size() != 6 || f[0] != "QQT_MATCH_PET" || f[1] != "1" ||
      !QqtTeamSteps::Number(f[2], candidate.game) || !candidate.game ||
      !QqtTeamSteps::Number(f[3], candidate.uin) || !candidate.uin ||
      !QqtTeamSteps::Number(f[4], id) || !id || id > 8 || f[5].size() != 116)
    return false;
  candidate.player = uint16_t(id);
  auto digit = [](char c) -> int {
    if (c >= '0' && c <= '9')
      return c - '0';
    if (c >= 'a' && c <= 'f')
      return c - 'a' + 10;
    return -1;
  };
  for (unsigned i = 0; i < 58; ++i) {
    int a = digit(f[5][i * 2]), b = digit(f[5][i * 2 + 1]);
    if (a < 0 || b < 0)
      return false;
    candidate.pet[i] = uint8_t(a * 16 + b);
  }
  auto *p = candidate.pet.data();
  const auto petID = BE(p, 4), type = BE(p + 4, 4), level = BE(p + 16, 2),
             state = BE(p + 20, 2), skills = BE(p + 34, 4);
  if (skills > 20 || (petID && (!type || !level || state != 1)))
    return false;
  if (!petID) {
    for (auto b : candidate.pet)
      if (b)
        return false;
  }
  // The decoded PET_BASE_INFO is packed, little-endian, with 20 skill slots.
  for (unsigned offset : {0U, 4U, 8U, 12U, 34U}) {
    auto v = BE(p + offset, 4);
    std::memcpy(p + offset, &v, 4);
  }
  for (unsigned offset : {16U, 18U, 20U}) {
    auto v = uint16_t(BE(p + offset, 2));
    std::memcpy(p + offset, &v, 2);
  }
  row = candidate;
  return true;
}
inline bool Control(const std::string &text) {
  if (text.compare(0, 14, "QQT_MATCH_PET|") != 0)
    return false;
  Record row;
  if (!Parse(text, row))
    return true;
  AcquireSRWLockExclusive(&lock);
  bool exists = false;
  for (const auto &old : records)
    if (old.game == row.game && old.player == row.player)
      exists = true;
  if (!exists)
    records[next++ % records.size()] = row;
  ReleaseSRWLockExclusive(&lock);
  return true;
}
inline bool Apply(uint32_t wire, unsigned player, void *info) {
  if (!info || !wire || !player || player > 8 ||
      Read<uint16_t>(info, 0x18) != player)
    return false;
  const auto uin = Read<uint32_t>(info, 0);
  bool applied = false;
  AcquireSRWLockShared(&lock);
  for (const auto &row : records)
    if (row.game == wire && row.player == player && row.uin == uin) {
      std::memcpy(static_cast<unsigned char *>(info) + 0x23a4, row.pet.data(),
                  58);
      // GAME_INFO at +0x24; its packed carried instance is +27.
      std::memcpy(static_cast<unsigned char *>(info) + 0x3f, row.pet.data(), 4);
      applied = true;
      break;
    }
  ReleaseSRWLockShared(&lock);
  return applied;
}
using Getter = unsigned char(__thiscall *)(void *, int, void *);
inline Getter original = nullptr;
inline unsigned char __fastcall Get(void *layer, void *, int player,
                                    void *info) {
  auto ok = original(layer, player, info);
  // Only the live scene; never rewrite practice or replay records. The layer
  // retains decoded GAME_BEGIN at +0xe even while the scene is being created.
  if (ok && layer && Read<uint32_t>(layer, 0x56ee0) == 1 &&
      !Read<uint8_t>(layer, 0x56f04))
    Apply(Read<uint32_t>(layer, 0xe), unsigned(player), info);
  return ok;
}
inline bool Install() {
  if (original)
    return true;
  if (reinterpret_cast<uintptr_t>(GetModuleHandleW(nullptr)) != 0x400000)
    return false;
  auto *entry = reinterpret_cast<unsigned char *>(0x5a3be2);
  constexpr unsigned char prologue[] = {0x55, 0x8b, 0xec, 0xb8,
                                        0xd4, 0x23, 0,    0};
  if (std::memcmp(entry, prologue, 8))
    return false;
  auto *bridge = static_cast<unsigned char *>(
      VirtualAlloc(nullptr, 16, MEM_COMMIT | MEM_RESERVE, PAGE_READWRITE));
  if (!bridge)
    return false;
  std::memcpy(bridge, entry, 8);
  bridge[8] = 0xe9;
  int32_t back = int32_t(reinterpret_cast<uintptr_t>(entry + 8) -
                         reinterpret_cast<uintptr_t>(bridge + 13));
  std::memcpy(bridge + 9, &back, 4);
  DWORD old = 0;
  if (!VirtualProtect(bridge, 16, PAGE_EXECUTE_READ, &old)) {
    VirtualFree(bridge, 0, MEM_RELEASE);
    return false;
  }
  FlushInstructionCache(GetCurrentProcess(), bridge, 16);
  if (!VirtualProtect(entry, 8, PAGE_EXECUTE_READWRITE, &old)) {
    VirtualFree(bridge, 0, MEM_RELEASE);
    return false;
  }
  unsigned char jump[8] = {0xe9, 0, 0, 0, 0, 0x90, 0x90, 0x90};
  int32_t target = int32_t(reinterpret_cast<uintptr_t>(&Get) -
                           reinterpret_cast<uintptr_t>(entry + 5));
  std::memcpy(jump + 1, &target, 4);
  original = reinterpret_cast<Getter>(bridge);
  std::memcpy(entry, jump, 8);
  FlushInstructionCache(GetCurrentProcess(), entry, 8);
  DWORD unused = 0;
  VirtualProtect(entry, 8, old, &unused);
  return true;
}
} // namespace QqtMatchPets
