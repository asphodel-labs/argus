// Package execx wraps external commands behind a small interface,
// so that tests can use a fake runner and never call a real binary.
package execx

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Runner runs an external command.
//
// Run returns err only when the command cannot start or the context stops it.
// A command that exits with a non-zero status returns its exit code and a nil err.
type Runner interface {
	Run(ctx context.Context, name string, args ...string) (stdout, stderr string, exitCode int, err error)
}

// Exec is the real Runner. It uses os/exec.
type Exec struct{}

// pipeDelay is the time that Run reads the output after the context is done.
const pipeDelay = time.Second

// Run implements Runner.
//
// A child of the command can keep the output pipes open after the command
// exits. Run reads the output until the pipes close, so it waits for such a
// child. When the context is done, Run reads for pipeDelay more, then closes
// the pipes and returns. The exit status of the command sets the result.
func (Exec) Run(ctx context.Context, name string, args ...string) (string, string, int, error) {
	// Run gives os/exec the write ends of its own pipes, not the buffers.
	// With buffers, cmd.Wait reads until EOF and ignores the context after
	// the command exits.
	outR, outW, err := os.Pipe()
	if err != nil {
		return "", "", -1, err
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		closeAll(outR, outW)
		return "", "", -1, err
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout, cmd.Stderr = outW, errW
	err = cmd.Start()
	// The process has its own copies of the write ends. The pipes close when
	// the process and its children close them.
	closeAll(outW, errW)
	if err != nil {
		closeAll(outR, errR)
		return "", "", -1, err
	}

	var stdout, stderr bytes.Buffer
	var wg sync.WaitGroup
	wg.Go(func() { _, _ = io.Copy(&stdout, outR) })
	wg.Go(func() { _, _ = io.Copy(&stderr, errR) })
	read := make(chan struct{})
	go func() { wg.Wait(); close(read) }()

	err = cmd.Wait()
	stopped := ctx.Err() != nil
	select {
	case <-read:
	case <-ctx.Done():
		select {
		case <-read:
		case <-time.After(pipeDelay):
		}
	}
	// A close stops a copy that still waits for a child.
	closeAll(outR, errR)
	<-read

	if err == nil {
		return stdout.String(), stderr.String(), 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && !stopped {
		return stdout.String(), stderr.String(), exitErr.ExitCode(), nil
	}
	return stdout.String(), stderr.String(), -1, err
}

func closeAll(files ...*os.File) {
	for _, f := range files {
		_ = f.Close()
	}
}

// ShellQuote returns s in single quotes for sh. Each single quote in s
// ends the quoted part, adds an escaped quote, and starts a new part.
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
