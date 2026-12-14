package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/cloudposse/atmos/sdk/component"
	pb "github.com/cloudposse/atmos/sdk/proto/atmos/plugin/v1"
	"github.com/hashicorp/hcl/v2"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var (
	errDependencyCycle      = errors.New("component dependency cycle")
	errInvalidProviderSlot  = errors.New("invalid provider slot")
	errOccupiedProviderSlot = fmt.Errorf("%w: module already configures", errInvalidProviderSlot)
)

// Preserve author locations and diagnostics across the SDK process boundary.
func operationError(err error, operation string, address *pb.ComponentAddress) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return status.FromContextError(err).Err()
	}
	headline := err.Error()
	var diags hcl.Diagnostics
	if errors.As(err, &diags) && len(diags) > 0 {
		headline = diags[0].Summary
	}
	failure := component.NewFailure("stack_adapter_configuration", headline).Operation(operation)
	if len(diags) > 0 {
		if loc := diags[0].Subject; loc != nil {
			failure.At(loc.Filename, uint32(loc.Start.Line), uint32(loc.Start.Column))
		}
		failure.Detail(diags[0].Detail)
	}
	if address != nil {
		failure.Unit(address.Stack, address.Component)
	}
	return failure.Err(codes.InvalidArgument)
}
