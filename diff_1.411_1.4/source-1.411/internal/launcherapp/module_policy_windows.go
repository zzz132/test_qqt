//go:build windows

package launcherapp

import (
	"context"
	"qqtang/internal/clientmodulepolicy"
	"time"
)

func (manager *Manager) checkClientModules() (*clientmodulepolicy.Lease, error) {
	ctx, cancel := context.WithTimeout(clientmodulepolicy.WithProgress(manager.startupCtx(), manager.inspectionProgress), clientmodulepolicy.StartupTimeout)
	defer cancel()
	started := time.Now()
	lease, recovery, err := clientmodulepolicy.CheckAndRecover(ctx, manager.paths().clientRoot)
	if err != nil {
		manager.appendLog("文件检查失败 elapsed=%s context=%v detail=%#v", time.Since(started), ctx.Err(), err)
		// A timeout or read problem is an incomplete check, never a cheat
		// finding; the queued event keeps that distinction explicit.
		diagnosticError := err
		if ctx.Err() != nil {
			diagnosticError = ctx.Err()
		}
		manager.reportModuleInspectionError(started, diagnosticError)
	} else {
		manager.appendLog("文件检查完成 elapsed=%s files=%d modules=%d bytes=%d", time.Since(started), lease.FilesChecked, lease.ModulesChecked, lease.BytesHashed)
	}
	if manager.startupCtx().Err() != nil {
		if lease != nil {
			lease.Close()
		}
		return nil, manager.startupCtx().Err()
	}
	if recovery != nil {
		moved := 0
		for _, file := range recovery.Files {
			if file.State == "moved" {
				moved++
			}
		}
		manager.appendLog("清单外程序文件已备份 %d 个，记录目录：%s", moved, recovery.Directory)
	}
	return lease, err
}
