package starlark

import (
	"fmt"
	printfmt "fmt"
	"io"
	"strings"
)

type session struct{}

const (
	stdoutStream = iota
	stderrStream
)

func (*session) writer(_ any, _ int) io.Writer { return io.Discard }

type output struct{}

func (output) Writef(_ string, _ ...any) {}

var ui = struct{ New func(io.Writer) output }{}

func progress(s *session, t any, message string) {
	fmt.Fprintln(s.writer(t, stderrStream), message)             // want "use ui.New.*for masked Starlark stderr"
	printfmt.Fprintf(s.writer(t, stderrStream), "%s\n", message) // want "use ui.New.*for masked Starlark stderr"
	var builder strings.Builder
	fmt.Fprintf(&builder, "%s", message)
	fmt.Fprintln(s.writer(t, stdoutStream), message)
	ui.New(s.writer(t, stderrStream)).Writef("%s\n", message)
}
