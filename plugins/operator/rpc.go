package main

import (
	"errors"
	"fmt"
	"sync"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	atmoserrors "github.com/cloudposse/atmos/errors"
	pluginv1 "github.com/cloudposse/atmos/sdk/proto/atmos/plugin/v1"
)

type commands struct {
	pluginv1.UnimplementedCommandsServer
}

func (*commands) Run(request *pluginv1.CommandRequest, stream grpc.ServerStreamingServer[pluginv1.CommandEvent]) error {
	if request.GetName() != "operator" {
		return status.Error(codes.NotFound, "unknown operator command")
	}
	command := operatorCommand(request.GetInvocation().GetWorkingDirectory(), request.GetInvocation().GetEnvironment())
	command.SilenceUsage = true
	command.SilenceErrors = true
	args := request.GetArguments()
	if args == nil {
		args = []string{}
	}
	command.SetArgs(args)

	var mu sync.Mutex
	stdout := commandOutput{stream: stream, mu: &mu}
	stderr := commandOutput{stream: stream, mu: &mu, diagnostic: true}
	command.SetOut(stdout)
	command.SetErr(stderr)
	err := command.ExecuteContext(stream.Context())
	var exit atmoserrors.ExitCodeError
	if err != nil && !(errors.As(err, &exit) && exit.Silent) {
		if _, writeErr := fmt.Fprintln(stderr, err); writeErr != nil {
			return writeErr
		}
	}
	return stream.Send(&pluginv1.CommandEvent{Event: &pluginv1.CommandEvent_Exit{Exit: &pluginv1.CommandExit{Code: uint32(atmoserrors.GetExitCode(err))}}})
}

type commandOutput struct {
	stream     grpc.ServerStreamingServer[pluginv1.CommandEvent]
	mu         *sync.Mutex
	diagnostic bool
}

func (out commandOutput) Write(data []byte) (int, error) {
	out.mu.Lock()
	defer out.mu.Unlock()
	written := 0
	for len(data) > 0 {
		// The native command contract accepts up to 64 KiB in one event.
		n := min(len(data), 64<<10)
		event := &pluginv1.CommandEvent{Event: &pluginv1.CommandEvent_Stdout{Stdout: data[:n]}}
		if out.diagnostic {
			event.Event = &pluginv1.CommandEvent_Stderr{Stderr: data[:n]}
		}
		if err := out.stream.Send(event); err != nil {
			return written, err
		}
		data = data[n:]
		written += n
	}
	return written, nil
}
