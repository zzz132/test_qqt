#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include "adventure_notices.h"
#include "feature_commands.h"
#include <cassert>
#include <cstdio>

static bool capture(const std::string &text, uint32_t source = 0) {
  unsigned char body[0x800]{};
  uint16_t size = uint16_t(text.size());
  uint32_t identity = 0x4000;
  std::memcpy(body + 4, &size, 2);
  std::memcpy(body + 6, text.data(), size);
  std::memcpy(body + 0x406, &source, 4);
  std::memcpy(body + 0x40a, &identity, 4);
  return QqtAdventureNotices::Capture(body);
}
static void putBE(unsigned char *p, uint32_t v, unsigned n) {
  while (n) {
    p[--n] = uint8_t(v);
    v >>= 8;
  }
}
int main() {
  assert(!capture("QQT_PICKUP_CAPS|1|71|1,3;2,0", 123));
  assert(!QqtPickupCaps::Blocks(71, 1, 81));
  assert(capture("QQT_PICKUP_CAPS|1|71|1,3;2,0"));
  for (unsigned id = 81; id <= 89; ++id)
    assert(QqtPickupCaps::Blocks(71, 1, id));
  assert(!QqtPickupCaps::Blocks(71, 2, 81));
  assert(!QqtPickupCaps::Blocks(72, 1, 81));
  assert(!QqtPickupCaps::Blocks(71, 30001, 81));
  assert(!QqtPickupCaps::Blocks(71, 1, 32005));
  assert(!QqtPickupCaps::Blocks(71, 1, 1));
  assert(capture("QQT_PICKUP_CAPS|1|71|1,0;2,3"));
  assert(QqtPickupCaps::Blocks(71, 1, 81));
  assert(QqtFeatureCommands::Allowed("/qqt pickup-cap 71 1 81"));
  QqtPickupCaps::Snapshot malformed;
  assert(!malformed.Parse("QQT_PICKUP_CAPS|1|71|1,3;1,0"));
  assert(!malformed.Parse("QQT_PICKUP_CAPS|1|71|9,1"));
  unsigned char pet[58]{};
  putBE(pet, 987, 4);
  putBE(pet + 4, 25002, 4);
  putBE(pet + 8, 345, 4);
  putBE(pet + 12, 456, 4);
  putBE(pet + 16, 7, 2);
  putBE(pet + 18, 80, 2);
  putBE(pet + 20, 1, 2);
  putBE(pet + 34, 2, 4);
  pet[38] = 11;
  pet[39] = 12;
  std::string hex;
  for (auto b : pet) {
    char s[3];
    std::snprintf(s, 3, "%02x", b);
    hex += s;
  }
  auto text = std::string("QQT_MATCH_PET|1|71|100001|1|") + hex;
  assert(!capture(text, 100001));
  assert(capture(text));
  assert(QqtAdventureNotices::Pop().empty());
  unsigned char player[0x23e8]{};
  uint32_t uin = 100001;
  uint16_t id = 1;
  std::memcpy(player, &uin, 4);
  std::memcpy(player + 0x18, &id, 2);
  assert(!QqtMatchPets::Apply(72, 1, player));
  assert(!QqtMatchPets::Apply(71, 2, player));
  assert(QqtMatchPets::Apply(71, 1, player));
  assert(QqtMatchPets::Read<uint32_t>(player, 0x23a4) == 987);
  assert(QqtMatchPets::Read<uint32_t>(player, 0x3f) == 987);
  assert(QqtMatchPets::Read<uint32_t>(player, 0x23a8) == 25002);
  assert(QqtMatchPets::Read<uint16_t>(player, 0x23b4) == 7);
  assert(player[0x23a4 + 38] == 11);
  uin = 100002;
  std::memcpy(player, &uin, 4);
  assert(!QqtMatchPets::Apply(71, 1, player));
  uin = 100001;
  std::memcpy(player, &uin, 4);
  // Withdraw on a later match clears every field, including the carried ID.
  assert(capture(std::string("QQT_MATCH_PET|1|72|100001|1|") +
                 std::string(116, '0')));
  assert(QqtMatchPets::Apply(72, 1, player));
  for (unsigned i = 0; i < 58; ++i)
    assert(player[0x23a4 + i] == 0);
  assert(QqtMatchPets::Read<uint32_t>(player, 0x3f) == 0);
  QqtMatchPets::Record row;
  assert(!QqtMatchPets::Parse("QQT_MATCH_PET|1|72|100001|1|00", row));
  puts("match start caps and full pet snapshot: PASS");
}
