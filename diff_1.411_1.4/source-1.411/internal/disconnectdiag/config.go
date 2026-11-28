package disconnectdiag

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	DefaultDuration = 4 * time.Hour
	MaxDuration     = 4 * time.Hour
	DefaultInterval = time.Second
	MinInterval     = time.Second
	MaxInterval     = 5 * time.Second
	MaxInstances    = 16
	DefaultBudget   = int64(16 << 20)
	MaxBudget       = int64(16 << 20)
	MinBudget       = int64(16 << 10)

	networkConfigRel   = "configs/network.json"
	networkConfigLimit = int64(64 << 10)
	clientRel          = "runtime/client-patched/Client.exe"
	clientDirRel       = "runtime/client-patched"
)

// ServerConfig describes only the publicly configured server_ip field. A
// hostname is not resolved and its raw text is never written to the log.
type ServerConfig struct {
	State string // literal, hostname, missing, invalid, denied, too_large
	IP    netip.Addr
	HasIP bool
}

func (s ServerConfig) Display() string {
	if s.HasIP {
		return s.IP.String()
	}
	switch s.State {
	case "hostname":
		return "（server_ip 不是 IP 字面量，未做 DNS 解析）"
	case "missing":
		return "（未配置 server_ip）"
	case "invalid":
		return "（server_ip 无法解析）"
	case "denied":
		return "（server_ip 读取被拒绝）"
	case "too_large":
		return "（network.json 超过读取上限）"
	default:
		return "（不可用）"
	}
}

// Config is the validated session configuration. Install and Output are
// canonical final paths; the tool only reads/writes beneath the held os.Root.
type Config struct {
	Root         string
	Output       string
	Background   bool
	Duration     time.Duration
	Interval     time.Duration
	BudgetBytes  int64
	MaxInstances int
	AuxSnapshot  string

	RootFinal  string
	ClientPath string
	OutputRel  string
	Server     ServerConfig

	root *os.Root
	aux  AuxSource
}

// Validate resolves the install root, verifies the exact client executable and
// the output path, then holds an os.Root for the session. It is idempotent.
func (c *Config) Validate() error {
	if c.root != nil {
		return nil
	}
	if c.Duration == 0 {
		c.Duration = DefaultDuration
	}
	if c.Interval == 0 {
		c.Interval = DefaultInterval
	}
	if c.BudgetBytes == 0 {
		c.BudgetBytes = DefaultBudget
	}
	if c.MaxInstances == 0 {
		c.MaxInstances = MaxInstances
	}
	if c.Duration <= 0 || c.Duration > MaxDuration {
		return fmt.Errorf("观测时长必须大于 0 且不超过 %s", MaxDuration)
	}
	if c.Interval < MinInterval || c.Interval > MaxInterval {
		return fmt.Errorf("采样间隔必须在 %s 到 %s 之间", MinInterval, MaxInterval)
	}
	if c.BudgetBytes < MinBudget || c.BudgetBytes > MaxBudget {
		return fmt.Errorf("磁盘预算必须在 %d 到 %d 字节之间", MinBudget, MaxBudget)
	}
	if c.MaxInstances < 1 || c.MaxInstances > MaxInstances {
		return fmt.Errorf("客户端实例上限必须在 1 到 %d 之间", MaxInstances)
	}
	rootFinal, clientPath, root, err := openVerifiedRoot(c.Root, "")
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			_ = root.Close()
		}
	}()
	c.RootFinal, c.ClientPath, c.root = rootFinal, clientPath, root
	if err = c.prepareOutput(); err != nil {
		return err
	}
	if own, err := os.Executable(); err == nil {
		if p, err := filepath.Abs(own); err == nil {
			if within(filepath.Join(rootFinal, clientDirRel), p) {
				return errors.New("请把诊断工具放在安装根或安装根的“诊断工具”目录，不要放进 runtime/client-patched")
			}
		}
	}
	c.Server = readServerConfig(root, rootFinal)
	if c.AuxSnapshot != "" {
		if _, _, err = resolveAuxSnapshot(rootFinal, c.AuxSnapshot); err != nil {
			return err
		}
	}
	c.aux, err = newAuxSource(root, rootFinal, c.AuxSnapshot)
	if err != nil {
		return err
	}
	ok = true
	return nil
}

// AuxSource returns the validated read-only snapshot source, if any.
func (c *Config) AuxSource() AuxSource { return c.aux }

func (c *Config) prepareOutput() error {
	if c.Output == "" {
		c.Output = filepath.Join(c.RootFinal, "诊断工具", "掉线记录", "session-"+time.Now().UTC().Format("20060102T150405.000000000Z"))
	}
	abs, err := filepath.Abs(c.Output)
	if err != nil {
		return fmt.Errorf("输出目录: %w", err)
	}
	future, err := canonicalFuture(abs)
	if err != nil {
		return fmt.Errorf("输出目录: %w", err)
	}
	if !within(c.RootFinal, future) {
		return errors.New("输出目录必须位于安装根内，拒绝目录逃逸")
	}
	if strings.EqualFold(filepath.Clean(future), filepath.Clean(c.RootFinal)) {
		return errors.New("输出目录不能是安装根本身")
	}
	if within(filepath.Join(c.RootFinal, clientDirRel), future) {
		return errors.New("输出目录不能位于 runtime/client-patched")
	}
	if err = rejectReparseAlong(c.RootFinal, future); err != nil {
		return fmt.Errorf("输出目录: %w", err)
	}
	if _, err = os.Lstat(future); err == nil {
		return errors.New("输出目录已存在，拒绝覆盖")
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("输出目录: %w", err)
	}
	rel, err := filepath.Rel(c.RootFinal, future)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return errors.New("输出目录必须位于安装根内")
	}
	c.Output, c.OutputRel = future, rel
	return nil
}

// Close releases the install-root handle. It does not modify any file.
func (c *Config) Close() error {
	if c.root == nil {
		return nil
	}
	err := c.root.Close()
	c.root = nil
	return err
}

// openVerifiedRoot accepts a directory (or, when input is empty, walks up from
// the tool executable) and verifies the exact runtime/client-patched/Client.exe.
func openVerifiedRoot(input, exePath string) (string, string, *os.Root, error) {
	candidates, err := rootCandidates(input, exePath)
	if err != nil {
		return "", "", nil, err
	}
	var last error
	for _, candidate := range candidates {
		rootFinal, clientPath, root, err := verifyInstall(candidate)
		if err == nil {
			return rootFinal, clientPath, root, nil
		}
		last = err
	}
	if last == nil {
		last = errors.New("未找到安装根")
	}
	if input == "" {
		return "", "", nil, fmt.Errorf("未能从工具位置识别安装根，请用 --root 指定安装目录: %w", last)
	}
	return "", "", nil, fmt.Errorf("安装根验证失败: %w", last)
}

func rootCandidates(input, exePath string) ([]string, error) {
	if strings.TrimSpace(input) != "" {
		abs, err := filepath.Abs(strings.Trim(strings.TrimSpace(input), `"'`))
		if err != nil {
			return nil, err
		}
		return []string{abs}, nil
	}
	if exePath == "" {
		var err error
		exePath, err = os.Executable()
		if err != nil {
			return nil, err
		}
	}
	dir, err := filepath.Abs(exePath)
	if err != nil {
		return nil, err
	}
	dir = filepath.Dir(dir)
	var out []string
	for i := 0; i < 3; i++ {
		out = append(out, dir)
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return out, nil
}

func verifyInstall(candidate string) (string, string, *os.Root, error) {
	candidate, err := filepath.Abs(candidate)
	if err != nil {
		return "", "", nil, err
	}
	if info, err := os.Stat(candidate); err != nil || !info.IsDir() {
		return "", "", nil, errors.New("安装根不是目录")
	}
	final, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", "", nil, err
	}
	final = filepath.Clean(final)
	root, err := os.OpenRoot(final)
	if err != nil {
		return "", "", nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = root.Close()
		}
	}()
	for _, rel := range []string{"runtime", clientDirRel} {
		info, err := root.Lstat(rel)
		if err != nil || !info.IsDir() {
			return "", "", nil, fmt.Errorf("缺少目录 %s", rel)
		}
		if reparse, err := reparsePoint(filepath.Join(final, rel)); err != nil || reparse {
			return "", "", nil, fmt.Errorf("%s 不能是重解析点/目录联接", rel)
		}
	}
	info, err := root.Lstat(clientRel)
	if err != nil {
		return "", "", nil, errors.New("缺少 runtime/client-patched/Client.exe")
	}
	if !info.Mode().IsRegular() {
		return "", "", nil, errors.New("Client.exe 不是普通文件")
	}
	if reparse, err := reparsePoint(filepath.Join(final, clientRel)); err != nil || reparse {
		return "", "", nil, errors.New("Client.exe 不能是重解析点")
	}
	f, err := root.Open(clientRel)
	if err != nil {
		return "", "", nil, err
	}
	finalFile, okFinal := finalPathOfFile(f)
	_ = f.Close()
	expected := filepath.Join(final, filepath.FromSlash(clientRel))
	if !okFinal || !strings.EqualFold(filepath.Clean(finalFile), filepath.Clean(expected)) {
		return "", "", nil, errors.New("Client.exe 句柄最终路径与安装根不一致")
	}
	ok = true
	return final, expected, root, nil
}

func readServerConfig(root *os.Root, rootFinal string) ServerConfig {
	info, err := root.Lstat(networkConfigRel)
	if err != nil {
		if os.IsNotExist(err) {
			return ServerConfig{State: "missing"}
		}
		return ServerConfig{State: "denied"}
	}
	if !info.Mode().IsRegular() {
		return ServerConfig{State: "denied"}
	}
	if info.Size() > networkConfigLimit {
		return ServerConfig{State: "too_large"}
	}
	if reparse, err := reparsePoint(filepath.Join(rootFinal, filepath.FromSlash(networkConfigRel))); err != nil || reparse {
		return ServerConfig{State: "denied"}
	}
	f, err := root.Open(networkConfigRel)
	if err != nil {
		return ServerConfig{State: "denied"}
	}
	defer f.Close()
	final, ok := finalPathOfFile(f)
	if !ok || !within(rootFinal, final) {
		return ServerConfig{State: "denied"}
	}
	data, err := io.ReadAll(io.LimitReader(f, networkConfigLimit+1))
	if err != nil {
		return ServerConfig{State: "invalid"}
	}
	if int64(len(data)) > networkConfigLimit {
		return ServerConfig{State: "too_large"}
	}
	var raw struct {
		ServerIP string `json:"server_ip"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return ServerConfig{State: "invalid"}
	}
	host := strings.TrimSpace(raw.ServerIP)
	if host == "" {
		return ServerConfig{State: "missing"}
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return ServerConfig{State: "hostname"}
	}
	return ServerConfig{State: "literal", IP: ip, HasIP: true}
}

func canonicalFuture(s string) (string, error) {
	a, err := filepath.Abs(s)
	if err != nil {
		return "", err
	}
	var suffix []string
	for {
		if _, err = os.Lstat(a); err == nil {
			break
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(a)
		if parent == a {
			return "", err
		}
		suffix = append(suffix, filepath.Base(a))
		a = parent
	}
	a, err = filepath.EvalSymlinks(a)
	if err != nil {
		return "", err
	}
	a = filepath.Clean(a)
	for i := len(suffix) - 1; i >= 0; i-- {
		a = filepath.Join(a, suffix[i])
	}
	return a, nil
}

func within(root, path string) bool {
	r, p := strings.ToLower(filepath.Clean(root)), strings.ToLower(filepath.Clean(path))
	return r == p || strings.HasPrefix(p, r+string(os.PathSeparator))
}

// rejectReparseAlong refuses existing reparse points between root and target.
// os.Root already prevents escapes; this is defense in depth and also keeps
// output from silently landing behind a directory junction.
func rejectReparseAlong(finalRoot, target string) error {
	rel, err := filepath.Rel(finalRoot, target)
	if err != nil {
		return err
	}
	if rel == "." {
		return nil
	}
	cur := finalRoot
	for _, part := range strings.Split(rel, string(os.PathSeparator)) {
		if part == "" || part == "." {
			continue
		}
		cur = filepath.Join(cur, part)
		if _, err := os.Lstat(cur); err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		reparse, err := reparsePoint(cur)
		if err != nil {
			return err
		}
		if reparse {
			return errors.New("路径包含重解析点/目录联接，拒绝访问")
		}
	}
	return nil
}
