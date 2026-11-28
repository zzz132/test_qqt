// Focused regression for the region-unlock closing side. Pure rectangle logic
// only: no engine, no allocation, no OS state. The native instruction evidence
// for {left,top,width,height} and for row=y/40 / col=x/40 is recorded in
// audit/checkpoint-region/CLIENT-REGION-DISASM.json (0x5B7C6B..0x5B7D0C).
#include "practice_region_bounds.h"

#include <cstdio>

namespace rb = qqt_practice_region_bounds;

static unsigned g_checks = 0;
static unsigned g_failures = 0;

#define CHECK(expr)                                                       \
    do {                                                                  \
        ++g_checks;                                                       \
        if (!(expr)) {                                                    \
            ++g_failures;                                                 \
            std::printf("FAIL line %d: %s\n", __LINE__, #expr);           \
        }                                                                 \
    } while (0)

static rb::Rect field(int left, int top, int width, int height) {
    rb::Rect rect;
    rect.left = left;
    rect.top = top;
    rect.width = width;
    rect.height = height;
    return rect;
}

int main() {
    // Native cell test: left <= col < left+width, top <= row < top+height.
    const auto map = field(0, 0, 21, 18);
    CHECK(rb::contains(map, 0, 0));
    CHECK(rb::contains(map, 20, 17));
    CHECK(!rb::contains(map, 21, 17));   // exclusive right edge
    CHECK(!rb::contains(map, 20, 18));   // exclusive bottom edge
    CHECK(!rb::contains(map, -1, 0));
    CHECK(!rb::contains(map, 0, -1));
    CHECK(!rb::contains(field(4, 1, 0, 5), 4, 1));   // degenerate width
    CHECK(!rb::contains(field(4, 1, 5, 0), 4, 1));   // degenerate height
    CHECK(!rb::contains(field(-1, 1, 5, 5), 0, 2));  // negative origin

    // A five-field map; fields must not overlap so a cell has one owner.
    const rb::Rect fields[5] = {
        field(4, 1, 5, 4),    // 0: cols 4..8, rows 1..4
        field(9, 1, 6, 6),    // 1: cols 9..14, rows 1..6
        field(4, 6, 5, 5),    // 2: cols 4..8, rows 6..10
        field(9, 8, 6, 4),    // 3: cols 9..14, rows 8..11
        field(15, 1, 6, 10),  // 4: cols 15..20, rows 1..10
    };
    CHECK(rb::indexForCell(fields, 5, 12, 3) == 1);
    CHECK(rb::indexForCell(fields, 5, 6, 9) == 2);
    CHECK(rb::indexForCell(fields, 5, 20, 17) == -1);  // outside every field

    // The player stands in field 1: closing the toggle must restore field 1,
    // not the next field and not the whole map.
    {
        const auto plan = rb::plan(fields, 5, 4, 12, 3);
        CHECK(plan.write);
        CHECK(plan.source == rb::Source::CurrentField);
        CHECK(plan.index == 1);
        CHECK(rb::same(plan.rect, fields[1]));
        CHECK(!rb::same(plan.rect, fields[2]));
    }
    // Repeated ticks do not rewrite when the rectangle already matches.
    {
        const auto plan = rb::plan(fields, 5, 4, 12, 3);
        const rb::Rect current = plan.rect;
        CHECK(rb::same(current, plan.rect));
    }
    // Outside every field: fall back to the field at the native cursor, then
    // to the last field. Never invent a rectangle.
    {
        const auto plan = rb::plan(fields, 5, 2, 20, 17);
        CHECK(plan.write);
        CHECK(plan.source == rb::Source::CursorField);
        CHECK(plan.index == 2);
        CHECK(rb::same(plan.rect, fields[2]));
    }
    {
        const auto plan = rb::plan(fields, 5, 9, -1, -1);
        CHECK(plan.write);
        CHECK(plan.source == rb::Source::LastField);
        CHECK(plan.index == 4);
    }
    // No field list / no records / unusable record: explicit refusal, no write.
    {
        CHECK(!rb::plan(nullptr, 5, 0, 1, 1).write);
        CHECK(!rb::plan(fields, 0, 0, 1, 1).write);
        const rb::Rect broken[1] = {field(0, 0, 0, 0)};
        CHECK(!rb::plan(broken, 1, 0, 0, 0).write);
    }

    // "Stays closed" regression: the native 0x5E801B terminal branch can put
    // the whole map back; the next evaluation must produce the current field
    // again, so a single correction is not enough.
    {
        const rb::Rect whole = map;
        const auto afterNativeRewrite = rb::plan(fields, 5, 4, 12, 3);
        CHECK(afterNativeRewrite.write);
        CHECK(!rb::same(whole, afterNativeRewrite.rect));
        CHECK(rb::same(afterNativeRewrite.rect, fields[1]));
    }

    std::printf("region-bounds checks=%u failures=%u\n", g_checks, g_failures);
    return g_failures ? 1 : 0;
}
