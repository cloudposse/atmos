package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	pluginv1 "github.com/cloudposse/atmos/sdk/proto/atmos/plugin/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
)

type assessmentStream struct {
	grpc.ServerStreamingServer[pluginv1.CommandEvent]
	ctx    context.Context
	events []*pluginv1.CommandEvent
}

func (s *assessmentStream) Context() context.Context { return s.ctx }
func (s *assessmentStream) Send(e *pluginv1.CommandEvent) error {
	s.events = append(s.events, e)
	return nil
}

func TestMigrationDiscovery(t *testing.T) {
	stream := &assessmentStream{ctx: t.Context()}
	handler := MigrationDiscovery{Name: "sites", Discover: func(_ context.Context, org, token string) (any, error) {
		if org != "example" || token != "" {
			t.Fatal("unexpected discovery arguments")
		}
		return strings.Repeat("x", 70<<10), nil
	}}
	req := &pluginv1.CommandRequest{Name: "sites", Arguments: []string{"example"}}
	if err := handler.Run(req, stream); err != nil {
		t.Fatal(err)
	}
	if len(stream.events) != 3 || len(stream.events[0].GetStdout()) != 64<<10 || stream.events[2].GetExit() == nil {
		t.Fatal("invalid framing")
	}
	handler.Discover = func(context.Context, string, string) (any, error) { return nil, errors.New("sensitive diagnostic") }
	err := handler.Run(req, stream)
	if status.Code(err) != codes.FailedPrecondition || strings.Contains(err.Error(), "sensitive") {
		t.Fatal("unsafe failure")
	}
	req.Name = "another"
	if status.Code(handler.Run(req, stream)) != codes.InvalidArgument {
		t.Fatal("accepted wrong export")
	}
}

func TestEvidenceStreamLimit(t *testing.T) {
	stream := &assessmentStream{ctx: t.Context()}
	snapshot := make([]byte, 13<<20)
	if err := sendMigration(stream, snapshot, MaxMessage); status.Code(err) != codes.ResourceExhausted {
		t.Fatalf("discovery limit: %v", err)
	}
	if err := sendMigration(stream, snapshot, maxEvidenceSize); err != nil {
		t.Fatal(err)
	}
	var size int
	for _, event := range stream.events {
		size += len(event.GetStdout())
	}
	if size <= MaxMessage || size > maxEvidenceSize {
		t.Fatalf("unexpected stream size %d", size)
	}
}

type interruptedAssessment struct{ *assessmentStream }

func (s *interruptedAssessment) Send(*pluginv1.CommandEvent) error { return context.Canceled }

func TestEvidenceDispatchScope(t *testing.T) {
	stream := &assessmentStream{ctx: t.Context()}
	settings, err := structpb.NewStruct(map[string]any{"credential_host": "fixture.invalid", "read_token": "synthetic", "selection": `{"id":"ws"}`})
	if err != nil {
		t.Fatal(err)
	}
	req := &pluginv1.CommandRequest{Name: "fixture", Arguments: []string{"org"}, Settings: settings}
	handler := MigrationDiscovery{Name: "fixture", Discover: func(context.Context, string, string) (any, error) {
		t.Fatal("evidence fell back to discovery")
		return nil, nil
	}}
	if err = handler.Run(req, stream); status.Code(err) != codes.Unimplemented {
		t.Fatalf("unsupported evidence: %v", err)
	}
	handler.Evidence = func(ctx context.Context, org, token string, raw json.RawMessage) (any, error) {
		if MigrationHost(ctx) != "fixture.invalid" || org != "org" || token != "synthetic" || string(raw) != `{"id":"ws"}` {
			t.Fatal("incorrect evidence scope")
		}
		return "verified", nil
	}
	if err = handler.Run(req, stream); err != nil || len(stream.events) != 2 || string(stream.events[0].GetStdout()) != `"verified"` || stream.events[1].GetExit() == nil {
		t.Fatalf("unexpected frame sequence: %v", err)
	}
	if err = handler.Run(req, &interruptedAssessment{stream}); !errors.Is(err, context.Canceled) {
		t.Fatalf("lost stream error: %v", err)
	}
	if MigrationHost(t.Context()) != "" {
		t.Fatal("credential host escaped request")
	}
}
