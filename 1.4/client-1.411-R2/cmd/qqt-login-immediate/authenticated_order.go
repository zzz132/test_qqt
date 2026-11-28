package main

import (
	"errors"
	"fmt"

	"qqtang/internal/tooling/winlaunch"
)

// installedAuthenticatedAccount is issued only after the existing mandatory
// adventure transport installer returns success. It does not attest monitor
// readiness, an owner callback, a qualified profile, or a completed sample.
type installedAuthenticatedAccount struct {
	authenticatedAccount
	adventureInstalled bool
}

// Authentication rejection remains retryable in run. Activation failure remains
// fatal; keeping a distinct private error preserves that original distinction.
type adventureActivationError struct {
	err error
}

func (err *adventureActivationError) Error() string {
	return fmt.Sprintf("activate authenticated adventure client: %v", err.err)
}

func (err *adventureActivationError) Unwrap() error { return err.err }

func authenticateAndInstallLocalAccount(address string, credential winlaunch.LocalLoginCredential, install func(uint32, []byte) error, opts ...shopOptions) (installedAuthenticatedAccount, error) {
	profile, authErr := authenticateLocalAccount(address, credential, opts...)
	// Preserve the existing timing: password bytes are cleared after the real
	// password challenge returns, and before any native installer is called.
	clear(credential.Password)
	if authErr != nil {
		return installedAuthenticatedAccount{}, authErr
	}
	defer clear(profile.sessionKey)
	var installErr error
	if install == nil {
		installErr = errors.New("authenticated adventure installer is unavailable")
	} else {
		installErr = install(credential.UIN, profile.sessionKey)
	}
	if installErr == nil && profile.ShopAuthVersion != 0 {
		if len(opts) == 0 || opts[0].install == nil {
			installErr = errors.New("shop installer unavailable")
		} else {
			installErr = opts[0].install(credential.UIN, profile.sessionKey, profile.ShopAuthServerTime)
		}
	}
	if installErr == nil && len(opts) != 0 && opts[0].confirm != nil {
		installErr = opts[0].confirm(credential.UIN, profile.sessionKey)
	}
	// The installer owns/clears its separate QSA1 encoding. Clear this derived
	// key before publishing the successful local gate or reporting an error.
	clear(profile.sessionKey)
	profile.sessionKey = nil
	if installErr != nil {
		return installedAuthenticatedAccount{}, &adventureActivationError{err: installErr}
	}
	return installedAuthenticatedAccount{authenticatedAccount: profile, adventureInstalled: true}, nil
}

// run uses this guard around each original successful SSO delivery attempt.
// The guard is not consumed on a delivery failure: the original six-attempt
// callback delivery policy and its parameters remain owned by run.
func replayAuthenticatedSSO(profile installedAuthenticatedAccount, replay func() (winlaunch.SSOMessageReplayResult, error)) (winlaunch.SSOMessageReplayResult, error) {
	if !profile.adventureInstalled {
		return winlaunch.SSOMessageReplayResult{}, errors.New("authenticated adventure material is not installed")
	}
	if replay == nil {
		return winlaunch.SSOMessageReplayResult{}, errors.New("authenticated SSO delivery is unavailable")
	}
	return replay()
}
