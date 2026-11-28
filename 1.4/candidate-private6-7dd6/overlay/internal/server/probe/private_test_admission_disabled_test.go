//go:build !qqt_private_test

package probe

import "testing"

func TestPrivateTestAdmissionPolicyOrdinaryBuildIgnoresPrivateEnvironment(t *testing.T) {
	t.Setenv(privateTestAdmissionAllowlistEnv, "nonexistent-private-file-must-not-be-read")
	policy, err := loadPrivateTestAdmissionPolicy()
	if err != nil || policy != nil {
		t.Fatal("ordinary build tried to activate private admission")
	}
	if validatePrivateTestAdmissionPolicy(nil) != nil || !privateTestAdmissionAccountAllowed(nil, 1) {
		t.Fatal("ordinary build changed the existing admission path")
	}
	if _, ok := privateTestAdmissionActorIndex(nil, 1); ok {
		t.Fatal("ordinary build exposed a private actor mapping")
	}
}
