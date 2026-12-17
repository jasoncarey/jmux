package check

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"github.com/jasoncarey/jmux/internal/cleanup"
)

func execute(argv []string, limit time.Duration, log *os.File) (string, int) {
	failed := func(err error) (string, int) {
		if _, writeErr := fmt.Fprintln(log, err); writeErr != nil {
			fmt.Fprintln(os.Stderr, "jmux:", err, "writing check log:", writeErr)
		}
		return "failed", 127
	}
	exe, err := os.Executable()
	if err != nil {
		return failed(err)
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGHUP, syscall.SIGTERM)
	defer signal.Stop(signals)
	supervisor := exec.Command(exe, append([]string{"__supervise"}, argv...)...)
	supervisor.Stdout, supervisor.Stderr = log, log
	supervisor.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	lifetime, err := supervisor.StdinPipe()
	if err != nil {
		return failed(err)
	}
	if err := supervisor.Start(); err != nil {
		return failed(err)
	}
	done := make(chan int, 1)
	go func() { done <- waitCode(supervisor) }()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	state, code := "timeout", 124
	select {
	case status := <-done:
		if status == 0 {
			return "exit 0", 0
		}
		return "failed", status
	case <-signals:
		state, code = "interrupted", 130
	case <-timer.C:
	}
	cleanup.Close(lifetime)
	<-done
	return state, code
}

func Supervise(argv []string) int {
	if len(argv) == 0 {
		return 2
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 127
	}
	parentGone := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		close(parentGone)
	}()
	done := make(chan int, 1)
	go func() { done <- waitCode(cmd) }()
	select {
	case code := <-done:
		return code
	case <-parentGone:
		group := -cmd.Process.Pid
		signalGroup(group, syscall.SIGTERM)
		time.Sleep(300 * time.Millisecond)
		signalGroup(group, syscall.SIGKILL)
		return <-done
	}
}

func signalGroup(group int, sig syscall.Signal) {
	if err := syscall.Kill(group, sig); err != nil && err != syscall.ESRCH {
		fmt.Fprintln(os.Stderr, "jmux: signaling check:", err)
	}
}

func waitCode(cmd *exec.Cmd) int {
	err := cmd.Wait()
	if err == nil {
		return 0
	}
	exit, ok := err.(*exec.ExitError)
	if !ok {
		fmt.Fprintln(os.Stderr, "jmux: waiting for check:", err)
		return 127
	}
	if code := exit.ExitCode(); code >= 0 {
		return code
	}
	return 128 + int(exit.Sys().(syscall.WaitStatus).Signal())
}
