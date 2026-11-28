package probe

import (
	"fmt"

	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

func recordCompetitiveSculptureExplosion(battle *match.CompetitiveBattle, producerID uint16, explosion game.BombExplodeEvent) (int, bool, error) {
	if battle == nil || !battle.UsesSculptureObjective() {
		return 0, false, nil
	}
	arbitratorID := battle.ArbitratorPlayerID()
	if producerID != arbitratorID || explosion.PlayerID != arbitratorID {
		return 0, false, fmt.Errorf("sculpture explosion producer/header %d/%d is not arbitrator %d", producerID, explosion.PlayerID, arbitratorID)
	}
	bombs := make([]match.CompetitiveSculptureExplodedBomb, len(explosion.Bombs))
	for index, bomb := range explosion.Bombs {
		bombs[index] = match.CompetitiveSculptureExplodedBomb{
			PlayerID: bomb.PlayerID, ClientTime: bomb.ClientTime,
			BombID: bomb.BombID, Row: bomb.Row, Column: bomb.Column,
			RowMin: bomb.RowMin, RowMax: bomb.RowMax, ColumnMin: bomb.ColumnMin, ColumnMax: bomb.ColumnMax,
		}
	}
	return battle.RecordSculptureExplosion(explosion.PlayerID, explosion.ClientTime, bombs)
}
