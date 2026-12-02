package acp

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	supervisorArg = "--gomlin-acp-stdio-supervisor"
	reaperArg     = "--gomlin-acp-stdio-reaper"
)

// The executable that imports acp also hosts the private process entry points.
func init() {
	if len(os.Args) >= 4 {
		switch os.Args[1] {
		case reaperArg:
			os.Exit(reapSupervisor(os.Args[2:]))
		case supervisorArg:
			os.Exit(superviseAdapter(os.Args[2], os.Args[3:]))
		}
	}
}

func startAdapter(ctx context.Context, argv, env []string, cwd string, stdin, stdout *os.File) (func() error, *os.File, error) {
	adapter := exec.Command(argv[0], argv[1:]...)
	if adapter.Err != nil {
		return nil, nil, adapter.Err
	}
	watch, lifetime, err := os.Pipe()
	if err != nil {
		return nil, nil, err
	}
	defer watch.Close()
	started, report, err := os.Pipe()
	if err != nil {
		lifetime.Close()
		return nil, nil, err
	}
	defer report.Close()

	args := append([]string{reaperArg, adapter.Path}, adapter.Args...)
	cmd := exec.Command("/proc/self/exe", args...)
	cmd.Dir = cwd
	cmd.Stdin, cmd.Stdout = stdin, stdout
	cmd.Env = append([]string{}, env...)
	cmd.ExtraFiles = []*os.File{watch, report}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		lifetime.Close()
		started.Close()
		return nil, nil, err
	}
	_ = report.Close()
	wait := func() error {
		err := cmd.Wait()
		// If the reaper died first, closing this pipe wakes the supervisor.
		// It holds the reporting pipe until all adapter children are gone.
		_ = lifetime.Close()
		_, _ = io.Copy(io.Discard, started)
		_ = started.Close()
		return err
	}
	interrupted := make(chan struct{})
	unwatch := context.AfterFunc(ctx, func() {
		_ = started.SetReadDeadline(time.Now())
		close(interrupted)
	})
	var status [4]byte
	_, err = io.ReadFull(started, status[:])
	if !unwatch() {
		<-interrupted
	}
	_ = started.SetReadDeadline(time.Time{})
	if ctx.Err() != nil {
		err = context.Cause(ctx)
	} else if code := binary.LittleEndian.Uint32(status[:]); err == nil && code != 0 {
		err = syscall.Errno(code)
	}
	if err != nil {
		lifetime.Close()
		_ = wait()
		return nil, nil, err
	}
	return wait, lifetime, nil
}

func processPipes() (watch, report *os.File, ok bool) {
	const watchFD, reportFD = 3, 4
	syscall.CloseOnExec(watchFD)
	syscall.CloseOnExec(reportFD)
	watch = os.NewFile(watchFD, "ACP host lifetime")
	report = os.NewFile(reportFD, "ACP supervisor report")
	for _, pipe := range []*os.File{watch, report} {
		info, err := pipe.Stat()
		if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
			return nil, nil, false
		}
	}
	return watch, report, true
}

func becomeSubreaper() error {
	const setChildSubreaper = 36 // Linux PR_SET_CHILD_SUBREAPER
	_, _, err := syscall.Syscall6(syscall.SYS_PRCTL, setChildSubreaper, 1, 0, 0, 0, 0)
	if err != 0 {
		return err
	}
	return nil
}

// Keep fallback adoption local to this runtime. If the supervisor exits
// abruptly, its adapter and adopted tools become children of this reaper.
func reapSupervisor(args []string) int {
	watch, report, ok := processPipes()
	if !ok {
		return 1
	}
	cmd := exec.Command("/proc/self/exe", append([]string{supervisorArg}, args...)...)
	cmd.Stdin, cmd.Stdout = os.Stdin, os.Stdout
	cmd.ExtraFiles = []*os.File{watch, report}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	err := becomeSubreaper()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		reportStartup(report, err)
		return 1
	}
	_ = watch.Close()
	_ = report.Close()
	_ = os.Stdin.Close()
	_ = os.Stdout.Close()
	_ = cmd.Wait()
	reapAdapterDescendants()
	return processExitCode(cmd)
}

func superviseAdapter(path string, args []string) int {
	watch, report, ok := processPipes()
	if !ok {
		return 1
	}
	defer report.Close()

	// Adopt orphaned tool processes during the session and after host exit.
	childExited := make(chan os.Signal, 1)
	signal.Notify(childExited, syscall.SIGCHLD)
	defer signal.Stop(childExited)
	cmd := &exec.Cmd{
		Path: path, Args: args,
		Stdin: os.Stdin, Stdout: os.Stdout,
		SysProcAttr: &syscall.SysProcAttr{Setpgid: true},
	}
	err := becomeSubreaper()
	if err == nil {
		err = cmd.Start()
	}
	_ = os.Stdin.Close()
	_ = os.Stdout.Close()

	reportStartup(report, err)
	if err != nil {
		return 1
	}

	adapterPID := cmd.Process.Pid
	stopAdapter := sync.OnceFunc(func() {
		_ = syscall.Kill(-adapterPID, syscall.SIGKILL)
		// The adapter may have moved to another process group.
		_ = cmd.Process.Kill()
	})
	go func() {
		_, _ = io.Copy(io.Discard, watch)
		stopAdapter()
	}()

	// Keep the adapter PID reserved until group termination. Reaping it
	// first could let another process group acquire that numeric ID.
	adapterExited := make(chan struct{})
	go func() {
		waitForAdapterExit(adapterPID)
		close(adapterExited)
	}()
	parent := strconv.Itoa(os.Getpid())
wait:
	for {
		select {
		case <-adapterExited:
			break wait
		case <-childExited:
			// Reap orphaned tools without consuming the adapter exit status.
			forEachChild(parent, func(pid int) {
				if pid == adapterPID {
					return
				}
				for {
					_, err := syscall.Wait4(pid, nil, syscall.WNOHANG, nil)
					if err != syscall.EINTR {
						return
					}
				}
			})
		}
	}
	stopAdapter()
	_ = cmd.Wait()
	reapAdapterDescendants()
	return processExitCode(cmd)
}

func reportStartup(report *os.File, err error) {
	var status [4]byte
	if err != nil {
		var errno syscall.Errno
		if !errors.As(err, &errno) {
			errno = syscall.EIO
		}
		binary.LittleEndian.PutUint32(status[:], uint32(errno))
	}
	_, _ = report.Write(status[:])
}

func processExitCode(cmd *exec.Cmd) int {
	statusValue := cmd.ProcessState.Sys().(syscall.WaitStatus)
	if statusValue.Signaled() {
		return 128 + int(statusValue.Signal())
	}
	return statusValue.ExitStatus()
}

func reapAdapterDescendants() {
	parent := strconv.Itoa(os.Getpid())
	for {
		pid, err := syscall.Wait4(-1, nil, syscall.WNOHANG, nil)
		if err == syscall.ECHILD {
			return
		}
		if pid > 0 || err == syscall.EINTR {
			continue
		}
		// Only this supervisor reaps its children. A verified child PID
		// stays reserved through Kill. Exiting children can expose another
		// generation of adopted processes, which the next pass will find.
		forEachChild(parent, func(pid int) { _ = syscall.Kill(pid, syscall.SIGKILL) })
		time.Sleep(5 * time.Millisecond)
	}
}

func forEachChild(parent string, visit func(pid int)) {
	entries, _ := os.ReadDir("/proc")
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		stat, err := os.ReadFile("/proc/" + entry.Name() + "/stat")
		if err != nil {
			continue
		}
		// The process name can contain spaces and parentheses. After its
		// closing delimiter, stat begins with the state and parent PID.
		fields := string(stat)
		end := strings.LastIndex(fields, ") ")
		if end < 0 {
			continue
		}
		_, rest, _ := strings.Cut(fields[end+2:], " ")
		ppid, _, _ := strings.Cut(rest, " ")
		if ppid == parent {
			visit(pid)
		}
	}
}

func waitForAdapterExit(pid int) {
	const waitPID = 1 // Linux P_PID
	// Linux siginfo_t is 128 bytes. The status itself is collected by Wait.
	var info [16]uint64
	for {
		_, _, err := syscall.Syscall6(syscall.SYS_WAITID, waitPID, uintptr(pid),
			uintptr(unsafe.Pointer(&info)), syscall.WEXITED|syscall.WNOWAIT, 0, 0)
		if err != syscall.EINTR {
			return
		}
	}
}
