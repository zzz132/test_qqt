package accountauth

import (
	"encoding/binary"
	"fmt"
)

// AdventureSessionMaterial builds the existing 56-byte QSA1 native setter
// argument. It carries no independent launcher-version attestation and grants
// no monitor readiness. The caller must clear the returned private material.
func AdventureSessionMaterial(uin uint32, key []byte) ([]byte, error) {
	if uin == 0 {
		return nil, fmt.Errorf("adventure session requires an account")
	}
	identity, err := AdventureSessionID(key)
	if err != nil {
		return nil, err
	}
	material := make([]byte, 56)
	binary.LittleEndian.PutUint32(material[0:4], 0x31415351)
	binary.LittleEndian.PutUint32(material[4:8], uin)
	copy(material[8:40], key)
	copy(material[40:56], identity[:])
	return material, nil
}
