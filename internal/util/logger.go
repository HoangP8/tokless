package util

import (
	"fmt"
	"os"
	"strings"
	"sync/atomic"
)

// logger flags are atomic: EnsureProxyUp and friends toggle quiet from
// goroutines that may run beside protocol output on stdout.
type logger struct {
	verbose  atomic.Bool
	quiet    atomic.Bool
	toStderr atomic.Bool
}

// L is the shared logger instance.
var L = &logger{}

func SetVerbose(v bool) {
	L.verbose.Store(v)
	if v {
		L.quiet.Store(false)
	}
}

func SetQuiet(q bool) { L.quiet.Store(q) }

// SetLogStderr sends human-readable logs to stderr while keeping Raw on
// stdout. Session-boot commands use it so hook/MCP stdout stays protocol-only.
func SetLogStderr(v bool) { L.toStderr.Store(v) }

// Quiet reports whether informational logs are suppressed.
func Quiet() bool { return L.quiet.Load() }

func (l *logger) logOut() *os.File {
	if l.toStderr.Load() {
		return os.Stderr
	}
	return os.Stdout
}

// WithQuiet runs fn with informational logs suppressed, then restores prior state.
func WithQuiet(fn func()) {
	was := L.quiet.Swap(true)
	defer func() { L.quiet.Store(was) }()
	fn()
}

func (l *logger) Info(msg string) { fmt.Fprintln(l.logOut(), C.Cyan(Sym.Info)+" "+msg) }
func (l *logger) Ok(msg string)   { fmt.Fprintln(l.logOut(), C.Green(Sym.Check)+" "+msg) }
func (l *logger) Warn(msg string) { fmt.Fprintln(l.logOut(), C.Yellow(Sym.Warn)+" "+msg) }
func (l *logger) Err(msg string)  { fmt.Fprintln(os.Stderr, C.Red(Sym.Cross)+" "+msg) }

func (l *logger) Step(msg string) {
	if !l.quiet.Load() {
		fmt.Fprintln(l.logOut(), "\n"+C.Bold(C.Magenta(Sym.Arrow+" "+msg)))
	}
}

func (l *logger) Sub(msg string) {
	if !l.quiet.Load() {
		fmt.Fprintln(l.logOut(), "  "+C.Gray(Sym.Bullet)+" "+msg)
	}
}

func (l *logger) Debug(msg string) {
	if l.verbose.Load() {
		fmt.Fprintln(l.logOut(), "  "+C.Gray("[debug] "+msg))
	}
}

func (l *logger) Raw(msg string) { fmt.Println(msg) }

func (l *logger) Banner(title, subtitle string) {
	if l.quiet.Load() {
		return
	}
	width := len(title)
	if len(subtitle) > width {
		width = len(subtitle)
	}
	line := strings.Repeat("─", width+4)
	out := l.logOut()
	fmt.Fprintln(out, "\n"+C.Cyan(line))
	fmt.Fprintln(out, "  "+C.Bold(C.Cyan(title)))
	if subtitle != "" {
		fmt.Fprintln(out, "  "+C.Gray(subtitle))
	}
	fmt.Fprintln(out, C.Cyan(line)+"\n")
}
