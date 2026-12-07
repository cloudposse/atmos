// Copyright 2023 Terramate GmbH
// SPDX-License-Identifier: MPL-2.0

package tmloader

import (
	"os"
	"path"
	"path/filepath"
	"regexp"

	"github.com/cloudposse/atmos/plugins/terramate/internal/tmloader/upstream/config/tag"
	"github.com/cloudposse/atmos/plugins/terramate/internal/tmloader/upstream/errors"
	"github.com/cloudposse/atmos/plugins/terramate/internal/tmloader/upstream/hcl"
	"github.com/cloudposse/atmos/plugins/terramate/internal/tmloader/upstream/project"
)

type (
	// Stack represents an evaluated stack.
	Stack struct {
		// Dir is project's stack directory.
		Dir project.Path

		// ID of the stack.
		ID string

		// Name of the stack.
		Name string

		// Description is the description of the stack.
		Description string

		// Tags is the list of tags of the stack.
		// A tag
		Tags []string

		// After is a list of stack paths that must run before this stack.
		After []string

		// Before is a list of stack paths that must run after this stack.
		Before []string

		// Wants is the list of stacks that must be selected whenever this stack
		// is selected.
		Wants []string

		// wantedBy is the list of stacks that must select this stack
		// whenever they are selected.
		WantedBy []string

		// Watch is the list of files to be watched for changes.
		Watch project.Paths
	}
)

const (
	// ErrStackValidation indicates an error when validating the stack fields.
	ErrStackValidation errors.Kind = "validating stack fields"

	// ErrStackDuplicatedID indicates that two or more stacks have the same ID.
	ErrStackDuplicatedID errors.Kind = "duplicated ID found on stacks"

	// ErrStackInvalidWatch indicates the stack.watch attribute contains invalid values.
	ErrStackInvalidWatch errors.Kind = "invalid stack.watch attribute"

	// ErrStackInvalidTag indicates the stack.tags is invalid.
	ErrStackInvalidTag errors.Kind = "invalid stack.tags entry"
)

// NewStackFromHCL creates a new stack from raw configuration cfg.
func NewStackFromHCL(root string, cfg hcl.Config) (*Stack, error) {
	name := cfg.Stack.Name
	if name == "" {
		name = filepath.Base(cfg.AbsDir())
	}

	watchFiles, err := ValidateWatchPaths(root, cfg.AbsDir(), cfg.Stack.Watch)
	if err != nil {
		return nil, errors.E(err, ErrStackInvalidWatch)
	}

	stack := &Stack{
		Name:        name,
		ID:          cfg.Stack.ID,
		Description: cfg.Stack.Description,
		Tags:        cfg.Stack.Tags,
		After:       cfg.Stack.After,
		Before:      cfg.Stack.Before,
		Wants:       cfg.Stack.Wants,
		WantedBy:    cfg.Stack.WantedBy,
		Watch:       watchFiles,
		Dir:         project.PrjAbsPath(root, cfg.AbsDir()),
	}
	err = stack.Validate()
	if err != nil {
		return nil, err
	}
	return stack, nil
}

// Validate if all stack fields are correct.
func (s Stack) Validate() error {
	errs := errors.L()
	errs.AppendWrap(ErrStackValidation, s.validateID(), s.ValidateSets(), s.ValidateTags())
	return errs.AsError()
}

// ValidateTags validates if tags are correctly used in all stack fields.
func (s Stack) ValidateTags() error {
	errs := errors.L()
	errs.Append(s.validateTagsField())
	return errs.AsError()
}

func (s Stack) validateTagsField() error {
	for _, tagname := range s.Tags {
		err := tag.Validate(tagname)
		if err != nil {
			return errors.E(ErrStackInvalidTag, err)
		}
	}
	return nil
}

const stackIDRegexPattern = "^[a-zA-Z0-9_-]{1,64}$"

var stackIDRegex = regexp.MustCompile(stackIDRegexPattern)

func (s Stack) validateID() error {
	if s.ID == "" {
		return nil
	}
	return validateID(s.ID, "stack.id")
}

func validateID(id string, field string) error {
	if !stackIDRegex.MatchString(id) {
		return errors.E("%q %q doesn't match %q", field, id, stackIDRegexPattern)
	}
	return nil
}

// ValidateSets validate all stack set fields.
func (s Stack) ValidateSets() error {
	errs := errors.L(
		validateSet("tags", s.Tags),
		validateSet("after", s.After),
		validateSet("before", s.Before),
		validateSet("wants", s.Wants),
		validateSet("wanted_by", s.WantedBy),
	)
	return errs.AsError()
}

func validateSet(field string, set []string) error {
	elems := map[string]struct{}{}
	for _, s := range set {
		if _, ok := elems[s]; ok {
			return errors.E("field %s has duplicate %q element", field, s)
		}
		elems[s] = struct{}{}
	}
	return nil
}

// ValidateWatchPaths validates if the provided watch paths points to regular files
// inside the project repository.
func ValidateWatchPaths(rootdir string, stackpath string, paths []string) (project.Paths, error) {
	var projectPaths project.Paths
	for _, pathstr := range paths {
		var abspath string
		if path.IsAbs(pathstr) {
			abspath = filepath.Join(rootdir, filepath.FromSlash(pathstr))
		} else {
			abspath = filepath.Join(stackpath, filepath.FromSlash(pathstr))
		}
		rel, err := filepath.Rel(rootdir, abspath)
		if err != nil || !filepath.IsLocal(rel) {
			return nil, errors.E("path %s is outside project root", pathstr)
		}
		st, err := os.Stat(abspath)
		if err == nil {
			if st.IsDir() {
				return nil, errors.E("stack.watch must be a list of regular files "+
					"but directory %q was provided", pathstr)
			}

			if !st.Mode().IsRegular() {
				return nil, errors.E("stack.watch must be a list of regular files "+
					"but file %q has mode %s", pathstr, st.Mode())
			}
		}
		projectPaths = append(projectPaths, project.PrjAbsPath(rootdir, abspath))
	}
	return projectPaths, nil
}
