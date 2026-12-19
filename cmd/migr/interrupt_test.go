package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/tosunlab/migr/internal/selfexec"
)

// asWedged is the variable that makes this test binary a command whose cleanup ignores the interrupt.
const asWedged = "MIGR_E2E_AS_WEDGED"

// wedge cancels on the first interrupt as run does, then hangs as a cleanup stuck in an unlock would.
func wedge() {
	ctx, restore := interruptible(context.Background())
	defer restore()

	fmt.Println("ready")
	<-ctx.Done()
	fmt.Println("canceled")
	time.Sleep(time.Hour)
}

// line waits for the next line a process prints, failing the test where none comes.
func line(t *testing.T, lines *bufio.Scanner, want string) {
	t.Helper()

	got := make(chan string, 1)
	go func() {
		lines.Scan()
		got <- lines.Text()
	}()

	select {
	case text := <-got:
		if text != want {
			t.Fatalf("the wedged command printed %q, want %q", text, want)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("the wedged command never printed %q", want)
	}
}

func TestASecondInterruptEndsACommandWedgedInItsCleanup(t *testing.T) {
	cmd := exec.Command(os.Args[0])
	cmd.Env = selfexec.Environ(asWedged + "=1")

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("piping stdout: %v", err)
	}

	if err := cmd.Start(); err != nil {
		t.Fatalf("starting the wedged command: %v", err)
	}

	defer func() { _ = cmd.Process.Kill() }()

	lines := bufio.NewScanner(stdout)
	line(t, lines, "ready")

	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatalf("sending the first interrupt: %v", err)
	}

	line(t, lines, "canceled")

	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatalf("sending the second interrupt: %v", err)
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	select {
	case err := <-done:
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != -1 {
			t.Errorf("the wedged command ended with %v, want it killed by the second interrupt", err)
		}
	case <-time.After(10 * time.Second):
		t.Error("the wedged command was still running 10s after the second interrupt")
		t.Log("NotifyContext keeps catching the signal until its stop is called, so a second Ctrl-C")
		t.Log("only canceled a context already canceled, and a cleanup stuck in an unlock or a session")
		t.Log("close could be ended by nothing short of SIGKILL.")
	}
}
