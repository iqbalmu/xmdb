package progress

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

// EventKind categorizes a progress event emitted by container or service operations.
type EventKind int

const (
	KindStep EventKind = iota
	KindProgress
	KindDone
	KindLog
	KindError
)

// Event represents a single progress, milestone, or log update.
type Event struct {
	Kind       EventKind
	Message    string
	Detail     string
	Percent    float64
	HasPercent bool
	Current    int64
	Total      int64
	Time       time.Time
}

// Sink receives progress events from an operation.
type Sink func(Event)

type contextKey struct{}

// WithSink attaches a progress sink to ctx.
func WithSink(ctx context.Context, sink Sink) context.Context {
	if sink == nil {
		return ctx
	}
	return context.WithValue(ctx, contextKey{}, sink)
}

// FromContext returns the progress sink attached to ctx, or nil.
func FromContext(ctx context.Context) Sink {
	if ctx == nil {
		return nil
	}
	sink, _ := ctx.Value(contextKey{}).(Sink)
	return sink
}

// Emit sends an event to the context sink if present.
func Emit(ctx context.Context, ev Event) {
	sink := FromContext(ctx)
	if sink == nil {
		return
	}
	if ev.Time.IsZero() {
		ev.Time = time.Now()
	}
	sink(ev)
}

// Step emits a new active step event.
func Step(ctx context.Context, msg string) {
	Emit(ctx, Event{Kind: KindStep, Message: msg})
}

// Done emits a step-completed event.
func Done(ctx context.Context, msg string) {
	Emit(ctx, Event{Kind: KindDone, Message: msg})
}

// Log emits a detailed/verbose log line.
func Log(ctx context.Context, line string) {
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return
	}
	Emit(ctx, Event{Kind: KindLog, Message: line})
}

// Error emits an error event.
func Error(ctx context.Context, msg string) {
	Emit(ctx, Event{Kind: KindError, Message: msg})
}

// Update emits a smooth progress update for the current step.
func Update(ctx context.Context, msg, detail string, pct float64, hasPct bool, cur, total int64) {
	if hasPct {
		if pct < 0 {
			pct = 0
		} else if pct > 100 {
			pct = 100
		}
	}
	Emit(ctx, Event{
		Kind:       KindProgress,
		Message:    msg,
		Detail:     detail,
		Percent:    pct,
		HasPercent: hasPct,
		Current:    cur,
		Total:      total,
	})
}

// Bridge returns a sink-aware legacy callback func(string) that emits KindStep
// events to ctx and also forwards to legacy if non-nil.
func Bridge(ctx context.Context, legacy func(string)) func(string) {
	return func(msg string) {
		if msg != "" {
			Step(ctx, msg)
		}
		if legacy != nil {
			legacy(msg)
		}
	}
}

// FormatBytes formats a byte count into a human-readable string.
func FormatBytes(b int64) string {
	const (
		kb = 1024
		mb = 1024 * kb
		gb = 1024 * mb
	)
	switch {
	case b >= gb:
		return fmt.Sprintf("%.2f GB", float64(b)/float64(gb))
	case b >= mb:
		return fmt.Sprintf("%.1f MB", float64(b)/float64(mb))
	case b >= kb:
		return fmt.Sprintf("%.0f KB", float64(b)/float64(kb))
	default:
		return fmt.Sprintf("%d B", b)
	}
}

// RenderBar renders a compact Unicode progress bar of the given width.
func RenderBar(pct float64, width int) string {
	if width <= 0 {
		width = 16
	}
	if pct < 0 {
		pct = 0
	} else if pct > 100 {
		pct = 100
	}
	filled := int(pct / 100 * float64(width))
	if filled > width {
		filled = width
	}
	return "[" + strings.Repeat("█", filled) + strings.Repeat("░", width-filled) + "]"
}

// CountingReader wraps an io.Reader and emits throttled KindProgress events.
type CountingReader struct {
	r        io.Reader
	ctx      context.Context
	msg      string
	total    int64
	read     int64
	lastEmit time.Time
}

// NewCountingReader creates a reader that reports byte/percentage progress to ctx.
func NewCountingReader(ctx context.Context, r io.Reader, total int64, msg string) *CountingReader {
	return &CountingReader{
		r:     r,
		ctx:   ctx,
		msg:   msg,
		total: total,
	}
}

func (c *CountingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 {
		c.read += int64(n)
		now := time.Now()
		if err == io.EOF || now.Sub(c.lastEmit) >= 100*time.Millisecond {
			c.lastEmit = now
			c.emit()
		}
	}
	if err == io.EOF {
		c.emit()
	}
	return n, err
}

func (c *CountingReader) emit() {
	if c.total > 0 {
		pct := float64(c.read) * 100 / float64(c.total)
		detail := fmt.Sprintf("%s / %s", FormatBytes(c.read), FormatBytes(c.total))
		Update(c.ctx, c.msg, detail, pct, true, c.read, c.total)
		return
	}
	Update(c.ctx, c.msg, FormatBytes(c.read), 0, false, c.read, 0)
}

// CountingWriter wraps an io.Writer and emits throttled KindProgress events.
type CountingWriter struct {
	w        io.Writer
	ctx      context.Context
	msg      string
	written  int64
	lastEmit time.Time
}

// NewCountingWriter creates a writer that reports written bytes to ctx.
func NewCountingWriter(ctx context.Context, w io.Writer, msg string) *CountingWriter {
	return &CountingWriter{
		w:   w,
		ctx: ctx,
		msg: msg,
	}
}

func (c *CountingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	if n > 0 {
		c.written += int64(n)
		now := time.Now()
		if now.Sub(c.lastEmit) >= 100*time.Millisecond {
			c.lastEmit = now
			Update(c.ctx, c.msg, FormatBytes(c.written)+" written", 0, false, c.written, 0)
		}
	}
	return n, err
}

// BytesWritten returns the total bytes written so far.
func (c *CountingWriter) BytesWritten() int64 {
	return c.written
}

// LineWriter buffers output and emits each complete line as a KindLog event.
type LineWriter struct {
	ctx context.Context
	mu  sync.Mutex
	buf bytes.Buffer
}

// NewLineWriter creates an io.Writer that forwards lines to progress.Log.
func NewLineWriter(ctx context.Context) *LineWriter {
	return &LineWriter{ctx: ctx}
}

func (lw *LineWriter) Write(p []byte) (int, error) {
	lw.mu.Lock()
	defer lw.mu.Unlock()
	lw.buf.Write(p)
	for {
		line, err := lw.buf.ReadString('\n')
		if err != nil {
			// Put partial line back into buffer.
			lw.buf.WriteString(line)
			break
		}
		Log(lw.ctx, line)
	}
	return len(p), nil
}

// Flush emits any remaining buffered partial line.
func (lw *LineWriter) Flush() {
	lw.mu.Lock()
	defer lw.mu.Unlock()
	if lw.buf.Len() > 0 {
		Log(lw.ctx, lw.buf.String())
		lw.buf.Reset()
	}
}
