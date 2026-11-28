package probe

import (
	"encoding/binary"
	"fmt"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

// Compatibility is an operator-selected rollback of inferred native producer,
// proxy and object rules. It never grants a connection, room or game identity.
func (server *Server) validateCompatibilityMatchSession(session *connectionSession) error {
	if err := server.validateMatchInputConnection(session); err != nil {
		return err
	}
	return server.validateMatchInputMembership(session)
}

func validateGameplayPackageGameIDs(packages []game.GameplayDataPackage, gameID uint32) error {
	if len(packages) == 0 || gameID == 0 {
		return fmt.Errorf("gameplay packages require a current match")
	}
	for index, packet := range packages {
		if packet.GameID != gameID {
			return fmt.Errorf("gameplay package %d game %d != active game %d", index, packet.GameID, gameID)
		}
	}
	return nil
}

func (server *Server) validateGameplayFastPackagesForMatch(packages []game.GameplayDataPackage, sender uint16, gameID uint32, competitive *match.CompetitiveBattle, adventure *match.AdventureBattle) error {
	if err := validatePickupResultPackages(packages, sender, gameID, competitive, adventure); err != nil {
		return err
	}
	if server.config.EnableGameplayCompatibilityMode {
		if err := validateGameplayPackageGameIDs(packages, gameID); err != nil {
			return err
		}
		return validateCompatibilityBossPackages(packages, sender, competitive)
	}
	return validateGameplayFastPackagesForMatch(packages, sender, gameID, competitive, adventure)
}

// Named Bosses are explicitly registered gameplay entities. Preserve their
// existing advertised object/skill contract while suspending inferred producer
// restrictions for ordinary player and unknown native scene traffic.
func validateCompatibilityBossPackages(packages []game.GameplayDataPackage, sender uint16, battle *match.CompetitiveBattle) error {
	if battle == nil || battle.BossID() == "" {
		return nil
	}
	for _, packet := range packages {
		if battle.HasBossEntity(packet.PlayerID) {
			if err := validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{packet}, sender, packet.GameID, battle, nil); err != nil {
				return err
			}
			continue
		}
		for _, message := range packet.Messages {
			referencesBoss := len(message.Data) >= 2 && battle.HasBossEntity(binary.BigEndian.Uint16(message.Data))
			if message.DataID != game.NotifyNPCUseSkill && !referencesBoss {
				continue
			}
			covered := packet
			covered.Messages = []game.BattleMessageData{message}
			if err := validateNativeEventActors(covered, sender, battle, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

func (server *Server) authorizeCompetitiveActor(session *connectionSession, battle *match.CompetitiveBattle, actorID uint16, operation string) (bool, error) {
	if server.config.EnableGameplayCompatibilityMode && battle != nil && battle.HasParticipant(actorID) {
		if err := server.validateCompatibilityMatchSession(session); err != nil {
			return false, err
		}
		return actorID != session.Profile.PlayerID, nil
	}
	return authorizeCompetitiveActor(session, battle, actorID, operation)
}

func (server *Server) spectatorRewardChecksEnabled() bool {
	return server.config.RequireSpectatorRewards && !server.config.EnableGameplayCompatibilityMode
}

// The battle remains the source of normal objective accounting. A cached
// session map or an inferred list of client producers is not an ingress veto
// while compatibility is enabled.
func (server *Server) compatibilityCompetitiveRule(session *connectionSession) (*match.CompetitiveBattle, mapdata.CompetitiveRuleKind, error) {
	if err := server.validateCompatibilityMatchSession(session); err != nil {
		return nil, "", err
	}
	battle, err := server.competitiveBattle(session.CurrentGameID)
	if err != nil {
		return nil, "", err
	}
	rule := mapdata.CompetitiveRuleOrdinary
	if server.mapCatalog != nil {
		if selected, ok := server.mapCatalog.CompetitiveMap(battle.MapID()); ok {
			rule = selected.Rule
		}
	}
	return battle, rule, nil
}
