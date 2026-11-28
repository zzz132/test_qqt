package probe

import (
	"fmt"
	"strings"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// observeBossCoinUDPPickups reads receipts from an already authenticated Type-2
// relay, as a fallback when its reliable 0x0FAD copy was not accounted. The
// native authority does queue a reliable copy for coins as well as loot.
// Do not use the relay normalizer here: its filtering would rewrite native
// ACK/sequence data.
// The reward event key shared with TCP provides exactly-once accounting.
func (server *Server) observeBossCoinUDPPickups(sender *connectionSession, roomID uint16, ciphertext []byte) {
	if sender == nil || sender.liveUIN.Load() == 0 || sender.moderationKicked.Load() ||
		sender.liveRoomID.Load() != uint32(roomID) {
		return
	}
	state, ok := server.worldState().Room(roomID)
	if !ok {
		return
	}
	snapshot := state.Snapshot()
	category, _ := snapshot.Settings.GameType.Category()
	if snapshot.Phase != roomstate.PhaseInMatch || snapshot.ActiveGameID == 0 || category != roomstate.CategoryCompetitive {
		return
	}
	battle, err := server.competitiveBattle(snapshot.ActiveGameID)
	if err != nil || battle.Objective() != match.CompetitiveObjectiveBoss || battle.ArbitratorPlayerID() != sender.routingPlayerID() {
		return
	}
	batch, err := game.DecodeQQTPPPGameplayBatch(ciphertext)
	if err != nil || batch.GameID != snapshot.ActiveGameID {
		return
	}
	count, money := 0, uint32(0)
	// Per-pickup receipts are debug detail only: accounting above is
	// unchanged, and the slice/join cost is paid solely when requested.
	details := server.rewardDetailLoggingEnabled()
	var receipts []string
	for _, entry := range batch.Entries {
		packet := entry.Package
		for _, message := range packet.Messages {
			if message.DataID != game.NotifyPlayerGetItem {
				continue
			}
			item, parseErr := game.ParsePlayerItemEvent(game.GameEvent{Schema: game.NotifyPlayerGetItem, Body: message.Data})
			if parseErr != nil || !battle.HasParticipant(item.PlayerID) {
				continue
			}
			// Arbitrator packages can carry another participant's notification;
			// actor-indexed packages must identify that same participant. NPC
			// pickups never become account currency.
			if packet.PlayerID != sender.routingPlayerID() && packet.PlayerID != item.PlayerID {
				continue
			}
			reward, proven := sceneelement.NativeReward(sceneelement.ID(item.ItemID))
			if !proven || reward.Kind != sceneelement.RewardMatchSugar {
				continue
			}
			recorded, recordErr := battle.RecordNativeSceneReward(item.PlayerID, item.ClientTime, item.ItemID, item.PosX, item.PosY)
			if recordErr == nil && recorded {
				count++
				money += reward.Value
				if details {
					receipts = append(receipts, fmt.Sprintf("player_%d_item_%d_time_%d_money_%d", item.PlayerID, item.ItemID, item.ClientTime, reward.Value))
				}
			}
		}
	}
	if count != 0 && details {
		server.log(logEvent{Level: "debug", Event: "competitive_boss_coin_udp_recorded", AccountID: fmt.Sprint(sender.liveUIN.Load()),
			RoomID: fmt.Sprint(roomID), GameID: snapshot.ActiveGameID, Result: fmt.Sprintf("pickups_%d_money_%d_pending_settlement_%s", count, money, strings.Join(receipts, ";"))})
	}
}
