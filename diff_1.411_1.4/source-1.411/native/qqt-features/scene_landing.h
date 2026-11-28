#pragma once

namespace QqtSceneLanding {
using Reservation = bool (*)(void* game, unsigned row, unsigned col);
using Flight = void (*)(void* game, void* object, short row, short col, int speed, int flags);
using CellCheck = bool (*)(void* game, unsigned row, unsigned col);
inline Reservation bossReserved = nullptr;
inline Reservation birdReserved = nullptr;
inline Flight bossFlight = nullptr;
inline CellCheck bossCellFree = nullptr;
inline bool (*finishBossFlight)(void* object) = nullptr;
inline bool (*waiting)(void* object) = nullptr;
inline void (*retire)(void* object) = nullptr;
inline bool (*desertBird)(void* game, void* exploded) = nullptr;
inline void (*excludeBossDropFromBird)(void* game, void* object) = nullptr;
}
