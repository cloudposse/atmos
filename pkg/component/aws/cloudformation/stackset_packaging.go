package cloudformation

import (
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/provisioner/target"
)

// prepareStackSetTemplate resolves the `kind: aws/stackset` target for stackset
// create/update and packages a template that exceeds CloudFormation's inline
// size limit. CreateStackSet and UpdateStackSet reject a TemplateBody over
// 51,200 bytes just as CreateChangeSet does, so a large template is uploaded
// through the component's `kind: aws/s3` target and referenced by TemplateURL.
// The StackSet target may name its packaging bucket with `packaging:`, like a
// deploy target. Packaging never creates the bucket here; a missing bucket fails
// with a hint to run `backend create` or `apply`.
func prepareStackSetTemplate(octx *opContext, spec *stackSpec, summary map[string]any) (*stackSetConfig, error) {
	ssCfg, err := resolveStackSetTargetFromContext(octx)
	if err != nil {
		return nil, err
	}
	if spec.TemplateURL != "" || !needsPackaging(spec.TemplateBody) {
		return ssCfg, nil
	}
	provisionSection, _ := octx.Info.ComponentSection[cfg.ProvisionSectionName].(map[string]any)
	err = packageTemplate(octx, &packagingRequest{
		ProvisionSection: provisionSection,
		Selected: &target.SelectedTarget{
			Name:   ssCfg.Name,
			Kind:   kindAwsStackSet,
			Config: targetConfigByName(octx.Info.ComponentSection, ssCfg.Name),
		},
		Spec:         spec,
		Summary:      summary,
		MayProvision: false,
	})
	if err != nil {
		return nil, err
	}
	return ssCfg, nil
}

// stackSetTemplateBody returns the inline template body, or nil once the
// template was packaged: the StackSet APIs accept exactly one of TemplateBody
// and TemplateURL.
func stackSetTemplateBody(spec *stackSpec) *string {
	if spec.TemplateURL != "" {
		return nil
	}
	return awsString(spec.TemplateBody)
}
