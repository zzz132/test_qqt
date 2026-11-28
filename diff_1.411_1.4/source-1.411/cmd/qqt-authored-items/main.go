package main

import (
	"flag"
	"fmt"
	"os"

	"qqtang/internal/game/authoreditemassets"
	"qqtang/internal/game/authoreditems"
)

func main() {
	root := flag.String("client-root", "", "client/resource root for authored items")
	flag.Parse()
	if *root == "" {
		fmt.Fprintln(os.Stderr, "-client-root is required")
		os.Exit(1)
	}
	n, err := authoreditemassets.Install(*root)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	items := authoreditems.List()
	ids := make([]uint32, len(items))
	for i, item := range items {
		ids[i] = item.ID
	}
	fmt.Printf("Authored items: count=%d IDs=%v staged=%d\n", len(ids), ids, n)
}
