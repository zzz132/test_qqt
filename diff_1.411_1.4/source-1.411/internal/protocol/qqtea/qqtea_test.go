package qqtea

import (
	"bytes"
	"encoding/hex"
	"testing"
)

func TestEncryptDecryptRoundTrip(t *testing.T) {
	key := []byte("0123456789abcdef")
	for _, length := range []int{0, 1, 7, 8, 9, 31, 136, 1024} {
		plaintext := make([]byte, length)
		for index := range plaintext {
			plaintext[index] = byte(index*37 + 11)
		}
		entropy := bytes.NewReader(bytes.Repeat([]byte{0xa5, 0x5a, 0xc3, 0x3c}, 4))
		ciphertext, err := EncryptWithReader(plaintext, key, entropy)
		if err != nil {
			t.Fatalf("length %d encrypt: %v", length, err)
		}
		decoded, err := Decrypt(ciphertext, key)
		if err != nil {
			t.Fatalf("length %d decrypt: %v", length, err)
		}
		if !bytes.Equal(decoded, plaintext) {
			t.Fatalf("length %d round trip mismatch", length)
		}
	}
}

func TestEncryptReproducesCapturedDirectoryPacket(t *testing.T) {
	key := mustDecodeHex(t, "101112131415161718191a1b1c1d1e1f")
	ciphertext := mustDecodeHex(t, "03a623373a01d16622598ed56a997abe55ae47c868139bab40ddae41f366e473e0b52b502fedcd0c26502eaa67b2588faa77bfefb5049a15f4502d206b319f4d10abb22141d86e99cbd59b74937bafc279bc1d90497aa11ef9011aabe05feca656e6ca7fd5ca056b5ac92685382111552bd2b7afabe4bcd499eac14a0956ed820a8060e4c73f0851fb2d0a639d58dd76d876473aa9969ad4")
	plaintext, err := Decrypt(ciphertext, key)
	if err != nil {
		t.Fatal(err)
	}
	formatted := decryptFormatted(ciphertext, key)
	padding := int(formatted[0] & 0x07)
	entropy := bytes.NewReader(formatted[:padding+3])
	reproduced, err := EncryptWithReader(plaintext, key, entropy)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(reproduced, ciphertext) {
		t.Fatalf("captured ciphertext mismatch\n got: %x\nwant: %x", reproduced, ciphertext)
	}
}

func TestEncryptRejectsInvalidInputs(t *testing.T) {
	if _, err := EncryptWithReader(nil, make([]byte, 15), bytes.NewReader(nil)); err == nil {
		t.Fatal("expected invalid key error")
	}
	if _, err := EncryptWithReader(nil, make([]byte, 16), nil); err == nil {
		t.Fatal("expected nil entropy error")
	}
	if _, err := EncryptWithReader(nil, make([]byte, 16), bytes.NewReader(nil)); err == nil {
		t.Fatal("expected short entropy error")
	}
}

func TestFormattedPreservesEveryPaddingLength(t *testing.T) {
	key := []byte("qqt is the best!")
	for size := 0; size <= 1024; size++ {
		plain := bytes.Repeat([]byte{byte(size), 0x87, 0x22}, size/3+1)[:size]
		cipher, err := EncryptWithReader(plain, key, bytes.NewReader(bytes.Repeat([]byte{0xff, 0x61, 0x93}, 4)))
		if err != nil {
			t.Fatal(err)
		}
		before := append([]byte(nil), cipher...)
		formatted, err := DecryptFormatted(cipher, key)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(formatted, decryptFormatted(cipher, key)) {
			t.Fatalf("size %d: original block transform changed", size)
		}
		restored, err := EncryptFormatted(formatted, key)
		if err != nil || !bytes.Equal(restored, cipher) || !bytes.Equal(before, cipher) {
			t.Fatalf("size %d: ciphertext changed: %v", size, err)
		}
		got, err := Decrypt(restored, key)
		if err != nil || !bytes.Equal(got, plain) {
			t.Fatalf("size %d: payload changed", size)
		}
	}
}

func TestFormattedRejectsInvalidData(t *testing.T) {
	key := make([]byte, 16)
	for _, size := range []int{0, 1, 8, 15, 17, 23} {
		if _, err := EncryptFormatted(make([]byte, size), key); err == nil {
			t.Fatalf("accepted length %d", size)
		}
		if _, err := DecryptFormatted(make([]byte, size), key); err == nil {
			t.Fatalf("accepted cipher length %d", size)
		}
	}
	for _, keySize := range []int{0, 15, 17} {
		if _, err := EncryptFormatted(make([]byte, 16), make([]byte, keySize)); err == nil {
			t.Fatal("accepted key")
		}
	}
	bad := make([]byte, 16)
	bad[0] = 7
	if _, err := EncryptFormatted(bad, key); err == nil {
		t.Fatal("accepted prefix overlapping tail")
	}
	for i := 9; i < 16; i++ {
		bad = make([]byte, 16)
		bad[i] = 1
		if _, err := EncryptFormatted(bad, key); err == nil {
			t.Fatalf("accepted nonzero tail at %d", i)
		}
	}
}

func decryptFormatted(ciphertext, key []byte) []byte {
	formatted := make([]byte, len(ciphertext))
	var previousCipher [blockSize]byte
	var previousIntermediate [blockSize]byte
	for offset := 0; offset < len(ciphertext); offset += blockSize {
		var mixed [blockSize]byte
		for index := range mixed {
			mixed[index] = ciphertext[offset+index] ^ previousIntermediate[index]
		}
		intermediate := decryptBlock(mixed, key)
		for index := range intermediate {
			formatted[offset+index] = intermediate[index] ^ previousCipher[index]
		}
		previousIntermediate = intermediate
		copy(previousCipher[:], ciphertext[offset:offset+blockSize])
	}
	return formatted
}

func mustDecodeHex(t *testing.T, value string) []byte {
	t.Helper()
	decoded, err := hex.DecodeString(value)
	if err != nil {
		t.Fatal(err)
	}
	return decoded
}
