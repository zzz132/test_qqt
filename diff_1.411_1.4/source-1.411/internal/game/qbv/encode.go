package qbv

import (
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// Encode writes a bounded segment in the original native QBV format. It
// preserves bootstrap bodies, equal-time event order and every header/opaque
// word. Invalid limits are rejected before writing anything. A write/close
// error means the caller must discard the partial output, not seal it.
//
// This is a lossless container writer, not proof that its input is a complete
// or trusted battle, or that a particular PVE engine can play its schemas.
// Those checks and resource/version binding belong to the recording contract.
// Encode does not close the caller's writer.
func Encode(output io.Writer, recording Recording) error {
	size, err := nativeSegmentSize(recording)
	if err != nil {
		return err
	}
	if output == nil {
		return fmt.Errorf("encode QBV: nil output writer")
	}
	body := make([]byte, 0, size)
	body = append(body, Magic[:]...)
	body = binary.LittleEndian.AppendUint32(body, recording.Version)
	for _, word := range [...]uint32{
		recording.Header.Opaque0, recording.Header.LocalUIN,
		recording.Header.Opaque2, recording.Header.PlayerCount,
	} {
		body = binary.LittleEndian.AppendUint32(body, word)
	}
	for _, record := range recording.Bootstrap {
		body = binary.LittleEndian.AppendUint32(body, uint32(len(record.Data)))
		body = binary.LittleEndian.AppendUint32(body, record.Schema)
		body = append(body, record.Data...)
	}
	body = binary.LittleEndian.AppendUint32(body, uint32(len(recording.Events)))
	for _, event := range recording.Events {
		body = binary.LittleEndian.AppendUint32(body, event.TimeMS)
		body = binary.LittleEndian.AppendUint16(body, event.Schema)
		body = binary.LittleEndian.AppendUint16(body, uint16(len(event.Data)))
		body = append(body, event.Data...)
		for _, word := range event.Opaque {
			body = binary.LittleEndian.AppendUint32(body, word)
		}
	}
	stream := zlib.NewWriter(checkedOutputWriter{output})
	n, writeErr := stream.Write(body)
	if writeErr == nil && n != len(body) {
		writeErr = io.ErrShortWrite
	}
	closeErr := stream.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return fmt.Errorf("encode QBV zlib stream: %w", err)
	}
	return nil
}

// Some compression header writes rely on the underlying io.Writer contract.
// Enforce it here too so a broken/short sink cannot report a valid archive.
type checkedOutputWriter struct{ io.Writer }

func (writer checkedOutputWriter) Write(data []byte) (int, error) {
	n, err := writer.Writer.Write(data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	return n, err
}
