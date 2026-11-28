#pragma once

// Native SetPosition propagates the sprite anchor to its render parts.
// Header-only stores leave the parts drawing their previous cached anchor.
// Use that same setter for the temporary draw and for every return path's
// restore. This guard does not select actions, directions or animation frames.
namespace qqt_remote_draw {
using SetPosition = void (__thiscall*)(void*, int, int);

class ScopedPosition {
public:
    ScopedPosition(void* sprite, SetPosition setter, bool enabled,
                   int originalX, int originalY, int drawX, int drawY)
        : sprite_(sprite), setter_(setter), x_(originalX), y_(originalY),
          active_(enabled && sprite && setter &&
                  (originalX!=drawX || originalY!=drawY)) {
        if(active_) setter_(sprite_,drawX,drawY);
    }
    ~ScopedPosition() {
        if(active_) setter_(sprite_,x_,y_);
    }
    ScopedPosition(const ScopedPosition&) = delete;
    ScopedPosition& operator=(const ScopedPosition&) = delete;
private:
    void* sprite_;
    SetPosition setter_;
    int x_, y_;
    bool active_;
};
}
