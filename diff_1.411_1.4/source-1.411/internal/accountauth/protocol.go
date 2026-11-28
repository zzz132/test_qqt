package accountauth

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"unicode/utf8"
)

const (
	MaxReasonBytes        = 200
	MessageHello     byte = 1
	MessageChallenge byte = 2
	MessageProof     byte = 3
	MessageResult    byte = 4
	MessageRegister  byte = 5
	// MessageCompatibility is a launcher preflight request. It intentionally
	// carries no account identity and can be answered before the player store
	// is opened.
	MessageCompatibility byte = 6
)

var protocolMagic = [8]byte{'Q', 'Q', 'T', 'A', 'U', 'T', 'H', '1'}

type Message struct {
	Type byte
	UIN  uint32
	// LauncherVersion is optional on the wire for legacy Hello/Register
	// messages. A zero value means an old launcher that predates the gate.
	ContentVersion  string
	LauncherVersion uint32
	Iterations      uint32
	Salt            []byte
	Nonce           []byte
	Proof           []byte
	StoredKey       []byte
	Accepted        bool
	Reason          string
	Nickname        string
	Gender          byte
	// The extension is emitted only after an explicit capability preflight.
	// Zero values preserve the legacy binary frame byte for byte.
	ShopAuthVersion    uint32
	ShopAuthServerTime int64
	ShopAuthTag        []byte
}

func IsProtocolFrame(frame []byte) bool {
	return len(frame) >= 13 && string(frame[4:12]) == string(protocolMagic[:])
}

func Marshal(message Message) ([]byte, error) {
	payload := append([]byte(nil), protocolMagic[:]...)
	wireType := message.Type
	if message.ShopAuthVersion != 0 {
		wireType |= shopAuthExtendedTypeFlag
	}
	payload = append(payload, wireType)
	switch message.Type {
	case MessageHello:
		if message.UIN == 0 {
			return nil, fmt.Errorf("account-auth hello requires a non-zero UIN")
		}
		payload = binary.BigEndian.AppendUint32(payload, message.UIN)
		if message.LauncherVersion != 0 {
			payload = binary.BigEndian.AppendUint32(payload, message.LauncherVersion)
		}
		if message.ContentVersion != "" {
			b, e := hex.DecodeString(message.ContentVersion)
			if e != nil || len(b) != 32 || message.LauncherVersion == 0 {
				return nil, fmt.Errorf("invalid content version")
			}
			payload = append(payload, b...)
		}
	case MessageChallenge:
		if message.UIN == 0 || message.Iterations == 0 || len(message.Salt) > 255 || len(message.Nonce) != NonceSize {
			return nil, fmt.Errorf("account-auth challenge is invalid")
		}
		payload = binary.BigEndian.AppendUint32(payload, message.UIN)
		payload = binary.BigEndian.AppendUint32(payload, message.Iterations)
		payload = append(payload, byte(len(message.Salt)))
		payload = append(payload, message.Salt...)
		payload = append(payload, message.Nonce...)
	case MessageProof:
		if message.UIN == 0 || len(message.Proof) != KeySize {
			return nil, fmt.Errorf("account-auth proof is invalid")
		}
		payload = binary.BigEndian.AppendUint32(payload, message.UIN)
		payload = append(payload, message.Proof...)
	case MessageRegister:
		nickname := []byte(message.Nickname)
		verifier := Verifier{Iterations: message.Iterations, Salt: message.Salt, StoredKey: message.StoredKey}
		if message.UIN == 0 || message.Gender > 1 || len(nickname) == 0 || len(nickname) > 255 || !utf8.Valid(nickname) {
			return nil, fmt.Errorf("account registration identity is invalid")
		}
		if err := verifier.Validate(); err != nil {
			return nil, fmt.Errorf("account registration verifier is invalid: %w", err)
		}
		payload = binary.BigEndian.AppendUint32(payload, message.UIN)
		payload = binary.BigEndian.AppendUint32(payload, message.Iterations)
		payload = append(payload, byte(len(message.Salt)))
		payload = append(payload, message.Salt...)
		payload = append(payload, message.StoredKey...)
		payload = append(payload, message.Gender, byte(len(nickname)))
		payload = append(payload, nickname...)
		if message.LauncherVersion != 0 {
			payload = binary.BigEndian.AppendUint32(payload, message.LauncherVersion)
		}
	case MessageCompatibility:
		if message.LauncherVersion == 0 {
			return nil, fmt.Errorf("account-auth compatibility request requires a non-zero launcher version")
		}
		payload = binary.BigEndian.AppendUint32(payload, message.LauncherVersion)
	case MessageResult:
		if len(message.Reason) > int(MaxReasonBytes) {
			return nil, fmt.Errorf("account-auth result reason is too long")
		}
		if message.Accepted {
			payload = append(payload, 1)
		} else {
			payload = append(payload, 0)
		}
		payload = append(payload, byte(len(message.Reason)))
		payload = append(payload, message.Reason...)
		if message.Nickname != "" {
			if !message.Accepted {
				return nil, fmt.Errorf("rejected account-auth result cannot contain a profile")
			}
			if message.Gender > 1 {
				return nil, fmt.Errorf("account-auth result gender %d is invalid", message.Gender)
			}
			if !utf8.ValidString(message.Nickname) || len(message.Nickname) > 255 {
				return nil, fmt.Errorf("account-auth result nickname is invalid")
			}
			payload = append(payload, message.Gender, byte(len(message.Nickname)))
			payload = append(payload, message.Nickname...)
		}
	default:
		return nil, fmt.Errorf("unknown account-auth message type %d", message.Type)
	}
	var extensionErr error
	payload, extensionErr = appendShopAuthExtension(payload, message)
	if extensionErr != nil {
		return nil, extensionErr
	}
	frame := make([]byte, 4, 4+len(payload))
	frame = append(frame, payload...)
	binary.BigEndian.PutUint32(frame[:4], uint32(len(frame)))
	return frame, nil
}

func Unmarshal(frame []byte) (Message, error) {
	if len(frame) < 13 || int(binary.BigEndian.Uint32(frame[:4])) != len(frame) || !IsProtocolFrame(frame) {
		return Message{}, fmt.Errorf("invalid account-auth frame")
	}
	extended := frame[12]&shopAuthExtendedTypeFlag != 0
	message := Message{Type: frame[12] &^ shopAuthExtendedTypeFlag}
	payload := frame[13:]
	var extensionErr error
	payload, extensionErr = readShopAuthExtension(payload, &message)
	if extensionErr != nil {
		return Message{}, extensionErr
	}
	if extended != (message.ShopAuthVersion != 0) {
		return Message{}, fmt.Errorf("account-auth shop extension marker mismatch")
	}
	switch message.Type {
	case MessageHello:
		if len(payload) != 4 && len(payload) != 8 && len(payload) != 40 {
			return Message{}, fmt.Errorf("account-auth hello payload length %d", len(payload))
		}
		message.UIN = binary.BigEndian.Uint32(payload)
		if len(payload) >= 8 {
			message.LauncherVersion = binary.BigEndian.Uint32(payload[4:])
			if message.LauncherVersion == 0 {
				return Message{}, fmt.Errorf("account-auth hello launcher version must be non-zero")
			}
		}
		if len(payload) == 40 {
			message.ContentVersion = hex.EncodeToString(payload[8:])
		}
	case MessageChallenge:
		if len(payload) < 9+NonceSize {
			return Message{}, fmt.Errorf("account-auth challenge payload length %d", len(payload))
		}
		message.UIN = binary.BigEndian.Uint32(payload[:4])
		message.Iterations = binary.BigEndian.Uint32(payload[4:8])
		saltLength := int(payload[8])
		if len(payload) != 9+saltLength+NonceSize {
			return Message{}, fmt.Errorf("account-auth challenge salt length %d", saltLength)
		}
		message.Salt = append([]byte(nil), payload[9:9+saltLength]...)
		message.Nonce = append([]byte(nil), payload[9+saltLength:]...)
	case MessageProof:
		if len(payload) != 4+KeySize {
			return Message{}, fmt.Errorf("account-auth proof payload length %d", len(payload))
		}
		message.UIN = binary.BigEndian.Uint32(payload[:4])
		message.Proof = append([]byte(nil), payload[4:]...)
	case MessageRegister:
		if len(payload) < 9+SaltSize+KeySize+2 {
			return Message{}, fmt.Errorf("account registration payload length %d", len(payload))
		}
		message.UIN = binary.BigEndian.Uint32(payload[:4])
		message.Iterations = binary.BigEndian.Uint32(payload[4:8])
		saltLength := int(payload[8])
		verifierEnd := 9 + saltLength + KeySize
		if saltLength < SaltSize || saltLength > 64 || len(payload) < verifierEnd+2 {
			return Message{}, fmt.Errorf("account registration salt length %d", saltLength)
		}
		message.Salt = append([]byte(nil), payload[9:9+saltLength]...)
		message.StoredKey = append([]byte(nil), payload[9+saltLength:verifierEnd]...)
		message.Gender = payload[verifierEnd]
		nicknameLength := int(payload[verifierEnd+1])
		identityEnd := verifierEnd + 2 + nicknameLength
		if (len(payload) != identityEnd && len(payload) != identityEnd+4) || nicknameLength == 0 || message.Gender > 1 {
			return Message{}, fmt.Errorf("account registration nickname length %d", nicknameLength)
		}
		message.Nickname = string(payload[verifierEnd+2 : identityEnd])
		if len(payload) == identityEnd+4 {
			message.LauncherVersion = binary.BigEndian.Uint32(payload[identityEnd:])
			if message.LauncherVersion == 0 {
				return Message{}, fmt.Errorf("account registration launcher version must be non-zero")
			}
		}
		if !utf8.ValidString(message.Nickname) {
			return Message{}, fmt.Errorf("account registration nickname is invalid")
		}
		if err := (Verifier{Iterations: message.Iterations, Salt: message.Salt, StoredKey: message.StoredKey}).Validate(); err != nil {
			return Message{}, fmt.Errorf("account registration verifier is invalid: %w", err)
		}
	case MessageCompatibility:
		if len(payload) != 4 {
			return Message{}, fmt.Errorf("account-auth compatibility payload length %d", len(payload))
		}
		message.LauncherVersion = binary.BigEndian.Uint32(payload)
		if message.LauncherVersion == 0 {
			return Message{}, fmt.Errorf("account-auth compatibility launcher version must be non-zero")
		}
	case MessageResult:
		if len(payload) < 2 {
			return Message{}, fmt.Errorf("account-auth result payload length %d", len(payload))
		}
		reasonEnd := 2 + int(payload[1])
		if len(payload) < reasonEnd {
			return Message{}, fmt.Errorf("account-auth result payload length %d", len(payload))
		}
		message.Accepted = payload[0] == 1
		message.Reason = string(payload[2:reasonEnd])
		profile := payload[reasonEnd:]
		if len(profile) != 0 {
			if !message.Accepted || len(profile) < 2 || len(profile) != 2+int(profile[1]) || profile[0] > 1 {
				return Message{}, fmt.Errorf("account-auth result profile length %d", len(profile))
			}
			message.Gender = profile[0]
			message.Nickname = string(profile[2:])
			if message.Nickname == "" || !utf8.ValidString(message.Nickname) {
				return Message{}, fmt.Errorf("account-auth result profile nickname is invalid")
			}
		}
	default:
		return Message{}, fmt.Errorf("unknown account-auth message type %d", message.Type)
	}
	return message, nil
}
