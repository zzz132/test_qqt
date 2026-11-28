package authoreditemassets

import (
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
)

// The current assets are verified by Resources. These fingerprints identify
// the initial plain star alone, so unrelated artwork keeps collision protection.
func isStarfleeceStarUpgrade(name string, prior []byte) bool {
	switch name {
	case "object/platform/platform32738_stand.img":
		return digest(prior) == "ff1bcf8c9d96dec0d5a98a8676a70d42bbedd95ee49dd99996109e5713a35375"
	case "res/uiRes/icon/platform/platform32738.img":
		return digest(prior) == "d90e1c8affcfa1db1b3f9faf8e6504cdb607c7ea926473f2470830d83ef6a83a"
	}
	return false
}

var previousStarfleeceHD = map[string]string{
	"1cbc43208b34df16325397d632d7c9363d4686341dd21e1aab55a24d7d39319b": "8929ce65bc71f123da651f3dab4a422eaceeb301643bc580f96eb7266d425df3",
	"46367bb5d6455e80478c2e72130bab19cffb20eca393f720bcd53c22994fe638": "d71664f97906c76cf9fd7120aa0e98512cd55a2ee1ff13c39d277ebbb619e2f7",
	"ae82e5ed44ae3a62ae2d6d1f57517ecc03452c19a9a534834b4732384bf96f03": "72d8d826d598112220791bd6e8c3cb033c15ca9c696a45183df9509f5fb49e6d",
	"ef18a8333180e1d2138d8f0cbbb8f86aff9a168fa9815ec05264e5a61b6d1f2b": "1c9a3f3f62b81e41437d406fec4a39e787e00164f4506e35291f2cb3d32270d2",
	"ff73424bb9a95e6b0e553fd49afce0decc600d9b1c7a2988aa56fa2d3749d498": "6ee2629a8de4fff7abe213d9b57909de4a46433be308a176d2fced1cab80936b",
}

// index has already passed MergeIndex validation. Preserve the record order.
func withoutPreviousStarfleeceHD(index []byte) []byte {
	revised := index[:12]
	for offset := 12; offset < len(index); offset += 80 {
		record := index[offset : offset+80]
		if previousStarfleeceHD[hex.EncodeToString(record[:32])] != hex.EncodeToString(record[48:80]) {
			revised = append(revised, record...)
		}
	}
	binary.LittleEndian.PutUint32(revised[8:12], uint32((len(revised)-12)/80))
	return revised
}

func removePreviousStarfleecePlanes(root string, index []byte) (int, error) {
	referenced := make(map[string]bool)
	for offset := 12; offset < len(index); offset += 80 {
		referenced[hex.EncodeToString(index[offset+48:offset+80])] = true
	}
	removed := 0
	for _, hash := range previousStarfleeceHD {
		if referenced[hash] {
			continue
		}
		path := filepath.Join(root, "res", "qqt-hd", "pixels", hash+".bin")
		raw, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return removed, err
		}
		if digest(raw) != hash {
			continue
		}
		if err := os.Remove(path); err != nil {
			return removed, err
		}
		removed++
	}
	return removed, nil
}
