package launcherapp

import (
	"fmt"
	"os"
	"path/filepath"

	"qqtang/internal/tooling/msgtable"
)

// This file is the native encoder's schema registry. Without it the first
// directory request dereferences a missing schema and crashes inside QQTEncoder.
func checkClientMessageDefinitions(clientRoot string) error {
	path := filepath.Join(clientRoot, "QQTMsgData.bin")
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("客户端协议文件缺失或无法读取：%s；请重新安装完整客户端", path)
	}
	records, err := msgtable.Parse(data)
	if err == nil {
		for _, record := range records {
			if record.SchemaID == 1070 && record.DeclaredFields > 0 {
				return nil
			}
		}
	}
	return fmt.Errorf("客户端协议文件损坏或不兼容：%s；请重新安装完整客户端", path)
}
