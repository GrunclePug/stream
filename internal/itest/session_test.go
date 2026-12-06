//go:build headless

package itest

import (
	"bufio"
	"bytes"
	"context"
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
	display string   // WAYLAND_DISPLAY
	runtime string   // XDG_RUNTIME_DIR
	shots   int
}

// startSession builds swm and streamctl, starts headless river and swm in it
// with config cfg, and waits until swm is running. It skips the test when
// river or grim isn't installed. Everything it starts is stopped by PID when
// the test ends.
func startSession(t *testing.T, cfg string) *session {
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
		"WLR_HEADLESS_OUTPUTS=1",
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

	s.start("swm", nil, filepath.Join(s.bin, "swm"), "-config", s.cfg, "-log-level", "debug")
	ctx, cancel := context.WithTimeout(t.Context(), settle)
	defer cancel()
	if out, err := s.command(ctx, filepath.Join(s.bin, "streamctl"), "wait").CombinedOutput(); err != nil {
		t.Fatalf("streamctl wait: %v\n%s", err, out)
	}
	return s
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
func (s *session) start(label string, extra []string, name string, args ...string) {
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
	done := make(chan struct{})
	go func() {
		cmd.Wait()
		logf.Close()
		close(done)
	}()
	s.t.Cleanup(func() {
		select {
		case <-done:
			return
		default:
		}
		cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			cmd.Process.Kill()
			<-done
		}
	})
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

// screenshot captures the whole output with grim.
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
