package launcherapp

import (
	"errors"
	"fmt"
	"net"
	"time"

	"qqtang/internal/accountauth"
	"qqtang/internal/launchercompat"
)

func checkRemoteCompatibility(address string) error {
	return checkRemoteCompatibilityVersion(address, launchercompat.CurrentVersion)
}

func checkRemoteCompatibilityVersion(address string, version uint32) error {
	request, err := accountauth.Marshal(accountauth.Message{
		Type:            accountauth.MessageCompatibility,
		LauncherVersion: version,
	})
	if err != nil {
		return fmt.Errorf("生成客户端版本检查请求：%w", err)
	}
	connection, err := net.DialTimeout("tcp", address, 5*time.Second)
	if err != nil {
		return fmt.Errorf("连接版本检查服务 %s：%w", address, err)
	}
	defer connection.Close()
	if err := connection.SetDeadline(time.Now().Add(12 * time.Second)); err != nil {
		return fmt.Errorf("设置版本检查超时：%w", err)
	}
	if _, err := connection.Write(request); err != nil {
		return fmt.Errorf("发送客户端版本：%w", err)
	}
	responseFrame, err := readRegistrationFrame(connection)
	if err != nil {
		return fmt.Errorf("读取版本检查结果：%w", err)
	}
	response, err := accountauth.Unmarshal(responseFrame)
	if err != nil || response.Type != accountauth.MessageResult {
		return errors.New("版本检查服务返回了无效响应")
	}
	if !response.Accepted {
		if response.Reason == "" {
			response.Reason = launchercompat.DefaultUpdateMessage
		}
		return errors.New(response.Reason)
	}
	return nil
}
