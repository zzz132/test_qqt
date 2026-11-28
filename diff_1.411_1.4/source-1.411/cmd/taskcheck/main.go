// taskcheck inspects task metadata only; no DB, profile or server writes.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"qqtang/internal/game/taskcatalog"
)

func main() {
	root := flag.String("client-root", "", "client resource directory")
	flag.Parse()
	if *root == "" {
		fmt.Fprintln(os.Stderr, "-client-root is required")
		os.Exit(2)
	}
	c, e := taskcatalog.Load(*root)
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
	out := struct {
		Tasks    int
		Days     int
		Warnings []string
	}{len(c.Definitions), len(c.Schedule.Days), c.Warnings}
	if e = json.NewEncoder(os.Stdout).Encode(out); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
