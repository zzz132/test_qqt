// Run a GUI-thread test script only in an explicitly marked, copied QA client.
package main

import (
	"flag"
	"fmt"
	"os"

	"qqtang/internal/tooling/winlaunch"
)

func main() {
	pid := flag.Uint("pid", 0, "PID created by this isolated test")
	fixture := flag.String("fixture", "", "root with the PID-specific isolated fixture marker")
	script := flag.String("script", "", "ASCII Python 2.3 test script inside the fixture")
	flag.Parse()
	if err := winlaunch.InvokeIsolatedFixtureScript(uint32(*pid), *fixture, *script); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("isolated main-interpreter-thread script completed")
}
