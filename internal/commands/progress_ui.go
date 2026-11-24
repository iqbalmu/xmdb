package commands

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/fatih/color"
	"github.com/iqbalmu/xmdb/internal/progress"
	"golang.org/x/term"
)

var cliSpinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

type cliProgressOpts struct {
	Quiet   bool
	Verbose bool
	Out     io.Writer
}

type cliProgressUI struct {
	out     io.Writer
	isTTY   bool
	verbose bool
	width   int

	mu         sync.Mutex
	activeStep string
	detail     string
	pct        float64
	hasPct     bool
	stepStart  time.Time
	frame      int
	stopped    bool
	doneCh     chan struct{}
}

// runWithProgress executes fn with a context wired to a TTY-aware CLI progress UI.
func runWithProgress(ctx context.Context, opts cliProgressOpts, fn func(context.Context) error) error {
	if opts.Quiet {
		return fn(ctx)
	}
	out := opts.Out
	if out == nil {
		out = os.Stdout
	}
	isTTY := false
	width := 80
	if f, ok := out.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		isTTY = true
		if w, _, err := term.GetSize(int(f.Fd())); err == nil && w > 20 {
			width = w
		}
	}

	ui := &cliProgressUI{
		out:     out,
		isTTY:   isTTY,
		verbose: opts.Verbose,
		width:   width,
		doneCh:  make(chan struct{}),
	}

	if isTTY {
		go ui.spinLoop()
	}

	pCtx := progress.WithSink(ctx, ui.handle)
	err := fn(pCtx)
	ui.finish(err)
	return err
}

func (u *cliProgressUI) spinLoop() {
	ticker := time.NewTicker(80 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-u.doneCh:
			return
		case <-ticker.C:
			u.mu.Lock()
			if !u.stopped && u.activeStep != "" {
				u.frame = (u.frame + 1) % len(cliSpinnerFrames)
				u.renderActiveLocked()
			}
			u.mu.Unlock()
		}
	}
}

func (u *cliProgressUI) handle(ev progress.Event) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.stopped {
		return
	}

	switch ev.Kind {
	case progress.KindStep:
		if u.activeStep != "" {
			u.printCompletedLocked(u.activeStep, time.Since(u.stepStart))
		}
		u.activeStep = ev.Message
		u.detail = ""
		u.pct = 0
		u.hasPct = false
		u.stepStart = time.Now()
		if !u.isTTY {
			fmt.Fprintf(u.out, "  ==> %s\n", ev.Message)
		} else {
			u.renderActiveLocked()
		}

	case progress.KindProgress:
		if u.activeStep == "" && ev.Message != "" {
			u.activeStep = ev.Message
			u.stepStart = time.Now()
		}
		u.detail = ev.Detail
		u.pct = ev.Percent
		u.hasPct = ev.HasPercent
		if u.isTTY && u.activeStep != "" {
			u.renderActiveLocked()
		}

	case progress.KindDone:
		elapsed := time.Since(u.stepStart)
		if u.stepStart.IsZero() {
			elapsed = 0
		}
		msg := ev.Message
		if msg == "" {
			msg = u.activeStep
		}
		u.activeStep = ""
		u.detail = ""
		u.pct = 0
		u.hasPct = false
		u.printCompletedLocked(msg, elapsed)

	case progress.KindLog:
		if !u.verbose {
			return
		}
		if u.isTTY {
			fmt.Fprint(u.out, "\r\033[K")
		}
		fmt.Fprintln(u.out, color.HiBlackString("    │ %s", ev.Message))
		if u.isTTY && u.activeStep != "" {
			u.renderActiveLocked()
		}

	case progress.KindError:
		if u.isTTY {
			fmt.Fprint(u.out, "\r\033[K")
		}
		fmt.Fprintln(u.out, color.RedString("  ✗ %s", ev.Message))
		u.activeStep = ""
	}
}

func (u *cliProgressUI) finish(err error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.stopped {
		return
	}
	u.stopped = true
	close(u.doneCh)

	if u.isTTY {
		fmt.Fprint(u.out, "\r\033[K")
	}
	if u.activeStep != "" {
		if err != nil {
			fmt.Fprintln(u.out, color.RedString("  ✗ %s", u.activeStep))
		} else {
			u.printCompletedLocked(u.activeStep, time.Since(u.stepStart))
		}
		u.activeStep = ""
	}
}

func (u *cliProgressUI) printCompletedLocked(msg string, elapsed time.Duration) {
	if u.isTTY {
		fmt.Fprint(u.out, "\r\033[K")
	}
	suffix := ""
	if elapsed >= 2*time.Second {
		suffix = color.HiBlackString(" (%s)", formatDurationCompact(elapsed))
	}
	fmt.Fprintf(u.out, "%s%s\n", color.GreenString("  ✓ %s", msg), suffix)
}

func (u *cliProgressUI) renderActiveLocked() {
	spinner := color.CyanString(cliSpinnerFrames[u.frame])
	var b strings.Builder
	b.WriteString("  ")
	b.WriteString(spinner)
	b.WriteByte(' ')
	b.WriteString(u.activeStep)

	if u.hasPct {
		b.WriteByte(' ')
		b.WriteString(progress.RenderBar(u.pct, 16))
		b.WriteString(fmt.Sprintf(" %.0f%%", u.pct))
	}
	if u.detail != "" {
		b.WriteByte(' ')
		b.WriteString(color.HiBlackString("(%s)", u.detail))
	}
	if !u.stepStart.IsZero() {
		if elapsed := time.Since(u.stepStart); elapsed >= 2*time.Second {
			b.WriteByte(' ')
			b.WriteString(color.HiBlackString(formatDurationCompact(elapsed)))
		}
	}

	line := b.String()
	if u.width > 4 && ansi.StringWidth(line) > u.width-1 {
		line = ansi.Truncate(line, u.width-1, "…")
	}
	fmt.Fprintf(u.out, "\r\033[K%s", line)
}

func formatDurationCompact(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	m := int(d.Minutes())
	s := int(d.Seconds()) % 60
	return fmt.Sprintf("%dm%02ds", m, s)
}
