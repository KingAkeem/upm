package pypi

import (
	"fmt"
	"os"
	"os/exec"
	"time"
)

// How long an interrupted child gets to exit before UPM steps in.
var interruptGrace = 2 * time.Second

// runInterruptible runs cmd, and fails if an interrupt arrives on interrupts
// before it finishes, even if the child then exits successfully. It returns
// only after the child has exited.
func runInterruptible(cmd *exec.Cmd, interrupts <-chan os.Signal) error {
	select {
	case sig := <-interrupts:
		return interrupted(sig)
	default:
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	select {
	case err := <-done:
		select {
		case sig := <-interrupts:
			return interrupted(sig)
		default:
			return err
		}
	case sig := <-interrupts:
		stop(cmd.Process, sig, done)
		return interrupted(sig)
	}
}

// Ctrl-C reaches the whole foreground process group, so first let the child
// exit by itself (Twine restores terminal echo on the way out). A signal sent
// only to UPM is then passed on, and a child that ignores it is killed.
func stop(process *os.Process, sig os.Signal, done <-chan error) {
	select {
	case <-done:
		return
	case <-time.After(interruptGrace):
	}
	// An error here leaves the child running until the Kill below.
	_ = process.Signal(sig)
	select {
	case <-done:
		return
	case <-time.After(interruptGrace):
	}
	_ = process.Kill()
	<-done
}

func interrupted(sig os.Signal) error {
	return fmt.Errorf("publish interrupted by signal: %v", sig)
}
