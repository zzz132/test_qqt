package probe

import (
	"errors"
	"testing"

	"qqtang/internal/protocol/game"
)

func TestClassifyStartGameRejection(t *testing.T) {
	tests := []struct {
		context string
		id      uint16
		message string
	}{
		{"competitive room 1 requires at least two players", game.StartGameResultPlayersRequired, "玩家个数不足，不能开始游戏。"},
		{"room player 2 is not ready", game.StartGameResultPlayersNotReady, "必须所有玩家准备才可以开始游戏。"},
		{"competitive room 1 requires at least two teams", game.StartGameResultTeamInvalid, "需要至少两个队伍才可以开始游戏。"},
		{"Bun room 1 requires exactly two teams", game.StartGameResultTeamInvalid, "包子玩法需要恰好两队且人数相等，只允许1v1、2v2、3v3、4v4；标准和自由规则均适用。"},
		{"standard competitive room 1 has unbalanced team 2 size 1; want 2", game.StartGameResultTeamInvalid, "标准场各队人数必须相同。"},
		{"random teams require an even number of human players, at least two: room members=3", game.StartGameResultTeamInvalid, "随机队友需要偶数名玩家（至少两人）；服务器当前统计到3人。"},
		{"random teams require an even number of human players, at least two: participants=3", game.StartGameResultTeamInvalid, "随机队友需要偶数名玩家（至少两人）；服务器当前统计到3人。"},
		{"single-player competitive Boss room 1 requires item 30098", game.StartGameResultItemRequired, "单人BOSS需要有效且未收藏的单人BOSS卡；召唤材料不能代替此卡。"},
		{"single-player competitive Boss map 910 requires item 30098", game.StartGameResultItemRequired, "单人BOSS需要有效且未收藏的单人BOSS卡；召唤材料不能代替此卡。"},
	}
	for _, test := range tests {
		t.Run(test.context, func(t *testing.T) {
			got := classifyStartGameRejection(errors.New(test.context))
			if got.ResultID != test.id || got.Message != test.message {
				t.Fatalf("rejection = %+v, want id 0x%04X message %q", got, test.id, test.message)
			}
		})
	}
}

func TestClassifySinglePlayerCompetitiveMapRejection(t *testing.T) {
	for _, tc := range []struct {
		name    string
		random  bool
		message string
	}{
		{"random map", true, "本次随机到的地图无法开启单人对局，请重试或手动选图。"},
		{"fixed map", false, "当前地图或召唤道具不满足BOSS卡的开始条件。"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyStartGameRejection(&singlePlayerCompetitiveMapError{mapID: 1001, random: tc.random})
			if got.ResultID != game.StartGameResultItemRequired || got.Message != tc.message {
				t.Fatalf("rejection = %+v, want message %q", got, tc.message)
			}
		})
	}
}
