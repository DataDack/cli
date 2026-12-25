package cli

import (
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/DataDack/ddack-cli/internal/brand"
	"github.com/DataDack/ddack-cli/internal/output"
	"github.com/DataDack/ddack-cli/internal/style"
)

// colours decides whether a stream gets colours.
func (a *App) colours(terminal bool) style.Style {
	switch a.flags.color {
	case "on":
		return true
	case "off":
		return false
	}
	return style.Style(terminal && a.Getenv("NO_COLOR") == "" && a.Getenv("TERM") != "dumb")
}

func (a *App) outStyle() style.Style { return a.colours(a.Width > 0) }

// problem prints the error a run ended with. The first line says what went
// wrong; the lines after it say what to do.
func (a *App) problem(err error) {
	st := a.colours(a.ErrTerminal)
	first, rest, more := strings.Cut(a.safe(err.Error()), "\n")
	msg := brand.Binary + ": " + st.Error("error:") + " " + first
	if more {
		msg += "\n" + rest
	}
	_, _ = io.WriteString(a.Err, msg+"\n")
}

// safe hides secrets and makes text from the API safe for a terminal.
func (a *App) safe(msg string) string {
	for _, s := range a.secrets {
		msg = strings.ReplaceAll(msg, s, "[hidden]")
	}
	lines := strings.Split(msg, "\n")
	for i := range lines {
		lines[i] = output.Clean(lines[i])
	}
	return strings.Join(lines, "\n")
}

// page shows long text in the person's pager, or prints it when the output is
// not a terminal or there is no pager.
func (a *App) page(text string) {
	if a.Width > 0 && !a.flags.noPager {
		pager, set := a.LookupEnv("DATADACK_PAGER")
		if !set {
			pager = first(a.Getenv("PAGER"), "less")
		}
		if words := strings.Fields(pager); len(words) > 0 {
			cmd := exec.Command(words[0], words[1:]...)
			cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(text), a.Out, a.Err
			cmd.Env = os.Environ()
			if a.Getenv("LESS") == "" {
				// Quit when it fits on one screen, keep colours, leave it on
				// the screen afterwards.
				cmd.Env = append(cmd.Env, "LESS=FRX")
			}
			if cmd.Start() == nil {
				_ = cmd.Wait() // leaving the pager early is not a failure
				return
			}
		}
	}
	_, _ = io.WriteString(a.Out, text)
}
