package main

import (
	"bytes"
	"encoding/binary"
	"net"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestProxyPreservesConnectionAndReplacesOnlyFirstMatchingSettlement(t *testing.T) {
	const uin = 1000001
	body, err := parseBody(example)
	if err != nil {
		t.Fatal(err)
	}
	frame, err := fixtureFrame(uin, body)
	if err != nil {
		t.Fatal(err)
	}
	other, err := fixtureFrame(uin+1, body)
	if err != nil {
		t.Fatal(err)
	}
	body.Results[0].Fields[0].Score = 333
	proxy := &gameOverProxy{uin: uin, replacement: &body}
	upstream, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer upstream.Close()
	upstreamDone := make(chan error, 1)
	go func() {
		conn, err := upstream.Accept()
		if err != nil {
			upstreamDone <- err
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		for range 4 {
			request, err := readFrame(conn)
			if err != nil {
				upstreamDone <- err
				return
			}
			if _, err := conn.Write(request); err != nil {
				upstreamDone <- err
				return
			}
		}
		upstreamDone <- nil
	}()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	client, err := net.DialTimeout("tcp", listener.Addr().String(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	proxySide, err := listener.Accept()
	if err != nil {
		client.Close()
		t.Fatal(err)
	}
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(5 * time.Second))
	proxyDone := make(chan error, 1)
	go func() { proxyDone <- proxy.forward(proxySide, upstream.Addr().String()) }()
	prelude := binary.BigEndian.AppendUint32(nil, 6)
	prelude = append(prelude, 'Q', 'A')
	for index, request := range [][]byte{prelude, other, frame, frame} {
		if _, err := client.Write(request); err != nil {
			t.Fatal(err)
		}
		response, err := readFrame(client)
		if err != nil {
			t.Fatal(err)
		}
		if index != 2 {
			if !bytes.Equal(response, request) {
				t.Fatalf("unrelated or later frame %d changed", index)
			}
			continue
		}
		beforeEvent, _, _, err := inspect(request, uin)
		if err != nil {
			t.Fatal(err)
		}
		afterEvent, after, matched, err := inspect(response, uin)
		if err != nil || !matched || after.Results[0].Fields[0].Score != 333 || beforeEvent.ClientTag != afterEvent.ClientTag || !bytes.Equal(request[4:50], response[4:50]) {
			t.Fatalf("settlement replacement or envelope mismatch: %+v, %v", after, err)
		}
		beforePacket, err := game.InspectLocalPacket(request)
		if err != nil {
			t.Fatal(err)
		}
		afterPacket, err := game.InspectLocalPacket(response)
		if err != nil || !bytes.Equal(beforePacket.Plaintext[:14], afterPacket.Plaintext[:14]) {
			t.Fatalf("inner routing header changed: %v", err)
		}
	}
	if err := <-upstreamDone; err != nil {
		t.Fatal(err)
	}
	if err := <-proxyDone; err != nil {
		t.Fatal(err)
	}
}
