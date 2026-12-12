package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"os/signal"
	"sync"
	"syscall"
)

// Main runs the tool on the real standard streams and environment, and returns the exit code:
// one of the Exit... values, ExitInterrupted when the person pressed Ctrl+C. A reader of the
// output that leaves early ("newsman list-methods | head") ends the program quietly with
// ExitOK.
//
//	os.Exit(cli.Main(os.Args[1:]))
func Main(args []string) int {
	// A write to a pipe whose reader left fails with EPIPE, in place of ending the program.
	pipes := make(chan os.Signal, 1)
	signal.Notify(pipes, syscall.SIGPIPE)
	defer signal.Stop(pipes)
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	defer signal.Stop(interrupts)

	stdin := NewStreamSource(os.Stdin)
	gone := &readerGone{left: make(chan struct{})}
	app := &App{
		Stdin:  stdin,
		Stdout: &pipeWriter{w: os.Stdout, gone: gone},
		Stderr: &pipeWriter{w: os.Stderr, gone: gone},
	}
	return runInterruptible(func(ctx context.Context) int { return app.Run(ctx, args) }, interrupts, gone.left, stdin.Restore)
}

// runInterruptible runs the tool until it ends, the person presses Ctrl+C (ExitInterrupted,
// after restore puts the terminal back) or the reader of the output leaves (ExitOK).
func runInterruptible(run func(ctx context.Context) int, interrupts <-chan os.Signal, left <-chan struct{}, restore func()) int {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan int, 1)
	go func() { done <- run(ctx) }()
	select {
	case code := <-done:
		return code
	case <-interrupts:
		cancel()
		restore()
		return ExitInterrupted
	case <-left:
		cancel()
		return ExitOK
	}
}

// readerGone is closed when the reader of the output left.
type readerGone struct {
	once sync.Once
	left chan struct{}
}

// pipeWriter tells readerGone when a write fails because the reader of the pipe left; nothing
// more is written after that.
type pipeWriter struct {
	w    io.Writer
	gone *readerGone
}

func (p *pipeWriter) Write(b []byte) (int, error) {
	select {
	case <-p.gone.left:
		return 0, io.ErrClosedPipe
	default:
	}
	n, err := p.w.Write(b)
	if errors.Is(err, syscall.EPIPE) {
		p.gone.once.Do(func() { close(p.gone.left) })
	}
	return n, err
}
