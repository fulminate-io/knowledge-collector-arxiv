// SPDX-License-Identifier: Apache-2.0

// Package pdftext reads the text of a PDF with the pdftotext program of the
// poppler utilities, one string per page.
package pdftext

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

const (
	// Program is the name of the program Pages runs, looked up on PATH.
	Program = "pdftotext"

	// timeout is how long one run of the program may take.
	timeout = 2 * time.Minute
	// waitDelay is how long Pages waits for the program's output to close
	// after the program is ended or exits.
	waitDelay = 5 * time.Second

	// The most bytes kept of the program's standard output and standard error.
	stdoutLimit = 64 << 20
	stderrLimit = 4 << 10

	// tokenEnv is the variable holding the graph's token, which the program
	// is not given.
	tokenEnv = "KNOWLEDGE_COLLECTOR_TOKEN"
)

// Find is the path of Program as PATH resolves it. When there is none the
// error names the program and says to install it.
func Find() (string, error) {
	path, err := exec.LookPath(Program)
	if err != nil {
		return "", fmt.Errorf("reading its PDF needs the %s program (poppler), which is not on PATH: install it and run again: %w", Program, err)
	}
	return path, nil
}

// Pages runs program, a pdftotext Find returned, on the PDF data, which it
// reads on standard input, and gives its text one string per page: the
// output, made valid UTF-8, split at each form feed, with the empty piece
// after the last one dropped. The program gets the arguments
// -enc UTF-8 -eol unix - - and the environment of this process without the
// graph's token, and is ended after two minutes. A non-zero exit is an error
// holding the exit status and what the program wrote on standard error, and
// standard output longer than 64 MiB ends the program and is an error.
func Pages(ctx context.Context, program string, data []byte) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, "-enc", "UTF-8", "-eol", "unix", "-", "-")
	cmd.Stdin = bytes.NewReader(data)
	cmd.Env = environWithout(os.Environ(), tokenEnv)
	cmd.WaitDelay = waitDelay
	stdout := &bounded{limit: stdoutLimit, over: cancel}
	stderr := &bounded{limit: stderrLimit}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	runErr := cmd.Run()
	if stdout.overflowed {
		return nil, fmt.Errorf("%s wrote more than %d bytes of text, the most this collector reads, and was stopped", Program, stdoutLimit)
	}
	if runErr != nil {
		return nil, failure(ctx, runErr, stderr.buf.String())
	}
	pages := strings.Split(strings.ToValidUTF8(stdout.buf.String(), "\uFFFD"), "\f")
	if pages[len(pages)-1] == "" {
		pages = pages[:len(pages)-1]
	}
	return pages, nil
}

// failure is the error of a run of Program that ended with runErr under ctx,
// having written stderr on standard error: stopped when ctx ended, the exit
// status and stderr made valid UTF-8 when it exited non-zero.
func failure(ctx context.Context, runErr error, stderr string) error {
	var exit *exec.ExitError
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return fmt.Errorf("%s was stopped after %s without finishing", Program, timeout)
	case ctx.Err() != nil:
		return fmt.Errorf("%s was stopped: %w", Program, ctx.Err())
	case errors.As(runErr, &exit):
		return fmt.Errorf("%s exited with status %d: %s", Program, exit.ExitCode(), strings.TrimSpace(strings.ToValidUTF8(stderr, "\uFFFD")))
	}
	return fmt.Errorf("running %s: %w", Program, runErr)
}

// environWithout is env without the variable name.
func environWithout(env []string, name string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); k != name {
			out = append(out, kv)
		}
	}
	return out
}

// bounded keeps the first limit bytes written to it. When over is set, a
// write past limit calls it, marks the buffer overflowed and fails; when it
// is not, the bytes past limit are dropped.
type bounded struct {
	buf        bytes.Buffer
	limit      int
	over       func()
	overflowed bool
}

func (b *bounded) Write(p []byte) (int, error) {
	room := b.limit - b.buf.Len()
	if len(p) <= room {
		return b.buf.Write(p)
	}
	b.buf.Write(p[:max(room, 0)])
	if b.over == nil {
		return len(p), nil
	}
	b.overflowed = true
	b.over()
	return 0, fmt.Errorf("more than %d bytes", b.limit)
}
