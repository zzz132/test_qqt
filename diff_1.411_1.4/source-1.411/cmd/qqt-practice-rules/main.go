package main

import (
	"flag"
	"fmt"
	"os"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/practice"
)

func main() {
	root := flag.String("client-root", ".", "installed client resources")
	id := flag.Uint("map", 0, "competitive map ID")
	seed := flag.Uint("seed", 0, "non-zero uint32 item seed")
	flag.Parse()
	if err := run(*root, *id, *seed); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(root string, id, seed uint) error {
	if id == 0 || id > 65535 || seed == 0 || uint64(seed) > 0xffffffff {
		return fmt.Errorf("invalid map or seed")
	}
	catalog, err := mapdata.LoadCatalog(root)
	if err != nil {
		return err
	}
	rules, err := mapdata.LoadDefaultCompetitiveMapRules()
	if err != nil {
		return err
	}
	if err := catalog.ApplyCompetitiveMapRules(rules); err != nil {
		return err
	}
	entry, ok := catalog.CompetitiveMap(uint32(id))
	if !ok {
		return fmt.Errorf("competitive map %d is not installed", id)
	}
	return practice.WriteRecipe(os.Stdout, entry, uint32(seed))
}
