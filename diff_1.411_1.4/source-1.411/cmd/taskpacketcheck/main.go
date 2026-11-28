// taskpacketcheck decrypts one controlled local-session capture packet.
// It is read-only and prints no account credentials or session secrets.
package main

import (
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"qqtang/internal/protocol/game"
)

func main() {
	packetHex := flag.String("hex", "", "captured local-session packet in hexadecimal")
	flag.Parse()
	packet, err := hex.DecodeString(*packetHex)
	if err != nil {
		fmt.Fprintln(os.Stderr, "decode hex:", err)
		os.Exit(2)
	}
	inspection, err := game.InspectLocalPacket(packet)
	if err != nil {
		fmt.Fprintln(os.Stderr, "inspect packet:", err)
		os.Exit(1)
	}
	output := struct {
		Command       string `json:"command"`
		OuterSequence uint32 `json:"outer_sequence"`
		RouteSequence uint16 `json:"route_sequence"`
		InnerSequence uint16 `json:"inner_sequence"`
		Route         uint16 `json:"route"`
		SectionID     uint16 `json:"section_id"`
		PayloadHex    string `json:"payload_hex"`
	}{
		Command: fmt.Sprintf("0x%04X", inspection.Command), OuterSequence: inspection.OuterSequence,
		RouteSequence: inspection.RouteSequence, InnerSequence: inspection.InnerSequence,
		Route: inspection.Route, SectionID: inspection.SectionID,
		PayloadHex: hex.EncodeToString(inspection.Payload),
	}
	if err := json.NewEncoder(os.Stdout).Encode(output); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
