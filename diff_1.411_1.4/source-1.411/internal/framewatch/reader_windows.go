//go:build windows

package framewatch

import (
	"crypto/sha256"
	_ "embed"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

//go:embed profiles.json
var profileJSON []byte

type moduleIdentity struct {
	SHA             string `json:"sha256"`
	HeaderSHA       string `json:"header_sha256"`
	HeaderBytes     int    `json:"header_bytes"`
	ImageBaseOffset int    `json:"imagebase_offset"`
	PreferredBase   uint32 `json:"preferred_base"`
	ImageSize       uint32 `json:"image_size"`
}
type profile struct {
	Name                      string            `json:"name"`
	Pyd                       moduleIdentity    `json:"pyd"`
	Engine                    moduleIdentity    `json:"engine"`
	RVA                       map[string]uint32 `json:"rva"`
	FrameOffsets              map[string]uint32 `json:"frame_offsets"`
	CompetitiveCounterMissing bool              `json:"competitive_counter_missing"`
}

var profiles = func() []profile {
	var p []profile
	if err := json.Unmarshal(profileJSON, &p); err != nil {
		panic(err)
	}
	return p
}()

type Candidate struct {
	PID  uint32
	Path string
}

func Discover() ([]Candidate, error) {
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(h)
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	var result []Candidate
	for err = windows.Process32First(h, &e); err == nil; err = windows.Process32Next(h, &e) {
		if !strings.EqualFold(windows.UTF16ToString(e.ExeFile[:]), "Client.exe") {
			continue
		}
		if len(result) >= 64 {
			return nil, errors.New("游戏进程过多，请先关闭多余测试端")
		}
		hp, x := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, e.ProcessID)
		if x != nil {
			continue
		}
		path, x := imagePath(hp)
		windows.CloseHandle(hp)
		if x == nil {
			result = append(result, Candidate{e.ProcessID, path})
		}
	}
	if err != windows.ERROR_NO_MORE_FILES {
		return nil, err
	}
	return result, nil
}

func imagePath(h windows.Handle) (string, error) {
	b := make([]uint16, 32768)
	n := uint32(len(b))
	if err := windows.QueryFullProcessImageName(h, 0, &b[0], &n); err != nil {
		return "", err
	}
	return windows.UTF16ToString(b[:n]), nil
}
func samePath(a, b string) bool {
	x, e := filepath.EvalSymlinks(a)
	if e != nil {
		return false
	}
	y, e := filepath.EvalSymlinks(b)
	return e == nil && strings.EqualFold(filepath.Clean(x), filepath.Clean(y))
}
func hashFile(p string) (string, error) {
	f, e := os.Open(p)
	if e != nil {
		return "", e
	}
	defer f.Close()
	s, e := f.Stat()
	if e != nil || !s.Mode().IsRegular() || s.Size() > 64<<20 {
		return "", errors.New("模块文件不符合大小限制")
	}
	h := sha256.New()
	_, e = io.Copy(h, io.LimitReader(f, 64<<20+1))
	return hex.EncodeToString(h.Sum(nil)), e
}

type module struct {
	base uintptr
	size uint32
	path string
}
type Reader struct {
	h           windows.Handle
	created     uint64
	client, pyd module
	profile     profile
	window      windows.Handle
}

func Attach(c Candidate) (*Reader, error) {
	// Never request VM_WRITE/VM_OPERATION, debug privilege, thread handles or
	// remote execution. All later reads use this creation-pinned handle.
	h, e := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.PROCESS_VM_READ|windows.SYNCHRONIZE, false, c.PID)
	if e != nil {
		return nil, fmt.Errorf("无法只读打开游戏，请让工具与游戏使用相同权限：%w", e)
	}
	r := &Reader{h: h}
	ok := false
	defer func() {
		if !ok {
			r.Close()
		}
	}()
	path, e := imagePath(h)
	if e != nil || !samePath(path, c.Path) || !strings.EqualFold(filepath.Base(path), "Client.exe") {
		return nil, errors.New("游戏进程已变化，请刷新列表")
	}
	if strings.HasPrefix(path, `\\`) {
		return nil, errors.New("请从本地磁盘运行客户端")
	}
	var ct, et, kt, ut windows.Filetime
	if e = windows.GetProcessTimes(h, &ct, &et, &kt, &ut); e != nil {
		return nil, e
	}
	r.created = filetime(ct)
	mods := make([]windows.Handle, 512)
	var needed uint32
	if e = windows.EnumProcessModulesEx(h, &mods[0], uint32(len(mods))*uint32(unsafe.Sizeof(mods[0])), &needed, windows.LIST_MODULES_ALL); e != nil {
		return nil, e
	}
	n := int(needed) / int(unsafe.Sizeof(mods[0]))
	if n > len(mods) {
		return nil, errors.New("模块数超出采集限制")
	}
	for _, m := range mods[:n] {
		b := make([]uint16, 32768)
		if windows.GetModuleFileNameEx(h, m, &b[0], uint32(len(b))) != nil {
			continue
		}
		p := windows.UTF16ToString(b)
		name := filepath.Base(p)
		if !strings.EqualFold(name, "Client.exe") && !strings.EqualFold(name, "qqtfeatures.pyd") {
			continue
		}
		var info windows.ModuleInfo
		if e = windows.GetModuleInformation(h, m, &info, uint32(unsafe.Sizeof(info))); e != nil {
			return nil, e
		}
		item := module{info.BaseOfDll, info.SizeOfImage, p}
		if strings.EqualFold(name, "Client.exe") {
			if r.client.base != 0 {
				return nil, errors.New("重复引擎模块")
			}
			r.client = item
		} else {
			if r.pyd.base != 0 {
				return nil, errors.New("重复功能模块")
			}
			r.pyd = item
		}
	}
	if r.client.base == 0 || r.pyd.base == 0 {
		return nil, errors.New("游戏功能模块尚未加载，请进入登录界面后重试")
	}
	if !samePath(r.client.path, path) || !samePath(r.pyd.path, filepath.Join(filepath.Dir(path), "qqtfeatures.pyd")) {
		return nil, errors.New("模块不在同一客户端目录")
	}
	engineSHA, e := hashFile(path)
	if e != nil {
		return nil, e
	}
	pydSHA, e := hashFile(r.pyd.path)
	if e != nil {
		return nil, e
	}
	found := false
	for _, p := range profiles {
		if p.Engine.SHA == engineSHA && p.Pyd.SHA == pydSHA {
			r.profile = p
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("当前版本未适配，未读取游戏数据。引擎 %s，功能模块 %s", engineSHA[:12], pydSHA[:12])
	}
	if r.client.size != r.profile.Engine.ImageSize || r.pyd.size != r.profile.Pyd.ImageSize || r.client.base != 0x400000 {
		return nil, errors.New("已加载模块布局不匹配")
	}
	for _, m := range []struct {
		mod module
		pin moduleIdentity
	}{{r.client, r.profile.Engine}, {r.pyd, r.profile.Pyd}} {
		if m.pin.HeaderBytes < 512 || m.pin.HeaderBytes > 4096 {
			return nil, errors.New("模块头长度不符合版本约束")
		}
		b, e := r.read(m.mod.base, m.pin.HeaderBytes)
		if e != nil {
			return nil, e
		}
		if !loadedHeaderMatches(b, m.mod.base, m.pin) {
			return nil, errors.New("已加载模块头与版本不匹配")
		}
	}
	r.window = findWindow(c.PID)
	ok = true
	return r, nil
}

// In these pinned PE32 images Windows changes only OptionalHeader.ImageBase
// in the loaded header. Require it to equal the actual module base, then
// normalize that field alone; all remaining header bytes must match exactly.
func loadedHeaderMatches(b []byte, base uintptr, p moduleIdentity) bool {
	if len(b) != p.HeaderBytes || p.ImageBaseOffset < 0 || p.ImageBaseOffset+4 > len(b) || uint64(base) > 0xffffffff {
		return false
	}
	if u32(b[p.ImageBaseOffset:]) != uint32(base) {
		return false
	}
	copyOf := append([]byte(nil), b...)
	binary.LittleEndian.PutUint32(copyOf[p.ImageBaseOffset:], p.PreferredBase)
	sum := sha256.Sum256(copyOf)
	return hex.EncodeToString(sum[:]) == p.HeaderSHA
}

func (r *Reader) Close() {
	if r != nil && r.h != 0 {
		windows.CloseHandle(r.h)
		r.h = 0
	}
}
func (r *Reader) Name() string { return r.profile.Name }
func (r *Reader) Identity() map[string]string {
	return map[string]string{"profile": r.profile.Name, "client_sha256": r.profile.Engine.SHA, "features_sha256": r.profile.Pyd.SHA}
}
func filetime(t windows.Filetime) uint64 { return uint64(t.HighDateTime)<<32 | uint64(t.LowDateTime) }
func processSeconds(h windows.Handle) (float64, error) {
	var c, e, k, u windows.Filetime
	err := windows.GetProcessTimes(h, &c, &e, &k, &u)
	return float64(filetime(k)+filetime(u)) / 1e7, err
}
func (r *Reader) read(at uintptr, n int) ([]byte, error) {
	if at < 0x10000 || n <= 0 || n > 4096 || uint64(at)+uint64(n) > 0x100000000 {
		return nil, errors.New("无效只读范围")
	}
	b := make([]byte, n)
	var got uintptr
	if e := windows.ReadProcessMemory(r.h, at, &b[0], uintptr(n), &got); e != nil {
		return nil, e
	}
	if got != uintptr(n) {
		return nil, io.ErrUnexpectedEOF
	}
	return b, nil
}
func (r *Reader) pydRead(key string, n int) ([]byte, error) {
	off, ok := r.profile.RVA[key]
	if !ok || uint64(off)+uint64(n) > uint64(r.pyd.size) {
		return nil, errors.New("未列入版本的读取")
	}
	return r.read(r.pyd.base+uintptr(off), n)
}
func u32(b []byte) uint32 { return binary.LittleEndian.Uint32(b) }
func u64(b []byte) uint64 { return binary.LittleEndian.Uint64(b) }
func (r *Reader) number(key string, n int) (uint64, error) {
	b, e := r.pydRead(key, n)
	if e != nil {
		return 0, e
	}
	if n == 4 {
		return uint64(u32(b)), nil
	}
	if n == 1 {
		return uint64(b[0]), nil
	}
	return u64(b), nil
}
func (r *Reader) numAt(at uintptr) (uint32, error) {
	b, e := r.read(at, 4)
	if e != nil {
		return 0, e
	}
	return u32(b), nil
}

func (r *Reader) actor(at uint32, scene uintptr) (*Actor, error) {
	if at < 0x10000 || at&3 != 0 {
		return nil, errors.New("角色地址无效")
	}
	table, e := r.numAt(uintptr(at))
	if e != nil {
		return nil, e
	}
	kind := ""
	switch table {
	case 0x7a1bcc:
		kind = "competitive-player"
	case 0x7a1e60:
		kind = "adventure-player"
	case 0x7a1d2c:
		kind = "competitive-boss"
	case 0x7a1f54:
		kind = "adventure-monster"
	default:
		return nil, nil
	}
	own, e := r.numAt(uintptr(at) + 0x3fc)
	if e != nil {
		return nil, e
	}
	if uintptr(own) != scene {
		return nil, errors.New("角色场景正在切换")
	}
	b, e := r.read(uintptr(at)+0x338, 8)
	if e != nil {
		return nil, e
	}
	x, y := math.Float32frombits(u32(b)), math.Float32frombits(u32(b[4:]))
	if math.IsNaN(float64(x)) || math.IsNaN(float64(y)) || math.Abs(float64(x)) > 8192 || math.Abs(float64(y)) > 8192 {
		return nil, errors.New("角色坐标无效")
	}
	return &Actor{kind, x, y}, nil
}

func (r *Reader) Read() (Sample, error) {
	started := time.Now()
	var s Sample
	if event, e := windows.WaitForSingleObject(r.h, 0); e != nil || event != uint32(windows.WAIT_TIMEOUT) {
		return s, errors.New("游戏已退出")
	}
	var ct, et, kt, ut windows.Filetime
	if e := windows.GetProcessTimes(r.h, &ct, &et, &kt, &ut); e != nil {
		return s, e
	}
	if filetime(ct) != r.created {
		return s, errors.New("进程身份变化")
	}
	s.ProcessCPUSeconds = float64(filetime(kt)+filetime(ut)) / 1e7
	s.CollectorCPUSeconds, _ = processSeconds(windows.CurrentProcess())
	var e error
	game, e := r.numAt(0x80724c)
	if e != nil {
		return s, e
	}
	gen, e := r.number("generation", 8)
	if e != nil {
		return s, e
	}
	s.Scene = gen
	owner, e := r.number("owner", 4)
	if e != nil {
		return s, e
	}
	cb, e := r.pydRead("counters", 64)
	if e != nil {
		return s, e
	}
	s.Counters.Layer = u64(cb)
	s.Counters.Extra = u64(cb[8:])
	s.Counters.Local = u64(cb[16:])
	s.Counters.World = u64(cb[24:])
	s.Counters.WorldMS = u64(cb[32:])
	s.Counters.Zero = u64(cb[40:])
	s.Counters.Fallback = u64(cb[48:])
	s.Counters.LocalMS = u64(cb[56:])
	for key, ptr := range map[string]*uint64{"hud_completed": &s.Counters.Completed, "hud_calls": &s.Counters.HUDCalls} {
		if *ptr, e = r.number(key, 8); e != nil {
			return s, e
		}
	}
	for key, ptr := range map[string]*uint32{"hud_value": &s.HUDFPS, "mode": &s.OperationMode} {
		v, er := r.number(key, 4)
		if er != nil {
			return s, er
		}
		*ptr = uint32(v)
	}
	v, e := r.number("enabled", 1)
	if e != nil {
		return s, e
	}
	s.OperationEnabled = v != 0
	for key, ptr := range map[string]*bool{"installed": &s.OperationHooksInstalled, "hud_installed": &s.HUDHookInstalled} {
		v, er := r.number(key, 1)
		if er != nil {
			return s, er
		}
		*ptr = v != 0
	}
	fo := r.profile.FrameOffsets
	before, e := r.pydRead("frame", int(fo["size"]))
	if e != nil {
		return s, e
	}
	f := func(name string) []byte { return before[fo[name]:] }
	freq := u64(f("frequency"))
	s.Frame = Frame{Enabled: f("enabled")[0] != 0, Trace: u32(f("trace")) != 0, Cap: u32(f("fps")), FollowDisplay: f("followDisplay")[0] != 0, DisplayNumerator: u32(f("displayRate")), DisplayDenominator: u32(f("displayRate")[4:]), Epoch: u64(f("statsStart")), Frames: u32(f("frames")), MinUS: u64(f("minInterval")), MaxUS: u64(f("maxInterval")), OperationPolicy: u32(f("operationPolicy"))}
	if freq > 0 {
		s.Frame.CallbackCostUS = float64(u64(f("operationCostTicks"))) * 1e6 / float64(freq)
	}
	// The first 208 bytes contain aggregate NPC stats, not actor identities.
	npc, e := r.pydRead("npc", 288)
	if e != nil {
		return s, e
	}
	sc := npc[208:]
	s.Counters.SchedulerCalls = u64(sc)
	s.Counters.SchedulerPassed = u64(sc[8:])
	s.Counters.SchedulerSkipped = u64(sc[16:])
	s.Counters.SchedulerNative = u64(sc[32:])
	s.SchedulerFPS = u32(sc[72:])
	s.Game = game != 0
	s.gameAddress = game
	s.OwnerMatches = game != 0 && uint32(owner) == game
	if game != 0 {
		g := uintptr(game)
		if game < 0x10000 || game&3 != 0 {
			return s, errors.New("场景地址无效")
		}
		if s.State, e = r.numAt(g + 8); e != nil {
			return s, e
		}
		if s.Map, e = r.numAt(g + 0x18); e != nil {
			return s, e
		}
		if s.Clock, e = r.numAt(g + 0x4b48); e != nil {
			return s, e
		}
		actor, e := r.numAt(g + 0x4b34)
		if e != nil {
			return s, e
		}
		s.actorAddress = actor
		host, e := r.numAt(g + 0x4b40)
		if e != nil {
			return s, e
		}
		s.Host = actor != 0 && actor == host
		if actor != 0 {
			s.Player, e = r.actor(actor, g+0x1310)
			if e != nil {
				return s, e
			}
		}
		if (s.State == 1 || s.State == 2) && s.OwnerMatches {
			bounds, e := r.read(g+0x264c, 8)
			if e != nil {
				return s, e
			}
			first, last := u32(bounds), u32(bounds[4:])
			if last < first || (last-first)%4 != 0 || last-first > 256*4 {
				return s, errors.New("场景对象列表正在切换")
			}
			if last > first {
				vec, e := r.read(uintptr(first), int(last-first))
				if e != nil {
					return s, e
				}
				for i := 0; i < len(vec) && len(s.Bosses) < 8; i += 4 {
					at := u32(vec[i:])
					if at == 0 || at == actor {
						continue
					}
					a, e := r.actor(at, g+0x1310)
					if e != nil {
						return s, e
					}
					if a != nil && (a.Kind == "competitive-boss" || a.Kind == "adventure-monster") {
						s.Bosses = append(s.Bosses, *a)
					}
				}
			}
		}
		actorAfter, e := r.numAt(g + 0x4b34)
		if e != nil || actorAfter != actor {
			return s, errors.New("角色正在切换")
		}
	}
	after, e := r.numAt(0x80724c)
	if e != nil || after != game {
		return s, errors.New("场景正在切换")
	}
	genAfter, e := r.number("generation", 8)
	if e != nil || genAfter != gen {
		return s, errors.New("场景代数正在切换")
	}
	frameAfter, e := r.pydRead("frame", int(fo["size"]))
	if e != nil {
		return s, e
	}
	if u64(frameAfter[fo["statsStart"]:]) != s.Frame.Epoch {
		s.Frame.Trace = false
	}
	s.Window = windowInfo(r.window)
	s.OwnCounterSupported = s.OperationHooksInstalled && s.Player != nil &&
		(s.Player.Kind == "adventure-player" || s.Player.Kind == "competitive-player" && !r.profile.CompetitiveCounterMissing)
	s.WorldCounterSupported = s.OwnCounterSupported && s.OperationEnabled && s.OperationMode != 0 && s.OwnerMatches
	s.PrivateBytes, s.WorkingSet = memoryUsage(r.h)
	s.ReadMS = float64(time.Since(started)) / float64(time.Millisecond)
	return s, nil
}

var winUser = windows.NewLazySystemDLL("user32.dll")
var enumWindows = winUser.NewProc("EnumWindows")
var windowPID = winUser.NewProc("GetWindowThreadProcessId")
var getRect = winUser.NewProc("GetClientRect")
var isVisible = winUser.NewProc("IsWindowVisible")
var isIconic = winUser.NewProc("IsIconic")
var foreground = winUser.NewProc("GetForegroundWindow")
var getMem = windows.NewLazySystemDLL("psapi.dll").NewProc("GetProcessMemoryInfo")

func findWindow(pid uint32) windows.Handle {
	var best windows.Handle
	var area int64
	cb := windows.NewCallback(func(h, p uintptr) uintptr {
		var id uint32
		windowPID.Call(h, uintptr(unsafe.Pointer(&id)))
		if id != pid {
			return 1
		}
		v, _, _ := isVisible.Call(h)
		if v == 0 {
			return 1
		}
		var r windows.Rect
		ok, _, _ := getRect.Call(h, uintptr(unsafe.Pointer(&r)))
		a := int64(r.Right) * int64(r.Bottom)
		if ok != 0 && a > area {
			area = a
			best = windows.Handle(h)
		}
		return 1
	})
	enumWindows.Call(cb, 0)
	return best
}
func windowInfo(h windows.Handle) Window {
	var out Window
	if h == 0 {
		return out
	}
	var rect windows.Rect
	if ok, _, _ := getRect.Call(uintptr(h), uintptr(unsafe.Pointer(&rect))); ok != 0 {
		out.Width = rect.Right
		out.Height = rect.Bottom
	}
	x, _, _ := isIconic.Call(uintptr(h))
	out.Minimized = x != 0
	fg, _, _ := foreground.Call()
	out.Foreground = fg == uintptr(h)
	return out
}

type memoryCounters struct {
	Size                                                                                                                      uint32
	PageFaults                                                                                                                uint32
	PeakWorkingSet, WorkingSet, QuotaPeakPaged, QuotaPaged, QuotaPeakNonPaged, QuotaNonPaged, Pagefile, PeakPagefile, Private uintptr
}

func memoryUsage(h windows.Handle) (uint64, uint64) {
	var m memoryCounters
	m.Size = uint32(unsafe.Sizeof(m))
	ok, _, _ := getMem.Call(uintptr(h), uintptr(unsafe.Pointer(&m)), uintptr(m.Size))
	if ok == 0 {
		return 0, 0
	}
	return uint64(m.Private), uint64(m.WorkingSet)
}
