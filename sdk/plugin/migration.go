package plugin

import (
	"context"
	"encoding/json"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pluginv1 "github.com/cloudposse/atmos/sdk/proto/atmos/plugin/v1"
)

// MigrationDiscovery serves one migration.discovery v1 export over Commands.
// The read grant is scoped to one RPC and must never be included in the report.
type MigrationDiscovery struct {
	pluginv1.UnimplementedCommandsServer
	Name     string
	Evidence func(context.Context, string, string, json.RawMessage) (any, error)
	Discover func(ctx context.Context, organization, readToken string) (any, error)
}

// Run validates the request and sends one bounded JSON report and a terminal event.
//
//nolint:lintroller // The standalone SDK cannot import host perf. The host tracks MigrationSource.Discover.
func (s *MigrationDiscovery) Run(req *pluginv1.CommandRequest, stream grpc.ServerStreamingServer[pluginv1.CommandEvent]) error {
	if req.Name != s.Name || len(req.Arguments) != 1 || s.Discover == nil {
		return status.Error(codes.InvalidArgument, "invalid discovery request")
	}
	ctx := context.WithValue(stream.Context(), migrationHostKey{}, req.GetSettings().GetFields()["credential_host"].GetStringValue())
	token := req.GetSettings().GetFields()["read_token"].GetStringValue()
	var report any
	var err error
	selection := req.GetSettings().GetFields()["selection"].GetStringValue()
	switch {
	case selection == "":
		report, err = s.Discover(ctx, req.Arguments[0], token)
	case s.Evidence != nil:
		report, err = s.Evidence(ctx, req.Arguments[0], token, json.RawMessage(selection))
	default:
		return status.Error(codes.Unimplemented, "source does not support evidence")
	}

	if err != nil {
		return status.Error(codes.FailedPrecondition, "discovery unavailable")
	}
	limit := MaxMessage
	if selection != "" {
		limit = maxEvidenceSize
	}
	return sendMigration(stream, report, limit)
}

// Evidence travels in chunks. Allow base64 expansion plus envelope fields
// without increasing the per-message or discovery report limits.
const maxEvidenceSize = 24 << 20

func sendMigration(stream grpc.ServerStreamingServer[pluginv1.CommandEvent], report any, limit int) error {
	data, err := json.Marshal(report)
	if err != nil || len(data) > limit {
		return status.Error(codes.ResourceExhausted, "assessment too large")
	}
	for len(data) > 0 {
		n := min(len(data), 64<<10)
		if err := stream.Send(&pluginv1.CommandEvent{Event: &pluginv1.CommandEvent_Stdout{Stdout: data[:n]}}); err != nil {
			return err
		}
		data = data[n:]
	}
	return stream.Send(&pluginv1.CommandEvent{Event: &pluginv1.CommandEvent_Exit{Exit: &pluginv1.CommandExit{}}})
}

type migrationHostKey struct{}

// MigrationHost returns the explicitly approved credential audience for this call.
//
//nolint:lintroller // SDK packages cannot import host performance instrumentation.
func MigrationHost(ctx context.Context) string {
	host, _ := ctx.Value(migrationHostKey{}).(string)
	return host
}
