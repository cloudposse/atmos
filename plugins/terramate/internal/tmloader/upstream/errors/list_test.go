// Copyright 2023 Terramate GmbH
// SPDX-License-Identifier: MPL-2.0

package errors_test

import (
	stderrors "errors"
	stdfmt "fmt"
	"testing"

	"github.com/cloudposse/atmos/plugins/terramate/internal/tmloader/upstream/errors"
	"github.com/google/go-cmp/cmp"
	"github.com/stretchr/testify/require"
	"github.com/terramate-io/hcl/v2"
)

func TestEmptyErrorListReturnsEmptyErrors(t *testing.T) {
	t.Parallel()
	e := errors.L()
	errs := e.Errors()

	require.Equal(t, 0, len(errs))
}

func TestErrorListReturnsAllErrors(t *testing.T) {
	t.Parallel()
	// This test was updated to reflect the changed API of errors.List.Errors().
	// Now it doesn't ignore errors anymore.

	e := errors.L()

	require.Equal(t, 0, len(e.Errors()))

	notIgnored := stderrors.New("not ignored")
	e.Append(E("one"))
	e.Append(stdfmt.Errorf("wrapped: %w", E("two")))
	e.Append(notIgnored)
	e.Append(E("three"))

	errs := e.Errors()

	require.Equal(t, 4, len(errs))
	require.ErrorIs(t, errs[0], E("one"))
	require.ErrorIs(t, errs[1], E("two"))
	require.ErrorIs(t, errs[2], notIgnored)
	require.ErrorIs(t, errs[3], E("three"))
}

func TestEmptyErrorListStringRepresentationIsEmpty(t *testing.T) {
	t.Parallel()
	errs := errors.L()
	require.Equal(t, "", errs.Error())
	require.Equal(t, "", errs.Detailed())
}

func TestEmptyErrorListAsErrorIsNil(t *testing.T) {
	t.Parallel()
	errs := errors.L()
	err := errs.AsError()
	if err != nil {
		t.Fatalf("got error %v but want nil", err)
	}
}

func TestErrorListIgnoresNilErrors(t *testing.T) {
	t.Parallel()
	errs := errors.L(nil, nil)
	errs.Append(nil)
	err := errs.AsError()
	if err != nil {
		t.Fatalf("got error %v but want nil", err)
	}
}

func TestErrorListFlattensAllDiagnostics(t *testing.T) {
	t.Parallel()
	const (
		detail1 = "error 1"
		detail2 = "error 2"
	)
	var (
		range1 = hcl.Range{
			Filename: "file1.tm",
			Start:    hcl.Pos{Line: 1, Column: 5, Byte: 3},
			End:      hcl.Pos{Line: 1, Column: 10, Byte: 13},
		}

		range2 = hcl.Range{
			Filename: "file2.tm",
			Start:    hcl.Pos{Line: 2, Column: 6, Byte: 4},
			End:      hcl.Pos{Line: 2, Column: 11, Byte: 14},
		}
	)
	diags := hcl.Diagnostics{
		&hcl.Diagnostic{
			Detail:   detail1,
			Severity: hcl.DiagError,
			Subject:  &range1,
		},
		&hcl.Diagnostic{
			Detail:   detail2,
			Severity: hcl.DiagError,
			Subject:  &range2,
		},
	}

	errs := errors.L()
	errs.Append(diags)

	wantErrs := []error{
		errors.E(detail1, range1),
		errors.E(detail2, range2),
	}
	gotErrs := errs.Errors()

	if diff := cmp.Diff(gotErrs, wantErrs); diff != "" {
		t.Fatalf("-(got) +(want):\n%s", diff)
	}
}

func TestErrorListFlattensOtherErrorList(t *testing.T) {
	t.Parallel()
	const (
		kind1 errors.Kind = "kind1"
		kind2 errors.Kind = "kind2"
		kind3 errors.Kind = "kind3"
	)

	error1 := errors.E(kind1)
	error2 := errors.E(kind2)
	error3 := errors.E(kind3)

	errs := errors.L(error1)
	errs.Append(errors.L(error2, error3))

	wantErrs := []error{error1, error2, error3}
	gotErrs := errs.Errors()

	if diff := cmp.Diff(gotErrs, wantErrs); diff != "" {
		t.Fatalf("-(got) +(want):\n%s", diff)
	}
}

func TestErrorListsWithMatchingErrors(t *testing.T) {
	t.Parallel()
	const (
		kind1 errors.Kind = "kind1"
		kind2 errors.Kind = "kind2"
		kind3 errors.Kind = "kind3"
	)

	t.Run("empty list match", func(t *testing.T) {
		require.True(t, errors.Is(errors.L(), errors.L()))
	})

	errs1 := errors.L(errors.E(kind1), errors.E(kind2), errors.E(kind3))

	t.Run("exact errors match", func(t *testing.T) {
		errs2 := errors.L(errors.E(kind1), errors.E(kind2), errors.E(kind3))
		require.True(t, errors.Is(errs1, errs2))
	})

	t.Run("wrong order doesnt match", func(t *testing.T) {
		errs2 := errors.L(errors.E(kind2), errors.E(kind1), errors.E(kind3))
		require.True(t, !errors.Is(errs1, errs2))
	})

	t.Run("partial doesnt match", func(t *testing.T) {
		require.True(t, !errors.Is(errs1, errors.L(errors.E(kind1))))
	})
}

func TestErrorListStringDetailedPresentation(t *testing.T) {
	t.Parallel()
	errs := errors.L(E("one"))
	require.Equal(t, "error list:\n\t-one", errs.Detailed())

	errs.Append(stderrors.New("two"))
	require.Equal(t, "error list:\n\t-one\n\t-two", errs.Detailed())
}
