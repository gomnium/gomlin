// Package winprocess runs Windows commands and their descendants in one job.
package winprocess

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

type Process struct {
	process   *os.Process
	job       windows.Handle
	closeOnce sync.Once
	closeErr  error
}

// Kill closes the only handle to the job. Windows also closes this handle
// automatically if the Gomlin host exits before it can cancel the command.
func (p *Process) Kill() error {
	p.closeOnce.Do(func() { p.closeErr = windows.CloseHandle(p.job) })
	return p.closeErr
}

func (p *Process) Close() error { return p.Kill() }

// Wait reports the root command's exit status and terminates any remaining children.
func (p *Process) Wait() error {
	defer p.Kill()
	state, err := p.process.Wait()
	if err == nil && !state.Success() {
		return &exec.ExitError{ProcessState: state}
	}
	return err
}

// Start takes Path, Args, Dir and Env from cmd. Standard streams are explicit
// file handles; nil streams use NUL. The caller owns cancellation and calls Wait once.
func Start(cmd *exec.Cmd, stdin, stdout, stderr *os.File) (*Process, error) {
	if cmd.Err != nil {
		return nil, cmd.Err
	}
	path := cmd.Path
	if !filepath.IsAbs(path) {
		// Resolve explicit relative executables against the child's directory.
		var err error
		path, err = filepath.Abs(filepath.Join(cmd.Dir, path))
		if err != nil {
			return nil, err
		}
	}
	if filepath.Ext(path) == "" {
		resolved, err := exec.LookPath(path)
		if err != nil {
			return nil, err
		}
		path = resolved
	}
	app, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	commandLine := windows.ComposeCommandLine(cmd.Args)
	if cmd.SysProcAttr != nil && cmd.SysProcAttr.CmdLine != "" {
		commandLine = cmd.SysProcAttr.CmdLine
	}
	args, err := windows.UTF16PtrFromString(commandLine)
	if err != nil {
		return nil, err
	}
	var dir *uint16
	if cmd.Dir != "" {
		dir, err = windows.UTF16PtrFromString(cmd.Dir)
		if err != nil {
			return nil, err
		}
	}
	env, err := environmentBlock(cmd.Environ())
	if err != nil {
		return nil, err
	}

	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("create process job: %w", err)
	}
	p := &Process{job: job}
	started := false
	defer func() {
		if !started {
			_ = p.Kill()
		}
	}()
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return nil, fmt.Errorf("set process job limits: %w", err)
	}

	attrs, err := windows.NewProcThreadAttributeList(2)
	if err != nil {
		return nil, err
	}
	defer attrs.Delete()
	// PROC_THREAD_ATTRIBUTE_JOB_LIST (WinBase.h). Set the job at creation
	// time so even a command that immediately spawns a tool cannot escape.
	const jobList = 0x0002000D
	if err := attrs.Update(jobList, unsafe.Pointer(&job), unsafe.Sizeof(job)); err != nil {
		return nil, fmt.Errorf("set process job list: %w", err)
	}

	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	defer null.Close()
	var handles [3]windows.Handle
	for i, file := range []*os.File{stdin, stdout, stderr} {
		if file == nil {
			file = null
		}
		if err := windows.DuplicateHandle(windows.CurrentProcess(), windows.Handle(file.Fd()), windows.CurrentProcess(), &handles[i], 0, true, windows.DUPLICATE_SAME_ACCESS); err != nil {
			return nil, err
		}
		runtime.KeepAlive(file)
		defer windows.CloseHandle(handles[i])
	}
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, unsafe.Pointer(&handles[0]), unsafe.Sizeof(handles)); err != nil {
		return nil, err
	}
	si := windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = windows.STARTF_USESTDHANDLES
	si.StdInput, si.StdOutput, si.StdErr = handles[0], handles[1], handles[2]
	var info windows.ProcessInformation
	err = windows.CreateProcess(app, args, nil, nil, true, windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_UNICODE_ENVIRONMENT, &env[0], dir, &si.StartupInfo, &info)
	if err != nil {
		return nil, &os.PathError{Op: "start", Path: path, Err: err}
	}
	defer windows.CloseHandle(info.Thread)
	defer windows.CloseHandle(info.Process)
	// Keep the kernel process handle open until FindProcess has acquired its
	// own reference; even an already-exited command retains this process ID.
	p.process, err = os.FindProcess(int(info.ProcessId))
	if err != nil {
		return nil, err
	}
	started = true
	return p, nil
}

func environmentBlock(env []string) ([]uint16, error) {
	// Windows sorts environment names case-insensitively. A per-drive
	// current directory has a name such as "=C:".
	name := func(entry string) string {
		key, _, _ := strings.Cut(strings.TrimPrefix(entry, "="), "=")
		if strings.HasPrefix(entry, "=") {
			key = "=" + key
		}
		return strings.ToUpper(key)
	}
	sort.Slice(env, func(i, j int) bool { return name(env[i]) < name(env[j]) })
	var block []uint16
	for _, entry := range env {
		value, err := windows.UTF16FromString(entry)
		if err != nil {
			return nil, err
		}
		block = append(block, value...)
	}
	if len(block) == 0 {
		block = append(block, 0)
	}
	return append(block, 0), nil
}
