#pragma once
// Verified retail thunks: room 0x4575d0, lobby 0x54eb00, generic part 0x4264e0.
// Scope ownership explicitly; shop/forge/collection previews never acquire it.
static uintptr_t appearancePartVtable=0x797058;
static void* appearanceRoom = nullptr;
static bool appearanceLobby = false;
static void __fastcall drawAppearanceRoom(void* room,void*) {
    void* previous=appearanceRoom; appearanceRoom=room;
    native<NoArgs>(0x4575d0)(room); appearanceRoom=previous;
}
static void __fastcall drawAppearanceLobby(void* lobby,void*) {
    const bool previous=appearanceLobby; appearanceLobby=true;
    native<NoArgs>(0x54eb00)(lobby); appearanceLobby=previous;
}
struct AppearancePartProxy {
    unsigned char part[0x98];
    void* methods[12];
    void* base;
    void* live;
    bool forge;
};
static void __fastcall drawAppearancePart(void* part,void*);
static void* visibleAppearanceBase(void* part) {
    if (part && field<void**>(part,0)[8]==reinterpret_cast<void*>(&drawAppearancePart))
        return static_cast<AppearancePartProxy*>(part)->base;
    return part;
}
#include "fox_tail_render.h"
static void drawAppearanceEffect(void* effect,uintptr_t address) {
    if (effect) native<NoArgs>(address)(effect);
}
static void __fastcall drawAppearancePart(void* part,void*) {
    auto* proxy=static_cast<AppearancePartProxy*>(part);
    void* owner=field<void*>(proxy->live,4);
    // Base and forge ownership are independent: a borrowed default tail may
    // be suppressed while an equipped backpack's forge effects stay visible.
    const bool showForge=proxy->forge && !QqtFoxTail::hideDefault(proxy->live,owner);
    const int direction=field<int>(proxy->live,0x1c);
    void* effect=showForge ? field<void*>(proxy->live,0x84) : nullptr;
    if (direction==90) drawAppearanceEffect(effect,0x583bc0);
    if (direction==270) drawAppearanceEffect(effect,0x583b20);
    if (proxy->base) {
        // Borrow only immutable image/action state. Never mutate real equipment
        // or effect objects, and never destroy borrowed resources.
        unsigned char base[0x98]; memcpy(base,proxy->base,sizeof(base));
        field<void*>(base,0x84)=field<void*>(base,0x88)=field<void*>(base,0x8c)=nullptr;
        QqtFoxTail::draw(base,owner);
    }
    if (direction==90) drawAppearanceEffect(effect,0x583b20);
    else if (direction==270) drawAppearanceEffect(effect,0x583bc0);
    else if (direction==0 || direction==180) {
        void* directional=showForge ? field<void*>(proxy->live,direction==0?0x88:0x8c):nullptr;
        drawAppearanceEffect(directional?directional:effect,0x583ac0);
    }
}
static bool matrixSpriteOwner(void* sprite,bool& self,void*& player) {
    player=nullptr;
    if (appearanceRoom) {
        const unsigned seat=field<unsigned char>(appearanceRoom,0x2e8);
        if (seat>=8) return false;
        for(unsigned i=0;i<8;++i) {
            void* wrapper=field<void*>(appearanceRoom,0x230+i*4);
            if(wrapper && field<void*>(wrapper,4)==sprite) {self=i==seat;return true;}
        }
        return false;
    }
    if (appearanceLobby) {self=true;return true;}
    player=playerForSprite(sprite,2);
    if(!player) return false;
    void* game=field<void*>(QQT_APPEARANCE_LAYER,0x7d4);
    void* local=game?field<void*>(game,0x4b34):nullptr;
    if(!local) return false;
    self=local==player; return true;
}
static bool drawMatrixCharacter(void* sprite) {
    if(!appearanceMatrixEnabled) return false;
    bool self=false;void* player=nullptr;
    if(!matrixSpriteOwner(sprite,self,player)) return false;
    bool changed=false;
    for(unsigned i=0;i<16;++i)
        if(!appearanceVisible(self,false,i)||!appearanceVisible(self,true,i)) changed=true;
    if(!changed) return false;
    const unsigned role=field<unsigned>(sprite,0x258);
    const DWORD now=GetTickCount();
    PlainCharacter* entry=findPlainCharacter(sprite,role);
    if(!entry){
        entry=&plain[0];
        for(auto& item:plain){if(!item.sprite){entry=&item;break;}if(now-item.drawn>now-entry->drawn)entry=&item;}
        clear(*entry);
        void* copy=HeapAlloc(GetProcessHeap(),HEAP_ZERO_MEMORY,0x330);
        if(!copy)return false;
        native<Constructor>(0x424460)(copy,role,field<unsigned>(sprite,0x25c));
        *entry={sprite,copy,role,now};
    }
    void* copy=entry->sprite;
    native<TwoArgs>(0x424a60)(copy,field<int>(sprite,0x268),-1);
    native<OneArg>(0x424eb0)(copy,field<int>(sprite,0x26c));
    native<TwoArgs>(0x424990)(copy,field<int>(sprite,0x260),field<int>(sprite,0x264));
    native<TwoArgs>(0x424f80)(copy,field<int>(sprite,0x324),field<int>(sprite,0x328));
    native<OneArg>(0x425020)(copy,static_cast<int>(std::min<DWORD>(now-entry->drawn,100)));
    entry->drawn=now;
    void* saved[42];memcpy(saved,static_cast<unsigned char*>(sprite)+0x278,sizeof(saved));
    AppearancePartProxy proxies[19] = {};
    void* stats=player?field<void*>(player,0x400):nullptr;
    for(unsigned i=0;i<21;++i){
        const int slot=qqt_appearance::physicalSlot[i];
        if(slot<0 || (i==0&&stats&&field<unsigned char>(stats,0x2b0)!=0xff))continue;
        const bool base=appearanceVisible(self,false,slot),forge=appearanceVisible(self,true,slot);
        void*& target=field<void*>(sprite,0x278+i*4);void* live=target;
        if(base&&forge)continue;
        if(i>=19){if(!base)target=nullptr;continue;}
        void* fallback=field<void*>(copy,0x278+i*4);
        if(!live){if(!base)target=fallback;continue;}
        // Only the verified generic part supports these effect fields.
        if(field<uintptr_t>(live,0)!=appearancePartVtable){continue;}
        auto& proxy=proxies[i];memcpy(proxy.part,live,sizeof(proxy.part));
        memcpy(proxy.methods,field<void*>(live,0),sizeof(proxy.methods));
        proxy.methods[8]=reinterpret_cast<void*>(&drawAppearancePart);
        field<void*>(proxy.part,0)=proxy.methods;
        proxy.base=base?live:fallback;proxy.live=live;proxy.forge=forge;
        target=&proxy;
    }
    native<NoArgs>(0x425220)(sprite);
    // The native renderer also sorts a second pointer array. Restore both so
    // no stack proxy can survive this draw or leak into update/destruction.
    memcpy(static_cast<unsigned char*>(sprite)+0x278,saved,sizeof(saved));
    ++hiddenDraws;return true;
}

// Retail HUD initializer 0x5e1c24 maps actor+0x3dc / +0x3e4 to resource
// categories 0x1e (namecard) / 0x1f (namecardbound), stored at +0x58/+0x5c.
// Its draw method draws those independently of nickname, title and avatar.
static void __fastcall drawAppearanceHud(void* hud,void*) {
    void* player=field<void*>(hud,4);
    void* game=field<void*>(QQT_APPEARANCE_LAYER,0x7d4);
    void* local=game?field<void*>(game,0x4b34):nullptr;
    if(!appearanceMatrixEnabled || !player || !local ||
       playerForSprite(field<void*>(player,0x31c),2)!=player) {
        native<NoArgs>(0x5e1e46)(hud);return;
    }
    const bool self=player==local;
    const bool card=appearanceVisible(self,false,19),bound=appearanceVisible(self,false,20);
    if(card&&bound){native<NoArgs>(0x5e1e46)(hud);return;}
    // Borrow the full verified 0x60-byte draw state. Never change the live
    // resource pointers: animation updates and destruction still own them.
    unsigned char view[0x60];memcpy(view,hud,sizeof(view));
    if(!card)field<void*>(view,0x58)=nullptr;
    if(!bound)field<void*>(view,0x5c)=nullptr;
    native<NoArgs>(0x5e1e46)(view);
}
