// qqt-launcher-ctl is the native controller used by the WPF launchers.
// It deliberately has no UI dependencies so process supervision remains
// testable and reliable even if the shell is closed or restarted.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"qqtang/internal/clientadmission"
	"qqtang/internal/inspectionreport"
	"qqtang/internal/launcherapp"
	"qqtang/internal/server/configupgrade"
	"qqtang/internal/server/networksetup"
)

type response struct {
	OK             bool                    `json:"ok"`
	Message        string                  `json:"message,omitempty"`
	Status         launcherapp.Status      `json:"status"`
	IPCandidates   []string                `json:"ip_candidates,omitempty"`
	DiagnosticPath string                  `json:"diagnostic_path,omitempty"`
	Admission      *clientadmission.Report `json:"admission,omitempty"`
}

func main() {
	root := flag.String("root", "", "QQTang-Local root")
	action := flag.String("action", "status", "status, start-server, stop-server, start-client, stop-clients, register-account, or save-gm")
	mode := flag.String("mode", "", "local, lan-host, or remote-host")
	serverIP := flag.String("server-ip", "", "published server IPv4 address or DNS name")
	clientIP := flag.String("client-ip", "", "client target IPv4 address or DNS name")
	activityURL := flag.String("activity-content-url", "", "public read-only activity content base URL")
	maximumFPS := flag.Int("max-fps", 128, "client display frame-rate limit: 64, 128, 256, or 512")
	showFPS := flag.Bool("show-fps", false, "show the client's FPS counter")
	loginUIN := flag.Uint64("login-uin", 0, "account UIN for direct single-lobby login")
	nativeLogin := flag.Bool("native-login", false, "use the integrated client login page and enter the only lobby")
	gmRemote := flag.Bool("gm-remote", false, "allow remote GM access")
	username := flag.String("username", "", "GM username")
	registerUIN := flag.Uint64("register-uin", 0, "account UIN to register")
	nickname := flag.String("nickname", "", "account nickname")
	gender := flag.Int("gender", 0, "account gender: 0 female, 1 male")
	passwordStdin := flag.Bool("password-stdin", false, "read a password from stdin")
	admissionPID := flag.Int("admission-pid", 0, "owned game instance for the local runtime policy")
	admissionCreated := flag.Uint64("admission-created", 0, "exact Windows game creation identity")
	admissionReady := flag.String("admission-ready", "", "local admission readiness record")
	startupProgress := flag.Bool("startup-progress", false, "emit structured startup progress on stderr")
	startupCancel := flag.String("startup-cancel", "", "UI cancellation marker")
	startupReady := flag.String("startup-ready", "", "UI process ownership handshake")
	flag.Parse()
	if *action == "upgrade-minimum-victory-config" {
		receipt, upgradeErr := configupgrade.EnableMinimumVictory(*root)
		if upgradeErr != nil {
			_ = json.NewEncoder(os.Stderr).Encode(struct {
				configupgrade.Receipt
				Error string `json:"error"`
			}{receipt, upgradeErr.Error()})
			os.Exit(1)
		}
		_ = json.NewEncoder(os.Stdout).Encode(receipt)
		return
	}
	if *action == "inspect-client-admission" || *action == "probe-client-admission" {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		var r clientadmission.Report
		if *action == "inspect-client-admission" && *admissionPID == 0 && *admissionCreated == 0 {
			// A default diagnostic is self-only, never a session-wide scan.
			r = clientadmission.NewScanner().Scan(ctx)
		} else if *admissionPID <= 0 || *admissionCreated == 0 {
			r = clientadmission.Report{Verdict: clientadmission.Incomplete, Reason: "owned_process_scope_required"}
		} else {
			selectedRoot := *root
			if selectedRoot == "" {
				var err error
				selectedRoot, err = launcherapp.LocateRoot()
				if err != nil {
					fatal("", err)
				}
			}
			manager, err := launcherapp.New(selectedRoot)
			if err != nil {
				fatal(selectedRoot, err)
			}
			r = manager.InspectClientAdmission(ctx, *admissionPID, *admissionCreated)
		}
		if *action == "probe-client-admission" {
			if r.Verdict == clientadmission.Denied {
				os.Exit(3)
			}
			if !r.Allowed() {
				os.Exit(4)
			}
			return
		}
		emit(response{OK: true, Admission: &r})
		return
	}

	if *root == "" {
		located, err := launcherapp.LocateRoot()
		if err != nil {
			fatal("", err)
		}
		*root = located
	}
	if *action == "flush-inspection-reports" {
		// Diagnostic-only action: it never exposes the queue, never blocks the
		// check path and always exits 0 so a failed upload cannot affect play.
		ctx, cancel := context.WithTimeout(context.Background(), inspectionreport.FlushTimeout)
		defer cancel()
		sent, flushErr := inspectionreport.Flush(ctx, *root)
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": flushErr == nil, "sent": sent})
		return
	}
	manager, err := launcherapp.New(*root)
	if err != nil {
		fatal(*root, err)
	}

	var status launcherapp.Status
	var message string
	switch *action {
	case "watch-client-admission":
		err = manager.WatchClientAdmission(*admissionPID, *admissionCreated, *admissionReady)
		if err != nil {
			manager.RecordDiagnostic("运行环境检查进程退出：%v", err)
			fatal(*root, err)
		}
		return
	case "status":
		status = manager.Status()
	case "start-server":
		settings, loadErr := manager.LoadSettings()
		if loadErr != nil {
			settings = networksetup.Default()
		}
		flag.Visit(func(f *flag.Flag) {
			if f.Name == "activity-content-url" {
				settings.ActivityContentURL = *activityURL
			}
		})
		if *mode != "" {
			settings.Mode = networksetup.Mode(*mode)
		}
		if *serverIP != "" {
			settings.ServerIP = strings.TrimSpace(*serverIP)
		}
		if *clientIP != "" {
			settings.ClientServerIP = strings.TrimSpace(*clientIP)
		} else {
			settings.ClientServerIP = settings.ServerIP
		}
		settings.GMRemote = *gmRemote
		status, err = manager.StartServer(settings)
		message = "服务端已启动"
	case "stop-server":
		status, err = manager.StopServer()
		message = "服务端已停止"
	case "start-client":
		ctx, cancel := context.WithTimeout(context.Background(), launcherapp.ClientStartupTimeout)
		defer cancel()
		if *startupReady != "" {
			deadline := time.Now().Add(10 * time.Second)
			for {
				if _, e := os.Stat(*startupReady); e == nil {
					break
				}
				if time.Now().After(deadline) {
					fatal(*root, fmt.Errorf("启动窗口未能接管本次进程，请重试"))
				}
				time.Sleep(50 * time.Millisecond)
			}
		}
		if *startupCancel != "" {
			go func() {
				ticker := time.NewTicker(100 * time.Millisecond)
				defer ticker.Stop()
				for {
					select {
					case <-ctx.Done():
						return
					case <-ticker.C:
						if _, e := os.Stat(*startupCancel); e == nil {
							cancel()
							return
						}
					}
				}
			}()
		}
		manager.ConfigureStartup(ctx, func(p launcherapp.StartupProgress) {
			if *startupProgress {
				b, _ := json.Marshal(p)
				fmt.Fprintln(os.Stderr, "QQT_STARTUP_PROGRESS "+string(b))
			}
		})
		settings, loadErr := manager.LoadSettings()
		if loadErr != nil {
			err = fmt.Errorf("读取客户端服务器配置：%w", loadErr)
			break
		}
		target := strings.TrimSpace(settings.ClientServerIP)
		if target == "" {
			target = strings.TrimSpace(settings.ServerIP)
		}
		if target == "" {
			err = fmt.Errorf("configs/network.json 未配置 client_server_ip 或 server_ip")
			break
		}
		if *loginUIN != 0 {
			if *loginUIN < 10001 || *loginUIN > 4294967295 || !*passwordStdin {
				err = fmt.Errorf("直接登录需要有效的 -login-uin 和 -password-stdin")
				break
			}
			password, readErr := io.ReadAll(io.LimitReader(os.Stdin, 128))
			if readErr != nil {
				err = fmt.Errorf("读取登录密码：%w", readErr)
				break
			}
			password = bytes.TrimRight(password, "\r\n")
			status, err = manager.StartAuthenticatedClient(target, *maximumFPS, *showFPS, uint32(*loginUIN), password)
			clear(password)
			message = "已登录并进入游戏大厅"
		} else {
			if *passwordStdin {
				err = fmt.Errorf("-password-stdin requires -login-uin for start-client")
				break
			}
			if *nativeLogin {
				status, err = manager.StartNativeClient(target)
			} else {
				status, err = manager.StartClient(target, *maximumFPS, *showFPS)
			}
			message = "客户端已启动"
		}
	case "stop-clients":
		status, err = manager.StopClients()
		message = "客户端已全部停止"
	case "register-account":
		settings, loadErr := manager.LoadSettings()
		if loadErr != nil {
			err = fmt.Errorf("读取客户端服务器配置：%w", loadErr)
			break
		}
		target := strings.TrimSpace(settings.ClientServerIP)
		if target == "" {
			target = strings.TrimSpace(settings.ServerIP)
		}
		if target == "" || *registerUIN == 0 || *registerUIN > 4294967295 || *gender < 0 || *gender > 1 || strings.TrimSpace(*nickname) == "" {
			err = fmt.Errorf("注册账号、昵称、性别或服务器地址无效")
			break
		}
		if !*passwordStdin {
			err = fmt.Errorf("register-account requires -password-stdin")
			break
		}
		password, readErr := io.ReadAll(io.LimitReader(os.Stdin, 128))
		if readErr != nil {
			err = fmt.Errorf("读取注册密码：%w", readErr)
			break
		}
		status, message, err = manager.RegisterAccountWithMessage(target, uint32(*registerUIN), strings.TrimSpace(*nickname), byte(*gender), strings.TrimRight(string(password), "\r\n"))
	case "save-gm":
		if !*passwordStdin {
			err = fmt.Errorf("save-gm requires -password-stdin")
			break
		}
		password, readErr := io.ReadAll(io.LimitReader(os.Stdin, 1024))
		if readErr != nil {
			err = fmt.Errorf("读取 GM 密码：%w", readErr)
			break
		}
		err = manager.SaveGMCredentials(*username, strings.TrimRight(string(password), "\r\n"))
		status = manager.Status()
		message = "远程 GM 密码已保存"
	default:
		err = fmt.Errorf("unknown action %q", *action)
	}
	if err != nil {
		manager.RecordDiagnostic("控制器 action=%s 失败：%v", *action, err)
		fatal(*root, err)
	}
	if *action == "start-client" {
		// A successful start is the only place a previous failure report is
		// retried; the hidden uploader does not delay or alter this result.
		manager.RetryPendingInspectionReports()
	}
	emit(response{
		OK:             true,
		Message:        message,
		Status:         status,
		IPCandidates:   networksetup.PrivateIPv4Candidates(),
		DiagnosticPath: manager.DiagnosticPath(),
	})
}

func fatal(root string, err error) {
	diagnostic := ""
	if root != "" {
		diagnostic = root + "\\runtime\\logs\\launcher-ui.log"
	}
	emit(response{OK: false, Message: err.Error(), DiagnosticPath: diagnostic})
	os.Exit(1)
}

func emit(value response) {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(value)
}
