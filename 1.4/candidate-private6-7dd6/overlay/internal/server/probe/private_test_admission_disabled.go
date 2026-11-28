//go:build !qqt_private_test

package probe

const privateTestAdmissionBuild = false

func loadPrivateTestAdmissionPolicy() (*privateTestAdmissionPolicy, error) {
	// Do not inspect the private environment or file in an ordinary build.
	return nil, nil
}
