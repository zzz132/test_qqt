package game

import "qqtang/internal/protocol/qqtea"

// InspectQQTPPPGameplayEnvelope distinguishes an opaque control/ACK from a
// recognizable encrypted gameplay envelope that failed strict parsing. The
// fixed QQ-TEA key identifies a format, not an authenticated sender.
//
// A nonempty native seven-byte batch header must not become opaque merely
// because a compact package, length, token or trailing byte is invalid: the
// original receiver can hand off a compact package with an unparsed tail.
// Keep undecodable controls, short unrelated plaintext and count-zero ACKs
// byte-exact under their existing transport contract.
func InspectQQTPPPGameplayEnvelope(ciphertext []byte) (batch GameplayBatch, recognized bool, err error) {
	plaintext, decryptErr := qqtea.Decrypt(ciphertext, qqtpppGameplayKey)
	if decryptErr != nil || len(plaintext) < 7 || plaintext[0] == 0 {
		return GameplayBatch{}, false, nil
	}
	batch, err = ParseGameplayBatch(plaintext)
	if err != nil {
		// QQTPPP also batches the two exact waiting-room schemas. Keep a
		// successful gameplay parse authoritative; timestamp bytes can collide
		// with a waiting-room schema. Only a complete, homogeneous known room
		// batch may continue to the caller's phase/seat authorization below.
		if _, waitingErr := parseQQTPPPWaitingRoomBatch(plaintext); waitingErr == nil {
			return GameplayBatch{}, false, nil
		}
	}
	return batch, true, err
}
