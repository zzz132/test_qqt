//go:build qqt_private_test

package probe

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPrivateTestAdmissionPolicyPrivateBuildRequiresExplicitFile(t *testing.T) {
	for _, path := range []string{"", filepath.Join(t.TempDir(), "absent.json")} {
		t.Setenv(privateTestAdmissionAllowlistEnv, path)
		if policy, err := loadPrivateTestAdmissionPolicy(); err == nil || policy != nil {
			t.Fatal("private build accepted a missing explicit policy file")
		}
	}
	path := filepath.Join(t.TempDir(), "synthetic-policy.json")
	if err := os.WriteFile(path, []byte(`{"allowed_uins":[1,2,3,4,5]}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(privateTestAdmissionAllowlistEnv, path)
	if policy, err := loadPrivateTestAdmissionPolicy(); err == nil || policy != nil {
		t.Fatal("private build accepted an incomplete policy file")
	}
	if err := os.WriteFile(path, []byte(`{"allowed_uins":[7,2,9,4,8,6]}`), 0600); err != nil {
		t.Fatal(err)
	}
	policy, err := loadPrivateTestAdmissionPolicy()
	if err != nil {
		t.Fatal(err)
	}
	if err := validatePrivateTestAdmissionPolicy(policy); err != nil {
		t.Fatal(err)
	}
	for index, uin := range []uint32{7, 2, 9, 4, 8, 6} {
		if got, ok := privateTestAdmissionActorIndex(policy, uin); !ok || got != index || !privateTestAdmissionAccountAllowed(policy, uin) {
			t.Fatal("private policy membership/index did not match private-file order")
		}
	}
	if privateTestAdmissionAccountAllowed(policy, 10) {
		t.Fatal("private policy admitted a nonmember")
	}
}

func TestPrivateTestAdmissionPolicyPrivateBuildDefaultFailsClosed(t *testing.T) {
	if validatePrivateTestAdmissionPolicy(nil) == nil || privateTestAdmissionAccountAllowed(nil, 1) {
		t.Fatal("uninitialized private server did not fail closed")
	}
	if _, ok := privateTestAdmissionActorIndex(nil, 1); ok {
		t.Fatal("uninitialized private server exposed an index")
	}
	if validatePrivateTestAdmissionPolicy(&privateTestAdmissionPolicy{}) == nil {
		t.Fatal("invalid private policy passed the startup guard")
	}
}
