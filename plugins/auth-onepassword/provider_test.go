package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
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
	for _, ref := range []string{"op://vault/first/key", "op://vault/second/key"} {
		value, err := p.lookup(t.Context(), "chosen", ref)
		if value != ref || err != nil {
			t.Fatal(value, err)
		}
	}
	if _, err := p.lookup(t.Context(), "other", "op://vault/item/key"); err == nil || opens != 1 {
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
			_, err := p.lookup(t.Context(), "account", "op://vault/item/key")
			if err == nil || !strings.Contains(err.Error(), cause) || !strings.Contains(err.Error(), "Integrate with other apps") || opens != 1 {
				t.Fatal(err, opens)
			}
		}
	}
}

func TestLookupFailureClassification(t *testing.T) {
	for _, tc := range []struct {
		cause   string
		missing bool
	}{
		{"account not found", false}, {"desktop app locked", false}, {"item not found", true},
	} {
		p := provider{resolve: func(context.Context, string) (string, error) { return "", errors.New(tc.cause) }}
		_, err := p.lookup(t.Context(), "", "op://vault/item/key")
		if err == nil || (status.Code(err) == codes.NotFound) != tc.missing {
			t.Fatal(tc.cause, err)
		}
		if !tc.missing && !strings.Contains(err.Error(), tc.cause) {
			t.Fatal(err)
		}
	}
}

func TestMissingDiscoveryCLI(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := openDesktop(t.Context(), "")
	if err == nil || !strings.Contains(err.Error(), "OP_ACCOUNT") {
		t.Fatal(err)
	}
}
