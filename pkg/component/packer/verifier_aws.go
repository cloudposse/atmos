package packer

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/smithy-go"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
)

// awsBuilderPrefix selects every AWS builder: amazon-ebs, amazon-ebssurrogate, amazon-instance, ...
const awsBuilderPrefix = "amazon-"

// describeImagesAPI is the one EC2 call the verifier makes.
type describeImagesAPI interface {
	DescribeImages(ctx context.Context, in *ec2.DescribeImagesInput, optFns ...func(*ec2.Options)) (*ec2.DescribeImagesOutput, error)
}

// awsVerifier confirms in EC2 that every AMI named by the artifact exists and is usable. The call runs
// with the identity of the source component, which the reader puts in the process environment.
type awsVerifier struct {
	client func(ctx context.Context, region string) (describeImagesAPI, error)
}

func init() {
	RegisterVerifier(awsBuilderPrefix, &awsVerifier{client: newEC2Client})
}

func newEC2Client(ctx context.Context, region string) (describeImagesAPI, error) {
	conf, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(region))
	if err != nil {
		return nil, fmt.Errorf("%w: load AWS configuration: %w", errUtils.ErrAuthenticationFailed, err)
	}
	return ec2.NewFromConfig(conf), nil
}

// Verify checks each `region:ami-id` pair of the artifact. Packer joins several regions with commas.
func (v *awsVerifier) Verify(ctx context.Context, artifact Artifact) error {
	defer perf.Track(nil, "packer.awsVerifier.Verify")()

	pairs := strings.Split(artifact.ID, ",")
	for _, pair := range pairs {
		region, ami, ok := strings.Cut(strings.TrimSpace(pair), ":")
		if !ok || region == "" || !strings.HasPrefix(ami, "ami-") {
			return fmt.Errorf("%w: artifact %q of builder %q is not in the form region:ami-id", errUtils.ErrInvalidComponent, artifact.ID, artifact.BuilderType)
		}
		if err := v.verifyOne(ctx, artifact, region, ami); err != nil {
			return err
		}
	}
	return nil
}

func (v *awsVerifier) verifyOne(ctx context.Context, artifact Artifact, region, ami string) error {
	client, err := v.client(ctx, region)
	if err != nil {
		return err
	}
	out, err := client.DescribeImages(ctx, &ec2.DescribeImagesInput{ImageIds: []string{ami}})
	if err != nil {
		var apiErr smithy.APIError
		if errors.As(err, &apiErr) && strings.HasPrefix(apiErr.ErrorCode(), "InvalidAMIID") {
			return notFound(artifact, "EC2 region "+region)
		}
		return fmt.Errorf("describe AMI %q in %s: %w", ami, region, err)
	}
	if len(out.Images) == 0 {
		return notFound(artifact, "EC2 region "+region)
	}
	if state := out.Images[0].State; state != ec2types.ImageStateAvailable {
		return fmt.Errorf("%w: AMI %q in %s is %s, not available", errUtils.ErrOutputNotFound, ami, region, aws.ToString((*string)(&state)))
	}
	return nil
}
