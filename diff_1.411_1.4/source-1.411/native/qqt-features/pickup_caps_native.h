#pragma once
#include "feature_commands.h"
#include "pickup_caps.h"
#include "jie_prince_native.h"
#include "competitive_contacts.h"
namespace QqtPickupCapsNative {
template <class T> inline T &Field(void *p, size_t offset) {
  return *reinterpret_cast<T *>(static_cast<unsigned char *>(p) + offset);
}
inline void *LiveGame(void *receiver) {
  auto *layer = reinterpret_cast<void *>(0x806a78);
  if (!receiver || Field<uint32_t>(layer, 0x56ee0) != 1 ||
      Field<uint8_t>(layer, 0x56f04))
    return nullptr;
  void *game = Field<void *>(receiver, 4);
  return game == Field<void *>(layer, 0x7d4) ? game : nullptr;
}
inline bool BlockEvent(void *receiver, int schema, void *body) {
  void *game = LiveGame(receiver);
  if (!game || !body || (schema != 0xfac && schema != 0xfad)) return false;
  const auto id = QqtJiePrinceNative::read<uint16_t>(body, 0);
  const auto item = QqtJiePrinceNative::read<uint32_t>(body, 6);
  return QqtJiePrinceNative::blocksOrder(game, id, item) ||
      QqtPickupCaps::Blocks(Field<uint32_t>(game, 0x14), id, item);
}
using Receive = void(__thiscall *)(void *, int, short *);
inline void __fastcall Request(void *self, void *, int schema, short *body) {
  if (!BlockEvent(self, schema, body))
    reinterpret_cast<Receive>(0x60546b)(self, schema, body);
}
inline void __fastcall Notify(void *self, void *, int schema, short *body) {
  if (BlockEvent(self, schema, body)) return;
  if (schema == 0xfad && body) {
    void *game = LiveGame(self);
    auto *receipt = QqtPrinceEquipmentNative::receipt(game, body);
    if (receipt) {
      std::array<unsigned char, 14> copy{};
      std::memcpy(copy.data(), body, copy.size());
      reinterpret_cast<Receive>(0x604db0)(self, schema, body);
      QqtPrinceEquipmentNative::forward(receipt, copy.data());
      return;
    }
  }
  if (schema == 0xfad && body && QqtJiePrinceNative::read<uint32_t>(body, 6) == 991) {
    void *game = LiveGame(self);
    const short row = QqtJiePrinceNative::read<int16_t>(body, 12) / 40;
    const short col = QqtJiePrinceNative::read<int16_t>(body, 10) / 40;
    void *order = QqtJiePrinceNative::orderOnGround(game, row, col);
    reinterpret_cast<Receive>(0x604db0)(self, schema, body);
    if (order && QqtJiePrinceNative::orderOnGround(game, row, col) != order)
      QqtJiePrinceNative::claimOrder(QqtJiePrinceNative::read<uint16_t>(body, 0));
    return;
  }
  reinterpret_cast<Receive>(0x604db0)(self, schema, body);
}
inline bool Block(void *game, void *actor, uint32_t item) {
  if (QqtCompetitiveContacts::bossActor(actor) && item >= 1 && item <= 3)
    return true;
  if (actor && QqtJiePrinceNative::blocksOrder(game, Field<uint16_t>(actor, 0x328), item)) return true;
  if (!game || !actor ||
      !QqtPickupCaps::Blocks(Field<uint32_t>(game, 0x14),
                             Field<uint16_t>(actor, 0x328), item))
    return false;
  if (actor == Field<void *>(game, 0x4b34))
    QqtPickupCaps::Attempt(Field<uint32_t>(game, 0x14),
                           Field<uint16_t>(actor, 0x328), item, GetTickCount(),
                           &QqtFeatureCommands::Send);
  return true;
}
using WalkFn = void(__thiscall *)(void *, void *);
using Lookup = void *(__thiscall *)(void *, int, int);
// Legacy build variant: the predictor variant integrates the same masks in
// its existing activity/Boss collision hook instead of installing twice.
inline void __fastcall MapPickup(void *receiver, void *, void *actor) {
  void *game = LiveGame(receiver);
  if (game && actor) {
    auto *element = reinterpret_cast<Lookup>(0x5dbd54)(
        static_cast<unsigned char *>(game) + 0x4e30,
        int(Field<float>(actor, 0x33c)) / 40,
        int(Field<float>(actor, 0x338)) / 40);
    if(element&&!QqtCompetitiveContacts::allowMapPickup(game,Field<uint32_t>(element,4)))return;
    if (element && Block(game, actor, Field<uint32_t>(element, 4)))
      return;
  }
  reinterpret_cast<WalkFn>(0x60c518)(receiver, actor);
}
inline void __fastcall Walk(void *receiver, void *, void *actor) {
  struct Restore {
    std::vector<void *> items;
    ~Restore() {
      for (auto *p : items)
        Field<uint8_t>(p, 0x18) = 1;
    }
  } restore;
  void *game = LiveGame(receiver);
  void *attempted = nullptr;
  int row = 0, col = 0;
  if (game && actor) {
    if (QqtCompetitiveContacts::stationaryNativeWalk(game, actor)) {
      QqtCompetitiveContacts::standingPickup(game, actor, &Walk);
      return;
    }
    QqtCompetitiveContacts::observeWalk(game, actor);
    row = int(Field<float>(actor, 0x33c)) / 40;
    col = int(Field<float>(actor, 0x338)) / 40;
    auto *cell = reinterpret_cast<Lookup>(0x5d9b59)(
        static_cast<unsigned char *>(game) + 0x2220, row, col);
    if (cell) {
      auto **begin = Field<void **>(cell, 4);
      auto **end = Field<void **>(cell, 8);
      if (begin && end && end >= begin && end - begin <= 64) {
        for (auto **at = begin; at != end; ++at)
          if (*at && Field<uint8_t>(*at, 0x18) == 1 &&
              Block(game, actor, Field<uint32_t>(*at, 0xc))) {
            restore.items.push_back(*at);
            Field<uint8_t>(*at, 0x18) = 0;
          }
        QqtCompetitiveContacts::rotateReady(begin, end);
        if (begin != end) attempted = *begin;
      }
    }
  }
  reinterpret_cast<WalkFn>(0x60c357)(receiver, actor);
  if(game&&actor)QqtCompetitiveContacts::yieldHead(static_cast<unsigned char*>(game)+0x2220,row,col,attempted);
}
} // namespace QqtPickupCapsNative
