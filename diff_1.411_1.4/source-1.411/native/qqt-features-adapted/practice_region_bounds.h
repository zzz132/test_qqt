#pragma once
// Closing side of the practice "unlock regions" toggle.
//
// Opening the toggle runs the native 0x5E801B advance to the last field. That
// terminal branch leaves manager+0xA4 = 1 and the whole-map rectangle
// (0, 0, columns, rows) at manager+0x20..0x2C. Closing the toggle therefore has
// to rewrite that rectangle, because the native player cell check reads it
// through the getter 0x5E7F92.
//
// Field semantics are read from the same-version Client.exe instructions (see
// audit/checkpoint-region/CLIENT-REGION-DISASM.json and REGION-RECT.md):
//   0x5B7C2F  call 0x5E7F92            -> rect copy (16 bytes from manager+0x20)
//   0x5B7C6B  fld [actor+0x33C] ... /40 -> row   (y, from the movement actor
//   0x5B7C79  fld [actor+0x338] ... /40 -> col   (x, at world+0x3828)
//   0x5B7C98  cmp row,  [scene+0x37F8->... ] ... 0x3B7C rows, 0x3B78 cols
//   0x5B7CB2  cmp row,  rect+0x24 (top)   ; 0x5B7CBF add rect+0x2C (height)
//   0x5B7CC9  cmp col,  rect+0x20 (left)  ; 0x5B7CD3 add rect+0x28 (width)
// so the record is {left, top, width, height} with an exclusive right/bottom
// edge, and rows come from the actor's y while columns come from x.
//
// This header only decides *which* existing field record to write back. It
// never moves the cursor, never writes +0xA4 and never touches an actor, so
// closing the toggle cannot recreate a dead monster or reopen the map.
#include <cstdint>

namespace qqt_practice_region_bounds {

constexpr unsigned kMaxFields = 64;  // the audited region-manager bound

struct Rect {
    int32_t left = 0;
    int32_t top = 0;
    int32_t width = 0;
    int32_t height = 0;
};

inline bool usable(const Rect& rect) {
    return rect.left >= 0 && rect.top >= 0 && rect.width >= 1 && rect.height >= 1;
}

inline bool same(const Rect& a, const Rect& b) {
    return a.left == b.left && a.top == b.top && a.width == b.width && a.height == b.height;
}

// Native test: rect.left <= col < rect.left + rect.width and
// rect.top <= row < rect.top + rect.height (0x5B7CB2..0x5B7CD7).
inline bool contains(const Rect& rect, int col, int row) {
    if (!usable(rect)) return false;
    const int right = rect.left + rect.width;
    const int bottom = rect.top + rect.height;
    return col >= rect.left && col < right && row >= rect.top && row < bottom;
}

inline int indexForCell(const Rect* fields, unsigned count, int col, int row) {
    if (!fields) return -1;
    if (count > kMaxFields) count = kMaxFields;
    for (unsigned i = 0; i < count; ++i)
        if (contains(fields[i], col, row)) return static_cast<int>(i);
    return -1;
}

enum class Source : int {
    None = 0,
    CurrentField,   // the field the local player currently stands in
    CursorField,    // outside every field: the field at the native cursor
    LastField,      // outside every field and the cursor index is unusable
};

inline const char* describe(Source source) {
    switch (source) {
    case Source::CurrentField: return "current";
    case Source::CursorField: return "cursor";
    case Source::LastField: return "last";
    case Source::None: break;
    }
    return "none";
}

struct Plan {
    bool write = false;
    Rect rect{};
    int index = -1;
    Source source = Source::None;
};

// Chosen rectangle to write back. Never invents a rectangle: the result is
// always one of the records the native field list already holds, so the
// boundary can only be a real field of this map.
inline Plan plan(const Rect* fields, unsigned count, int cursorIndex, int col, int row) {
    Plan out;
    if (!fields || !count) return out;
    if (count > kMaxFields) count = kMaxFields;
    const int last = static_cast<int>(count) - 1;
    int index = indexForCell(fields, count, col, row);
    Source source = Source::CurrentField;
    if (index < 0) {
        if (cursorIndex >= 0 && cursorIndex <= last) {
            index = cursorIndex;
            source = Source::CursorField;
        } else {
            index = last;
            source = Source::LastField;
        }
    }
    if (!usable(fields[index])) return out;
    out.write = true;
    out.rect = fields[index];
    out.index = index;
    out.source = source;
    return out;
}

}  // namespace qqt_practice_region_bounds
