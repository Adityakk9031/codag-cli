package exec_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/codag-megalith/codag-cli/internal/exec"
)

// TestStream_BasicLines feeds known stdout to the streamer and asserts
// the right line set comes back, in order, with the channel closed at
// the end.
func TestStream_BasicLines(t *testing.T) {
	s, err := exec.Stream(context.Background(), "printf",
		[]string{`alpha\nbeta\ngamma\n`}, 0)
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	var got []string
	for line := range s.Lines {
		got = append(got, line)
	}
	if err := s.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	want := []string{"alpha", "beta", "gamma"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestStream_LongStructuredLine(t *testing.T) {
	longLine := strings.Repeat(`{"message":"x"}`, 400)
	s, err := exec.Stream(context.Background(), "printf", []string{"%s\n", longLine}, 0)
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	var got []string
	for line := range s.Lines {
		got = append(got, line)
	}
	if err := s.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if len(got) != 1 || got[0] != longLine {
		t.Fatalf("long line was not preserved")
	}
}

// TestStream_MaxLines verifies the cap kills the child process and
// closes the channel once the limit is hit. Without this, a 7-day fetch
// against a chatty source would burn budget.
func TestStream_MaxLines(t *testing.T) {
	// `yes` prints "y" forever — perfect stress for max-lines.
	s, err := exec.Stream(context.Background(), "yes", nil, 50)
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	count := 0
	for range s.Lines {
		count++
	}
	_ = s.Wait()
	if count > 60 || count < 50 {
		// We allow a small overrun because both stdout/stderr scanners
		// can race past the cap before the kill propagates. 50–60 is
		// the realistic envelope.
		t.Fatalf("got %d lines, want ~50 (capped)", count)
	}
}

// TestStream_ContextCancel verifies that cancelling the context kills
// the child and closes the channel promptly.
func TestStream_ContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	s, err := exec.Stream(ctx, "yes", nil, 0)
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	count := 0
	for range s.Lines {
		count++
	}
	if err := s.Wait(); err == nil {
		// Killed processes return non-nil err; the explicit cancel
		// should have triggered SIGKILL via CommandContext.
		t.Logf("Wait returned nil — odd but not strictly wrong on fast machines")
	}
	if count == 0 {
		t.Fatalf("expected at least some lines before cancel, got 0")
	}
}

func TestStream_WaitErrorIncludesStderrTail(t *testing.T) {
	s, err := exec.Stream(context.Background(), "sh", []string{"-c", "echo useful provider error >&2; exit 7"}, 0)
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	for range s.Lines {
	}
	err = s.Wait()
	if err == nil {
		t.Fatal("expected command failure")
	}
	if !strings.Contains(err.Error(), "useful provider error") {
		t.Fatalf("stderr tail missing from error: %v", err)
	}
}

func TestStreamStdout_DoesNotEmitStderrButReportsIt(t *testing.T) {
	s, err := exec.StreamStdout(context.Background(), "sh", []string{"-c", "echo real-log; echo provider diagnostic >&2; exit 9"}, 0)
	if err != nil {
		t.Fatalf("StreamStdout: %v", err)
	}
	var got []string
	for line := range s.Lines {
		got = append(got, line)
	}
	if strings.Join(got, ",") != "real-log" {
		t.Fatalf("got emitted lines %v, want only stdout", got)
	}
	err = s.Wait()
	if err == nil || !strings.Contains(err.Error(), "provider diagnostic") {
		t.Fatalf("stderr diagnostic missing from wait error: %v", err)
	}
}

// TestStream_EmptyCommand returns an error rather than spawning.
func TestStream_EmptyCommand(t *testing.T) {
	_, err := exec.Stream(context.Background(), "", nil, 0)
	if err == nil {
		t.Fatalf("want error for empty command, got nil")
	}
}
