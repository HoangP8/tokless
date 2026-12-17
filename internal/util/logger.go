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
	verbose atomic.Bool
	quiet   atomic.Bool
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

// Quiet reports whether informational logs are suppressed.
func Quiet() bool { return L.quiet.Load() }

// WithQuiet runs fn with informational logs suppressed, then restores prior state.
func WithQuiet(fn func()) {
	was := L.quiet.Swap(true)
	defer func() { L.quiet.Store(was) }()
	fn()
}

func (l *logger) Info(msg string) {
	if !l.quiet.Load() {
		fmt.Println(C.Cyan(Sym.Info) + " " + msg)
	}
}
func (l *logger) Ok(msg string) {
	if !l.quiet.Load() {
		fmt.Println(C.Green(Sym.Check) + " " + msg)
	}
}

// Warn goes to stderr so it cannot corrupt stdout protocols (hooks, MCP).
func (l *logger) Warn(msg string) { fmt.Fprintln(os.Stderr, C.Yellow(Sym.Warn)+" "+msg) }
func (l *logger) Err(msg string)  { fmt.Fprintln(os.Stderr, C.Red(Sym.Cross)+" "+msg) }

func (l *logger) Step(msg string) {
	if !l.quiet.Load() {
		fmt.Println("\n" + C.Bold(C.Magenta(Sym.Arrow+" "+msg)))
	}
}

func (l *logger) Sub(msg string) {
	if !l.quiet.Load() {
		fmt.Println("  " + C.Gray(Sym.Bullet) + " " + msg)
	}
}

func (l *logger) Debug(msg string) {
	if l.verbose.Load() {
		fmt.Println("  " + C.Gray("[debug] "+msg))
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
	fmt.Println("\n" + C.Cyan(line))
	fmt.Println("  " + C.Bold(C.Cyan(title)))
	if subtitle != "" {
		fmt.Println("  " + C.Gray(subtitle))
	}
	fmt.Println(C.Cyan(line) + "\n")
}
