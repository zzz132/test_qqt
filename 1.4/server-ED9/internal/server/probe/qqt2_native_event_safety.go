package probe

import (
	"fmt"

	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

// Keep this list explicit: adjacent schemas and the high bits of a native
// DWORD are not aliases. Unknown/ACK traffic retains its transport contract.
func nativeSafetyEventPresent(schema uint32) bool {
	switch schema {
	case game.NotifyPlayerLeave, game.NotifyPlayerEatBomb, game.NotifyCancelUseProp, game.NotifyWrestleSkill,
		game.PlayerKnocked, game.BoxStopped,
		game.NotifyPlayerRelive, game.NotifyPropTrigger,
		game.NotifyGenerateBox, game.NotifyPushMapElement, game.NotifyMapElementKnock, game.NotifyFire,
		game.NotifyMapElementStop, game.NotifyPlayerKnocked, game.NotifyPlayerTrapped,
		game.PlayerBeExploded, game.PlayerThrowBomb, game.NotifyBombExplode, game.NotifyPlayerDieEvent, game.NotifyPlayerKilled,
		game.RequestKillPlayer, game.RequestSavePlayer, game.NotifyPlayerSaved,
		game.NotifyNPCDropItem, game.NotifyDispatchItem, game.NotifyDispatchBomb,
		game.NotifyNPCTalk, game.NotifyRecoverAvatar,
		game.NotifyMapElementExploded,
		game.NotifyMachineFree, game.NotifyMachineAngry, game.NotifyMachineGrace,
		game.NotifyMachineCool, game.NotifyMachineMove:
		return true
	default:
		return false
	}
}

// Type-2 reaches peers before its REQUEST_PLAY audit mirror. A later TCP
// rejection cannot protect the native receive code from an invalid array or
// a forged authoritative notification. Apply existing protocol decoders and
// the proven TCP producer rules before either native relay or fast accounting.
// This does not establish collision, damage, NPC lifetime or cheat attribution.
// Avatar recovery uses validateNativeAvatarRecoveryMessages at package scope.
func validateNativePeerEventSafety(message game.BattleMessageData, sender uint16, competitive *match.CompetitiveBattle, adventure *match.AdventureBattle) error {
	if err := validateOrdinaryCompetitivePickup(message, sender, competitive); err != nil {
		return err
	}
	if !nativeSafetyEventPresent(message.DataID) {
		return nil
	}
	event := game.GameEvent{Schema: uint16(message.DataID), Body: message.Data}
	participant := func(id uint16) bool {
		return (competitive != nil && competitive.HasParticipant(id)) ||
			(adventure != nil && adventure.HasParticipant(id))
	}
	arbitrator := func() error {
		if (competitive != nil && competitive.IsArbitrator(sender)) ||
			(adventure != nil && adventure.IsArbitrator(sender)) {
			return nil
		}
		return fmt.Errorf("schema 0x%04X sender %d is not the current arbitrator", message.DataID, sender)
	}
	var err error
	switch message.DataID {
	case game.NotifyPlayerLeave:
		return rejectPeerSceneLeave()
	case game.NotifyPlayerEatBomb, game.NotifyCancelUseProp:
		return fmt.Errorf("schema 0x%04X is server-generated, not a peer notification", message.DataID)
	case game.NotifyWrestleSkill:
		// Native rule 7 installs the 0x6184BA request producer; its elected
		// host's 0x5FFF01 emits 0x115B. validateNativeMachinePackages checks
		// the battle's frozen map rule before both raw relay and fast audit.
		var action game.WrestleAction
		action, err = game.ParseWrestleAction(event)
		if err == nil && (competitive == nil || !competitive.IsArbitrator(sender)) {
			err = fmt.Errorf("skill notify requires the current competitive arbitrator")
		}
		if err == nil && !competitive.HasParticipant(action.PlayerID) {
			err = fmt.Errorf("skill notify target %d is not a current participant", action.PlayerID)
		}
	case game.PlayerKnocked, game.BoxStopped:
		return fmt.Errorf("schema 0x%04X is an internal physics record, not a peer notification", message.DataID)
	case game.NotifyPlayerRelive:
		var relive game.PlayerReliveEvent
		relive, err = game.ParsePlayerReliveEvent(event)
		if err == nil {
			err = arbitrator()
		}
		if err == nil && !participant(relive.PlayerID) {
			err = fmt.Errorf("relive target %d is not a participant", relive.PlayerID)
		}
	case game.NotifyPropTrigger:
		var trigger game.PropTriggerEvent
		trigger, err = game.ParsePropTriggerEvent(event)
		if err == nil {
			err = arbitrator()
		}
		if err == nil {
			err = validateNativePropTriggerEntities(trigger, competitive, adventure)
		}
	case game.NotifyGenerateBox, game.NotifyPushMapElement, game.NotifyMapElementKnock, game.NotifyFire:
		var referenced uint16
		switch message.DataID {
		case game.NotifyGenerateBox:
			_, err = game.ParseGenerateBoxesEvent(event)
		case game.NotifyPushMapElement:
			var push game.PushMapElementNotify
			push, err = game.ParsePushMapElementNotify(event)
			referenced = push.PlayerID
		case game.NotifyMapElementKnock:
			_, err = game.ParseMapElementKnockEvent(event)
		case game.NotifyFire:
			var fire game.PlayerTimedStateEvent
			fire, err = game.ParsePlayerTimedStateEvent(event)
			referenced = fire.PlayerID
		}
		if err == nil {
			err = arbitrator()
		}
		if err == nil && referenced != 0 && !participant(referenced) {
			err = fmt.Errorf("box state target %d is not a participant", referenced)
		}
	// Any observer may emit these three box-physics notifications. Do not
	// mistake their target for the sender or impose an arbitrator-only rule.
	case game.NotifyMapElementStop:
		_, err = game.ParseMapElementStopEvent(event)
	case game.NotifyPlayerKnocked, game.NotifyPlayerTrapped:
		var target uint16
		if message.DataID == game.NotifyPlayerKnocked {
			var knocked game.PlayerKnockedEvent
			knocked, err = game.ParsePlayerKnockedEvent(event)
			target = knocked.PlayerID
		} else {
			var trapped game.PlayerTimedStateEvent
			trapped, err = game.ParsePlayerTimedStateEvent(event)
			target = trapped.PlayerID
		}
		// Observers may report other participants. The native proxy path also
		// accepts registered rule entities; retain those identities and only
		// reject targets absent from the competitive battle's known tables.
		// Adventure runtime objects are not registered here.
		if err == nil && competitive != nil && !competitive.HasParticipant(target) &&
			!competitive.HasNativeNPCEntity(target) && !competitive.HasBossEntity(target) {
			err = fmt.Errorf("box observation target %d is not a registered battle entity", target)
		}
	case game.PlayerBeExploded:
		// Reuse the reliable path's fixed-body decoder before native relay.
		// This checks shape only; positions and every nonzero avatar flag keep
		// their existing meaning, and it does not establish a real collision.
		_, err = game.ParsePlayerExplodedEvent(event)
	case game.PlayerThrowBomb:
		// Reuse the reliable peer-uplink parser. The server-generated 12-byte
		// projection with this schema is a separate outbound-only contract.
		_, err = game.ParseKickBombAction(event)
	case game.RequestKillPlayer, game.RequestSavePlayer, game.NotifyPlayerSaved:
		// The reliable path already uses this exact 12-byte schema. Preserve
		// valid reported identities; this does not authorize a kill or rescue.
		_, err = game.ParsePlayerInteractionEvent(event)
	case game.NotifyBombExplode:
		err = game.ValidateBombExplodeEvent(event)
	case game.NotifyPlayerDieEvent:
		var death game.PlayerDeathEvent
		death, err = game.ParsePlayerDeathEvent(event)
		// Match the reliable adventure dispatcher's existing producer rule
		// before the native peer copy can affect another client. Self reports
		// and the elected host's proxies remain valid, including retransmits.
		// This proves only report authority, not damage or an actual NPC death.
		if err == nil && adventure != nil && death.PlayerID != sender && !adventure.IsArbitrator(sender) {
			err = fmt.Errorf("adventure death sender %d cannot report target %d", sender, death.PlayerID)
		}
	case game.NotifyPlayerKilled:
		_, err = game.ParsePlayerKilledEvent(event)
	case game.NotifyNPCDropItem:
		_, err = game.ParseNPCDropItemEvent(event)
	case game.NotifyNPCTalk:
		_, err = game.ParseNPCTalkEvent(event)
	case game.NotifyDispatchItem:
		_, err = game.ParseDispatchItemEvent(event)
	case game.NotifyDispatchBomb:
		_, err = game.ParseDispatchBombEvent(event)
	case game.NotifyMapElementExploded:
		_, err = game.ParseMapElementsExplodedEvent(event)
	case game.NotifyMachineFree, game.NotifyMachineAngry, game.NotifyMachineGrace,
		game.NotifyMachineCool, game.NotifyMachineMove:
		_, err = game.ParseMachineBombState(event)
	}
	return err
}

// The 0x10F7 producer and consumer resolve both UserID and affected IDs
// through the player table, then the NPC table (0x5DBC3E, 0x5F9830, 0x601D18).
// The human roster alone therefore rejects native NPC traps and any mixed
// death/pickup batch carrying them. Only recognize the battle's known scene
// entities; this helper never grants sender authority or proves the effect.
// Both callers separately require the elected arbitrator and a parsed body.
func validateNativePropTriggerEntities(trigger game.PropTriggerEvent, competitive *match.CompetitiveBattle, adventure *match.AdventureBattle) error {
	known := func(id uint16) bool {
		return (competitive != nil && (competitive.HasParticipant(id) || competitive.HasBossEntity(id) || competitive.HasNativeNPCEntity(id))) ||
			(adventure != nil && (adventure.HasParticipant(id) || adventure.HasNativeNPCEntity(id)))
	}
	if !known(trigger.UserID) {
		return fmt.Errorf("prop user %d is not a registered battle entity", trigger.UserID)
	}
	for _, affected := range trigger.AffectedPlayers {
		if !known(affected.PlayerID) {
			return fmt.Errorf("prop target %d is not a registered battle entity", affected.PlayerID)
		}
	}
	return nil
}
