#include <cassert>
#include <cstdarg>
#include <cstdio>
#include <random>
#define QQT_NPC_PREDICTION_TEST
#define QQT_GAMEPLAY_TEST
#include "features.cpp"

static unsigned char game[0x5200], rule[0x20], receiver[12];
static unsigned char players[4][0x410], sprites[4][0x330], stats[4][0x400];
static void* roster[] = {players[0], players[1], players[2], players[3]};
static unsigned char packet[20], factory[8], bubble[0x50];
static unsigned factoryStyle, factoryEffect, factoryColor, receiveCalls;
static void* drawnSprite;
static unsigned characterConstructions;
static void* drawnObjective;
static int baseObjective, liveObjective, cosmetic, stoneComponent;
static void* stoneMethods[9];
static unsigned stoneDraws;
static int argumentMode;
static int argumentMatrix[4]={};
static bool matrixDrawTest=false;
static unsigned basePartDraws=0,effectDraws=0;
static void* foxDrawnPart;
static int foxDrawnX;
static unsigned char defaultParts[19][0x98];
static int matrixPart=0;
static unsigned char drawnHud[0x60];
static void __thiscall hudDrawStub(void* hud){memcpy(drawnHud,hud,sizeof(drawnHud));}

static void* __thiscall actorStub(void* pool, uint16_t id) {
    assert(pool == game + 0x1310);
    for (auto* player : roster) if (field<uint16_t>(player, 0x328) == id) return player;
    return nullptr;
}
static void* __thiscall factoryStub(void* target, unsigned style, unsigned effect, unsigned color) {
    assert(target == factory);
    factoryStyle = style; factoryEffect = effect; factoryColor = color;
    field<unsigned>(bubble, 4) = style;
    field<unsigned>(bubble, 8) = effect;
    field<unsigned>(bubble, 12) = color;
    return bubble;
}
static void __thiscall receiverStub(void* target, int schema, void* data) {
    assert(target == receiver);
    ++receiveCalls;
    if (schema == 0x0fa3)
        createRemotePlayerBubble(factory, nullptr, field<unsigned>(data, 6),
                                 field<unsigned>(data, 10), field<unsigned>(data, 14));
}
static void __thiscall drawStub(void* sprite) {
    drawnSprite = sprite;
    if(matrixDrawTest){
        void* part=field<void*>(sprite,0x278+matrixPart*4);
        if(part){auto* methods=field<void**>(part,0);reinterpret_cast<NoArgs>(methods[8])(part);}
    }
    drawnObjective = field<void*>(sprite, 0x278);
}
static void __thiscall constructorStub(void* sprite, unsigned role, unsigned color) {
    ++characterConstructions;
    field<unsigned>(sprite, 0x258) = role;
    field<unsigned>(sprite, 0x25c) = color;
    field<void*>(sprite, 0x278) = &baseObjective;
    if(matrixDrawTest) for(unsigned i=0;i<19;++i)field<void*>(sprite,0x278+i*4)=defaultParts[i];
}
static void __thiscall noArgsStub(void*) {}
static void __thiscall oneArgStub(void*, int) {}
static void __thiscall twoArgsStub(void*, int, int) {}
static void __thiscall stoneStub(void* component) {
    assert(component == &stoneComponent);
    ++stoneDraws;
}
static unsigned char fixedStoneSprite[0x330];
static void __thiscall fixedStoneConstructor(void* s,unsigned role,unsigned) {
    assert(role==1);field<void*>(s,0x278+13*4)=&stoneComponent;
}
static void __thiscall fixedStoneAction(void* s,int action,int) {assert(action==3);field<int>(s,0x268)=action;}
static void __thiscall fixedStoneDirection(void* s,int direction) {assert(direction==270);field<int>(s,0x26c)=direction;}
static void __thiscall fixedStonePosition(void* s,int x,int y) {field<int>(s,0x260)=x;field<int>(s,0x264)=y;}
static int __cdecl parseStub(PyObject*, const char* format, ...) {
    assert(strcmp(format, "i") == 0 || strcmp(format,"iiii")==0);
    va_list args;
    va_start(args, format);
    if(strcmp(format,"i")==0)*va_arg(args, int*) = argumentMode;
    else for(int value:argumentMatrix)*va_arg(args,int*)=value;
    va_end(args);
    return 1;
}
static PyObject* __cdecl integerStub(long value) {
    return reinterpret_cast<PyObject*>(static_cast<uintptr_t>(value + 1));
}
static void __thiscall partDrawStub(void* part){
    foxDrawnPart=part;
    foxDrawnX=field<int>(part,0x7c);
    ++basePartDraws;
}
static void __thiscall effectDrawStub(void* effect){assert(effect);++effectDraws;}
static uintptr_t gameplayTestAddress(uintptr_t address) {
    switch (address) {
    case 0x5e1e46:return reinterpret_cast<uintptr_t>(&hudDrawStub);
    case 0x4264e0:return reinterpret_cast<uintptr_t>(&partDrawStub);
    case 0x583ac0:case 0x583bc0:case 0x583b20:return reinterpret_cast<uintptr_t>(&effectDrawStub);
    case 0x5a287f: return reinterpret_cast<uintptr_t>(&actorStub);
    case 0x5cc58f: return reinterpret_cast<uintptr_t>(&factoryStub);
    case 0x6084bf: return reinterpret_cast<uintptr_t>(&receiverStub);
    case 0x425220: return reinterpret_cast<uintptr_t>(&drawStub);
    case 0x424460: return reinterpret_cast<uintptr_t>(&constructorStub);
    case 0x4247b0: return reinterpret_cast<uintptr_t>(&noArgsStub);
    case 0x424eb0: case 0x425020: return reinterpret_cast<uintptr_t>(&oneArgStub);
    case 0x424a60: case 0x424990: case 0x424f80: return reinterpret_cast<uintptr_t>(&twoArgsStub);
    default: assert(false); return 0;
    }
}

static void setupScene() {
    QqtJiePrinceNative::testLayer = clientLayer();
    field<void*>(clientLayer(), 0x7d4) = game;
    field<uint8_t>(clientLayer(), 0x20) = 2;
    field<uint16_t>(clientLayer(), 0x21) = 7;
    field<uint16_t>(clientLayer(), 0x21 + 0x49) = 100;
    field<void*>(game, 0x4b34) = players[0];
    field<void**>(game, 0x264c) = roster;
    field<void**>(game, 0x2650) = roster + 4;
    field<void*>(game, 0x4ea4) = rule;
    field<int>(rule, 8) = 1;
    field<void*>(receiver, 4) = game;
    const uint16_t ids[] = {7, 100, 1000, 30001};
    for (unsigned i = 0; i < 4; ++i) {
        field<uint16_t>(players[i], 0x328) = ids[i];
        field<void*>(players[i], 0x31c) = sprites[i];
        field<void*>(players[i], 0x400) = stats[i];
        field<uint8_t>(stats[i], 0x2b0) = 0xff;
        field<unsigned>(sprites[i], 0x258) = 1 + i;
        field<void*>(sprites[i], 0x278) = &liveObjective;
        field<void*>(sprites[i], 0x280) = &cosmetic;
    }
    predictorTestDrawAddress = 0x425220;
    bubbleAppearanceInstalled = true;
}

static PlainCharacter* colorClone(void* sprite) {
    for (auto& entry : plain) if (entry.source == sprite) return &entry;
    assert(false);
    return nullptr;
}

static void testAppearanceColorChanges() {
    for (bool matrix : {false, true}) {
        for (auto& entry : plain) clear(entry);
        setupScene();
        appearanceMatrixEnabled = matrix;
        appearance = 2;
        appearanceMatrix.migrate(2);
        matrixDrawTest = false;
        field<uint32_t>(clientLayer(), 0xe) = 100;
        for (unsigned oldColor = 0; oldColor < 8; ++oldColor)
        for (unsigned newColor = 0; newColor < 8; ++newColor) {
            void* sprite = sprites[0];
            field<unsigned>(sprite, 0x25c) = oldColor;
            drawCharacter(sprite, nullptr);
            field<unsigned>(sprite, 0x25c) = newColor;
            field<uint8_t>(players[0], 0x395) = uint8_t(newColor + 1);
            drawCharacter(sprite, nullptr);
            assert(field<unsigned>(colorClone(sprite)->sprite, 0x25c) == newColor);
            assert(field<uint8_t>(players[0], 0x395) == newColor + 1);
            const auto warm = characterConstructions;
            drawCharacter(sprite, nullptr);
            assert(characterConstructions == warm);
            // Same scene address, role and colour in the next game must
            // still discard the previous game's cached resources.
            ++field<uint32_t>(clientLayer(), 0xe);
            drawCharacter(sprite, nullptr);
            assert(characterConstructions == warm + 1);
            assert(field<unsigned>(colorClone(sprite)->sprite, 0x25c) == newColor);
        }
    }
    for (auto& entry : plain) clear(entry);
    appearanceMatrixEnabled = false;
    std::puts("PASS: both appearance paths, all 64 colour transitions, warm reuse and same-address new-game invalidation");
}

static void testEightTeamRandomRounds() {
    static unsigned char actors[8][0x410], models[8][0x330], actorStats[8][0x400];
    void* randomRoster[8];
    unsigned identities[8] = {0,1,2,3,4,5,6,7};
    std::mt19937 random(0x514354);
    for (bool matrix : {false, true}) {
        for (auto& entry : plain) clear(entry);
        appearanceMatrixEnabled = matrix;
        appearance = 2;
        appearanceMatrix.migrate(2);
        matrixDrawTest = false;
        field<uint8_t>(clientLayer(), 0x20) = 8;
        field<void**>(game, 0x264c) = randomRoster;
        field<void**>(game, 0x2650) = randomRoster + 8;
        field<void*>(game, 0x4b34) = actors[0];
        for (unsigned round = 0; round < 32; ++round) {
            std::shuffle(identities, identities + 8, random);
            // Reuse every allocation and the scene pointer. Only the match
            // ID and the player/colour assigned to each allocation change.
            field<uint32_t>(clientLayer(), 0xe) = 200 + round;
            for (unsigned seat = 0; seat < 8; ++seat) {
                const auto identity = identities[seat];
                randomRoster[seat] = actors[seat];
                field<uint16_t>(clientLayer(), 0x21 + seat * 0x49) = uint16_t(identity + 1);
                field<uint16_t>(actors[seat], 0x328) = uint16_t(identity + 1);
                field<uint8_t>(actors[seat], 0x395) = uint8_t(identity + 1);
                field<void*>(actors[seat], 0x31c) = models[seat];
                field<void*>(actors[seat], 0x400) = actorStats[seat];
                field<uint8_t>(actorStats[seat], 0x2b0) = 0xff;
                field<unsigned>(models[seat], 0x258) = 1;
                field<unsigned>(models[seat], 0x25c) = identity;
            }
            const auto before = characterConstructions;
            for (unsigned seat = 0; seat < 8; ++seat) {
                unsigned char original[0x330];
                memcpy(original, models[seat], sizeof(original));
                drawCharacter(models[seat], nullptr);
                assert(field<unsigned>(colorClone(models[seat])->sprite, 0x25c) == identities[seat]);
                assert(memcmp(original, models[seat], sizeof(original)) == 0);
                assert(field<uint8_t>(actors[seat], 0x395) == identities[seat] + 1);
            }
            assert(characterConstructions == before + 8);
            for (unsigned seat = 0; seat < 8; ++seat) drawCharacter(models[seat], nullptr);
            assert(characterConstructions == before + 8);
        }
    }
    for (auto& entry : plain) clear(entry);
    appearanceMatrixEnabled = false;
    setupScene();
    std::puts("PASS: both appearance paths, 32 eight-team shuffled rounds each, current colours, unchanged actors and stable within-game reuse");
}

static void testCharacterRoutes() {
    // Expectations: mode 0 all real; 1 only local plain; 2 all humans plain;
    // mode 3 local real, teammate plain. Dummies and monsters always stay real.
    const bool hidden[4][4] = {{false, false, false, false}, {true, false, false, false},
                              {true, true, false, false}, {false, true, false, false}};
    unsigned char before[sizeof(sprites)];
    memcpy(before, sprites, sizeof(sprites));
    for (int mode = 0; mode < 4; ++mode) {
        appearance = mode;
        for (unsigned i = 0; i < 4; ++i) {
            drawnSprite = nullptr;
            drawCharacter(sprites[i], nullptr);
            assert(drawnSprite);
            assert((drawnSprite != sprites[i]) == hidden[mode][i]);
            if (hidden[mode][i]) {
                assert(field<void*>(drawnSprite, 0x280) == nullptr);
                assert(field<unsigned>(drawnSprite, 0x258) == 1 + i);
            }
        }
    }
    assert(memcmp(before, sprites, sizeof(sprites)) == 0);
    appearance = 3;
    // A carried objective is gameplay information and remains visible.
    field<uint8_t>(stats[1], 0x2b0) = 2;
    drawCharacter(sprites[1], nullptr);
    assert(drawnObjective == &liveObjective);
    assert(field<void*>(drawnSprite, 0x278) == &baseObjective);
    field<uint8_t>(stats[1], 0x2b0) = 0xff;
    field<void*>(game, 0x4b34) = nullptr;
    drawCharacter(sprites[1], nullptr);
    assert(drawnSprite == sprites[1]);
    field<void*>(game, 0x4b34) = players[0];
    // The same setting belongs to the local client, including a non-host seat.
    field<void*>(game, 0x4b34) = players[1];
    drawCharacter(sprites[1], nullptr);
    assert(drawnSprite == sprites[1]);
    drawCharacter(sprites[0], nullptr);
    assert(drawnSprite != sprites[0]);
    field<void*>(game, 0x4b34) = players[0];
    stoneMethods[8] = reinterpret_cast<void*>(&stoneStub);
    field<void**>(&stoneComponent, 0) = stoneMethods;
    QqtPetrificationNative::fallbackStone=fixedStoneSprite;
    QqtPetrificationNative::stoneConstructor=fixedStoneConstructor;
    QqtPetrificationNative::setAction=fixedStoneAction;
    QqtPetrificationNative::setDirection=fixedStoneDirection;
    QqtPetrificationNative::stonePosition=fixedStonePosition;
    fixedStoneConstructor(fixedStoneSprite,1,0);
    for (unsigned i = 0; i < 2; ++i) {
        // A live but unrelated cloth pointer must never defeat the fixed
        // statue resource or draw the crying base body.
        field<void*>(sprites[i], 0x278 + 13 * 4) = &cosmetic;
        field<int>(sprites[i], 0x268) = 3;
        drawCharacter(sprites[i], nullptr);
        field<int>(sprites[i], 0x268) = 0;
    }
    assert(stoneDraws == 2);
    for (auto& entry : plain) clear(entry);
}

static void testBubbleRoutes() {
    for (int mode = 0; mode < 4; ++mode) {
        appearance = mode;
        createLocalPlayerBubble(factory, nullptr, 218, 5, 4);
        const bool hidden = mode == 1 || mode == 2;
        assert(factoryStyle == (hidden ? defaultBubbleAppearance : 218));
        assert(factoryEffect == (hidden ? 0U : 5U) && factoryColor == (hidden ? 0U : 4U));
        assert(field<unsigned>(bubble, 4) == 218 && field<unsigned>(bubble, 8) == 5);
        assert(field<unsigned>(bubble, 12) == 4);
        for (unsigned i = 0; i < 4; ++i) {
            field<uint16_t>(packet, 0) = field<uint16_t>(players[i], 0x328);
            field<unsigned>(packet, 6) = 218;
            field<unsigned>(packet, 10) = 5;
            field<unsigned>(packet, 14) = 4;
            receivePlayerBubble(receiver, nullptr, 0x0fa3, packet);
            const bool remoteHidden = i < 2 && (mode == 2 || (mode == 3 && i == 1));
            assert(factoryStyle == (remoteHidden ? defaultBubbleAppearance : 218));
            assert(factoryEffect == (remoteHidden ? 0U : 5U) && factoryColor == (remoteHidden ? 0U : 4U));
            assert(field<unsigned>(bubble, 4) == 218 && field<unsigned>(bubble, 8) == 5);
            assert(field<unsigned>(bubble, 12) == 4 && !hideReceivedPlayerBubble);
        }
    }
    for (int mode : {2, 3}) {
        appearance = mode;
        field<uint16_t>(packet, 0) = 100;
        for (int schema : {0x10e1, 0x115d, 0x1169})
            assert(!shouldHideReceivedPlayerBubble(receiver, schema, packet));
        field<int>(rule, 8) = 6;
        field<unsigned>(packet, 6) = 9;
        receivePlayerBubble(receiver, nullptr, 0x0fa3, packet);
        assert(factoryStyle == 9);
        field<int>(rule, 8) = 1;
        field<unsigned>(packet, 6) = 218;
    }
    appearance = 3;
    field<void*>(game, 0x4b34) = nullptr;
    assert(!shouldHideReceivedPlayerBubble(receiver, 0x0fa3, packet));
    field<void*>(game, 0x4b34) = players[0];
    field<void*>(game, 0x4b34) = players[1];
    field<uint16_t>(packet, 0) = 100;
    assert(!shouldHideReceivedPlayerBubble(receiver, 0x0fa3, packet));
    field<uint16_t>(packet, 0) = 7;
    assert(shouldHideReceivedPlayerBubble(receiver, 0x0fa3, packet));
    field<void*>(game, 0x4b34) = players[0];
    field<uint16_t>(packet, 0) = 999;
    assert(!shouldHideReceivedPlayerBubble(receiver, 0x0fa3, packet));
    assert(!shouldHideReceivedPlayerBubble(nullptr, 0x0fa3, packet));
    assert(!shouldHideReceivedPlayerBubble(receiver, 0x0fa3, nullptr));
    hideReceivedPlayerBubble = true;
    receivePlayerBubble(receiver, nullptr, 0x0fa3, packet);
    assert(hideReceivedPlayerBubble && factoryStyle == 218);
    hideReceivedPlayerBubble = false;
    assert(receiveCalls == 19);
}

static void testSavedPreference() {
    assert(GetModuleFileNameW(nullptr, settingsPath, MAX_PATH));
    auto* slash = wcsrchr(settingsPath, L'\\');
    assert(slash);
    swprintf(slash + 1, MAX_PATH - static_cast<unsigned>(slash + 1 - settingsPath),
             L"appearance-test-%lu.ini", GetCurrentProcessId());
    parse = &parseStub; integer = &integerStub;
    supported = drawInstalled = bubbleAppearanceInstalled = true;
    for (int mode = 0; mode < 4; ++mode) {
        argumentMode = mode;
        assert(setAppearance(nullptr, nullptr) == integerStub(1));
        appearance = 0; // A fresh client reads the same INI key.
        appearance = loadAppearancePreference();
        assert(appearanceMode(nullptr, nullptr) == integerStub(mode));
    }
    for (int mode : {-1, 4, 99}) {
        argumentMode = mode;
        assert(setAppearance(nullptr, nullptr) == integerStub(0));
        assert(appearance == 3 && loadAppearancePreference() == 3);
    }
    drawInstalled = false;
    argumentMode = 0;
    assert(setAppearance(nullptr, nullptr) == integerStub(0));
    assert(loadAppearancePreference() == 3);
    assert(WritePrivateProfileStringW(L"appearance", L"hide", L"99", settingsPath));
    assert(loadAppearancePreference() == 0);
    assert(DeleteFileW(settingsPath));
}

static void testMatrix() {
    void* methods[12]={};methods[8]=reinterpret_cast<void*>(&partDrawStub);
    appearancePartVtable=reinterpret_cast<uintptr_t>(methods);
    matrixDrawTest=true;appearanceMatrixEnabled=true;appearance=0;
    unsigned char live[0x98]={};field<uintptr_t>(live,0)=appearancePartVtable;
    int effect;field<void*>(live,0x84)=&effect;
    for(bool inRoom:{false,true})for(unsigned owner:{0U,1U})
    for(int direction:{0,90,180,270})
    for(int part:{0,1,2,3,5,7,8,9,10,13,14,15,16,17,18})
    for(int base:{0,1})for(int forge:{0,1}){
        unsigned char roomScope[0x330]={},roomWrapper[16]={};
        field<void*>(roomWrapper,4)=sprites[owner];
        field<void*>(roomScope,0x230+owner*4)=roomWrapper;
        field<unsigned char>(roomScope,0x2e8)=0;
        appearanceRoom=inRoom?roomScope:nullptr;
        const unsigned column=owner*2;
        matrixPart=part;const unsigned slot=qqt_appearance::physicalSlot[part];
        field<int>(live,0x1c)=direction;
        for(auto& mask:appearanceMatrix.masks)mask=qqt_appearance::allSlots;
        if(!base)appearanceMatrix.masks[column]&=~(1U<<slot);
        if(!forge)appearanceMatrix.masks[column+1]&=~(1U<<slot);
        // Force another hidden slot so even all-visible exercises mixed rendering.
        appearanceMatrix.masks[column]&=~(1U<<((slot+1)%13));
        field<void*>(sprites[owner],0x278+part*4)=live;
        unsigned char before[0x330];memcpy(before,sprites[owner],sizeof(before));
        basePartDraws=effectDraws=0;
        assert(drawMatrixCharacter(sprites[owner]));
        // Unmodified generic parts use the native vtable (direct stub); its
        // full effect path is covered by changed slots below.
        if(!(base&&forge)){
            assert(basePartDraws==1);
            assert(effectDraws==unsigned(forge?(direction==90||direction==270?2:1):0));
        }
        assert(memcmp(before,sprites[owner],sizeof(before))==0);
        assert(field<void*>(live,0x84)==&effect);
        field<void*>(sprites[owner],0x278+part*4)=nullptr;
        appearanceRoom=nullptr;
    }
    // Independent self/other bubble columns, preserving packet metadata.
    for(int base:{0,1})for(int forge:{0,1}){
        appearanceMatrix.masks[0]=appearanceMatrix.masks[2]=base?qqt_appearance::allSlots:0;
        appearanceMatrix.masks[1]=appearanceMatrix.masks[3]=forge?qqt_appearance::allSlots:0;
        createLocalPlayerBubble(factory,nullptr,218,5,4);
        assert(factoryStyle==(base?218:defaultBubbleAppearance));assert(factoryEffect==unsigned(forge?5:0));
        field<uint16_t>(packet,0)=100;field<unsigned>(packet,6)=218;field<unsigned>(packet,10)=5;field<unsigned>(packet,14)=4;
        receivePlayerBubble(receiver,nullptr,0x0fa3,packet);
        assert(factoryStyle==(base?218:defaultBubbleAppearance));assert(factoryEffect==unsigned(forge?5:0));
        assert(field<unsigned>(bubble,4)==218&&field<unsigned>(bubble,8)==5&&field<unsigned>(bubble,12)==4);
    }
    for(int mode=0;mode<4;++mode){
        appearanceMatrix.migrate(mode);
        for(bool self:{false,true})for(unsigned slot=0;slot<21;++slot)
            assert(appearanceVisible(self,false,slot)==!qqt_appearance::hidesPlayer(mode,self));
    }
    // Owner scope: room self seat can be nonzero; lobby is local; previews
    // without a room/game actor are deliberately left untouched.
    unsigned char room[0x330]={},wrapper[16]={},preview[0x330]={};
    field<void*>(wrapper,4)=preview;field<void*>(room,0x230+3*4)=wrapper;field<unsigned char>(room,0x2e8)=3;
    appearanceRoom=room;bool self=false;void* actor=nullptr;
    assert(matrixSpriteOwner(preview,self,actor)&&self&&!actor);
    field<unsigned char>(room,0x2e8)=0;assert(matrixSpriteOwner(preview,self,actor)&&!self);
    appearanceRoom=nullptr;assert(!matrixSpriteOwner(preview,self,actor));
    appearanceLobby=true;assert(matrixSpriteOwner(preview,self,actor)&&self);appearanceLobby=false;
    // Persisted v1 body checkbox must hide sailor clothes (cladorn, slot 8)
    // in both scopes without changing either base column or the other player.
    assert(WritePrivateProfileStringW(L"appearance_matrix",L"version",L"1",settingsPath));
    assert(WritePrivateProfileStringW(L"appearance_matrix",L"self_forge",L"2087806",settingsPath));
    assert(WritePrivateProfileStringW(L"appearance_matrix",L"others_forge",L"2097151",settingsPath));
    loadAppearanceMatrix(0);
    for(unsigned slot:{0U,2U,4U,5U,6U,7U,8U,9U,10U,13U}) {
        assert(!appearanceMatrix.visible(true,true,slot));
        assert(appearanceMatrix.visible(false,true,slot));
    }
    assert(appearanceMatrix.masks[0]==qqt_appearance::allSlots);
    assert(appearanceMatrix.masks[2]==qqt_appearance::allSlots);
    assert(GetPrivateProfileIntW(L"appearance_matrix",L"version",0,settingsPath)==2);
    // New independent choices survive restart; migration must run only once.
    appearanceMatrix.masks[1]|=1U<<8;
    assert(saveAppearanceMatrix());loadAppearanceMatrix(0);
    assert(appearanceMatrix.visible(true,true,8)&&!appearanceMatrix.visible(true,true,7));
    assert(WritePrivateProfileStringW(L"appearance_matrix",nullptr,nullptr,settingsPath));
    // Settings round-trip preserves all independent columns and masks unknown bits.
    loadAppearanceMatrix(3);assert(appearanceMatrix.masks[0]==qqt_appearance::allSlots&&appearanceMatrix.masks[2]==0);
    appearanceMatrix.masks[0]=123;appearanceMatrix.masks[1]=456;appearanceMatrix.masks[2]=789;appearanceMatrix.masks[3]=1023;
    assert(saveAppearanceMatrix());appearanceMatrix.migrate(0);loadAppearanceMatrix(0);
    assert(appearanceMatrix.masks[0]==123&&appearanceMatrix.masks[1]==456&&appearanceMatrix.masks[2]==789&&appearanceMatrix.masks[3]==1023);
    // Exercise the public API, including refusal/rollback when persistence fails.
    supported=drawInstalled=bubbleAppearanceInstalled=appearanceScopesInstalled=true;
    for(int i=0;i<4;++i)argumentMatrix[i]=(i+1)*37;
    assert(setAppearanceMatrix(nullptr,nullptr)==integerStub(1));
    loadAppearanceMatrix(0);
    for(int i=0;i<4;++i)assert(appearanceMatrix.masks[i]==unsigned(argumentMatrix[i]));
    const auto before=appearanceMatrix;
    argumentMatrix[0]=-1;assert(setAppearanceMatrix(nullptr,nullptr)==integerStub(0));
    argumentMatrix[0]=7;appearanceScopesInstalled=false;
    assert(setAppearanceMatrix(nullptr,nullptr)==integerStub(0));appearanceScopesInstalled=true;
    const wchar_t first=settingsPath[0];settingsPath[0]=0;
    assert(setAppearanceMatrix(nullptr,nullptr)==integerStub(0));settingsPath[0]=first;
    assert(memcmp(&before,&appearanceMatrix,sizeof(before))==0);
    assert(DeleteFileW(settingsPath));
    for(auto& entry:plain)clear(entry);
    appearanceMatrixEnabled=false;matrixDrawTest=false;
    appearancePartVtable=0x797058;
}

static void testHud() {
    appearanceMatrixEnabled=true;
    unsigned char hud[0x60],before[0x60];
    memset(hud,0x47,sizeof(hud));
    for(unsigned actor=0;actor<4;++actor)for(unsigned hidden=0;hidden<16;++hidden){
        appearanceMatrix.migrate(0);
        for(unsigned col=0;col<2;++col)for(unsigned part=0;part<2;++part)
            if(hidden&(1U<<(col*2+part)))appearanceMatrix.masks[col*2]&=~(1U<<(19+part));
        field<void*>(hud,4)=players[actor];memcpy(before,hud,sizeof(hud));
        drawAppearanceHud(hud,nullptr);
        const unsigned selected=actor==0?0:2;
        for(unsigned byte=0;byte<sizeof(hud);++byte){
            const bool hideCard=actor<2&&(hidden&(1U<<selected));
            const bool hideBound=actor<2&&(hidden&(1U<<(selected+1)));
            assert(drawnHud[byte]==((hideCard&&byte>=0x58&&byte<0x5c)||(hideBound&&byte>=0x5c)?0:before[byte]));
        }
        assert(memcmp(hud,before,sizeof(hud))==0);
    }
    // Missing local identity fails open; changing host/self seat is honored.
    appearanceMatrix.migrate(0);appearanceMatrix.masks[0]&=~(1U<<19);
    field<void*>(hud,4)=players[1];field<void*>(game,0x4b34)=players[1];
    drawAppearanceHud(hud,nullptr);assert(field<void*>(drawnHud,0x58)==nullptr);
    field<void*>(game,0x4b34)=nullptr;
    drawAppearanceHud(hud,nullptr);assert(memcmp(drawnHud,hud,sizeof(hud))==0);
    field<void*>(game,0x4b34)=players[0];appearanceMatrixEnabled=false;
    drawAppearanceHud(hud,nullptr);assert(memcmp(drawnHud,hud,sizeof(hud))==0);
}

static void testFoxTail() {
    const unsigned roles[]={1,2,3,4,5,6,7,8,9,10,11,13,14,15,16,18,19,20,21,22,200};
    void* methods[12]={};
    methods[8]=reinterpret_cast<void*>(&QqtFoxTail::drawPart);
    void* proxyMethods[12]={};
    proxyMethods[8]=reinterpret_cast<void*>(&drawAppearancePart);
    for (unsigned role:roles) for (int action:{1,4,2})
    for (int direction:{0,90,180,270}) for (int layer:{15,16}) {
        unsigned char sprite[0x330]={},tail[0x98]={},back[0x98]={};
        field<unsigned>(sprite,0x258)=role;
        field<void*>(tail,0)=methods;
        field<void*>(tail,4)=sprite;
        field<int>(tail,0x0c)=layer;
        field<int>(tail,0x14)=action;
        field<int>(tail,0x1c)=direction;
        field<unsigned>(tail,0x10)=layer==16 ? 51U : 351U;
        // The real native setter leaves this default key intact. Reading it
        // as the equipped ID misses foxes and can hide a different backpack.
        field<unsigned>(tail,0x30)=layer==16 ? 0x1a000001U : 0x19283d01U;
        field<int>(tail,0x7c)=200;
        field<int>(tail,0x80)=300;
        int effect;
        field<void*>(tail,0x84)=&effect;
        field<void*>(sprite,0x278+layer*4)=tail;
        field<void*>(back,0)=methods;
        field<void*>(back,4)=sprite;
        field<int>(back,0x0c)=15;
        field<unsigned>(back,0x30)=10301U<<8;
        if (layer==16) field<void*>(sprite,0x278+15*4)=back;
        unsigned char before[sizeof(tail)];memcpy(before,tail,sizeof(before));
        unsigned char spriteBefore[sizeof(sprite)];memcpy(spriteBefore,sprite,sizeof(spriteBefore));
        basePartDraws=0;
        QqtFoxTail::drawPart(tail,nullptr);
        assert(basePartDraws==1);
        const int shift=(action==1 || action==4) ? (direction==0 ? 4 : direction==180 ? -4 : 0) : 0;
        assert(foxDrawnX==200+shift);
        assert(memcmp(before,tail,sizeof(before))==0);
        assert(memcmp(spriteBefore,sprite,sizeof(spriteBefore))==0);
        // Repeated frames cannot accumulate the offset or replace ownership.
        QqtFoxTail::drawPart(tail,nullptr);assert(foxDrawnX==200+shift);
        assert(memcmp(before,tail,sizeof(before))==0);

        if (layer==16) {
            basePartDraws=0;QqtFoxTail::drawPart(back,nullptr);
            assert(basePartDraws==unsigned(role==3 ? 0 : 1));
            // Every other equipped backpack and other roles' default back
            // parts retain their exact draw path alongside the fox front item.
            for (unsigned resource:{141U,154U,10101U,10601U}) {
                field<unsigned>(back,0x10)=resource;
                basePartDraws=0;QqtFoxTail::drawPart(back,nullptr);
                assert(basePartDraws==1 && foxDrawnPart==back);
            }
        }
        // Same-layer resource IDs alone must not catch other equipment.
        field<unsigned>(tail,0x10)=layer==16 ? 351U : 51U;
        basePartDraws=0;QqtFoxTail::drawPart(tail,nullptr);
        assert(basePartDraws==1 && foxDrawnPart==tail && foxDrawnX==200);
    }

    // Matrix hidden/replaced fox parts must restore the default tail. Its
    // fallback may belong to a plain clone, so pass the displayed owner.
    unsigned char sprite[0x330]={},clone[0x330]={},tail[0x98]={},back[0x98]={};
    field<unsigned>(sprite,0x258)=3;
    field<void*>(tail,0)=methods;field<void*>(tail,4)=sprite;
    field<int>(tail,0x0c)=16;field<unsigned>(tail,0x10)=51;
    field<void*>(back,0)=methods;field<void*>(back,4)=clone;
    field<int>(back,0x0c)=15;field<unsigned>(back,0x30)=10301U<<8;
    AppearancePartProxy front{},rear{};
    field<void*>(front.part,0)=proxyMethods;
    field<void*>(rear.part,0)=proxyMethods;
    front.live=tail;
    field<void*>(sprite,0x278+16*4)=&front;
    for (bool visible:{false,true}) {
        front.base=visible ? tail : nullptr;
        assert(QqtFoxTail::hideDefault(back,sprite)==visible);
        rear.live=tail;rear.base=back;rear.forge=false;
        basePartDraws=0;drawAppearancePart(&rear,nullptr);
        assert(basePartDraws==unsigned(visible ? 0 : 1));
    }
    // Only the three reviewed front items also replace XiaoQian's default
    // tail. They keep their native origins and never hide an equipped back.
    for (unsigned role:roles) for (unsigned resource:{32U,206U,237U,36U,48U,141U,351U}) {
        field<unsigned>(sprite,0x258)=role;
        field<unsigned>(tail,0x10)=resource;
        field<void*>(sprite,0x278+16*4)=tail;
        const bool replaces=resource==32 || resource==206 || resource==237;
        assert(QqtFoxTail::hideDefault(back,sprite)==(role==3 && replaces));
        field<int>(tail,0x14)=1;field<int>(tail,0x1c)=0;field<int>(tail,0x7c)=200;
        basePartDraws=0;QqtFoxTail::drawPart(tail,nullptr);
        assert(basePartDraws==1 && foxDrawnX==200);
        field<unsigned>(back,0x10)=141;
        assert(!QqtFoxTail::hideDefault(back,sprite));
        field<unsigned>(back,0x10)=0;
        front.base=nullptr;
        field<void*>(sprite,0x278+16*4)=&front;
        assert(!QqtFoxTail::hideDefault(back,sprite));
        front.base=tail;
        assert(QqtFoxTail::hideDefault(back,sprite)==(role==3 && replaces));
    }
    field<unsigned>(sprite,0x258)=3;
    // A hidden backpack base borrows the orange tail from the default clone.
    // Replacing that tail must not discard the equipped backpack's independent
    // forge effects, including when the replacing front item is hidden too.
    unsigned char equippedBack[0x98]={};int backEffect;
    field<void*>(equippedBack,4)=sprite;
    field<int>(equippedBack,0x0c)=15;field<unsigned>(equippedBack,0x10)=141;
    field<unsigned>(equippedBack,0x30)=10301U<<8;
    field<void*>(equippedBack,0x84)=&backEffect;
    rear.live=equippedBack;rear.base=back;
    field<void*>(sprite,0x278+15*4)=&rear;
    field<void*>(sprite,0x278+16*4)=&front;
    for (unsigned resource:{51U,32U,206U,237U}) for (int direction:{0,90,180,270})
    for (bool frontVisible:{false,true}) for (bool forge:{false,true}) for (unsigned backResource:{0U,141U}) {
        field<unsigned>(tail,0x10)=resource;
        front.base=frontVisible ? tail : nullptr;
        field<unsigned>(equippedBack,0x10)=backResource;
        field<int>(equippedBack,0x1c)=direction;rear.forge=forge;
        unsigned char before[sizeof(equippedBack)];memcpy(before,equippedBack,sizeof(before));
        basePartDraws=effectDraws=0;drawAppearancePart(&rear,nullptr);
        assert(basePartDraws==unsigned(frontVisible ? 0 : 1));
        const bool showForge=forge && (!frontVisible || backResource!=0);
        assert(effectDraws==unsigned(showForge ? (direction==90 || direction==270 ? 2 : 1) : 0));
        assert(memcmp(before,equippedBack,sizeof(before))==0);
    }
    field<void*>(sprite,0x278+15*4)=nullptr;
    // Unequip or change to an unrelated front accessory restores the tail.
    field<void*>(sprite,0x278+16*4)=tail;
    field<unsigned>(tail,0x10)=36;
    assert(!QqtFoxTail::hideDefault(back,sprite));
    field<void*>(sprite,0x278+16*4)=nullptr;
    assert(!QqtFoxTail::hideDefault(back,sprite));
    std::puts("PASS fox-tail: all 21 roles, two assets, four directions, stand/walk/special actions, default-tail suppression, unrelated front/back resources, appearance fallback and immutable repeated draws");
}

int main() {
    static_assert(sizeof(void*) == 4, "Exercise the native x86 calling conventions");
    setupScene();
    testCharacterRoutes();
    testAppearanceColorChanges();
    testEightTeamRandomRounds();
    testBubbleRoutes();
    testSavedPreference();
    testMatrix();
    testHud();
    testFoxTail();
    std::puts("PASS: legacy modes + 960 room/match self/other directional matrix combinations, bubble base/forge independence, owner scope, HUD namecard layers, objectives, stone, INI migration/reload");
    return 0;
}
