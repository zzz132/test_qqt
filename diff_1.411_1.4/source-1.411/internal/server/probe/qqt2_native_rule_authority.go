package probe

import (
	"fmt"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

// Adapt Dot's ordinary f247c0d6 dispatch guard at the two actual uplinks. The
// native 0x10E1 producer exists only in rule 2 and belongs to its arbitrator.
// A rule-1 Boss receiver does not authorize a client producer. Use the battle's
// frozen map, not the potentially delayed TCP session map projection.
func (server *Server) validateNativeBombDispatchPackages(packages []game.GameplayDataPackage, sender uint16, battle *match.CompetitiveBattle) error {
	if server.config.EnableGameplayCompatibilityMode {
		return nil
	}
	for _, packet := range packages {
		for _, message := range packet.Messages {
			if message.DataID != game.NotifyDispatchBomb {
				continue
			}
			dispatch, err := game.ParseDispatchBombEvent(game.GameEvent{Schema: game.NotifyDispatchBomb, Body: message.Data})
			if err != nil {
				return err
			}
			if battle == nil || server.mapCatalog == nil || !battle.IsArbitrator(sender) || dispatch.PlayerID != sender || packet.PlayerID != sender {
				return fmt.Errorf("dispatch-bomb requires the current participant arbitrator as sender and author")
			}
			selected, ok := server.mapCatalog.CompetitiveMap(battle.MapID())
			if !ok || selected.Rule != mapdata.CompetitiveRuleKickBomb {
				return fmt.Errorf("dispatch-bomb has no client producer on this map rule")
			}
		}
	}
	return nil
}

// Mirror the known reliable machine-state producer gate before native relay
// and fast accounting. The inner PlayerID is a referenced participant and may
// differ from the arbitrator; use the battle's frozen map for the rule check.
func (server *Server) validateNativeMachinePackages(packages []game.GameplayDataPackage, sender uint16, battle *match.CompetitiveBattle) error {
	if server.config.EnableGameplayCompatibilityMode {
		return nil
	}
	for _, packet := range packages {
		for _, message := range packet.Messages {
			var target uint16
			switch message.DataID {
			case game.NotifyMachineFree, game.NotifyMachineAngry, game.NotifyMachineGrace, game.NotifyMachineCool, game.NotifyMachineMove:
				state, err := game.ParseMachineBombState(game.GameEvent{Schema: uint16(message.DataID), Body: message.Data})
				if err != nil {
					return err
				}
				target = state.PlayerID
			case game.NotifyWrestleSkill:
				// Despite its schema name, native rule 7 registers this producer.
				action, err := game.ParseWrestleAction(game.GameEvent{Schema: game.NotifyWrestleSkill, Body: message.Data})
				if err != nil {
					return err
				}
				target = action.PlayerID
			default:
				continue
			}
			if battle == nil || server.mapCatalog == nil || !battle.IsArbitrator(sender) || !battle.HasParticipant(target) {
				return fmt.Errorf("machine state requires the current competitive arbitrator and a participant target")
			}
			selected, ok := server.mapCatalog.CompetitiveMap(battle.MapID())
			if !ok || selected.Rule != mapdata.CompetitiveRuleMachine {
				return fmt.Errorf("machine state has no client producer on this map rule")
			}
		}
	}
	return nil
}
