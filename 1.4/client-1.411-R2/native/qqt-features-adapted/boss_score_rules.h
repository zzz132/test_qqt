#pragma once

#include <algorithm>

namespace qqt_boss_score {

struct HitPlan {
    unsigned points = 0;
    unsigned money = 0;
};

// The native harm callback runs after exactly one HP is removed. Accepting a
// larger observed change also keeps the plan correct if several hits are
// delivered together. HP 1 is the ninth non-lethal hit. The death reward
// uses a separate pool and never consumes unused hit-trial points.
template<class Roll>
HitPlan onHarm(int& lastHealth, int currentHealth, unsigned& pointsLeft,
               unsigned& moneyLeft, Roll roll) {
    HitPlan plan;
    if (currentHealth < 1 || currentHealth > 9 || currentHealth >= lastHealth)
        return plan;
    for (int hp = lastHealth - 1; hp >= currentHealth; --hp) {
        const bool success = roll();
        // The hit pool has nine units, independent of player count.
        if (success && pointsLeft) {
            --pointsLeft;
            ++plan.points;
        }
        // Spread money across the nine callbacks so the death packet leaves
        // room for fixed points, outfit rewards, and recycled base items.
        const unsigned moneyNow = std::min<unsigned>(moneyLeft,
            (moneyLeft + static_cast<unsigned>(hp) - 1) / static_cast<unsigned>(hp));
        moneyLeft -= moneyNow;
        plan.money += moneyNow;
    }
    lastHealth = currentHealth;
    return plan;
}

} // namespace qqt_boss_score
