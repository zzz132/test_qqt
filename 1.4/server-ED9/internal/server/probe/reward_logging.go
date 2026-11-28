package probe

import (
	"fmt"

	"qqtang/internal/protocol/game"
)

// Per-round settlement receipts were repeating every multiplier, scene and
// pattern value on the info stream for every player and round. The durable
// reconciliation facts are the outcome, the points actually credited with the
// new total, the sugar credited with the resulting wallet balance, plus the
// daily allowance and GM multiplier that explain a clipped award.
// Info therefore formats only that compact receipt. The full breakdown is
// formatted only at log_level=debug, as a separate *_details record, so the
// default info stream does not pay its formatting cost.
const (
	competitiveSettlementReceiptFormat = "outcome_%d_points_applied_%d_points_total_%d_degree_%d_money_final_%d_balance_%d_cap_%d_gm_%.2f"
	competitiveSettlementDetailsFormat = "outcome_%d_points_outcome_base_%d_points_pre_effect_%d_base_allowed_%d_equipment_percent_%d_pet_percent_%d_pet_double_chance_%d_pet_double_applied_%t_win_multiplier_%d_final_%d_applied_%d_total_%d_degree_%d_money_base_%d_pet_percent_%d_pet_double_chance_%d_pet_double_applied_%t_money_final_%d_balance_%d_patterns_%s_native_base_%d_scene_%d_scene_final_%d_cap_%d_gm_%.2f"
)

// competitiveSettlementReceipt is the committed competitive settlement snapshot
// shared by the room settlement and the single-session commit, so both paths
// describe the same event with the same fields.
type competitiveSettlementReceipt struct {
	Result               game.GameResultCode
	PointOutcomeBase     uint32
	PointBase            uint32
	PointBaseAllowed     uint32
	EquipmentPercent     uint32
	PetPercent           int32
	PetDoubleChance      uint32
	PetDoubleApplied     bool
	WinMultiplier        uint32
	PointsFinal          uint32
	AppliedPoints        uint32
	TotalPoints          uint32
	Degree               uint16
	MoneyBase            uint32
	MoneyPercent         int32
	MoneyDoubleChance    uint32
	MoneyDoubleApplied   bool
	MoneyFinal           uint32
	MoneyBalance         uint32
	Patterns             []game.PatternPoint
	NativeBase           uint32
	SceneExperience      uint32
	ScenePoints          uint32
	PointCap             uint32
	ExperienceMultiplier float64
}

// rewardDetailLoggingEnabled reports whether per-round detail records are
// wanted. Reward accounting never depends on it; it only gates formatting and
// emission of debug detail records.
func (server *Server) rewardDetailLoggingEnabled() bool {
	return server != nil && server.config.LogLevel == "debug"
}

func (server *Server) logCompetitiveSettlementReceipt(connectionID string, uin, gameID uint32, receipt competitiveSettlementReceipt) {
	server.log(logEvent{
		Level: "info", Event: "competitive_profile_result_committed", ConnectionID: connectionID, AccountID: fmt.Sprint(uin), GameID: gameID,
		Result: fmt.Sprintf(competitiveSettlementReceiptFormat,
			receipt.Result, receipt.AppliedPoints, receipt.TotalPoints, receipt.Degree,
			receipt.MoneyFinal, receipt.MoneyBalance, receipt.PointCap, receipt.ExperienceMultiplier),
	})
	if !server.rewardDetailLoggingEnabled() {
		return
	}
	server.log(logEvent{
		Level: "debug", Event: "competitive_profile_result_committed_details", ConnectionID: connectionID, AccountID: fmt.Sprint(uin), GameID: gameID,
		Result: fmt.Sprintf(competitiveSettlementDetailsFormat,
			receipt.Result, receipt.PointOutcomeBase, receipt.PointBase, receipt.PointBaseAllowed,
			receipt.EquipmentPercent, receipt.PetPercent, receipt.PetDoubleChance, receipt.PetDoubleApplied,
			receipt.WinMultiplier, receipt.PointsFinal, receipt.AppliedPoints, receipt.TotalPoints,
			receipt.Degree, receipt.MoneyBase, receipt.MoneyPercent, receipt.MoneyDoubleChance,
			receipt.MoneyDoubleApplied, receipt.MoneyFinal, receipt.MoneyBalance, competitivePatternSummary(receipt.Patterns),
			receipt.NativeBase, receipt.SceneExperience, receipt.ScenePoints, receipt.PointCap,
			receipt.ExperienceMultiplier),
	})
}
