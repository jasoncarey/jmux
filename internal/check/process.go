package check

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"
)

func execute(argv []string, limit time.Duration, log *os.File) (string, int) {
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(log, err)
		return "failed", 127
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGHUP, syscall.SIGTERM)
	defer signal.Stop(signals)
	supervisor := exec.Command(exe, append([]string{"__supervise"}, argv...)...)
	supervisor.Stdout, supervisor.Stderr = log, log
	supervisor.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	lifetime, err := supervisor.StdinPipe()
	if err != nil {
		fmt.Fprintln(log, err)
		return "failed", 127
	}
	defer lifetime.Close()
	if err := supervisor.Start(); err != nil {
		fmt.Fprintln(log, err)
		return "failed", 127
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
	lifetime.Close()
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
		io.Copy(io.Discard, os.Stdin)
		close(parentGone)
	}()
	done := make(chan int, 1)
	go func() { done <- waitCode(cmd) }()
	select {
	case code := <-done:
		return code
	case <-parentGone:
		group := -cmd.Process.Pid
		syscall.Kill(group, syscall.SIGTERM)
		time.Sleep(300 * time.Millisecond)
		syscall.Kill(group, syscall.SIGKILL)
		return <-done
	}
}

func waitCode(cmd *exec.Cmd) int {
	cmd.Wait()
	if code := cmd.ProcessState.ExitCode(); code >= 0 {
		return code
	}
	return 128 + int(cmd.ProcessState.Sys().(syscall.WaitStatus).Signal())
}
