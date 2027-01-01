//go:build unix

package pypi

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/KingAkeem/upm/pkg/registry"
)

// A child in the middle of a build or a Twine prompt. It announces that it is
// ready, then waits to be stopped.
func blockUntilSignalled(t *testing.T, marker string) {
	t.Helper()
	signals := make(chan os.Signal, 1)
	switch os.Getenv("HELPER_ON_SIGNAL") {
	case "exit-zero":
		signal.Notify(signals, os.Interrupt)
	case "ignore":
		signal.Ignore(os.Interrupt)
	}
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-signals:
		os.Exit(0)
	case <-time.After(time.Minute):
		os.Exit(1)
	}
}

// Signals are tested against a separate UPM process so that they cannot stop
// the test runner.
func TestPublishInterrupted(t *testing.T) {
	for _, tc := range []struct {
		name     string
		stage    string
		signal   syscall.Signal
		group    bool // Ctrl-C signals the whole foreground process group.
		onSignal string
	}{
		{name: "Ctrl-C during build", stage: "build", signal: syscall.SIGINT, group: true},
		{name: "Ctrl-C during twine check", stage: "check", signal: syscall.SIGINT, group: true},
		{name: "Ctrl-C at Twine prompt", stage: "upload", signal: syscall.SIGINT, group: true},
		{name: "child exits successfully", stage: "build", signal: syscall.SIGINT, group: true, onSignal: "exit-zero"},
		{name: "signal only to UPM", stage: "upload", signal: syscall.SIGINT},
		{name: "child ignores interrupt", stage: "build", signal: syscall.SIGINT, group: true, onSignal: "ignore"},
		{name: "terminated", stage: "build", signal: syscall.SIGTERM},
	} {
		t.Run(tc.name, func(t *testing.T) {
			temp := t.TempDir()
			marker := filepath.Join(t.TempDir(), "ready")
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			var output strings.Builder
			upm := exec.Command(exe, "-test.run=^TestPublishInterruptedHelperProcess$")
			upm.Dir = t.TempDir()
			upm.Env = append(os.Environ(), "TMPDIR="+temp, "INTERRUPT_STAGE="+tc.stage,
				"INTERRUPT_MARKER="+marker, "HELPER_ON_SIGNAL="+tc.onSignal)
			upm.Stdout = &output
			upm.Stderr = &output
			upm.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			if err := upm.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- upm.Wait() }()
			// Clean up any process left behind by a failure.
			t.Cleanup(func() { _ = syscall.Kill(-upm.Process.Pid, syscall.SIGKILL) })

			deadline := time.Now().Add(10 * time.Second)
			for {
				if _, err := os.Stat(marker); err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("child never started")
				}
				time.Sleep(10 * time.Millisecond)
			}
			if entries, err := os.ReadDir(temp); err != nil || len(entries) != 1 {
				t.Fatalf("expected one temporary directory, got %v, %v", entries, err)
			}

			pid := upm.Process.Pid
			if tc.group {
				pid = -pid
			}
			if err := syscall.Kill(pid, tc.signal); err != nil {
				t.Fatal(err)
			}
			select {
			case err = <-done:
			case <-time.After(20 * time.Second):
				t.Fatal("publish did not stop")
			}
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) || exitErr.ExitCode() != 2 {
				t.Fatalf("expected an interrupted publish, got %v\n%s", err, output.String())
			}
			if entries, err := os.ReadDir(temp); err != nil || len(entries) != 0 {
				t.Errorf("temporary files left behind: %v, %v", entries, err)
			}
		})
	}
}

// Exits 2 only if Publish returns an interrupt error.
func TestPublishInterruptedHelperProcess(t *testing.T) {
	stage := os.Getenv("INTERRUPT_STAGE")
	if stage == "" {
		return
	}
	interruptGrace = 200 * time.Millisecond
	builds := 0
	reg := &PypiRegistry{command: func(name string, args ...string) *exec.Cmd {
		child := pypiHelperCmd(t, false)
		current := "upload"
		if name == "twine" && args[0] == "check" {
			current = "check"
		}
		if name != "twine" {
			current = "build"
			builds++
			child.Env = append(child.Env, "HELPER_DIST="+args[3], "HELPER_WHEEL=demo_pkg")
		}
		if current == stage {
			child.Env = append(child.Env, "HELPER_BLOCK="+os.Getenv("INTERRUPT_MARKER"))
		} else if current == "upload" {
			t.Fatal("must not upload after an interrupted build")
		}
		return child
	}}
	err := reg.Publish(registry.PublishOptions{Package: "demo-pkg"})
	if err != nil && strings.Contains(err.Error(), "publish interrupted") && builds == 1 {
		os.Exit(2)
	}
	t.Fatalf("unexpected result: %v", err)
}
