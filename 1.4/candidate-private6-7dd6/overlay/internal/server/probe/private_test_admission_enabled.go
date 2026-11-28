//go:build qqt_private_test

package probe

import (
	"fmt"
	"io"
	"os"
	"strings"
)

const privateTestAdmissionBuild = true

func loadPrivateTestAdmissionPolicy() (*privateTestAdmissionPolicy, error) {
	path := strings.TrimSpace(os.Getenv(privateTestAdmissionAllowlistEnv))
	if path == "" {
		return nil, fmt.Errorf("private test admission: %s must name a private allowlist file", privateTestAdmissionAllowlistEnv)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("private test admission: cannot open the private allowlist file")
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, privateTestAdmissionMaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("private test admission: cannot read the private allowlist file")
	}
	return parsePrivateTestAdmissionPolicy(data)
}
