package game

import (
	"encoding/binary"
	"fmt"
	"io"
)

const MaxTaskInfoEntries = 6

type TaskInfoRequest struct{ UIN, Time uint32 }
type TaskActionRequest struct {
	UIN, Time uint32
	TaskID    uint16
	Action    uint16
}

type TaskActionResponse struct {
	Result uint16
	TaskID uint16
	Action uint16
	State  uint16
}
type TaskInfoEntry struct {
	TaskID              uint16
	StartTime, Deadline uint32
	State               uint16
	Progresses          []uint16
}

func DecodeLocalTaskInfoRequest(packet []byte) (TaskInfoRequest, error) {
	decoded, err := decodeLocalPacket(packet)
	if err != nil {
		return TaskInfoRequest{}, err
	}
	if decoded.Command != TaskInfoCommand {
		return TaskInfoRequest{}, fmt.Errorf("task-info command 0x%04X, want 0x%04X", decoded.Command, TaskInfoCommand)
	}
	payload := decoded.Plaintext[localInnerHeaderSize:]
	if len(payload) != 8 {
		return TaskInfoRequest{}, fmt.Errorf("task-info payload length %d, want 8", len(payload))
	}
	request := TaskInfoRequest{UIN: binary.BigEndian.Uint32(payload[:4]), Time: binary.BigEndian.Uint32(payload[4:8])}
	if request.UIN == 0 || request.UIN != decoded.EnvelopeUIN {
		return TaskInfoRequest{}, fmt.Errorf("task-info UIN %d does not match envelope %d", request.UIN, decoded.EnvelopeUIN)
	}
	return request, nil
}

func DecodeLocalTaskActionRequest(packet []byte) (TaskActionRequest, error) {
	decoded, err := decodeLocalPacket(packet)
	if err != nil {
		return TaskActionRequest{}, err
	}
	if decoded.Command != TaskActionCommand {
		return TaskActionRequest{}, fmt.Errorf("task-action command 0x%04X, want 0x%04X", decoded.Command, TaskActionCommand)
	}
	payload := decoded.Plaintext[localInnerHeaderSize:]
	if len(payload) != 12 {
		return TaskActionRequest{}, fmt.Errorf("task-action payload length %d, want 12", len(payload))
	}
	request := TaskActionRequest{
		UIN: binary.BigEndian.Uint32(payload[:4]), Time: binary.BigEndian.Uint32(payload[4:8]),
		TaskID: binary.BigEndian.Uint16(payload[8:10]), Action: binary.BigEndian.Uint16(payload[10:12]),
	}
	if request.UIN == 0 || request.UIN != decoded.EnvelopeUIN {
		return TaskActionRequest{}, fmt.Errorf("task-action UIN %d does not match envelope %d", request.UIN, decoded.EnvelopeUIN)
	}
	if request.TaskID == 0 || (request.Action != 1 && request.Action != 2) {
		return TaskActionRequest{}, fmt.Errorf("invalid task action task=%d action=%d", request.TaskID, request.Action)
	}
	return request, nil
}

func BuildLocalTaskActionResponse(requestPacket []byte, response TaskActionResponse) ([]byte, error) {
	request, err := decodeLocalPacket(requestPacket)
	if err != nil {
		return nil, err
	}
	fields, err := DecodeLocalTaskActionRequest(requestPacket)
	if err != nil {
		return nil, err
	}
	if response.TaskID != fields.TaskID || response.Action != fields.Action {
		return nil, fmt.Errorf("task-action response does not match request")
	}
	payload := make([]byte, 0, 16)
	payload = binary.BigEndian.AppendUint32(payload, fields.UIN)
	payload = binary.BigEndian.AppendUint32(payload, fields.Time)
	payload = binary.BigEndian.AppendUint16(payload, response.Result)
	payload = binary.BigEndian.AppendUint16(payload, response.TaskID)
	payload = binary.BigEndian.AppendUint16(payload, response.Action)
	payload = binary.BigEndian.AppendUint16(payload, response.State)
	return buildLocalResponse(requestPacket, request, TaskActionCommand, payload, nil)
}

func BuildLocalTaskInfoResponse(requestPacket []byte, entries []TaskInfoEntry) ([]byte, error) {
	return buildLocalTaskInfoResponse(requestPacket, entries, nil)
}

func buildLocalTaskInfoResponse(requestPacket []byte, entries []TaskInfoEntry, entropy io.Reader) ([]byte, error) {
	request, err := decodeLocalPacket(requestPacket)
	if err != nil {
		return nil, err
	}
	fields, err := DecodeLocalTaskInfoRequest(requestPacket)
	if err != nil {
		return nil, err
	}
	if len(entries) > MaxTaskInfoEntries {
		return nil, fmt.Errorf("task-info entry count %d exceeds %d", len(entries), MaxTaskInfoEntries)
	}
	payload := make([]byte, 0, 10+len(entries)*26)
	payload = binary.BigEndian.AppendUint32(payload, fields.UIN)
	payload = binary.BigEndian.AppendUint32(payload, fields.Time)
	payload = binary.BigEndian.AppendUint16(payload, uint16(len(entries)))
	for _, entry := range entries {
		if entry.TaskID == 0 || len(entry.Progresses) > MaxTaskInfoEntries {
			return nil, fmt.Errorf("invalid task-info entry task=%d progresses=%d", entry.TaskID, len(entry.Progresses))
		}
		payload = binary.BigEndian.AppendUint16(payload, entry.TaskID)
		payload = binary.BigEndian.AppendUint16(payload, uint16(len(entry.Progresses)))
		payload = binary.BigEndian.AppendUint32(payload, entry.StartTime)
		payload = binary.BigEndian.AppendUint32(payload, entry.Deadline)
		payload = binary.BigEndian.AppendUint16(payload, entry.State)
		for _, progress := range entry.Progresses {
			payload = binary.BigEndian.AppendUint16(payload, progress)
		}
	}
	return buildLocalResponse(requestPacket, request, TaskInfoCommand, payload, entropy)
}
