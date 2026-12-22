package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	onepassword "github.com/1password/onepassword-sdk-go"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pluginv1 "github.com/cloudposse/atmos/sdk/proto/atmos/plugin/v1"
)

func TestAccountSelection(t *testing.T) {
	id, err := selectAccount([]byte(`[{"url":"personal.test","account_uuid":"aaa"}]`))
	if err != nil || id != "aaa" {
		t.Fatal(id, err)
	}
	_, err = selectAccount([]byte(`[{"url":"personal.test","account_uuid":"aaa"},{"url":"work.test","account_uuid":"bbb"}]`))
	for _, hint := range []string{"personal.test", "work.test", "aaa", "bbb", "OP_ACCOUNT", "options.account"} {
		if err == nil || !strings.Contains(err.Error(), hint) {
			t.Fatal(err)
		}
	}
	for _, raw := range []string{"[]", "invalid", "[{}]"} {
		if _, err = selectAccount([]byte(raw)); err == nil {
			t.Fatal(raw)
		}
	}
}

func TestDesktopSession(t *testing.T) {
	opens := 0
	p := provider{open: func(_ context.Context, account string) (resolveFunc, error) {
		opens++
		if account != "chosen" {
			t.Fatal(account)
		}
		return func(_ context.Context, ref string) (string, error) { return ref, nil }, nil
	}}
	var events []*pluginv1.AuthenticateEvent
	send := func(event *pluginv1.AuthenticateEvent) error { events = append(events, event); return nil }
	for _, ref := range []string{"op://vault/first/key", "op://vault/second/key"} {
		value, err := p.lookup(t.Context(), "chosen", ref, send)
		if value != ref || err != nil {
			t.Fatal(value, err)
		}
	}
	if len(events) != 2 || events[0].GetInteraction().GetKind() != "onepassword-approval" || events[1].GetProgress().GetMessage() != "onepassword-approved" {
		t.Fatal(events)
	}
	if _, err := p.lookup(t.Context(), "other", "op://vault/item/key", discardEvent); err == nil || opens != 1 {
		t.Fatal(opens, err)
	}
}

func TestDesktopFailure(t *testing.T) {
	for _, cause := range []string{"app not running", "app locked", "SDK integration disabled", "approval denied"} {
		opens := 0
		p := provider{open: func(context.Context, string) (resolveFunc, error) {
			opens++
			return nil, desktopError(errors.New(cause))
		}}
		for range 2 {
			_, err := p.lookup(t.Context(), "account", "op://vault/item/key", discardEvent)
			if err == nil || !strings.Contains(err.Error(), cause) || !strings.Contains(err.Error(), "Integrate with other apps") || opens != 1 {
				t.Fatal(err, opens)
			}
		}
	}
}

func discardEvent(*pluginv1.AuthenticateEvent) error { return nil }

func TestLookupFailureClassification(t *testing.T) {
	for _, kind := range []onepassword.ResolveReferenceErrorTypes{"itemNotFound", "vaultNotFound", "fieldNotFound", "noMatchingSections", "tooManyVaults", "other"} {
		_, err := referenceValue(onepassword.Response[onepassword.ResolvedReference, onepassword.ResolveReferenceError]{Error: &onepassword.ResolveReferenceError{Type: kind}})
		missing := kind != "tooManyVaults" && kind != "other"
		if err == nil || (status.Code(err) == codes.NotFound) != missing {
			t.Fatal(kind, err)
		}
	}
}

func TestMissingDiscoveryCLI(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := (&provider{}).initialize(t.Context(), "", discardEvent)
	if err == nil || !strings.Contains(err.Error(), "OP_ACCOUNT") {
		t.Fatal(err)
	}
}
