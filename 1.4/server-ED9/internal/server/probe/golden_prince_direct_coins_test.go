package probe

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

func TestSpecialPrinceDirectHitSocketKeepsXPWithoutCoin(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("explicit client resource root required")
	}
	for _, golden := range []bool{false, true} {
		name := "jie"
		boss := "jie_prince"
		mapID := uint32(217)
		hp := uint16(4)
		base := game.JiePrinceHitBase
		if golden {
			name = "golden"
			boss = match.GoldenPrinceID
			mapID = 310
			hp = 9
			base = game.GoldenPrinceHitBase
		}
		t.Run(name, func(t *testing.T) {
			s, owner, peer, _ := newBossCoinUDPFixture(t)
			cleanupTestTCPSenders(t, s)
			var err error
			s.mapCatalog, err = mapdata.LoadCatalog(root)
			if err != nil {
				t.Fatal(err)
			}
			b, err := match.NewCompetitiveBattleWithRuleConfig(77, mapID, 1, []match.CompetitiveParticipant{{UIN: owner.UIN, PlayerID: 1, RoleID: 7, TeamID: 1}, {UIN: peer.UIN, PlayerID: 2, RoleID: 8, TeamID: 1}}, match.CompetitiveRuleConfig{ConclusionPolicy: match.CompetitiveConclusionClientRule, Objective: match.CompetitiveObjectiveBoss, TeamTopology: match.CompetitiveTeamsCooperative, BossID: boss, BossEntityIDs: []uint16{30001}, TeamCoinsDirect: true, BossCoinPools: map[uint16]uint32{30001: 0}})
			if err != nil {
				t.Fatal(err)
			}
			s.competitiveBattles[77] = b
			start := time.Now().Add(-10 * time.Second)
			if golden {
				b.StartGoldenPrinceClock(start, 2000)
			} else {
				b.StartJiePrinceClock(start, 2000)
			}
			members := []*connectionSession{owner, peer}
			wires := make([]*roundDispatchWrittenConn, 2)
			for i, member := range members {
				member.notePacket(testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, member.RoomID, member.UIN, nil))
				wires[i] = recordMatchStartDelivery(t, s, member)
			}
			hit := game.NPCUseSkillEvent{ObjectID: 30001, Time: 8000, PosX: 77, SkillID: base + hp}
			prepare := s.prepareJiePrinceObservation
			if golden {
				prepare = s.prepareGoldenPrinceObservation
			}
			if _, err := prepare(peer, hit); err == nil {
				t.Fatal("nonowner hit accepted")
			}
			for i := 0; i < 2; i++ {
				publish, err := prepare(owner, hit)
				if err != nil {
					t.Fatal(err)
				}
				if i == 0 && publish == nil {
					t.Fatal("valid hit missing publication")
				}
				if publish != nil {
					publish()
				}
			}
			for i, member := range members {
				observed := 0
				for _, packet := range matchStartDeliveredPackets(t, s, member, wires[i]) {
					if packet.Command != game.GameEventNotifyCommand {
						continue
					}
					event, err := game.ParseNotifyGameEventPayload(packet.Payload)
					if err != nil {
						t.Fatal(err)
					}
					if event.Schema != game.NotifyNPCUseSkill {
						continue
					}
					notice, err := game.ParseNPCUseSkillEvent(game.GameEvent{Schema: event.Schema, Body: event.Body})
					if err != nil {
						t.Fatal(err)
					}
					xp := 0
					for _, item := range notice.Items {
						if item.SceneID == uint32(sceneelement.SugarCoin100) && (golden || item.Row != 255 || item.Col != 255) {
							t.Fatal("direct mode sent a drawable native coin")
						}
						if item.SceneID == uint32(sceneelement.Experience50) || item.SceneID == uint32(sceneelement.Experience100) {
							xp++
						}
					}
					if xp != 1 {
						t.Fatalf("hit notice changed XP: %+v", notice)
					}
					observed++
				}
				if observed == 0 {
					t.Fatal("no actual socket hit notice")
				}
			}
		})
	}
}

// Execute the actual installed-protocol consumers' source blocks, rather than
// assuming socket delivery proves that native accepted a reduced loot count.
// Only engine allocation/drawing calls are stubbed; gates and bounds are exact.
func TestPrinceDirectInstalledNativeConsumption(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows native harness")
	}
	compiler := os.Getenv("QQT_X86_CXX")
	if compiler == "" {
		const name = "i686-w64-mingw32-clang++.exe"
		compiler, _ = exec.LookPath(name)
		if compiler == "" {
			compiler = filepath.Join(filepath.Dir(os.Getenv("CC")), name)
		}
		if _, err := os.Stat(compiler); err != nil {
			t.Skip("set QQT_X86_CXX or install the x86 LLVM-MinGW compiler")
		}
	}
	readSource := func(name string) string {
		t.Helper()
		sourcePath := filepath.Join("..", "..", "..", "native", "qqt-features", name)
		if b, err := os.ReadFile(sourcePath); err == nil {
			return string(b)
		}
		// Sparse server checkouts still have the paired native Git objects.
		b, err := exec.Command("git", "show", "HEAD:native/qqt-features/"+name).Output()
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	block := func(source, marker string) string {
		t.Helper()
		start := strings.Index(source, marker)
		if start < 0 {
			t.Fatal("native marker missing", marker)
		}
		open := strings.IndexByte(source[start:], '{')
		if open < 0 {
			t.Fatal("native block has no opening brace", marker)
		}
		brace := start + open
		depth := 0
		for i := brace; i < len(source); i++ {
			if source[i] == '{' {
				depth++
			}
			if source[i] == '}' {
				depth--
				if depth == 0 {
					return source[start : i+1]
				}
			}
		}
		t.Fatal("unclosed native block")
		return ""
	}
	gold := block(readSource("golden_prince_native.h"), "if(kind==State) {")
	jieSource := readSource("jie_prince_native.h")
	jie := block(jieSource, "inline bool place(void* game, SceneItem item, Cell origin, QqtSceneLanding::Flight route = nullptr)")
	gateStart := strings.Index(jieSource, "const bool lock = kind == GlueLock || kind == BubbleLock;")
	if gateStart < 0 {
		t.Fatal("native Jie gate start missing")
	}
	jieGate, _, found := strings.Cut(jieSource[gateStart:], "if (kind == VictoryLoot || hitLoot) {")
	if !found {
		t.Fatal("native Jie gate end missing")
	}
	prefix := `#include <cstdint>
#include <cstring>
#include <cassert>
struct Cell {short row=-1,col=-1;};
struct SceneItem {uint32_t id;uint8_t row,col;};
template<class T> T read(const void* p,unsigned o){T v;std::memcpy(&v,(const unsigned char*)p+o,sizeof(v));return v;}
namespace QqtSceneLanding {using Flight=void(*)(void*,void*,short,short,int,int);}
namespace QqtPrinceEquipmentNative {bool allowed(unsigned,uint32_t){return false;}bool stage(void*,uint32_t,short,short){return false;}}
int allocations=0,coinAllocations=0;
void* createItem(uint32_t id){allocations++;if(id==82)coinAllocations++;return nullptr;}
namespace J {
`
	middle := `
constexpr unsigned GlueLock=0x4a16,BubbleLock=0x4a17,EarlyForks=0x4a18,VictoryLoot=0x4a11,Glue=0x4a12,Boss=30001,Map=217;
struct Batch {static constexpr unsigned Capacity=34;unsigned count=0;SceneItem items[Capacity]{};};
struct {bool earlyForksPlaced=false;} round;
bool consumeHit(void* game,const void* body){unsigned kind=0x4a24,target=Boss,count=read<uint8_t>(body,12);bool hitLoot=true;
` + jieGate + `
for(unsigned i=0;i<count;++i)place(game,batch.items[i],{2,3});return false;
}
}
struct {bool dead=false,hasState=false;uint32_t stateTick=0,hitUntil=0;} round;
constexpr unsigned State=0x4b40,GuardMS=5000;
int health=0,xp=0,coins=0;
void clearPhasePlacements(){} void setHP(void*,short v){health=v;}void showGuard(void*){}Cell bossCell(void*){return {};}
void place(void*,SceneItem v,uint32_t,Cell){if(v.id==88)xp++;if(v.id==82)coins++;}
bool consume(void* game,const void* body){unsigned kind=State,count=read<uint8_t>(body,12);uint32_t time=read<uint32_t>(body,2);
`
	suffix := `
return false;}
int main(){
unsigned char game[0x2300]{};int width=15,height=13;std::memcpy(game+0x2234,&width,4);std::memcpy(game+0x2238,&height,4);
unsigned char state[31]{};state[12]=3;uint32_t tick=8000,hp=9,id=88,ignored=1;std::memcpy(state+2,&tick,4);std::memcpy(state+13,&hp,4);std::memcpy(state+19,&id,4);std::memcpy(state+25,&ignored,4);
assert(consume(game,state));assert(health==9&&xp==1&&coins==0);
// Execute Jie's exact count/ID gates and exact place bounds, with XP + an
// unrenderable money slot. The allocator sees XP exactly once and no money.
unsigned char hit[25]{};hit[12]=2;uint32_t xpID=87,coinID=82;std::memcpy(hit+13,&xpID,4);hit[17]=2;hit[18]=3;std::memcpy(hit+19,&coinID,4);hit[23]=hit[24]=255;
assert(!J::consumeHit(game,hit));assert(allocations==1&&coinAllocations==0);
}
`
	dir := t.TempDir()
	source := filepath.Join(dir, "native-consumers.cpp")
	binary := filepath.Join(dir, "native-consumers.exe")
	if err := os.WriteFile(source, []byte(prefix+jie+middle+gold+suffix), 0600); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(compiler, "-std=c++17", "-O0", "-static", source, "-o", binary).CombinedOutput(); err != nil {
		t.Fatalf("native compile: %s: %v", output, err)
	}
	if output, err := exec.Command(binary).CombinedOutput(); err != nil {
		t.Fatalf("native consume: %s: %v", output, err)
	}
}
