package game

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"testing"
)

const capturedTaskInfoRequest = "000000520000000001a3ffff000f42420120202122232425262728292a2b2c2d2e2f303132333435363738393a3b3c3d3e3f98f3fb230551832a72a0851605ede2ff4d0d6690340313a0b2317094f4b83f65"

func TestDecodeCapturedTaskInfoRequest(t *testing.T) {
	packet, _ := hex.DecodeString(capturedTaskInfoRequest)
	request, err := DecodeLocalTaskInfoRequest(packet)
	if err != nil {
		t.Fatal(err)
	}
	if request.UIN != 1_000_002 || request.Time != 0x027272aa {
		t.Fatalf("request=%+v", request)
	}
}

func TestTaskActionRequestAndResponseSchema(t *testing.T) {
	payload := make([]byte, 12)
	binary.BigEndian.PutUint32(payload[0:4], 1_000_001)
	binary.BigEndian.PutUint32(payload[4:8], 1234)
	binary.BigEndian.PutUint16(payload[8:10], 6001)
	binary.BigEndian.PutUint16(payload[10:12], 2)
	packet := makeLocalPacketForTest(t, append(buildInnerHeaderForTest(TaskActionCommand), payload...))
	request, err := DecodeLocalTaskActionRequest(packet)
	if err != nil {
		t.Fatal(err)
	}
	if request.UIN != 1_000_001 || request.Time != 1234 || request.TaskID != 6001 || request.Action != 2 {
		t.Fatalf("request=%+v", request)
	}
	response, err := BuildLocalTaskActionResponse(packet, TaskActionResponse{TaskID: 6001, Action: 2, State: 3})
	if err != nil {
		t.Fatal(err)
	}
	inspection, err := InspectLocalPacket(response)
	if err != nil {
		t.Fatal(err)
	}
	want := "000f4241000004d20000177100020003"
	if got := hex.EncodeToString(inspection.Payload); got != want {
		t.Fatalf("payload=%s want=%s", got, want)
	}
}

func TestBuildTaskInfoResponse(t *testing.T) {
	packet, _ := hex.DecodeString(capturedTaskInfoRequest)
	response, err := buildLocalTaskInfoResponse(packet, []TaskInfoEntry{{TaskID: 1, Deadline: 99, State: 1, Progresses: []uint16{3}}}, bytes.NewReader(make([]byte, 64)))
	if err != nil {
		t.Fatal(err)
	}
	inspection, err := InspectLocalPacket(response)
	if err != nil {
		t.Fatal(err)
	}
	want := "000f4242027272aa000100010001000000000000006300010003"
	if got := hex.EncodeToString(inspection.Payload); got != want {
		t.Fatalf("payload=%s want=%s", got, want)
	}
}
