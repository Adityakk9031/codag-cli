// Package exec runs child processes and streams their output line-by-line.
//
// Built for `codag onboard`, where bulk log fetches (e.g. `vercel logs
// --since=7d`) can spit out hundreds of thousands of lines. The MCP-side
// `codag wrap` and MCP tools use the same streaming path so log commands
// do not have to finish before codag starts bounding their output.
package exec

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const maxLineLen = 256 * 1024

// streamWaitDelay bounds how long we wait for the child's I/O pipes to
// close after the child exits (or is killed on ctx cancel / line cap).
// Without it, a grandchild that inherited the pipes — `sh -c 'echo x;
// sleep 300'` leaves `sleep` holding stdout — blocks the scanners until
// the grandchild exits, hanging Collect long past its timeout. After the
// delay the pipes are force-closed; an orphaned grandchild keeps running
// but no longer stalls codag.
const streamWaitDelay = 2 * time.Second

// Stream spawns `cmd args...` and returns a channel of non-empty trimmed
// stdout+stderr lines. The channel closes when the child exits, the
// context is cancelled, or maxLines lines have been emitted (whichever
// comes first). Calling Wait() blocks until the child exits and returns
// the child's exit error.
//
// On context cancel or maxLines reached, the child is killed via the
// context. Always drain the channel — leaking a reader leaks a goroutine.
type Streamed struct {
	Lines    <-chan string
	wait     func() error
	hitLimit *atomic.Bool
}

func (s *Streamed) Wait() error { return s.wait() }

// HitLineLimit reports whether the stream stopped because maxLines was
// reached. Only meaningful once the Lines channel has closed. Callers
// should surface this — a silently capped log window reads as complete.
func (s *Streamed) HitLineLimit() bool { return s.hitLimit.Load() }

// Collect streams a child command into memory with practical incident-sized
// bounds. maxLines = 0 means unlimited; timeout = 0 means no extra timeout.
// truncated reports that the line cap cut the stream short; a timeout
// surfaces as a context.DeadlineExceeded error with the collected lines.
func Collect(ctx context.Context, cmd string, args []string, maxLines int, timeout time.Duration) (lines []string, truncated bool, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	s, err := Stream(ctx, cmd, args, maxLines)
	if err != nil {
		return nil, false, err
	}
	for line := range s.Lines {
		lines = append(lines, line)
	}
	return lines, s.HitLineLimit(), s.Wait()
}

// Stream starts the child and begins emitting lines on the returned
// channel. maxLines = 0 means unlimited.
func Stream(ctx context.Context, cmd string, args []string, maxLines int) (*Streamed, error) {
	return stream(ctx, cmd, args, maxLines, true)
}

// StreamStdout is like Stream, but stderr is captured only for Wait()
// errors. Use this for provider CLIs where stderr is command diagnostics,
// not log data.
func StreamStdout(ctx context.Context, cmd string, args []string, maxLines int) (*Streamed, error) {
	return stream(ctx, cmd, args, maxLines, false)
}

func stream(ctx context.Context, cmd string, args []string, maxLines int, emitStderr bool) (*Streamed, error) {
	if cmd == "" {
		return nil, fmt.Errorf("empty command")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	c := exec.CommandContext(ctx, cmd, args...) // #nosec G204 -- codag intentionally wraps user-selected log commands without invoking a shell.
	c.WaitDelay = streamWaitDelay
	stdout, err := c.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("stdout pipe: %w", err)
	}
	stderr, err := c.StderrPipe()
	if err != nil {
		return nil, fmt.Errorf("stderr pipe: %w", err)
	}
	if err := c.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", cmd, err)
	}

	out := make(chan string, 256)
	var wg sync.WaitGroup
	var emitted int
	var emittedMu sync.Mutex
	var hitLimit atomic.Bool
	scanErrs := make(chan error, 2)
	var stderrMu sync.Mutex
	var stderrTail []string

	scan := func(r io.Reader, captureStderr bool) {
		defer wg.Done()
		s := bufio.NewScanner(r)
		s.Buffer(make([]byte, maxLineLen), maxLineLen)
		for s.Scan() {
			line := strings.TrimRight(s.Text(), "\r\n")
			if line == "" {
				continue
			}
			if captureStderr {
				stderrMu.Lock()
				stderrTail = append(stderrTail, line)
				if len(stderrTail) > 8 {
					stderrTail = stderrTail[len(stderrTail)-8:]
				}
				stderrMu.Unlock()
				if !emitStderr {
					continue
				}
			}
			emittedMu.Lock()
			if maxLines > 0 && emitted >= maxLines {
				hitLimit.Store(true)
				emittedMu.Unlock()
				_ = c.Process.Kill()
				return
			}
			emitted++
			emittedMu.Unlock()
			select {
			case out <- line:
			case <-ctx.Done():
				return
			}
		}
		if err := s.Err(); err != nil && !errors.Is(err, fs.ErrClosed) {
			// fs.ErrClosed is the WaitDelay force-close — end of stream,
			// not a scan failure.
			scanErrs <- err
			_ = c.Process.Kill()
		}
	}

	wg.Add(2)
	go scan(stdout, false)
	go scan(stderr, true)

	withStderr := func(err error) error {
		if err == nil {
			return nil
		}
		stderrMu.Lock()
		tail := append([]string(nil), stderrTail...)
		stderrMu.Unlock()
		if len(tail) == 0 {
			return err
		}
		return fmt.Errorf("%w: %s", err, strings.Join(tail, "\n"))
	}

	waitErr := make(chan error, 1)
	go func() {
		// Wait() first: with WaitDelay set it force-closes the pipes if a
		// grandchild still holds them, which is what unblocks the
		// scanners. (For well-behaved children the pipes hit EOF naturally
		// and no force-close happens.)
		runErr := c.Wait()
		wg.Wait()
		close(scanErrs)
		close(out)
		for err := range scanErrs {
			if err != nil {
				waitErr <- withStderr(err)
				return
			}
		}
		if hitLimit.Load() && runErr != nil {
			waitErr <- nil
			return
		}
		if err := ctx.Err(); err != nil {
			waitErr <- err
			return
		}
		if errors.Is(runErr, exec.ErrWaitDelay) {
			// Child exited cleanly; only its orphaned I/O was cut off.
			runErr = nil
		}
		waitErr <- withStderr(runErr)
	}()

	return &Streamed{
		Lines:    out,
		wait:     func() error { return <-waitErr },
		hitLimit: &hitLimit,
	}, nil
}
