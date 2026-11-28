#pragma once
#include "team_steps.h"

namespace QqtPickupCaps {
struct Snapshot {
  uint32_t game = 0;
  std::array<uint8_t, 9> players{};
  bool Parse(const std::string &text) {
    auto f = QqtTeamSteps::Split(text, '|');
    Snapshot candidate;
    if (f.size() != 4 || f[0] != "QQT_PICKUP_CAPS" || f[1] != "1" ||
        !QqtTeamSteps::Number(f[2], candidate.game) || !candidate.game)
      return false;
    std::array<bool, 9> seen{};
    for (auto row : QqtTeamSteps::Split(f[3], ';')) {
      auto pair = QqtTeamSteps::Split(row, ',');
      uint32_t id = 0, flags = 0;
      if (pair.size() != 2 || !QqtTeamSteps::Number(pair[0], id) || !id ||
          id > 8 || seen[id] || !QqtTeamSteps::Number(pair[1], flags) ||
          flags > 3)
        return false;
      seen[id] = true;
      candidate.players[id] = uint8_t(flags);
    }
    *this = candidate;
    return true;
  }
  bool Blocks(uint32_t wire, uint16_t player, uint32_t item) const {
    if (wire != game || !wire || !player || player > 8)
      return false;
    const auto flags = players[player];
    return ((flags & 1) &&
            ((item >= 81 && item <= 85) || item == 93 || item == 94)) ||
           ((flags & 2) && item >= 86 && item <= 89);
  }
};
inline SRWLOCK lock = SRWLOCK_INIT;
inline std::array<Snapshot, 8> recent{};
inline unsigned next = 0;
inline bool Control(const std::string &text) {
  if (text.compare(0, 16, "QQT_PICKUP_CAPS|") != 0)
    return false;
  Snapshot candidate;
  if (!candidate.Parse(text))
    return true;
  AcquireSRWLockExclusive(&lock);
  bool exists = false;
  for (const auto &old : recent)
    if (old.game == candidate.game)
      exists = true;
  if (!exists)
    recent[next++ % recent.size()] = candidate;
  ReleaseSRWLockExclusive(&lock);
  return true;
}
inline bool Blocks(uint32_t game, uint16_t player, uint32_t item) {
  AcquireSRWLockShared(&lock);
  bool blocked = false;
  for (const auto &s : recent)
    if (s.Blocks(game, player, item))
      blocked = true;
  ReleaseSRWLockShared(&lock);
  return blocked;
}
inline void Attempt(uint32_t game, uint16_t player, uint32_t item, DWORD now,
                    bool (*send)(int, const char *)) {
  static uint32_t lastGame = 0;
  static DWORD sent[2] = {};
  static bool used[2] = {};
  if (!send || !Blocks(game, player, item))
    return;
  if (lastGame != game) {
    lastGame = game;
    used[0] = used[1] = false;
  }
  unsigned kind = (item >= 86 && item <= 89) ? 1 : 0;
  if (used[kind] && DWORD(now - sent[kind]) < 1000)
    return;
  char command[128];
  std::snprintf(command, sizeof(command), "/qqt pickup-cap %u %u %u", game,
                unsigned(player), item);
  if (send(1, command)) {
    sent[kind] = now;
    used[kind] = true;
  }
}
} // namespace QqtPickupCaps
