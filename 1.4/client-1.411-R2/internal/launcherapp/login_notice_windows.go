//go:build windows

package launcherapp

import (
	"context"
	"qqtang/internal/launcher/loginnotice"
	"time"
)

func (manager *Manager) updateLoginNotice(address string) {
	ctx, cancel := context.WithTimeout(manager.startupCtx(), 800*time.Millisecond)
	defer cancel()
	// Optional public text: network failure keeps the installed default or cache.
	_ = loginnotice.Update(ctx, nil, address, manager.root)
}
