package starlark

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// helperProcessEnv switches the test binary into a helper process, a cross-platform stand-in for
// Unix tools in real-process tests: the test binary runs itself with a mode as its first argument.
const helperProcessEnv = "_ATMOS_STARLARK_TEST_HELPER"

// Exit code of a helper whose stdout write failed, for example because its reader exited.
const helperWriteFailed = 3

func TestMain(m *testing.M) {
	if os.Getenv(helperProcessEnv) == "1" {
		os.Exit(runHelperProcess(os.Args[1:]))
	}
	os.Exit(m.Run())
}

// runHelperProcess implements the helper modes:
//
//	upper        copies stdin to stdout, uppercased.
//	cat          copies stdin to stdout.
//	count        prints the number of bytes read from stdin.
//	emit N       writes N bytes of "a" to stdout.
//	exit K [MSG] writes MSG to stderr and exits with code K.
//	sleep        sleeps until it is killed.
//	serve LINE   prints LINE to stdout, then sleeps until it is killed, like a port-forward.
func runHelperProcess(args []string) int {
	// A write to a closed pipe then fails with EPIPE instead of killing the helper with SIGPIPE.
	signal.Ignore(syscall.SIGPIPE)
	if len(args) == 0 {
		return 2
	}
	switch args[0] {
	case "upper":
		return copyStdout(bytes.ToUpper)
	case "cat":
		return copyStdout(func(chunk []byte) []byte { return chunk })
	case "count":
		n, _ := io.Copy(io.Discard, os.Stdin)
		_, _ = os.Stdout.WriteString(strconv.FormatInt(n, 10))
		return 0
	case "emit":
		n, _ := strconv.Atoi(args[1])
		return emit(n)
	case "exit":
		code, _ := strconv.Atoi(args[1])
		if len(args) > 2 {
			_, _ = os.Stderr.WriteString(args[2] + "\n")
		}
		return code
	case "sleep":
		time.Sleep(time.Minute)
		return 0
	case "serve":
		if _, err := os.Stdout.WriteString(args[1] + "\n"); err != nil {
			return helperWriteFailed
		}
		time.Sleep(time.Minute)
		return 0
	}
	return 2
}

func copyStdout(transform func([]byte) []byte) int {
	reader := bufio.NewReaderSize(os.Stdin, 64*1024)
	buffer := make([]byte, 64*1024)
	for {
		n, err := reader.Read(buffer)
		if n > 0 {
			if _, writeErr := os.Stdout.Write(transform(buffer[:n])); writeErr != nil {
				return helperWriteFailed
			}
		}
		if err != nil {
			return 0
		}
	}
}

func emit(n int) int {
	chunk := bytes.Repeat([]byte("a"), 64*1024)
	for n > 0 {
		size := min(n, len(chunk))
		if _, err := os.Stdout.Write(chunk[:size]); err != nil {
			return helperWriteFailed
		}
		n -= size
	}
	return 0
}
