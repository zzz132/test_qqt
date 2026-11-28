package main

import (
	"os"
	"qqtang/internal/tooling/clientpatch"
)

func main() {
	b, e := os.ReadFile(os.Args[1])
	if e != nil {
		panic(e)
	}
	out, e := clientpatch.BuildSTLoginErrorDetails(b)
	if e != nil {
		panic(e)
	}
	if e = os.WriteFile(os.Args[2], out, 0600); e != nil {
		panic(e)
	}
}
