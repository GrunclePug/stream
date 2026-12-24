//go:build headless

package itest

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// settle is how long the tests wait for river and swm to reach a state.
const settle = 10 * time.Second

// session is a headless river with swm running in it, in a private runtime
// directory so nothing reaches the desktop the tests run on.
type session struct {
	t       *testing.T
	bin     string   // holds the swm and streamctl built for the test
	env     []string // for every process started in the session
	cfg     string   // swm's config file
	logs    []string // log files, printed when the test fails
	swm     *process // the running swm
	display string   // WAYLAND_DISPLAY
	runtime string   // XDG_RUNTIME_DIR
	shots   int
}

// process is a program start runs.
type process struct {
	cmd  *exec.Cmd
	done chan struct{} // closed once it has exited
}

// startSession is startSessionOn with one output.
func startSession(t *testing.T, cfg string) *session {
	t.Helper()
	return startSessionOn(t, cfg, 1)
}

// startSessionOn builds swm and streamctl, starts headless river with the
// given number of outputs and swm in it with config cfg, and waits until swm
// is running. It skips the test when river or grim isn't installed.
// Everything it starts is stopped by PID when the test ends.
func startSessionOn(t *testing.T, cfg string, outputs int) *session {
	t.Helper()
	for _, prog := range []string{"river", "grim"} {
		if _, err := exec.LookPath(prog); err != nil {
			t.Skipf("%s is not installed", prog)
		}
	}

	// A short directory of its own: Wayland socket paths are capped at 108
	// bytes, and t.TempDir's names are long, as a TMPDIR can be.
	base := os.TempDir()
	if len(base) > 60 {
		base = "/tmp"
	}
	rt, err := os.MkdirTemp(base, "swm-it-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(rt) })

	tmp := t.TempDir()
	s := &session{t: t, bin: filepath.Join(tmp, "bin"), runtime: rt, cfg: filepath.Join(tmp, "config")}
	if err := os.WriteFile(s.cfg, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	// Nothing started here may reach the desktop the tests run on.
	host := scrubEnv(os.Environ(), "XDG_RUNTIME_DIR", "WAYLAND_DISPLAY", "WAYLAND_SOCKET",
		"DISPLAY", "DBUS_SESSION_BUS_ADDRESS")
	s.build(host, "swm", "streamctl")

	s.env = append(scrubEnv(host, "XDG_CONFIG_HOME"),
		"XDG_RUNTIME_DIR="+rt,
		"XDG_CONFIG_HOME="+filepath.Join(tmp, "config-home"),
		"WLR_BACKENDS=headless",
		fmt.Sprintf("WLR_HEADLESS_OUTPUTS=%d", outputs),
		"WLR_LIBINPUT_NO_DEVICES=1",
		"WLR_RENDERER=pixman",
	)

	t.Cleanup(func() {
		if t.Failed() {
			s.dumpLogs()
		}
	})

	// river's init writes the display name where the test can read it.
	dpyFile := filepath.Join(tmp, "display")
	s.start("river", []string{"STREAM_ITEST_DISPLAY_FILE=" + dpyFile},
		"river", "-no-xwayland", "-c", `printf %s "$WAYLAND_DISPLAY" > "$STREAM_ITEST_DISPLAY_FILE"`)
	if err := waitFor(func() error {
		b, err := os.ReadFile(dpyFile)
		if err != nil || len(b) == 0 {
			return errors.New("river has not started its init")
		}
		s.display = string(b)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	s.env = append(s.env, "WAYLAND_DISPLAY="+s.display)

	s.startSwm()
	return s
}

// startSwm starts swm and waits until it is running.
func (s *session) startSwm() {
	s.t.Helper()
	s.swm = s.start("swm", nil, filepath.Join(s.bin, "swm"), "-config", s.cfg, "-log-level", "debug")
	ctx, cancel := context.WithTimeout(s.t.Context(), settle)
	defer cancel()
	if out, err := s.command(ctx, filepath.Join(s.bin, "streamctl"), "wait").CombinedOutput(); err != nil {
		s.t.Fatalf("streamctl wait: %v\n%s", err, out)
	}
}

// stopSwm ends swm as a user restarting it does, with SIGTERM, and waits for
// it to exit.
func (s *session) stopSwm() {
	s.t.Helper()
	s.endSwm(syscall.SIGTERM)
}

// endSwm ends swm with a signal, SIGKILL for a crash, and waits for it to exit.
func (s *session) endSwm(sig syscall.Signal) {
	s.t.Helper()
	s.swm.cmd.Process.Signal(sig)
	select {
	case <-s.swm.done:
	case <-time.After(settle):
		s.t.Fatal("swm did not exit")
	}
}

// scrubEnv returns env without the named variables, and without any WLR_
// variable.
func scrubEnv(env []string, names ...string) []string {
	var out []string
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if !slices.Contains(names, name) && !strings.HasPrefix(name, "WLR_") {
			out = append(out, kv)
		}
	}
	return out
}

// build compiles the stream programs into s.bin. go test puts its own go
// first in PATH.
func (s *session) build(env []string, progs ...string) {
	s.t.Helper()
	for _, p := range progs {
		cmd := exec.Command("go", "build", "-o", filepath.Join(s.bin, p), "github.com/grunclepug/stream/cmd/"+p)
		cmd.Env = append(env, "CGO_ENABLED=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			s.t.Fatalf("build %s: %v\n%s", p, err, out)
		}
	}
}

func (s *session) command(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = s.env
	return cmd
}

// start runs a program for the rest of the test, with extra added to the
// session's environment, logging to a file. It is stopped by its PID at
// cleanup: SIGTERM, then SIGKILL if it hangs.
func (s *session) start(label string, extra []string, name string, args ...string) *process {
	s.t.Helper()
	logPath := filepath.Join(s.t.TempDir(), label+".log")
	logf, err := os.Create(logPath)
	if err != nil {
		s.t.Fatal(err)
	}
	s.logs = append(s.logs, logPath)

	cmd := exec.Command(name, args...)
	cmd.Env = append(slices.Clip(s.env), extra...)
	cmd.Stdout, cmd.Stderr = logf, logf
	if err := cmd.Start(); err != nil {
		logf.Close()
		s.t.Fatalf("start %s: %v", label, err)
	}
	p := &process{cmd: cmd, done: make(chan struct{})}
	go func() {
		cmd.Wait()
		logf.Close()
		close(p.done)
	}()
	s.t.Cleanup(func() {
		select {
		case <-p.done:
			return
		default:
		}
		cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-p.done:
		case <-time.After(5 * time.Second):
			cmd.Process.Kill()
			<-p.done
		}
	})
	return p
}

func (s *session) dumpLogs() {
	for _, p := range s.logs {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
		lines = lines[max(0, len(lines)-40):]
		s.t.Logf("--- %s (last %d lines)\n%s", filepath.Base(p), len(lines), strings.Join(lines, "\n"))
	}
}

// streamctl runs streamctl in the session and fails the test if it fails.
func (s *session) streamctl(args ...string) string {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(s.t.Context(), settle)
	defer cancel()
	var out bytes.Buffer
	cmd := s.command(ctx, filepath.Join(s.bin, "streamctl"), args...)
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		s.t.Fatalf("streamctl %s: %v\n%s", strings.Join(args, " "), err, out.String())
	}
	return out.String()
}

// state returns the first line streamctl watch prints: swm's state as JSON.
func (s *session) state() string {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(s.t.Context(), settle)
	defer cancel()
	cmd := s.command(ctx, filepath.Join(s.bin, "streamctl"), "watch")
	out, err := cmd.StdoutPipe()
	if err != nil {
		s.t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		s.t.Fatalf("streamctl watch: %v", err)
	}
	line, err := bufio.NewReader(out).ReadString('\n')
	cancel() // stops streamctl by its PID
	cmd.Wait()
	if err != nil {
		s.t.Fatalf("streamctl watch: %v", err)
	}
	return line
}

// wmState is the part of swm's state the tests check.
type wmState struct {
	Outputs []outputState `json:"outputs"`
}

type outputState struct {
	Name     string `json:"name"`
	Focused  bool   `json:"focused"`
	Tags     []int  `json:"tags"`
	Occupied []int  `json:"occupied"`
	Title    string `json:"title"`
	Layout   string `json:"layout"`
}

// output returns the state of the output called name.
func (st wmState) output(name string) outputState {
	for _, o := range st.Outputs {
		if o.Name == name {
			return o
		}
	}
	return outputState{}
}

// expectState reads swm's state until check accepts it, and fails the test
// with check's last complaint if it never does.
func (s *session) expectState(what string, check func(wmState) error) {
	s.t.Helper()
	if err := waitFor(func() error {
		line := s.state()
		var st wmState
		if err := json.Unmarshal([]byte(line), &st); err != nil {
			return err
		}
		if err := check(st); err != nil {
			return fmt.Errorf("%w\n%s", err, line)
		}
		return nil
	}); err != nil {
		s.t.Fatalf("%s: %v", what, err)
	}
}

// shownTags checks which tags the output named shows.
func shownTags(name string, tags ...int) func(wmState) error {
	return func(st wmState) error {
		if got := st.output(name).Tags; !slices.Equal(got, tags) {
			return fmt.Errorf("%s: shows tags %v, want %v", name, got, tags)
		}
		return nil
	}
}

// occupied checks which tags have windows on the output named.
func occupied(name string, tags ...int) func(wmState) error {
	return func(st wmState) error {
		if got := st.output(name).Occupied; !slices.Equal(got, tags) {
			return fmt.Errorf("%s: occupied tags %v, want %v", name, got, tags)
		}
		return nil
	}
}

// focusedTitle checks which window has the focus on the output named.
func focusedTitle(name, want string) func(wmState) error {
	return func(st wmState) error {
		if got := st.output(name).Title; got != want {
			return fmt.Errorf("%s: %q is focused, want %q", name, got, want)
		}
		return nil
	}
}

// screenshot captures all outputs with grim.
func (s *session) screenshot() (image.Image, []byte, error) {
	ctx, cancel := context.WithTimeout(s.t.Context(), settle)
	defer cancel()
	var out, errb bytes.Buffer
	cmd := s.command(ctx, "grim", "-t", "png", "-l", "0", "-")
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return nil, nil, fmt.Errorf("grim: %v: %s", err, errb.String())
	}
	img, err := png.Decode(bytes.NewReader(out.Bytes()))
	if err != nil {
		return nil, nil, fmt.Errorf("decode screenshot: %w", err)
	}
	return img, out.Bytes(), nil
}

// expect takes screenshots until check accepts one, and fails the test with
// check's last complaint, keeping that screenshot, if none does in time.
func (s *session) expect(what string, check func(image.Image) error) image.Image {
	s.t.Helper()
	var (
		img  image.Image
		data []byte
	)
	err := waitFor(func() error {
		var err error
		if img, data, err = s.screenshot(); err != nil {
			return err
		}
		return check(img)
	})
	if err != nil {
		if data != nil {
			s.shots++
			p := filepath.Join(s.t.ArtifactDir(), fmt.Sprintf("%02d-failed.png", s.shots))
			if werr := os.WriteFile(p, data, 0o644); werr == nil {
				s.t.Logf("screenshot: %s", p)
			}
		}
		s.t.Fatalf("%s: %v", what, err)
	}
	return img
}

// waitFor calls fn until it returns nil or settle passes, and returns its
// last error.
func waitFor(fn func() error) error {
	deadline := time.Now().Add(settle)
	for {
		err := fn()
		if err == nil || time.Now().After(deadline) {
			return err
		}
		time.Sleep(50 * time.Millisecond)
	}
}
