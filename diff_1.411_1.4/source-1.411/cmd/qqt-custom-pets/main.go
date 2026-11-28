package main

import (
	"flag"
	"fmt"
	"os"

	"qqtang/internal/game/adventureicons"
	"qqtang/internal/game/camelpetassets"
	"qqtang/internal/game/felinepetassets"
	"qqtang/internal/game/petassets"
	"qqtang/internal/game/staffbadges"
)

func main() {
	root := flag.String("client-root", "", "client/resource root to stage owned pets")
	starfleeceOnly := flag.Bool("starfleece-only", false, "stage only Starfleece into a local test client")
	flag.Parse()
	if *root == "" {
		fmt.Fprintln(os.Stderr, "-client-root is required")
		os.Exit(1)
	}
	if *starfleeceOnly {
		changed, err := felinepetassets.InstallStarfleece(*root)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("Starfleece: card=28086 type=25920 models=100/139/140 staged=%d\n", changed)
		return
	}
	changed, err := petassets.Install(*root)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("Hellfire Dragon: card=28079 type=25914 models=100/127/128 staged=%d\n", changed)
	changed, err = camelpetassets.Install(*root)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("Desert Camel: card=28080 type=25915 models=100/129/130 staged=%d\n", changed)
	changed, err = felinepetassets.Install(*root)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("Authored pets: cards=28081..28084,28086 types=25916..25920 models=131..140 staged=%d\n", changed)
	changed, err = adventureicons.Install(*root)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("Adventure courage badges: levels=31..40 staged=%d\n", changed)
	changed, err = staffbadges.Install(*root)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("Staff chat image badges: admin/patrol/streamer/referee staged=%d\n", changed)
}
