#pragma once

namespace QqtFoxTail {

// CCharacterPart::Wear (0x425bf0) writes the equipped ID at +0x10. The packed
// key at +0x30 still describes the default layer even after changing outfits.
// Physical layer is at +0x0c, owner at +4 and image origin at +0x7c.
static bool fox(void* part) {
    if (!part) return false;
    const int layer=field<int>(part,0x0c);
    const unsigned resource=field<unsigned>(part,0x10);
    return (layer==16 && resource==51) || (layer==15 && resource==351);
}

static bool replacesDefaultTail(void* part) {
    if (fox(part)) return true;
    if (!part || field<int>(part,0x0c)!=16) return false;
    const unsigned resource=field<unsigned>(part,0x10);
    // Reviewed front-slot assets: phoenix tail, nine tails and the imported
    // Yulin cape. Their own origins and other front/back items stay native.
    return resource==32 || resource==206 || resource==237;
}

static bool hideDefault(void* part,void* owner) {
    if (!owner || field<unsigned>(owner,0x258)!=3 || field<int>(part,0x0c)!=15 ||
        field<unsigned>(part,0x10)!=0 ||
        ((field<unsigned>(part,0x30)>>8)&0xffff)!=10301) return false;
    // Inspect the effective base in this draw. An appearance proxy may show
    // the default part instead of its equipped item, or hide it altogether.
    return replacesDefaultTail(visibleAppearanceBase(field<void*>(owner,0x278+16*4))) ||
        replacesDefaultTail(visibleAppearanceBase(field<void*>(owner,0x278+15*4)));
}

static void draw(void* part,void* owner) {
    if (hideDefault(part,owner)) return;
    const int action=field<int>(part,0x14);
    const int direction=field<int>(part,0x1c);
    if (fox(part) && (action==1 || action==4) && (direction==0 || direction==180)) {
        // Bring the side root four logical pixels into the outfit. Borrow the
        // draw state so repeated draws, animation updates and destruction keep
        // the real origins, resources and forge-effect ownership intact.
        unsigned char view[0x98];
        memcpy(view,part,sizeof(view));
        field<int>(view,0x7c)+=direction==0 ? 4 : -4;
        native<NoArgs>(0x4264e0)(view);
        return;
    }
    native<NoArgs>(0x4264e0)(part);
}

static void __fastcall drawPart(void* part,void*) {
    draw(part,field<void*>(part,4));
}

static void install() {
    // All native generic-part callers, including shop/collection previews,
    // use this verified thunk. The matrix's borrowed-base path calls draw().
    redirect(0x4109ec,0x4264e0,reinterpret_cast<void*>(&drawPart));
}

}
