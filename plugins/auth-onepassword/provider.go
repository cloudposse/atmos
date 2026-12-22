package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"sync"

	onepassword "github.com/1password/onepassword-sdk-go"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"

	pluginv1 "github.com/cloudposse/atmos/sdk/proto/atmos/plugin/v1"
)

type resolveFunc func(context.Context, string) (string, error)

// The native SDK binds its shared library to the first account in a process.
type provider struct {
	pluginv1.UnimplementedAuthProviderServer
	open    func(context.Context, string) (resolveFunc, error)
	mu      sync.Mutex
	account string
	resolve resolveFunc
	initErr error
}

func selectAccount(data []byte) (string, error) {
	var accounts []struct {
		ID  string `json:"account_uuid"`
		URL string `json:"url"`
	}
	if json.Unmarshal(data, &accounts) != nil || len(accounts) == 0 {
		return "", errors.New("no 1Password accounts discovered: open and unlock 1Password, enable CLI integration or set options.account or OP_ACCOUNT")
	}
	var choices []string
	for _, a := range accounts {
		if a.ID == "" {
			return "", errors.New("op did not return account UUIDs: set options.account or OP_ACCOUNT to the desktop account name")
		}
		choices = append(choices, fmt.Sprintf("%s (%s)", a.URL, a.ID))
	}
	if len(accounts) > 1 {
		return "", fmt.Errorf("multiple 1Password accounts: %s. Set options.account or OP_ACCOUNT to a name or UUID", strings.Join(choices, ", "))
	}
	return accounts[0].ID, nil
}

type sendEvent func(*pluginv1.AuthenticateEvent) error

func (p *provider) initialize(ctx context.Context, account string, send sendEvent) (resolveFunc, error) {
	if account == "" {
		data, err := exec.CommandContext(ctx, "op", "account", "list", "--format=json").Output()
		if err != nil {
			return nil, errors.New("cannot list 1Password accounts: install op, open and unlock the app and enable CLI integration, or set options.account or OP_ACCOUNT")
		}
		account, err = selectAccount(data)
		if err != nil {
			return nil, err
		}
	}
	if err := send(&pluginv1.AuthenticateEvent{Event: &pluginv1.AuthenticateEvent_Interaction{Interaction: &pluginv1.Interaction{Kind: "onepassword-approval"}}}); err != nil {
		return nil, err
	}
	resolve, err := p.open(ctx, account)
	if err != nil {
		return nil, err
	}
	return resolve, send(&pluginv1.AuthenticateEvent{Event: &pluginv1.AuthenticateEvent_Progress{Progress: &pluginv1.Progress{Message: "onepassword-approved"}}})
}

func openDesktop(ctx context.Context, account string) (resolveFunc, error) {
	client, err := onepassword.NewClient(ctx, onepassword.WithDesktopAppIntegration(account), onepassword.WithIntegrationInfo("Atmos", description().GetPluginVersion()))
	if err != nil {
		return nil, desktopError(err)
	}
	return func(ctx context.Context, ref string) (string, error) {
		// The SDK finalizer releases the native session when the outer client dies.
		defer runtime.KeepAlive(client)
		response, err := client.Secrets().ResolveAll(ctx, []string{ref})
		if err != nil {
			return "", err
		}
		return referenceValue(response.IndividualResponses[ref])
	}, nil
}

func referenceValue(response onepassword.Response[onepassword.ResolvedReference, onepassword.ResolveReferenceError]) (string, error) {
	if response.Error != nil {
		switch response.Error.Type {
		case onepassword.ResolveReferenceErrorTypeVariantFieldNotFound, onepassword.ResolveReferenceErrorTypeVariantVaultNotFound, onepassword.ResolveReferenceErrorTypeVariantItemNotFound, onepassword.ResolveReferenceErrorTypeVariantNoMatchingSections:
			return "", status.Error(codes.NotFound, "1Password reference not found")
		default:
			return "", fmt.Errorf("1Password reference error: %s", response.Error.Type)
		}
	}
	if response.Content == nil {
		return "", errors.New("missing SDK response for 1Password reference")
	}
	return response.Content.Secret, nil
}

func desktopError(err error) error {
	return fmt.Errorf("1Password desktop: %w. Start and unlock 1Password, check the account and enable Settings > Developer > Integrate with other apps", err)
}

func (p *provider) lookup(ctx context.Context, account, reference string, send sendEvent) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.resolve == nil && p.initErr == nil {
		p.account = account
		p.resolve, p.initErr = p.initialize(ctx, account, send)
	}
	if account != p.account {
		return "", errors.New("1Password desktop account changed during session")
	}
	if p.initErr != nil {
		return "", p.initErr
	}
	value, err := p.resolve(ctx, reference)
	if err != nil && status.Code(err) != codes.NotFound {
		return "", desktopError(err)
	}
	return value, err
}

func (*provider) Validate(_ context.Context, r *pluginv1.ProviderRequest) (*pluginv1.ValidateResponse, error) {
	if r.GetKind() != "onepassword/desktop" || !strings.HasPrefix(r.GetSpec().GetFields()["reference"].GetStringValue(), "op://") {
		return nil, status.Error(codes.InvalidArgument, "expected a 1Password op:// reference")
	}
	return &pluginv1.ValidateResponse{}, nil
}

func (p *provider) Authenticate(r *pluginv1.ProviderRequest, s grpc.ServerStreamingServer[pluginv1.AuthenticateEvent]) error {
	if _, err := p.Validate(s.Context(), r); err != nil {
		return err
	}
	fields := r.GetSpec().GetFields()
	value, err := p.lookup(s.Context(), fields["account"].GetStringValue(), fields["reference"].GetStringValue(), s.Send)
	if status.Code(err) == codes.NotFound {
		return err
	}
	if err != nil {
		return status.Error(codes.Unauthenticated, err.Error())
	}
	data, err := structpb.NewStruct(map[string]any{"value": value})
	if err != nil {
		return status.Error(codes.Internal, "invalid secret encoding")
	}
	return s.Send(&pluginv1.AuthenticateEvent{Event: &pluginv1.AuthenticateEvent_Result{Result: &pluginv1.Credentials{Type: "secret-values/v1", Data: data}}})
}
