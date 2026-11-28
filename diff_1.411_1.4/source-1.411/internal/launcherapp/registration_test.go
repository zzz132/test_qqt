package launcherapp

import (
	"bytes"
	"net"
	"testing"

	"qqtang/internal/accountauth"
)

func TestRegisterRemoteAccountSendsVerifierAndAcceptsResult(t *testing.T) {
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
		if bytes.Contains(frame, []byte("register8")) {
			done <- &plaintextPasswordError{}
			return
		}
		message, parseErr := accountauth.Unmarshal(frame)
		if parseErr != nil {
			done <- parseErr
			return
		}
		if message.Type != accountauth.MessageRegister || message.UIN != 1_000_654 || message.Nickname != "新玩家" || message.Gender != 1 {
			done <- &unexpectedRegistrationError{}
			return
		}
		response, marshalErr := accountauth.Marshal(accountauth.Message{Type: accountauth.MessageResult, Accepted: true, Reason: "注册成功", Nickname: message.Nickname, Gender: message.Gender})
		if marshalErr == nil {
			_, marshalErr = connection.Write(response)
		}
		done <- marshalErr
	}()
	if err := registerRemoteAccount(listener.Addr().String(), 1_000_654, "新玩家", 1, "register8"); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

type plaintextPasswordError struct{}

func (*plaintextPasswordError) Error() string {
	return "registration frame contains plaintext password"
}

type unexpectedRegistrationError struct{}

func (*unexpectedRegistrationError) Error() string { return "unexpected registration request" }
