package probe

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

const (
	privateTestAdmissionAllowlistEnv  = "QQT_PRIVATE_TEST_ALLOWLIST_FILE"
	privateTestAdmissionAccountCount  = 6
	privateTestAdmissionMaxBytes      = 4096
	privateTestAdmissionDeniedMessage = "当前为六人私测，暂未开放此账号。"
)

// The policy is created once at startup and never mutated. Account values are
// read only from the operator's private file, not source or ordinary config.
type privateTestAdmissionPolicy struct {
	uins [privateTestAdmissionAccountCount]uint32
}

func parsePrivateTestAdmissionPolicy(data []byte) (*privateTestAdmissionPolicy, error) {
	invalid := func(reason string) (*privateTestAdmissionPolicy, error) {
		return nil, fmt.Errorf("private test admission: %s", reason)
	}
	if len(data) > privateTestAdmissionMaxBytes {
		return invalid("allowlist file is too large")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	opening, err := decoder.Token()
	if err != nil || opening != json.Delim('{') {
		return invalid("expected an object containing only allowed_uins")
	}
	var uins []uint32
	seen := false
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil || key != "allowed_uins" || seen {
			return invalid("expected exactly one allowed_uins field")
		}
		seen = true
		if err := decoder.Decode(&uins); err != nil {
			return invalid("allowed_uins must be an array of uint32 accounts")
		}
	}
	closing, err := decoder.Token()
	if err != nil || closing != json.Delim('}') || !seen {
		return invalid("expected exactly one allowed_uins field")
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return invalid("unexpected trailing JSON data")
	}
	if len(uins) != privateTestAdmissionAccountCount {
		return invalid("allowed_uins must contain exactly six accounts")
	}
	policy := &privateTestAdmissionPolicy{}
	copy(policy.uins[:], uins)
	if !policy.valid() {
		return invalid("accounts must be distinct and nonzero")
	}
	return policy, nil
}

func (policy *privateTestAdmissionPolicy) valid() bool {
	if policy == nil {
		return false
	}
	for index, uin := range policy.uins {
		if uin == 0 {
			return false
		}
		for previous := 0; previous < index; previous++ {
			if policy.uins[previous] == uin {
				return false
			}
		}
	}
	return true
}

func (policy *privateTestAdmissionPolicy) actorIndex(uin uint32) (int, bool) {
	if policy == nil || uin == 0 {
		return 0, false
	}
	for index, allowed := range policy.uins {
		if uin == allowed {
			return index, true
		}
	}
	return 0, false
}

func privateTestAdmissionActorIndex(policy *privateTestAdmissionPolicy, uin uint32) (int, bool) {
	if !privateTestAdmissionBuild {
		return 0, false
	}
	return policy.actorIndex(uin)
}

func privateTestAdmissionAccountAllowed(policy *privateTestAdmissionPolicy, uin uint32) bool {
	if !privateTestAdmissionBuild {
		return true
	}
	_, allowed := privateTestAdmissionActorIndex(policy, uin)
	return allowed
}

func validatePrivateTestAdmissionPolicy(policy *privateTestAdmissionPolicy) error {
	if privateTestAdmissionBuild && !policy.valid() {
		return fmt.Errorf("private test admission: a valid private six-account allowlist is required before startup")
	}
	return nil
}
