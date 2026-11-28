package launcherapp

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"qqtang/internal/accountauth"
	"qqtang/internal/launchercompat"
)

const registrationFrameLimit = 4096

func (manager *Manager) RegisterAccount(serverHost string, uin uint32, nickname string, gender byte, password string) (Status, error) {
	status, _, err := manager.RegisterAccountWithMessage(serverHost, uin, nickname, gender, password)
	return status, err
}

func (manager *Manager) RegisterAccountWithMessage(serverHost string, uin uint32, nickname string, gender byte, password string) (Status, string, error) {
	host := strings.TrimSpace(serverHost)
	if host == "" {
		return Status{}, "", fmt.Errorf("服务器地址不能为空")
	}
	message, err := registerRemoteAccountWithMessage(net.JoinHostPort(host, "18000"), uin, nickname, gender, password)
	if err != nil {
		return Status{}, "", err
	}
	return manager.Status(), message, nil
}

func registerRemoteAccount(address string, uin uint32, nickname string, gender byte, password string) error {
	_, err := registerRemoteAccountWithMessage(address, uin, nickname, gender, password)
	return err
}

func registerRemoteAccountWithMessage(address string, uin uint32, nickname string, gender byte, password string) (string, error) {
	nickname = strings.TrimSpace(nickname)
	if uin == 0 || nickname == "" || gender > 1 {
		return "", fmt.Errorf("账号、昵称和性别必须填写正确")
	}
	verifier, err := accountauth.NewVerifier(password)
	if err != nil {
		return "", fmt.Errorf("密码必须为 6–16 位可打印 ASCII 字符")
	}
	request, err := accountauth.Marshal(accountauth.Message{
		Type: accountauth.MessageRegister, UIN: uin, Nickname: nickname, Gender: gender,
		LauncherVersion: launchercompat.CurrentVersion,
		Iterations:      verifier.Iterations, Salt: verifier.Salt, StoredKey: verifier.StoredKey,
	})
	if err != nil {
		return "", fmt.Errorf("生成注册请求：%w", err)
	}
	connection, err := net.DialTimeout("tcp", address, 5*time.Second)
	if err != nil {
		return "", fmt.Errorf("连接注册服务器 %s：%w", address, err)
	}
	defer connection.Close()
	if err := connection.SetDeadline(time.Now().Add(12 * time.Second)); err != nil {
		return "", fmt.Errorf("设置注册超时：%w", err)
	}
	if _, err := connection.Write(request); err != nil {
		return "", fmt.Errorf("发送注册请求：%w", err)
	}
	responseFrame, err := readRegistrationFrame(connection)
	if err != nil {
		return "", err
	}
	response, err := accountauth.Unmarshal(responseFrame)
	if err != nil || response.Type != accountauth.MessageResult {
		return "", fmt.Errorf("注册服务器返回了无效响应")
	}
	if !response.Accepted {
		if response.Reason == "" {
			response.Reason = "注册失败"
		}
		return "", fmt.Errorf("%s", response.Reason)
	}
	return response.Reason, nil
}

func readRegistrationFrame(reader io.Reader) ([]byte, error) {
	header := make([]byte, 4)
	if _, err := io.ReadFull(reader, header); err != nil {
		return nil, fmt.Errorf("读取注册响应：%w", err)
	}
	length := int(binary.BigEndian.Uint32(header))
	if length < 13 || length > registrationFrameLimit {
		return nil, fmt.Errorf("注册响应长度无效：%d", length)
	}
	frame := make([]byte, length)
	copy(frame, header)
	if _, err := io.ReadFull(reader, frame[4:]); err != nil {
		return nil, fmt.Errorf("读取注册响应正文：%w", err)
	}
	return frame, nil
}
