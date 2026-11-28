// Package scenedata validates the existing QSA2 material and QSC2 drawing snapshot formats.
package scenedata

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"math"
)

const MaxFrame = 2 * 1024 * 1024
const MaxAsset = 4*1024*1024 + 4096

type Asset struct {
	Compressed []byte
	Pixels     int
}

func Inflate(encoded []byte, limit int) ([]byte, error) {
	if len(encoded) == 0 || len(encoded) > MaxAsset {
		return nil, fmt.Errorf("scene encoding size")
	}
	input := bytes.NewReader(encoded)
	reader, err := zlib.NewReader(input)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(reader, int64(limit)+1))
	closeErr := reader.Close()
	if err != nil || closeErr != nil || len(data) > limit || input.Len() != 0 {
		return nil, fmt.Errorf("scene compression bounds")
	}
	return data, nil
}
func DecodeAsset(encoded []byte) (string, Asset, error) {
	raw, err := Inflate(encoded, MaxAsset)
	if err != nil {
		return "", Asset{}, err
	}
	if len(raw) < 44 || string(raw[:4]) != "QSA2" || string(raw[40:44]) != "RGBA" {
		return "", Asset{}, fmt.Errorf("asset header")
	}
	w, h := int(binary.LittleEndian.Uint16(raw[36:])), int(binary.LittleEndian.Uint16(raw[38:]))
	if w < 1 || h < 1 || w > 1024 || h > 1024 || len(raw) != 44+w*h*4 {
		return "", Asset{}, fmt.Errorf("asset dimensions")
	}
	digest := sha256.Sum256(raw[36:])
	if !bytes.Equal(digest[:], raw[4:36]) {
		return "", Asset{}, fmt.Errorf("asset digest")
	}
	for at := 44; at < len(raw); at += 4 {
		if raw[at+3] == 0 && (raw[at] != 0 || raw[at+1] != 0 || raw[at+2] != 0) {
			return "", Asset{}, fmt.Errorf("asset invisible padding")
		}
	}
	return hex.EncodeToString(digest[:]), Asset{Compressed: append([]byte(nil), encoded...), Pixels: w * h * 4}, nil
}
func ValidateFrame(raw []byte) (uint32, []string, error) {
	fail := func() (uint32, []string, error) { return 0, nil, fmt.Errorf("scene frame invalid") }
	if len(raw) < 20 || len(raw) > MaxFrame || string(raw[:4]) != "QSC2" || binary.LittleEndian.Uint16(raw[8:]) != 800 || binary.LittleEndian.Uint16(raw[10:]) != 600 || binary.LittleEndian.Uint16(raw[18:]) != 0 {
		return fail()
	}
	seq := binary.LittleEndian.Uint32(raw[4:])
	count := int(binary.LittleEndian.Uint16(raw[12:]))
	names, roster := int(binary.LittleEndian.Uint16(raw[14:])), int(binary.LittleEndian.Uint16(raw[16:]))
	if seq == 0 || count < 1 || count > 4096 || names > 512 || roster > 512 {
		return fail()
	}
	at, totalVertices := 20, 0
	complete := false
	ids := map[string]bool{}
	var references []string
	for i := 0; i < count; i++ {
		if at+66 > len(raw)-names-roster {
			return fail()
		}
		cmd := raw[at : at+66]
		kind, primitive, flags := cmd[0], cmd[1], binary.LittleEndian.Uint16(cmd[2:])
		x, y, w, h := int(binary.LittleEndian.Uint16(cmd[20:])), int(binary.LittleEndian.Uint16(cmd[22:])), int(binary.LittleEndian.Uint16(cmd[24:])), int(binary.LittleEndian.Uint16(cmd[26:]))
		if x+w > 800 || y+h > 600 {
			return fail()
		}
		clearZ := math.Float32frombits(binary.LittleEndian.Uint32(cmd[28:]))
		if math.IsNaN(float64(clearZ)) || math.IsInf(float64(clearZ), 0) || clearZ < 0 || clearZ > 1 {
			return fail()
		}
		vertices := int(binary.LittleEndian.Uint16(cmd[64:]))
		at += 66
		if kind == 0 {
			if primitive != 0 || vertices != 0 || flags == 0 || flags&^uint16(48) != 0 || !bytes.Equal(cmd[4:16], make([]byte, 12)) || !bytes.Equal(cmd[32:64], make([]byte, 32)) {
				return fail()
			}
			if flags&16 != 0 && x == 0 && y == 0 && w == 800 && h == 600 {
				complete = true
			}
		} else if kind == 1 {
			if !complete || flags&^uint16(63) != 0 || flags>>4 < 1 || flags>>4 > 3 || primitive < 1 || primitive > 6 || vertices < 1 || vertices > 8192 || (primitive == 2 && vertices%2 != 0) || (primitive == 4 && vertices%3 != 0) || ((primitive == 5 || primitive == 6) && vertices < 3) {
				return fail()
			}
			for _, v := range cmd[4:6] {
				if v < 1 || v > 11 {
					return fail()
				}
			}
			for _, v := range cmd[6:8] {
				if v < 1 || v > 8 {
					return fail()
				}
			}
			if cmd[9]&2 != 0 || (cmd[9]>>2)&7 < 1 || (cmd[9]>>2)&7 > 4 || cmd[9]>>5 < 1 || cmd[9]>>5 > 4 || cmd[10] < 2 || cmd[10] > 7 || cmd[13] < 1 || cmd[13] > 7 {
				return fail()
			}
			for _, v := range []byte{cmd[11], cmd[12], cmd[14], cmd[15]} {
				if v&15 > 3 || v&^byte(63) != 0 {
					return fail()
				}
			}
			totalVertices += vertices
			if totalVertices > 32768 || at+vertices*24 > len(raw)-names-roster {
				return fail()
			}
			for v := 0; v < vertices; v++ {
				for f := 0; f < 5; f++ {
					value := math.Float32frombits(binary.LittleEndian.Uint32(raw[at+v*24+f*4:]))
					limit := float32(100000)
					if f > 2 {
						limit = 1000
					}
					if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) || value < -limit || value > limit {
						return fail()
					}
				}
			}
			if !bytes.Equal(cmd[32:64], make([]byte, 32)) {
				key := hex.EncodeToString(cmd[32:64])
				if !ids[key] {
					ids[key] = true
					references = append(references, key)
				}
			}
			at += vertices * 24
		} else {
			return fail()
		}
	}
	if !complete || at+names+roster != len(raw) {
		return fail()
	}
	// Metadata retains the existing bounded ASCII/GBK-hex format. Reject raw
	// control characters; the phone validates IDs and coordinates before use.
	for _, b := range raw[at:] {
		if b < 32 || b > 126 {
			return fail()
		}
	}
	return seq, references, nil
}
