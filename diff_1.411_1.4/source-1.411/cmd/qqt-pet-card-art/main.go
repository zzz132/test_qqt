// Install the approved front portraits shared by inventory, shop and pet codex.
package main

import (
	"flag"
	"fmt"
	"os"
	"qqtang/internal/game/petcardassets"
)

func main() {
	root := flag.String("client-root", "", "client directory")
	// Retained for old callers; the approved catalog includes all cards.
	flag.String("plan", "internal/game/petplan/client_card_plan.json", "legacy option; approved catalog covers all cards")
	check := flag.Bool("check", false, "verify approved resources without writing")
	flag.Parse()
	if err := petcardassets.Install(*root, *check); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("Verified approved front pet-card portraits and legacy aliases (check=%t)\n", *check)
}
