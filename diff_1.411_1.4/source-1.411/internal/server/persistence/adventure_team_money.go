package persistence

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

// ValidateAdventureTeamMoneyAward validates only the trusted server snapshot.
// Eligibility and the per-player round amount are decided by the final target
// producer. Legacy victory_money/money_policy_json never authorize this award.
func ValidateAdventureTeamMoneyAward(award *MoneyAward) error {
	if award == nil {
		return nil
	}
	if award.Bucket != "adventure" || award.Requested > 100000 {
		return fmt.Errorf("invalid adventure team money award")
	}
	return award.validate()
}

func encodeAdventureTeamMoneyAward(award *MoneyAward) (string, error) {
	if err := ValidateAdventureTeamMoneyAward(award); err != nil {
		return "", err
	}
	raw, err := json.Marshal(award)
	return string(raw), err
}

func decodeAdventureTeamMoneyAward(raw string) (*MoneyAward, error) {
	var award *MoneyAward
	decoder := json.NewDecoder(bytes.NewBufferString(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&award); err != nil {
		return nil, fmt.Errorf("decode adventure team money: %w", err)
	}
	if err := ValidateAdventureTeamMoneyAward(award); err != nil {
		return nil, err
	}
	// Marshal comparison is unnecessary; JSON payloads are private snapshots,
	// but reject trailing values rather than accepting a valid prefix.
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, fmt.Errorf("trailing adventure team money data")
	}
	return award, nil
}
