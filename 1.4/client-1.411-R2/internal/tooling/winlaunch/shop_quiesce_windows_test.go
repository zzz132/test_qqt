package winlaunch

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

func TestShopQuiesceChild(t *testing.T) {
	if os.Getenv("QQT_SHOP_QUIESCE_CHILD") != "1" {
		return
	}
	for {
		fmt.Println("tick")
		time.Sleep(5 * time.Millisecond)
	}
}

func TestShopQuiesceOwnedProcessAndConfirmedExit(t *testing.T) {
	for _, terminate := range []bool{false, true} {
		t.Run(fmt.Sprint(terminate), func(t *testing.T) {
			command := exec.Command(os.Args[0], "-test.run=^TestShopQuiesceChild$")
			command.Env = append(os.Environ(), "QQT_SHOP_QUIESCE_CHILD=1")
			stdout, err := command.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err = command.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = command.Process.Kill(); _ = command.Wait() }()
			ticks := make(chan struct{}, 100)
			go func() {
				scanner := bufio.NewScanner(stdout)
				for scanner.Scan() {
					if scanner.Text() == "tick" {
						select {
						case ticks <- struct{}{}:
						default:
						}
					}
				}
			}()
			select {
			case <-ticks:
			case <-time.After(5 * time.Second):
				t.Fatal("owned child did not start")
			}
			process, err := syscall.OpenProcess(attachedProcessAccess|0x0001, false, uint32(command.Process.Pid))
			if err != nil {
				t.Fatal(err)
			}
			defer syscall.CloseHandle(process)
			resume, err := suspendShopClientThreads(uint32(command.Process.Pid))
			if err != nil {
				t.Fatal(err)
			}
			defer resume()
			// Drain output already in the pipe when the last child thread stopped.
			time.Sleep(20 * time.Millisecond)
			for len(ticks) > 0 {
				<-ticks
			}
			select {
			case <-ticks:
				t.Fatal("child ran while all its threads were quiescent")
			case <-time.After(40 * time.Millisecond):
			}
			if terminate {
				if err = terminateShopStartup(process); err != nil {
					t.Fatal(err)
				}
				status, _, _ := procWaitForSingle.Call(uintptr(process), 0)
				if status != waitObject0 {
					t.Fatal("exit not confirmed")
				}
				return
			}
			if err = resume(); err != nil {
				t.Fatal(err)
			}
			select {
			case <-ticks:
			case <-time.After(3 * time.Second):
				t.Fatal("child did not resume")
			}
		})
	}
}
