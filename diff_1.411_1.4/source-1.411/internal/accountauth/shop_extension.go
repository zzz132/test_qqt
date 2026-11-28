package accountauth

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

const shopAuthExtensionSize = 48

// The type bit makes a truncated extension distinguishable from the legacy
// Hello's optional 32-byte content digest. Legacy message bytes stay unchanged.
const shopAuthExtendedTypeFlag byte = 0x80

var shopAuthExtensionMagic = []byte("QSH1")

func validateShopAuthExtension(m Message) error {
	if m.ShopAuthVersion != 1 {
		return fmt.Errorf("unsupported shop authentication version")
	}
	switch m.Type {
	case MessageHello:
		if m.ShopAuthServerTime != 0 || len(m.ShopAuthTag) != 0 {
			return fmt.Errorf("invalid shop hello extension")
		}
	case MessageChallenge:
		if m.ShopAuthServerTime <= 0 || len(m.ShopAuthTag) != 0 {
			return fmt.Errorf("invalid shop challenge extension")
		}
	case MessageProof, MessageResult:
		if m.ShopAuthServerTime <= 0 || len(m.ShopAuthTag) != KeySize || bytes.Equal(m.ShopAuthTag, make([]byte, KeySize)) {
			return fmt.Errorf("invalid shop authentication tag")
		}
	default:
		return fmt.Errorf("shop extension is not valid for this message")
	}
	return nil
}

func appendShopAuthExtension(payload []byte, m Message) ([]byte, error) {
	if m.ShopAuthVersion == 0 {
		if m.ShopAuthServerTime != 0 || len(m.ShopAuthTag) != 0 {
			return nil, fmt.Errorf("shop extension has no version")
		}
		return payload, nil
	}
	if err := validateShopAuthExtension(m); err != nil {
		return nil, err
	}
	b := make([]byte, shopAuthExtensionSize)
	copy(b, shopAuthExtensionMagic)
	binary.BigEndian.PutUint32(b[4:8], m.ShopAuthVersion)
	binary.BigEndian.PutUint64(b[8:16], uint64(m.ShopAuthServerTime))
	copy(b[16:], m.ShopAuthTag)
	return append(payload, b...), nil
}

func readShopAuthExtension(payload []byte, m *Message) ([]byte, error) {
	if len(payload) < shopAuthExtensionSize || !bytes.Equal(payload[len(payload)-shopAuthExtensionSize:len(payload)-shopAuthExtensionSize+4], shopAuthExtensionMagic) {
		return payload, nil
	}
	b := payload[len(payload)-shopAuthExtensionSize:]
	m.ShopAuthVersion = binary.BigEndian.Uint32(b[4:8])
	m.ShopAuthServerTime = int64(binary.BigEndian.Uint64(b[8:16]))
	if !bytes.Equal(b[16:], make([]byte, KeySize)) {
		m.ShopAuthTag = append([]byte(nil), b[16:]...)
	}
	if err := validateShopAuthExtension(*m); err != nil {
		return nil, err
	}
	return payload[:len(payload)-shopAuthExtensionSize], nil
}
