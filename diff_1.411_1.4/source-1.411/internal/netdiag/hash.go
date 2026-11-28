package netdiag

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
)

const moduleSizeLimit = 256 << 20

type moduleEntry struct {
	component string
	rels      []string
}

var moduleWhitelist = []moduleEntry{
	{component: "启动器核心", rels: []string{"QQTang-Client.exe"}},
	{component: "游戏客户端", rels: []string{"runtime/client-patched/Client.exe", "Client.exe"}},
	{component: "网络组件 NetCenter.dll", rels: []string{"runtime/client-patched/NetCenter.dll", "NetCenter.dll"}},
	{component: "分组组件 QQTSection.dll", rels: []string{"runtime/client-patched/QQTSection.dll", "QQTSection.dll"}},
	{component: "功能组件 qqtfeatures.pyd", rels: []string{"runtime/client-patched/qqtfeatures.pyd", "qqtfeatures.pyd"}},
}

// HashModules computes SHA256 for a fixed whitelist of product modules. It does
// not scan directories and does not hash player data.
func HashModules(ctx context.Context, root *os.Root, rootFinal string) []ModuleFingerprint {
	result := make([]ModuleFingerprint, 0, len(moduleWhitelist))
	for _, entry := range moduleWhitelist {
		fingerprint := ModuleFingerprint{Component: entry.component, RelativePath: entry.rels[0]}
		if ctx.Err() != nil {
			fingerprint.Status = ModuleTimeout
			result = append(result, fingerprint)
			continue
		}
		found := false
		for _, rel := range entry.rels {
			digest, size, status := hashFile(root, rootFinal, rel)
			if status == ModuleMissing {
				continue
			}
			found = true
			fingerprint.RelativePath = rel
			fingerprint.Status = status
			fingerprint.Size = size
			fingerprint.SHA256 = digest
			break
		}
		if !found {
			fingerprint.Status = ModuleMissing
		}
		result = append(result, fingerprint)
	}
	return result
}

func hashFile(root *os.Root, rootFinal, rel string) (string, int64, string) {
	if root == nil {
		return "", 0, ModuleDenied
	}
	info, err := root.Lstat(rel)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", 0, ModuleMissing
		}
		return "", 0, ModuleDenied
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return "", 0, ModuleDenied
	}
	if info.Size() > moduleSizeLimit {
		return "", info.Size(), ModuleTooLarge
	}
	file, err := root.Open(rel)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", 0, ModuleMissing
		}
		return "", 0, ModuleDenied
	}
	defer file.Close()
	final, ok := finalPathOfFile(file)
	if !ok || !pathWithinRoot(rootFinal, final) {
		return "", 0, ModuleDenied
	}
	hasher := sha256.New()
	written, err := io.Copy(hasher, io.LimitReader(file, moduleSizeLimit+1))
	if err != nil || written > moduleSizeLimit {
		return "", 0, ModuleDenied
	}
	return hex.EncodeToString(hasher.Sum(nil)), written, ModuleOK
}
