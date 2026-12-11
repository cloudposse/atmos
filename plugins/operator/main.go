package main

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"sync"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gopkg.in/yaml.v3"

	atmoserrors "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/sdk/api"
	"github.com/cloudposse/atmos/sdk/plugin"
	pluginv1 "github.com/cloudposse/atmos/sdk/proto/atmos/plugin/v1"
)

//go:embed plugin.yaml
var manifestData []byte

func description() *pluginv1.DescribeResponse {
	var manifest struct {
		Metadata struct {
			Name    string `yaml:"name"`
			Version string `yaml:"version"`
		} `yaml:"metadata"`
	}
	if err := yaml.Unmarshal(manifestData, &manifest); err != nil {
		panic("invalid embedded manifest")
	}
	digest := sha256.Sum256(manifestData)
	return &pluginv1.DescribeResponse{
		PluginName: manifest.Metadata.Name, PluginVersion: manifest.Metadata.Version,
		ManifestDigest: "sha256:" + hex.EncodeToString(digest[:]),
		Services:       []*pluginv1.ServiceVersionRange{{Service: "command", Min: 1, Max: 1}},
		Exports:        []*pluginv1.Export{{Service: "command", Kind: "operator"}},
	}
}

func main() {
	plugin.Main(plugin.Config{Description: description(), Build: func(_ *api.Client) plugin.Services {
		return plugin.Services{Commands: &commands{}}
	}})
}

type commands struct {
	pluginv1.UnimplementedCommandsServer
}

func (*commands) Run(request *pluginv1.CommandRequest, stream grpc.ServerStreamingServer[pluginv1.CommandEvent]) error {
	defer perf.Track(nil, "operator.commands.Run")()
	if request.GetName() != "operator" {
		return status.Error(codes.NotFound, "unknown operator command")
	}
	invocation := request.GetInvocation()
	settings, err := parseSettings(request.GetSettings().AsMap())
	if err != nil {
		return status.Error(codes.InvalidArgument, err.Error())
	}
	command := operatorCommands(invocation.GetWorkingDirectory(), invocation.GetEnvironment(), invocation.GetInteractive(), operatorCluster, &settings)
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
	err = command.ExecuteContext(stream.Context())
	var exit atmoserrors.ExitCodeError
	if err != nil && (!errors.As(err, &exit) || !exit.Silent) {
		if _, writeErr := fmt.Fprintln(stderr, err); writeErr != nil {
			return writeErr
		}
	}
	code := atmoserrors.GetExitCode(err)
	if code < 0 || code > math.MaxUint8 {
		code = 1
	}
	return stream.Send(&pluginv1.CommandEvent{Event: &pluginv1.CommandEvent_Exit{Exit: &pluginv1.CommandExit{Code: uint32(code)}}})
}

type commandOutput struct {
	stream     grpc.ServerStreamingServer[pluginv1.CommandEvent]
	mu         *sync.Mutex
	diagnostic bool
}

func (out commandOutput) Write(data []byte) (int, error) {
	defer perf.Track(nil, "operator.commandOutput.Write")()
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
