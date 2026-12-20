package commands

import (
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// prepareCmdShim fixes cmd.exe /c quote stripping for batch shims: Go's
// default quoting yields `cmd /c "C:\sp ace\shim.cmd" "arg"`, which cmd
// mangles (strips outer quotes, splits the path). The /d /s /c form with
// a doubly-quoted command line is the documented safe shape.
func prepareCmdShim(cmd *exec.Cmd) {
	if len(cmd.Args) < 3 {
		return
	}
	base := strings.ToLower(filepath.Base(cmd.Args[0]))
	if base != "cmd" && base != "cmd.exe" {
		return
	}
	if !strings.EqualFold(cmd.Args[1], "/c") {
		return
	}
	ext := strings.ToLower(cmd.Args[2])
	if !strings.HasSuffix(ext, ".cmd") && !strings.HasSuffix(ext, ".bat") {
		return
	}
	var b strings.Builder
	b.WriteString(`cmd /d /s /c ""`)
	b.WriteString(cmd.Args[2])
	b.WriteString(`"`)
	for _, arg := range cmd.Args[3:] {
		b.WriteString(` "`)
		b.WriteString(strings.ReplaceAll(arg, `"`, `\"`))
		b.WriteString(`"`)
	}
	b.WriteString(`"`)
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CmdLine = b.String()
}
