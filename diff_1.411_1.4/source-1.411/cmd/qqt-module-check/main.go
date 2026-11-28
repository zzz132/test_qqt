// qqt-module-check is read-only unless recovery is explicitly requested.
// It never starts the game or loads an inspected module.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"os"
	"qqtang/internal/clientmodulepolicy"
	"time"
)

func main() {
	root := flag.String("client-root", "", "runtime/client-patched directory")
	recoverExtras := flag.Bool("recover-extra-modules", false, "back up extra native files outside the game root, then strictly recheck")
	flag.Parse()
	if *root == "" {
		os.Exit(2)
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), clientmodulepolicy.StartupTimeout)
	defer cancel()
	var l *clientmodulepolicy.Lease
	var recovery *clientmodulepolicy.RecoveryReport
	var err error
	if *recoverExtras {
		l, recovery, err = clientmodulepolicy.CheckAndRecover(ctx, *root)
	} else {
		l, err = clientmodulepolicy.Check(ctx, *root)
	}
	report := map[string]any{"allowed": err == nil, "elapsed_ms": time.Since(start).Milliseconds(), "scope": "local_game_directory_only", "sample_execution": false}
	if *recoverExtras {
		report["scope"] = "local_game_directory_and_sibling_backup"
	}
	if recovery != nil {
		report["recovery"] = recovery
	}
	if l != nil {
		report["files"] = l.FilesChecked
		report["modules"] = l.ModulesChecked
		report["hashed_bytes"] = l.BytesHashed
		l.Close()
	}
	if err != nil {
		report["error"] = err.Error()
	}
	_ = json.NewEncoder(os.Stdout).Encode(report)
	if err != nil {
		os.Exit(1)
	}
}
