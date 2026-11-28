package winlaunch

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"qqtang/internal/accountauth"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// Set by the paired release build, after the native module is compiled.
var shopExpectedNativeSHA string

type ShopSessionInstaller struct {
	process syscall.Handle
	pid     uint32
	root    string
}

// Pin the startup client instance before credentials are read. Only the client
// next to this installed helper may receive the password-derived material.
func OpenShopSessionInstaller(pid uint32) (*ShopSessionInstaller, error) {
	if pid == 0 || pid == uint32(os.Getpid()) {
		return nil, fmt.Errorf("invalid shop client PID")
	}
	h, err := syscall.OpenProcess(attachedProcessAccess|processCreateThread|0x0001, false, pid)
	if err != nil {
		return nil, fmt.Errorf("open owned shop startup: %w", err)
	}
	self, err := os.Executable()
	if err != nil {
		syscall.CloseHandle(h)
		return nil, err
	}
	root, err := filepath.Abs(filepath.Join(filepath.Dir(self), "..", "client-patched"))
	if err != nil {
		syscall.CloseHandle(h)
		return nil, err
	}
	target := &ShopSessionInstaller{h, pid, root}
	if err = target.verifyModule(0, "Client.exe", "5fce083901cef451b11c121ef10d68b6f47f00424e731584ec2a14a77fbd5ebe"); err != nil {
		target.Close()
		return nil, err
	}
	return target, nil
}
func (target *ShopSessionInstaller) Close() {
	if target != nil && target.process != 0 {
		syscall.CloseHandle(target.process)
		target.process = 0
	}
}

// Adventure authentication shares the master key, so validate this receiver
// before either native setter can see the material, including legacy servers.
func (target *ShopSessionInstaller) VerifyKeyReceiver(timeout time.Duration) error {
	if target == nil || target.process == 0 {
		return fmt.Errorf("shop startup is closed")
	}
	base, err := waitForModule(target.process, target.pid, "qqtfeatures.pyd", timeout)
	if err != nil {
		return err
	}
	return target.verifyModule(base, "qqtfeatures.pyd", shopExpectedNativeSHA)
}
func (target *ShopSessionInstaller) verifyModule(base uintptr, name, expected string) error {
	state, _, _ := procWaitForSingle.Call(uintptr(target.process), 0)
	if state != waitTimeout {
		return fmt.Errorf("owned shop client has exited")
	}
	buffer := make([]uint16, 32768)
	n, _, err := procGetModuleFileNameEx.Call(uintptr(target.process), base, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)))
	if n == 0 || n >= uintptr(len(buffer)) {
		return fmt.Errorf("read shop client module path: %v", err)
	}
	path := syscall.UTF16ToString(buffer[:n])
	wanted := filepath.Join(target.root, name)
	actual, err := filepath.EvalSymlinks(path)
	if err != nil || !strings.EqualFold(filepath.Clean(actual), filepath.Clean(wanted)) {
		return fmt.Errorf("shop module is outside its paired installation: %s", name)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(data)
	if len(expected) != 64 || hex.EncodeToString(digest[:]) != expected {
		return fmt.Errorf("shop module identity mismatch: %s", name)
	}
	return nil
}
func InstallShopSession(pid uint32, uin uint32, key []byte, serverUnix int64, timeout time.Duration) error {
	target, err := OpenShopSessionInstaller(pid)
	if err != nil {
		return err
	}
	defer target.Close()
	return target.Install(uin, key, serverUnix, timeout)
}
func (target *ShopSessionInstaller) Install(uin uint32, key []byte, serverUnix int64, timeout time.Duration) (resultErr error) {
	material, err := shopSessionMaterial(uin, key, serverUnix)
	if err != nil {
		return err
	}
	defer clear(material)
	if target == nil || target.process == 0 || timeout <= 0 {
		return fmt.Errorf("invalid shop startup or timeout")
	}
	process, pid := target.process, target.pid
	// Never leave an uncertain remote call alive after this startup fails.
	defer func() {
		if resultErr != nil {
			resultErr = errors.Join(resultErr, terminateShopStartup(process))
		}
	}()
	for _, item := range []struct{ name, hash string }{{"NetCenter.dll", "cec370b93975834d9ec0d3adc8c5499637f8a4bb9f869445325f870f37783067"}, {"qqtfeatures.pyd", shopExpectedNativeSHA}} {
		base, e := waitForModule(process, pid, item.name, timeout)
		if e != nil {
			return e
		}
		if e = target.verifyModule(base, item.name, item.hash); e != nil {
			return e
		}
	}
	frame, err := findRemoteExport(process, pid, "qqtfeatures.pyd", "QqtShopFrame", timeout, 0)
	if err != nil {
		return fmt.Errorf("find shop framer: %w", err)
	}
	resolve := func(name string) (uintptr, error) {
		for _, symbol := range []string{name + "@4", "_" + name + "@4", name} {
			if address, e := findRemoteExport(process, pid, "qqtfeatures.pyd", symbol, timeout, 0); e == nil {
				return address, nil
			}
		}
		return 0, fmt.Errorf("paired client lacks %s", name)
	}
	prepare, err := resolve("QqtInstallShopSession")
	if err != nil {
		return err
	}
	finish, err := resolve("QqtFinalizeShopSession")
	if err != nil {
		return err
	}
	page, _, allocErr := procVirtualAllocEx.Call(uintptr(process), 0, 4096, memReserve|memCommit, pageReadWrite)
	if page == 0 || page > 0xffffffff {
		return fmt.Errorf("allocate private shop bridge: %v", allocErr)
	}
	completed := true
	defer func() {
		_ = writeRemote(process, page, make([]byte, 160))
		if completed {
			procVirtualFreeEx.Call(uintptr(process), page, 0, memRelease)
		}
	}()
	if err = writeRemote(process, page, material); err != nil {
		return err
	}
	status, err := remoteCallOne(process, prepare, page, timeout)
	if err != nil {
		completed = false
		return fmt.Errorf("prepare shop transaction: %w", err)
	}
	if status != 1 {
		return fmt.Errorf("shop transaction preparation rejected")
	}
	if err = installShopFramerSafely(process, pid, frame, timeout); err != nil {
		return err
	}
	commit := shopFinishMaterial(material, true)
	defer clear(commit)
	if err = writeRemote(process, page+128, commit); err != nil {
		return err
	}
	status, err = remoteCallOne(process, finish, page+128, timeout)
	if err != nil {
		completed = false
		return fmt.Errorf("commit shop transaction: %w", err)
	}
	if status != 1 {
		return fmt.Errorf("shop transaction commit rejected")
	}
	return nil
}
func shopSessionMaterial(uin uint32, key []byte, serverUnix int64) ([]byte, error) {
	if uin == 0 || serverUnix <= 0 {
		return nil, fmt.Errorf("invalid shop session metadata")
	}
	identity, err := accountauth.AdventureSessionID(key)
	if err != nil {
		return nil, err
	}
	defer clear(identity[:])
	material := make([]byte, 72)
	binary.LittleEndian.PutUint32(material, 0x31534851)
	binary.LittleEndian.PutUint32(material[4:], uin)
	copy(material[8:40], key)
	copy(material[40:56], identity[:])
	binary.LittleEndian.PutUint64(material[56:], uint64(serverUnix))
	for binary.LittleEndian.Uint64(material[64:]) == 0 {
		if _, err = rand.Read(material[64:]); err != nil {
			clear(material)
			return nil, err
		}
	}
	return material, nil
}
func shopFinishMaterial(material []byte, accepted bool) []byte {
	result := make([]byte, 32)
	binary.LittleEndian.PutUint32(result, 0x31534651)
	if accepted {
		binary.LittleEndian.PutUint32(result[4:], 1)
	}
	copy(result[8:24], material[40:56])
	copy(result[24:], material[64:72])
	return result
}
