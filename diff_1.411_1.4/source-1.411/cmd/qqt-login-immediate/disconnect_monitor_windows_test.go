//go:build windows

package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"qqtang/internal/disconnectconfirm"
	"testing"
	"time"
)

func TestDisconnectDecisionUsesAuthenticatedCurrentQuery(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	arm := disconnectconfirm.Arm{UIN: 10001, Identity: [16]byte{1}, Generation: [16]byte{2}, Expires: time.Now().Unix() + 3600}
	for _, test := range []struct {
		name                       string
		state                      byte
		badNonce, badMAC, truncate bool
		wantError                  bool
	}{
		{name: "alive", state: disconnectconfirm.Alive}, {name: "closed", state: disconnectconfirm.Closed}, {name: "unknown"},
		{name: "old query nonce", state: disconnectconfirm.Closed, badNonce: true, wantError: true},
		{name: "forged closed", state: disconnectconfirm.Closed, badMAC: true, wantError: true},
		{name: "transport closes without decision", truncate: true, wantError: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			done := make(chan error, 1)
			go func() {
				c, e := listener.Accept()
				if e != nil {
					done <- e
					return
				}
				defer c.Close()
				b := make([]byte, disconnectconfirm.RequestSize)
				_, e = io.ReadFull(c, b)
				if e != nil {
					done <- e
					return
				}
				request, e := disconnectconfirm.ParseRequest(b)
				if e != nil || !disconnectconfirm.VerifyRequest(key, b) {
					done <- io.ErrUnexpectedEOF
					return
				}
				response := disconnectconfirm.Response{Identity: request.Identity, Generation: request.Generation, Nonce: request.Nonce, State: test.state, ServerTime: time.Now().Unix()}
				if test.badNonce {
					response.Nonce[0] ^= 1
				}
				wire, e := disconnectconfirm.EncodeResponse(key, response)
				if e != nil {
					done <- e
					return
				}
				if test.badMAC {
					wire[len(wire)-1] ^= 1
				}
				if test.truncate {
					wire = wire[:13]
				}
				_, e = c.Write(wire)
				done <- e
			}()
			state, err := queryDisconnect(context.Background(), listener.Addr().String(), key, arm)
			if (err != nil) != test.wantError {
				t.Fatalf("error=%v wantError=%v", err, test.wantError)
			}
			if err == nil && state != test.state {
				t.Fatalf("state=%d want%d", state, test.state)
			}
			if e := <-done; e != nil {
				t.Fatal(e)
			}
		})
	}
}

func TestDisconnectUIUnknownIsHiddenUntilConfirmed(t *testing.T) {
 ctx,cancel:=context.WithCancel(context.Background())
 ui:=&dcUI{retry:make(chan struct{},1),closeGame:func(bool){}}
 done:=make(chan struct{});go func(){ui.run(ctx);close(done)}()
 defer func(){cancel();select{case<-done:case<-time.After(3*time.Second):t.Error("confirmation UI did not close")}}()
 var hwnd uintptr
 deadline:=time.Now().Add(3*time.Second)
 for hwnd==0&&time.Now().Before(deadline){ui.mu.Lock();hwnd=ui.hwnd;ui.mu.Unlock();if hwnd==0{time.Sleep(10*time.Millisecond)}}
 if hwnd==0{t.Fatal("actual confirmation window did not initialize")}
 visible:=func()bool{v,_,_:=dcUser.NewProc("IsWindowVisible").Call(hwnd);return v!=0}
 ui.setStatus("等待服务端确认")
 if visible(){t.Fatal("unknown automatically displayed a window")}
 ui.clearStatus();if visible(){t.Fatal("alive displayed window")}
 ui.showConfirmed("服务器已确认测试连接结束")
 if !visible(){t.Fatal("confirmed closed window is not visible")}
 ui.clearStatus();if visible(){t.Fatal("resolved window did not hide")}
}
