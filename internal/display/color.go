package display

import (
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

type Palette bool

func Auto(out io.Writer) Palette {
	f, ok := out.(*os.File)
	return Palette(ok && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb" && term.IsTerminal(int(f.Fd())))
}

const (
	Cyan   = "96"
	Green  = "92"
	Yellow = "93"
	Red    = "91"
	Pink   = "95"
	Blue   = "94"
)

func (p Palette) Paint(code, s string) string {
	if !p || s == "" {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func (p Palette) Logo(version string) string {
	lines := strings.Split(Banner, "\n")
	for i, color := range []string{Cyan, Cyan, Blue, Pink, Pink} {
		lines[i+1] = p.Paint("1;"+color, lines[i+1])
	}
	lines[len(lines)-2] += "    " + p.Paint("2;"+Cyan, version)
	return strings.Join(lines, "\n")
}

const levels = "._-~=+*#%@"

func (p Palette) Scale(s string) string {
	if !p {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		color := Green
		switch {
		case r == 'X':
			color = Red
		case strings.ContainsRune("#%@", r):
			color = Yellow
		case strings.ContainsRune("~=+*", r):
			color = Cyan
		}
		b.WriteString(p.Paint(color, string(r)))
	}
	return b.String()
}
