package probe

import (
	"bytes"
	"testing"
)

func TestPrivateTestAdmissionPolicyPreservesAnonymousOrder(t *testing.T) {
	// Synthetic parser values only; never use the operator's private accounts.
	policy, err := parsePrivateTestAdmissionPolicy([]byte(`{"allowed_uins":[7,2,9,4,4294967295,6]}`))
	if err != nil {
		t.Fatal(err)
	}
	for index, uin := range []uint32{7, 2, 9, 4, 4294967295, 6} {
		got, ok := policy.actorIndex(uin)
		if !ok || got != index {
			t.Fatalf("synthetic position %d: index=%d allowed=%t", index, got, ok)
		}
	}
	for _, uin := range []uint32{0, 1, 8} {
		if _, ok := policy.actorIndex(uin); ok {
			t.Fatal("nonmember received an anonymous actor index")
		}
	}
	var absent *privateTestAdmissionPolicy
	if _, ok := absent.actorIndex(7); ok {
		t.Fatal("missing policy admitted a member")
	}
}

func TestPrivateTestAdmissionPolicyRejectsMalformedOrIncompleteFiles(t *testing.T) {
	cases := map[string][]byte{
		"empty":          nil,
		"root_array":     []byte(`[1,2,3,4,5,6]`),
		"missing":        []byte(`{}`),
		"null":           []byte(`{"allowed_uins":null}`),
		"four_accounts":  []byte(`{"allowed_uins":[1,2,3,4]}`),
		"five_accounts":  []byte(`{"allowed_uins":[1,2,3,4,5]}`),
		"seven_accounts": []byte(`{"allowed_uins":[1,2,3,4,5,6,7]}`),
		"zero":           []byte(`{"allowed_uins":[1,2,0,4,5,6]}`),
		"duplicate":      []byte(`{"allowed_uins":[1,2,2,4,5,6]}`),
		"negative":       []byte(`{"allowed_uins":[1,2,-3,4,5,6]}`),
		"overflow":       []byte(`{"allowed_uins":[1,2,4294967296,4,5,6]}`),
		"string":         []byte(`{"allowed_uins":[1,2,"3",4,5,6]}`),
		"fraction":       []byte(`{"allowed_uins":[1,2,3.5,4,5,6]}`),
		"null_member":    []byte(`{"allowed_uins":[1,2,null,4,5,6]}`),
		"extra_field":    []byte(`{"allowed_uins":[1,2,3,4,5,6],"enabled":true}`),
		"repeat_key":     []byte(`{"allowed_uins":[1,2,3,4,5,6],"allowed_uins":[7,8,9,10,11,12]}`),
		"trailing":       []byte(`{"allowed_uins":[1,2,3,4,5,6]} {}`),
		"truncated":      []byte(`{"allowed_uins":[1,2,3,4,5,6]`),
		"oversized":      bytes.Repeat([]byte(" "), privateTestAdmissionMaxBytes+1),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			policy, err := parsePrivateTestAdmissionPolicy(data)
			if err == nil || policy != nil {
				t.Fatal("invalid private policy did not fail closed")
			}
		})
	}
}
