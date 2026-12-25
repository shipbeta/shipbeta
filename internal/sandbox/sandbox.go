// Package sandbox reads uploaded files in a separate process. A file made to
// use up memory or crash the reader then only takes that process down, which
// also can't see the server's passwords and keys.
package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"syscall"
	"time"

	"github.com/shipbeta/shipbeta/internal/parser"
)

// Command is the first argument that makes the server program act as the reader.
const Command = "read-build"

const (
	memoryLimit = 768 << 20
	exitMemory  = 86
	exitCrash   = 2 // what Go uses for errors it can't recover from
	maxAnswer   = 32 << 20
)

var timeout = 45 * time.Second

type answer struct {
	Info  parser.Info
	Error string // safe to show to the person who uploaded the file
}

var errTooMuch = &parser.Error{Msg: "This file needs too much memory to read. It may be damaged."}

// Read starts program, which has to call Main when its first argument is Command.
func Read(ctx context.Context, program, file string) (parser.Info, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, Command, file)
	cmd.Env = []string{} // none of the server's secrets
	cmd.WaitDelay = 5 * time.Second
	var out, errs bytes.Buffer
	cmd.Stdout = &limited{&out, maxAnswer}
	cmd.Stderr = &limited{&errs, 4 << 10}
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		return parser.Info{}, &parser.Error{Msg: "This file took too long to read."}
	case ctx.Err() != nil:
		return parser.Info{}, ctx.Err()
	case errors.As(err, &exit) && (exit.ExitCode() == exitMemory || wasKilled(exit) || bytes.Contains(errs.Bytes(), []byte("out of memory"))):
		return parser.Info{}, errTooMuch // stopped itself, or the system killed it
	case errors.As(err, &exit) && exit.ExitCode() == exitCrash:
		// It would crash again, so this is final.
		return parser.Info{}, &parser.Error{Msg: "This file is damaged and could not be read."}
	case err != nil:
		return parser.Info{}, fmt.Errorf("reading build: %w: %.500s", err, errs.String())
	}
	var a answer
	if err := json.Unmarshal(out.Bytes(), &a); err != nil {
		return parser.Info{}, fmt.Errorf("reading build: %w", err)
	}
	if a.Error != "" {
		return parser.Info{}, &parser.Error{Msg: a.Error}
	}
	return a.Info, nil
}

// wasKilled is true for the signal a system low on memory sends. Other signals
// come from someone stopping the server, which says nothing about the file.
func wasKilled(e *exec.ExitError) bool {
	status, ok := e.Sys().(syscall.WaitStatus)
	return ok && status.Signaled() && status.Signal() == syscall.SIGKILL
}

// limited keeps the first n bytes and refuses more.
type limited struct {
	w io.Writer
	n int
}

func (l *limited) Write(b []byte) (int, error) {
	if len(b) > l.n {
		return 0, errors.New("too much output")
	}
	l.n -= len(b)
	return l.w.Write(b)
}

// Main is the reader process. It never returns.
func Main(file string) {
	restrict()
	debug.SetMemoryLimit(memoryLimit * 3 / 4) // collect garbage harder before giving up
	go func() {
		sample := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
		for range time.Tick(5 * time.Millisecond) {
			metrics.Read(sample)
			if sample[0].Value.Uint64()-sample[1].Value.Uint64() > memoryLimit {
				os.Exit(exitMemory)
			}
		}
	}()
	runtime.GOMAXPROCS(2) // one to read, one to watch
	var a answer
	info, err := parser.ParseFile(context.Background(), file)
	var pe *parser.Error
	switch {
	case errors.As(err, &pe):
		a.Error = pe.Msg
	case err != nil:
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	default:
		a.Info = info
	}
	if err := json.NewEncoder(os.Stdout).Encode(a); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}
