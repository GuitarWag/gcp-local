package cloudrun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"time"
)

// runner owns the lifecycle of child processes spawned for cloudrun/functions
// resources and for per-attempt task attempts. The real Cloud Run runtime boots
// a container per revision; here we just exec a local binary on the first
// invoke, hand it a port, and proxy requests to it. The first invoke pays the
// cold-start cost; subsequent invokes reuse the cached handle. Task children
// are never cached: one subprocess per attempt, released when the attempt ends.
type runner struct {
	mu       sync.Mutex
	children map[string]*child
	tasks    map[string][]*taskChild
}

type child struct {
	cmd     *exec.Cmd
	port    int
	baseURL string
	done    chan struct{}
}

func newRunner() *runner {
	return &runner{
		children: make(map[string]*child),
		tasks:    make(map[string][]*taskChild),
	}
}

// startOrGet returns a running child for name, spawning one if needed.
// command[0] is the executable; command[1:] are its arguments. env is merged on
// top of the parent's environment, with PORT and K_SERVICE always set.
func (r *runner) startOrGet(ctx context.Context, name string, command []string, env map[string]string) (*child, error) {
	if len(command) == 0 {
		return nil, errors.New("command is empty")
	}

	r.mu.Lock()
	if c, ok := r.children[name]; ok {
		select {
		case <-c.done:
			// exited; fall through and respawn
			delete(r.children, name)
		default:
			r.mu.Unlock()
			return c, nil
		}
	}
	r.mu.Unlock()

	port, err := freeTCPPort()
	if err != nil {
		return nil, fmt.Errorf("allocate port: %w", err)
	}

	cmd := exec.Command(command[0], command[1:]...) // #nosec G204 -- command path comes from server config
	cmd.Env = append(os.Environ(),
		"PORT="+strconv.Itoa(port),
		"K_SERVICE="+lastSegment(name),
	)
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", command[0], err)
	}

	c := &child{
		cmd:     cmd,
		port:    port,
		baseURL: fmt.Sprintf("http://127.0.0.1:%d", port),
		done:    make(chan struct{}),
	}
	go func() {
		_ = cmd.Wait()
		close(c.done)
	}()

	if err := waitListening(ctx, c.port, 10*time.Second); err != nil {
		_ = cmd.Process.Kill()
		<-c.done
		return nil, fmt.Errorf("child %q did not bind port %d: %w", name, c.port, err)
	}

	r.mu.Lock()
	r.children[name] = c
	r.mu.Unlock()
	return c, nil
}

// stop terminates the child for name, if any, and every in-flight task
// child registered under that name. Safe to call when no child exists.
func (r *runner) stop(name string) {
	r.mu.Lock()
	c, ok := r.children[name]
	if ok {
		delete(r.children, name)
	}
	tasks := r.tasks[name]
	delete(r.tasks, name)
	r.mu.Unlock()
	if ok {
		killChild(c)
	}
	for _, t := range tasks {
		killTaskChild(t)
	}
}

// stopAll terminates every running child, for services/functions and for
// tasks in every execution.
func (r *runner) stopAll() {
	r.mu.Lock()
	all := r.children
	r.children = make(map[string]*child)
	tasks := r.tasks
	r.tasks = make(map[string][]*taskChild)
	r.mu.Unlock()
	for _, c := range all {
		killChild(c)
	}
	for _, taskList := range tasks {
		for _, t := range taskList {
			killTaskChild(t)
		}
	}
}

func killChild(c *child) {
	if c.cmd.Process == nil {
		return
	}
	_ = c.cmd.Process.Kill()
	select {
	case <-c.done:
	case <-time.After(2 * time.Second):
	}
}

func freeTCPPort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	addr, ok := l.Addr().(*net.TCPAddr)
	if !ok {
		_ = l.Close()
		return 0, fmt.Errorf("unexpected listener addr type %T", l.Addr())
	}
	port := addr.Port
	if err := l.Close(); err != nil {
		return 0, err
	}
	return port, nil
}

func waitListening(ctx context.Context, port int, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	addr := "127.0.0.1:" + strconv.Itoa(port)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", addr, 250*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
	return fmt.Errorf("timed out after %s", timeout)
}

func lastSegment(name string) string {
	for i := len(name) - 1; i >= 0; i-- {
		if name[i] == '/' {
			return name[i+1:]
		}
	}
	return name
}

// taskChild is one in-flight task attempt: a subprocess spawned for a single
// task run, distinct from the cached child reused by startOrGet.
type taskChild struct {
	name    string
	cmd     *exec.Cmd
	done    chan struct{}
	outcome TaskOutcome
}

// TaskOutcome captures how one task attempt ended. ExitCode is -1 when the
// child was terminated by a signal (Go's ProcessState convention); TermSignal
// carries the signal itself, and TimedOut is set when the per-attempt timeout
// killed the child rather than the child exiting on its own.
type TaskOutcome struct {
	ExitCode   int
	TermSignal os.Signal
	TimedOut   bool
}

// spawnTaskAttempt starts one subprocess for a single task attempt. PORT and
// K_SERVICE=jobID are always set (env cannot override them, same rule as
// startOrGet). The child is registered under taskName so stop and stopAll
// kill it. The child is not reused across retries; each attempt is a new one.
func (r *runner) SpawnTaskAttempt(taskName string, jobID string, command []string, env map[string]string) (*taskChild, error) {
	if len(command) == 0 {
		return nil, errors.New("command is empty")
	}

	port, err := freeTCPPort()
	if err != nil {
		return nil, fmt.Errorf("allocate port: %w", err)
	}

	cmd := exec.Command(command[0], command[1:]...) // #nosec G204 -- command path comes from the job record
	cmd.Env = append(os.Environ(),
		"PORT="+strconv.Itoa(port),
		"K_SERVICE="+jobID,
	)
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start task %q: %w", taskName, err)
	}

	t := &taskChild{
		name: taskName,
		cmd:  cmd,
		done: make(chan struct{}),
	}
	r.mu.Lock()
	r.tasks[taskName] = append(r.tasks[taskName], t)
	r.mu.Unlock()
	go func() {
		_ = cmd.Wait()
		t.outcome = taskOutcome(cmd)
		close(t.done)
	}()
	return t, nil
}

// waitTaskAttempt waits for the attempt to exit or for timeout to expire. On
// timeout the child is killed and the outcome reports TimedOut. The handle is
// released either way, so a completed or killed attempt is never reused.
func (r *runner) WaitTaskAttempt(t *taskChild, timeout time.Duration) TaskOutcome {
	select {
	case <-t.done:
		out := t.outcome
		r.releaseTaskChild(t)
		return out
	case <-time.After(timeout):
		select {
		case <-t.done:
			// exited between the timer firing and the kill; report the
			// natural outcome.
			out := t.outcome
			r.releaseTaskChild(t)
			return out
		default:
		}
		_ = t.cmd.Process.Kill()
		<-t.done
		r.releaseTaskChild(t)
		out := t.outcome
		out.TimedOut = true
		return out
	}
}

// StopTasks is the handle the delete handler calls: it kills every in-flight
// child for the named tasks, then releases them. Deleting a job or execution
// passes the task names of the affected executions. Regular service/function
// children with the same name are left running.
func (r *runner) StopTasks(taskNames ...string) {
	for _, name := range taskNames {
		r.mu.Lock()
		tasks := r.tasks[name]
		delete(r.tasks, name)
		r.mu.Unlock()
		for _, t := range tasks {
			killTaskChild(t)
		}
	}
}

func (r *runner) releaseTaskChild(t *taskChild) {
	r.mu.Lock()
	defer r.mu.Unlock()
	list := r.tasks[t.name]
	for i, x := range list {
		if x == t {
			list = append(list[:i], list[i+1:]...)
			if len(list) == 0 {
				delete(r.tasks, t.name)
			} else {
				r.tasks[t.name] = list
			}
			return
		}
	}
}

func killTaskChild(t *taskChild) {
	if t.cmd.Process == nil {
		return
	}
	_ = t.cmd.Process.Kill()
	select {
	case <-t.done:
	case <-time.After(2 * time.Second):
	}
}

func taskOutcome(cmd *exec.Cmd) TaskOutcome {
	out := TaskOutcome{}
	state := cmd.ProcessState
	if state == nil {
		return out
	}
	out.ExitCode = state.ExitCode()
	if ws, ok := state.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		out.TermSignal = ws.Signal()
	}
	return out
}
