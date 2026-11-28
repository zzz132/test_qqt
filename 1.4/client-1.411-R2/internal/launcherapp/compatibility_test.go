package launcherapp

import (
	"fmt"
	"net"
	"testing"

	"qqtang/internal/accountauth"
	"qqtang/internal/launchercompat"
)

func TestCheckRemoteCompatibilitySendsLauncherVersion(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	done := make(chan error, 1)
	go func() {
		connection, acceptErr := listener.Accept()
		if acceptErr != nil {
			done <- acceptErr
			return
		}
		defer connection.Close()
		frame, readErr := readRegistrationFrame(connection)
		if readErr != nil {
			done <- readErr
			return
		}
		message, parseErr := accountauth.Unmarshal(frame)
		if parseErr != nil {
			done <- parseErr
			return
		}
		if message.Type != accountauth.MessageCompatibility || message.LauncherVersion != launchercompat.CurrentVersion {
			done <- fmt.Errorf("compatibility request = %+v", message)
			return
		}
		response, marshalErr := accountauth.Marshal(accountauth.Message{Type: accountauth.MessageResult, Accepted: true, Reason: "ok"})
		if marshalErr == nil {
			_, marshalErr = connection.Write(response)
		}
		done <- marshalErr
	}()

	if err := checkRemoteCompatibility(listener.Addr().String()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestCheckRemoteCompatibilityReturnsServerReason(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	done := make(chan error, 1)
	go func() {
		connection, acceptErr := listener.Accept()
		if acceptErr != nil {
			done <- acceptErr
			return
		}
		defer connection.Close()
		if _, readErr := readRegistrationFrame(connection); readErr != nil {
			done <- readErr
			return
		}
		response, marshalErr := accountauth.Marshal(accountauth.Message{Type: accountauth.MessageResult, Accepted: false, Reason: "请更新启动器"})
		if marshalErr == nil {
			_, marshalErr = connection.Write(response)
		}
		done <- marshalErr
	}()

	if err := checkRemoteCompatibilityVersion(listener.Addr().String(), 7); err == nil || err.Error() != "请更新启动器" {
		t.Fatalf("compatibility error = %v", err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
