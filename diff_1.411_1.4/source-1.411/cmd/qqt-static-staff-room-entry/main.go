package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"qqtang/internal/tooling/clientpatch"
)

func main() {
	file := flag.String("file", filepath.Join("runtime", "client-patched", "QQTSection.dll"), "prepared QQTang QQTSection.dll")
	check := flag.Bool("check", false, "verify without changing files")
	output := flag.String("out", "", "optional JSON evidence output")
	flag.Parse()
	var result clientpatch.StaffRoomEntryPatchResult
	var err error
	if *check {
		result, err = clientpatch.CheckStaticStaffRoomEntry(*file)
	} else {
		result, err = clientpatch.PatchStaticStaffRoomEntry(*file)
	}
	if err == nil {
		var encoded []byte
		encoded, err = json.MarshalIndent(result, "", "  ")
		if err == nil {
			encoded = append(encoded, '\n')
			if *output != "" {
				err = os.MkdirAll(filepath.Dir(*output), 0755)
				if err == nil {
					err = os.WriteFile(*output, encoded, 0644)
				}
			}
			if err == nil {
				_, err = os.Stdout.Write(encoded)
			}
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "qqt-static-staff-room-entry:", err)
		os.Exit(1)
	}
}
