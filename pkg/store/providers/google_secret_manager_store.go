package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	secretmanager "cloud.google.com/go/secretmanager/apiv1"
	secretmanagerpb "cloud.google.com/go/secretmanager/apiv1/secretmanagerpb"
	"github.com/googleapis/gax-go/v2"
	"google.golang.org/api/iterator"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/cloudposse/atmos/internal/gcp"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/store"
)

const (
	gsmOperationTimeout = 30 * time.Second
	gsmKeySeparator     = "_"
)

// SecretIterator abstracts the paging behavior Keys consumes from ListSecrets (just Next). The
// real *secretmanager.SecretIterator satisfies this structurally via its exported Next method --
// its paging state is otherwise unexported, so it can't be constructed by a test double; this
// narrower interface is what makes ListSecrets mockable at all. See gsmClientAdapter, which
// narrows the real SDK client's wider return type to this interface.
type SecretIterator interface {
	Next() (*secretmanagerpb.Secret, error)
}

// GSMClient is the interface that wraps the Google Secret Manager client methods we use.
//
//go:generate go run go.uber.org/mock/mockgen@v0.6.0 -source=$GOFILE -destination=mock_google_secret_manager_store.go -package=providers
type GSMClient interface {
	CreateSecret(ctx context.Context, req *secretmanagerpb.CreateSecretRequest, opts ...gax.CallOption) (*secretmanagerpb.Secret, error)
	AddSecretVersion(ctx context.Context, req *secretmanagerpb.AddSecretVersionRequest, opts ...gax.CallOption) (*secretmanagerpb.SecretVersion, error)
	AccessSecretVersion(ctx context.Context, req *secretmanagerpb.AccessSecretVersionRequest, opts ...gax.CallOption) (*secretmanagerpb.AccessSecretVersionResponse, error)
	GetSecretVersion(ctx context.Context, req *secretmanagerpb.GetSecretVersionRequest, opts ...gax.CallOption) (*secretmanagerpb.SecretVersion, error)
	DeleteSecret(ctx context.Context, req *secretmanagerpb.DeleteSecretRequest, opts ...gax.CallOption) error
	// ListSecrets returns an iterator (unlike the other methods here) rather than a
	// (response, error) pair, matching the underlying secretmanager.Client.ListSecrets signature.
	ListSecrets(ctx context.Context, req *secretmanagerpb.ListSecretsRequest, opts ...gax.CallOption) SecretIterator
	Close() error
}

// gsmClientAdapter adapts the real *secretmanager.Client to GSMClient, narrowing ListSecrets'
// return type from the concrete *secretmanager.SecretIterator to the SecretIterator interface.
// All other GSMClient methods are satisfied by promotion from the embedded client unchanged.
type gsmClientAdapter struct {
	*secretmanager.Client
}

// ListSecrets narrows the embedded client's *secretmanager.SecretIterator to SecretIterator.
func (a *gsmClientAdapter) ListSecrets(ctx context.Context, req *secretmanagerpb.ListSecretsRequest, opts ...gax.CallOption) SecretIterator {
	return a.Client.ListSecrets(ctx, req, opts...)
}

// GSMStore is an implementation of the store.Store interface for Google Secret Manager.
type GSMStore struct {
	client                GSMClient
	projectID             string
	prefix                string
	stackDelimiter        *string
	replication           *secretmanagerpb.Replication
	credentials           *string // Store-level credentials (from options).
	endpoint              string
	endpointInsecure      bool
	withoutAuthentication bool
	secret                bool

	// Identity-based authentication fields.
	identityName string
	authResolver store.AuthContextResolver
	initOnce     sync.Once
	initErr      error
}

// GSMStoreOptions defines the configuration options for Google Secret Manager store.
type GSMStoreOptions struct {
	Prefix                *string   `mapstructure:"prefix"`
	ProjectID             string    `mapstructure:"project_id"`
	StackDelimiter        *string   `mapstructure:"stack_delimiter"`
	Credentials           *string   `mapstructure:"credentials"` // Optional JSON credentials
	Locations             *[]string `mapstructure:"locations"`   // Optional replication locations
	Endpoint              *string   `mapstructure:"endpoint"`
	EndpointURL           *string   `mapstructure:"endpoint_url"`
	EndpointInsecure      bool      `mapstructure:"endpoint_insecure"`
	WithoutAuthentication bool      `mapstructure:"without_authentication"`
}

// Verify that GSMStore implements the store.Store, store.IdentityAwareStore,
// store.DeletableStore, and store.StatusStore interfaces.
var (
	_ store.Store              = (*GSMStore)(nil)
	_ store.IdentityAwareStore = (*GSMStore)(nil)
	_ store.DeletableStore     = (*GSMStore)(nil)
	_ store.StatusStore        = (*GSMStore)(nil)
	_ store.ListableStore      = (*GSMStore)(nil)
	_ store.SecretAwareStore   = (*GSMStore)(nil)
)

// NewGSMStore initializes a new Google Secret Manager store.Store.
// Client initialization is always deferred to first use via ensureClient().
// This allows auth credentials (e.g., GOOGLE_OAUTH_ACCESS_TOKEN) to be
// established after config loading but before the store is actually used.
func NewGSMStore(options GSMStoreOptions, identityName string) (store.Store, error) {
	if options.ProjectID == "" {
		return nil, store.ErrProjectIDRequired
	}

	store := &GSMStore{
		projectID:             options.ProjectID,
		credentials:           options.Credentials,
		endpoint:              firstNonEmptyStringPtr(options.Endpoint, options.EndpointURL),
		endpointInsecure:      options.EndpointInsecure,
		withoutAuthentication: options.WithoutAuthentication,
		identityName:          identityName,
	}

	if options.Prefix != nil {
		store.prefix = *options.Prefix
	}

	if options.StackDelimiter != nil {
		store.stackDelimiter = options.StackDelimiter
	} else {
		defaultDelimiter := "-"
		store.stackDelimiter = &defaultDelimiter
	}

	store.replication = createReplicationFromLocations(options.Locations)

	return store, nil
}

// SetAuthContext implements store.IdentityAwareStore.
// If identityName is non-empty, it overrides the store's identity. Otherwise, the existing identity is preserved.
// The client is dropped when the identity or, for an identity-bound store, the resolver changes (store.Rebind).
func (s *GSMStore) SetAuthContext(resolver store.AuthContextResolver, identityName string) {
	identity, reset := store.Rebind(s.identityName, s.authResolver, identityName, resolver)
	s.authResolver = resolver
	s.identityName = identity
	if reset {
		if s.client != nil {
			if err := s.client.Close(); err != nil {
				log.Trace("Failed to close Google Secret Manager client during rebind", "error", err)
			}
		}
		s.client = nil
		s.initOnce = sync.Once{}
		s.initErr = nil
	}
}

// ResetAuthContext clears all runtime authentication and cached client state.
func (s *GSMStore) ResetAuthContext() {
	defer perf.Track(nil, "providers.GSMStore.ResetAuthContext")()

	if s.client != nil {
		if err := s.client.Close(); err != nil {
			log.Trace("Failed to close Google Secret Manager client during auth reset", "error", err)
		}
	}
	s.authResolver = nil
	s.identityName = ""
	s.client = nil
	s.initOnce = sync.Once{}
	s.initErr = nil
}

// IdentityName returns the configured identity name, if any.
func (s *GSMStore) IdentityName() string {
	return s.identityName
}

// AuthResolver returns the resolver the store obtains credentials from, if bound.
func (s *GSMStore) AuthResolver() store.AuthContextResolver {
	return s.authResolver
}

// initDefaultClient initializes the GCP client using store-level credentials or default credential chain.
func (s *GSMStore) initDefaultClient() error {
	ctx := context.Background()

	clientOpts := gcp.GetClientOptions(s.defaultAuthOptions())

	client, err := secretmanager.NewClient(ctx, clientOpts...)
	if err != nil {
		if client != nil {
			if closeErr := client.Close(); closeErr != nil {
				log.Trace("Failed to close Google Secret Manager client after creation error", "error", closeErr)
			}
		}
		return fmt.Errorf(errWrapFormat, store.ErrCreateClient, err)
	}

	s.client = &gsmClientAdapter{client}

	return nil
}

// initIdentityClient initializes the GCP client using identity-based credentials.
func (s *GSMStore) initIdentityClient() error {
	if s.authResolver == nil {
		return fmt.Errorf("%w: store requires identity %q but no auth resolver was injected", store.ErrIdentityNotConfigured, s.identityName)
	}

	ctx := context.Background()
	authContext, err := s.authResolver.ResolveGCPAuthContext(ctx, s.identityName)
	if err != nil {
		return fmt.Errorf("%w: failed to resolve GCP auth context for identity %q: %w", store.ErrAuthContextNotAvailable, s.identityName, err)
	}

	clientOpts := gcp.GetClientOptions(s.identityAuthOptions(authContext))

	client, err := secretmanager.NewClient(ctx, clientOpts...)
	if err != nil {
		if client != nil {
			if closeErr := client.Close(); closeErr != nil {
				log.Trace("Failed to close Google Secret Manager client after creation error", "error", closeErr)
			}
		}
		return fmt.Errorf(errWrapFormat, store.ErrCreateClient, err)
	}

	s.client = &gsmClientAdapter{client}

	return nil
}

func (s *GSMStore) identityAuthOptions(authContext *store.GCPAuthConfig) gcp.AuthOptions {
	opts := s.defaultAuthOptions()
	if authContext == nil {
		return opts
	}
	if authContext.AccessToken != "" {
		opts.Credentials = ""
		opts.AccessToken = authContext.AccessToken
		opts.TokenExpiry = authContext.TokenExpiry
		return opts
	}
	if authContext.CredentialsFile != "" {
		opts.Credentials = authContext.CredentialsFile
	}
	return opts
}

// defaultAuthOptions builds the GCP AuthOptions for this store from its configured
// credentials, endpoint, insecure-endpoint flag, and without-authentication flag.
func (s *GSMStore) defaultAuthOptions() gcp.AuthOptions {
	return gcp.AuthOptions{
		Credentials:           gcp.GetCredentialsFromStore(s.credentials),
		Endpoint:              s.endpoint,
		EndpointInsecure:      s.endpointInsecure,
		WithoutAuthentication: s.withoutAuthentication,
	}
}

// ensureClient lazily initializes the GCP client if it hasn't been initialized yet.
// The client-nil check is inside initOnce.Do to avoid a data race between the
// unsynchronized read and the write that happens inside Do on another goroutine.
func (s *GSMStore) ensureClient() error {
	s.initOnce.Do(func() {
		if s.client != nil {
			return // Already initialized (eager init path).
		}
		if s.identityName == "" {
			s.initErr = s.initDefaultClient()
		} else {
			s.initErr = s.initIdentityClient()
		}
	})

	return s.initErr
}

// createReplicationFromLocations builds a replication config: automatic if no locations, user-managed otherwise.
func createReplicationFromLocations(locations *[]string) *secretmanagerpb.Replication {
	if locations == nil || len(*locations) == 0 {
		return &secretmanagerpb.Replication{
			Replication: &secretmanagerpb.Replication_Automatic_{
				Automatic: &secretmanagerpb.Replication_Automatic{},
			},
		}
	} else {
		replicas := make([]*secretmanagerpb.Replication_UserManaged_Replica, len(*locations))
		for i, location := range *locations {
			replicas[i] = &secretmanagerpb.Replication_UserManaged_Replica{
				Location: location,
			}
		}

		return &secretmanagerpb.Replication{
			Replication: &secretmanagerpb.Replication_UserManaged_{
				UserManaged: &secretmanagerpb.Replication_UserManaged{
					Replicas: replicas,
				},
			},
		}
	}
}

// getKey generates a key for the Google Secret Manager.
func (s *GSMStore) getKey(stack string, component string, key string) (string, error) {
	if s.stackDelimiter == nil {
		return "", store.ErrStackDelimiterNotSet
	}

	baseKey, err := getKey(s.prefix, *s.stackDelimiter, stack, component, key, gsmKeySeparator)
	if err != nil {
		return "", fmt.Errorf(errWrapFormat, store.ErrGetKey, err)
	}

	// Replace any remaining slashes with underscores as Secret Manager doesn't allow slashes
	baseKey = strings.ReplaceAll(baseKey, "/", gsmKeySeparator)
	// Remove any double underscores that might have been created
	baseKey = strings.ReplaceAll(baseKey, gsmKeySeparator+gsmKeySeparator, gsmKeySeparator)
	// Trim any leading or trailing underscores
	baseKey = strings.Trim(baseKey, gsmKeySeparator)

	return baseKey, nil
}

// createSecret creates a new secret in Google Secret Manager, returning an existing one if already present.
func (s *GSMStore) createSecret(ctx context.Context, secretID string) (*secretmanagerpb.Secret, error) {
	parent := fmt.Sprintf("projects/%s", s.projectID)
	createSecretReq := &secretmanagerpb.CreateSecretRequest{
		Parent:   parent,
		SecretId: secretID,
		Secret: &secretmanagerpb.Secret{
			Replication: s.replication,
		},
	}

	secret, err := s.client.CreateSecret(ctx, createSecretReq)
	if err != nil {
		if st, ok := status.FromError(err); ok {
			switch st.Code() {
			case codes.AlreadyExists:
				return &secretmanagerpb.Secret{
					Name: fmt.Sprintf("projects/%s/secrets/%s", s.projectID, secretID),
				}, nil
			case codes.NotFound:
				return nil, fmt.Errorf(errWrapFormatWithID, store.ErrResourceNotFound, fmt.Sprintf("projects/%s/secrets/%s", s.projectID, secretID), err)
			case codes.PermissionDenied:
				return nil, fmt.Errorf(errWrapFormatWithID, store.ErrPermissionDenied, fmt.Sprintf("project %s", s.projectID), err)
			}
		}
		return nil, fmt.Errorf(errWrapFormat, store.ErrCreateSecret, err)
	}
	return secret, nil
}

// addSecretVersion adds a new version with the given value to an existing secret.
func (s *GSMStore) addSecretVersion(ctx context.Context, secret *secretmanagerpb.Secret, value string) error {
	addVersionReq := &secretmanagerpb.AddSecretVersionRequest{
		Parent: secret.GetName(),
		Payload: &secretmanagerpb.SecretPayload{
			Data: []byte(value),
		},
	}

	_, err := s.client.AddSecretVersion(ctx, addVersionReq)
	if err != nil {
		if st, ok := status.FromError(err); ok {
			switch st.Code() {
			case codes.NotFound:
				return fmt.Errorf(errWrapFormatWithID, store.ErrResourceNotFound, secret.GetName(), err)
			case codes.PermissionDenied:
				return fmt.Errorf(errWrapFormatWithID, store.ErrPermissionDenied, secret.GetName(), err)
			}
		}
		return fmt.Errorf(errWrapFormat, store.ErrAddSecretVersion, err)
	}
	return nil
}

// Set stores a key-value pair in Google Secret Manager. An empty stack and/or component is
// permitted: scoped secret coordinates (stack/global scope) omit those path segments.
func (s *GSMStore) Set(stack string, component string, key string, value any) error {
	if key == "" {
		return store.ErrEmptyKey
	}
	if value == nil {
		return fmt.Errorf("%w for key %s in stack %s component %s", store.ErrNilValue, key, stack, component)
	}

	if err := s.ensureClient(); err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), gsmOperationTimeout)
	defer cancel()

	strValue, err := marshalGSMValue(value, s.secret)
	if err != nil {
		return fmt.Errorf(errWrapFormat, store.ErrSerializeJSON, err)
	}

	// Get the secret ID using getKey
	secretID, err := s.getKey(stack, component, key)
	if err != nil {
		return fmt.Errorf(errWrapFormat, store.ErrGetKey, err)
	}

	secret, err := s.createSecret(ctx, secretID)
	if err != nil {
		return err
	}

	if err := s.addSecretVersion(ctx, secret, strValue); err != nil {
		return err
	}

	return nil
}

// SetSecret implements SecretAwareStore. Secret string values are written verbatim so
// `atmos secret set` round-trips through `!secret ... | raw`; structured values remain JSON.
func (s *GSMStore) SetSecret(secret bool) {
	s.secret = secret
}

func marshalGSMValue(value any, rawStrings bool) (string, error) {
	if rawStrings {
		if text, ok := value.(string); ok {
			return text, nil
		}
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

// Get retrieves a value by key from Google Secret Manager. An empty stack and/or component is
// permitted: scoped secret coordinates (stack/global scope) omit those path segments.
func (s *GSMStore) Get(stack string, component string, key string) (any, error) {
	payload, err := s.getRaw(stack, component, key)
	if err != nil {
		return nil, err
	}

	var unmarshalled interface{}
	// Intentionally ignoring JSON unmarshal error to handle legacy or 3rd-party secrets that might not be JSON-encoded
	if err := json.Unmarshal([]byte(payload), &unmarshalled); err != nil {
		// If it's not valid JSON, return the raw string value
		return payload, nil
	}
	return unmarshalled, nil
}

func (s *GSMStore) getRaw(stack string, component string, key string) (string, error) {
	if key == "" {
		return "", store.ErrEmptyKey
	}

	if err := s.ensureClient(); err != nil {
		return "", err
	}

	ctx, cancel := context.WithTimeout(context.Background(), gsmOperationTimeout)
	defer cancel()

	// Get the secret ID using getKey
	secretID, err := s.getKey(stack, component, key)
	if err != nil {
		return "", fmt.Errorf(errWrapFormat, store.ErrGetKey, err)
	}

	// Build the resource name for the latest version
	name := fmt.Sprintf("projects/%s/secrets/%s/versions/latest", s.projectID, secretID)

	// Access the secret version
	result, err := s.client.AccessSecretVersion(ctx, &secretmanagerpb.AccessSecretVersionRequest{
		Name: name,
	})
	if err != nil {
		st, ok := status.FromError(err)
		if ok {
			switch st.Code() {
			case codes.NotFound:
				return "", fmt.Errorf(errWrapFormatWithID, store.ErrResourceNotFound, secretID, err)
			case codes.PermissionDenied:
				return "", fmt.Errorf(errWrapFormatWithID, store.ErrPermissionDenied, fmt.Sprintf("secret %s", secretID), err)
			}
		}
		return "", fmt.Errorf(errWrapFormat, store.ErrAccessSecret, err)
	}
	return string(result.Payload.Data), nil
}

// GetRaw retrieves the original Secret Manager payload without JSON decoding.
func (s *GSMStore) GetRaw(stack string, component string, key string) (string, error) {
	defer perf.Track(nil, "providers.GSMStore.GetRaw")()

	value, err := s.getRaw(stack, component, key)
	if err != nil {
		return "", err
	}
	return value, nil
}

// Delete removes a secret (and all its versions) from Google Secret Manager for the given
// stack, component, and key. An empty stack and/or component is permitted: scoped secret
// coordinates (stack/global scope) omit those path segments.
func (s *GSMStore) Delete(stack string, component string, key string) error {
	if key == "" {
		return store.ErrEmptyKey
	}

	if err := s.ensureClient(); err != nil {
		return err
	}

	secretID, err := s.getKey(stack, component, key)
	if err != nil {
		return fmt.Errorf(errWrapFormat, store.ErrGetKey, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), gsmOperationTimeout)
	defer cancel()

	name := fmt.Sprintf("projects/%s/secrets/%s", s.projectID, secretID)
	err = s.client.DeleteSecret(ctx, &secretmanagerpb.DeleteSecretRequest{
		Name: name,
	})
	if err != nil {
		if st, ok := status.FromError(err); ok {
			switch st.Code() {
			case codes.NotFound:
				return fmt.Errorf(errWrapFormatWithID, store.ErrResourceNotFound, secretID, err)
			case codes.PermissionDenied:
				return fmt.Errorf(errWrapFormatWithID, store.ErrPermissionDenied, fmt.Sprintf("secret %s", secretID), err)
			}
		}
		return fmt.Errorf(errWrapFormatWithID, store.ErrDeleteSecret, secretID, err)
	}

	return nil
}

// Has reports whether a secret exists for the given stack, component, and key. It queries the
// latest version's metadata via GetSecretVersion, which does NOT access or decrypt the secret
// payload. A not-found result maps to false; any other error is propagated.
func (s *GSMStore) Has(stack string, component string, key string) (bool, error) {
	if key == "" {
		return false, store.ErrEmptyKey
	}

	if err := s.ensureClient(); err != nil {
		return false, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), gsmOperationTimeout)
	defer cancel()

	// Get the secret ID using getKey.
	secretID, err := s.getKey(stack, component, key)
	if err != nil {
		return false, fmt.Errorf(errWrapFormat, store.ErrGetKey, err)
	}

	// Build the resource name for the latest version, matching Get's naming scheme.
	name := fmt.Sprintf("projects/%s/secrets/%s/versions/latest", s.projectID, secretID)

	// Fetch only the version metadata; this avoids accessing/decrypting the payload.
	_, err = s.client.GetSecretVersion(ctx, &secretmanagerpb.GetSecretVersionRequest{
		Name: name,
	})
	if err != nil {
		st, ok := status.FromError(err)
		if ok {
			switch st.Code() {
			case codes.NotFound:
				return false, nil
			case codes.PermissionDenied:
				return false, fmt.Errorf(errWrapFormatWithID, store.ErrPermissionDenied, fmt.Sprintf("secret %s", secretID), err)
			}
		}
		return false, fmt.Errorf(errWrapFormat, store.ErrAccessSecret, err)
	}

	// The existence of the version means the secret is initialized.
	return true, nil
}

// Keys lists the secret names under a stack/component scope (or globally when both are empty),
// via Secret Manager's ListSecrets. Its filter field is a substring/wildcard match, not a
// guaranteed prefix, so each returned secret ID is also verified client-side before its prefix
// is stripped.
func (s *GSMStore) Keys(stack string, component string) ([]string, error) {
	if s.stackDelimiter == nil {
		return nil, store.ErrStackDelimiterNotSet
	}

	if err := s.ensureClient(); err != nil {
		return nil, err
	}

	prefix := getKeyPrefix(s.prefix, *s.stackDelimiter, stack, component, gsmKeySeparator)

	ctx, cancel := context.WithTimeout(context.Background(), gsmOperationTimeout)
	defer cancel()

	req := &secretmanagerpb.ListSecretsRequest{
		Parent: fmt.Sprintf("projects/%s", s.projectID),
	}
	if prefix != "" {
		req.Filter = fmt.Sprintf("name:%s*", prefix)
	}

	it := s.client.ListSecrets(ctx, req)
	var names []string
	for {
		secret, err := it.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf(errWrapFormatWithID, store.ErrListGoogleSecrets, prefix, err)
		}
		names = append(names, gsmSecretNames(secret, prefix)...)
	}

	return names, nil
}

// gsmSecretNames extracts a secret's ID from its full resource name
// ("projects/{project}/secrets/{secret_id}") and, if it matches prefix, returns the key with
// prefix stripped. GSM's list filter is a substring/wildcard match, not a guaranteed prefix, so
// this verifies the match client-side before trusting it -- against prefix+gsmKeySeparator, not
// the bare prefix, so a same-level sibling that merely shares a character prefix (e.g.
// "prod_api-backup" for scope "prod_api") is excluded rather than returned unstripped. Split out
// as a pure function (no SDK iterator involved) because secretmanager.SecretIterator cannot be
// constructed outside its own package -- its paging state is unexported -- so this is the
// unit-testable half of Keys.
func gsmSecretNames(secret *secretmanagerpb.Secret, prefix string) []string {
	parts := strings.Split(secret.GetName(), "/")
	secretID := parts[len(parts)-1]
	if prefix == "" {
		return []string{secretID}
	}
	name, ok := strings.CutPrefix(secretID, prefix+gsmKeySeparator)
	if !ok || name == "" {
		return nil
	}
	return []string{name}
}

// GetKey retrieves a secret value directly by its key name, without stack/component scoping.
func (s *GSMStore) GetKey(key string) (interface{}, error) {
	if key == "" {
		return nil, store.ErrEmptyKey
	}

	if err := s.ensureClient(); err != nil {
		return nil, err
	}

	// Use the key directly as the secret name without any prefix transformation.
	// This allows !store.get to access arbitrary keys as-is, per documentation.
	secretName := key

	// Construct the full secret name
	fullSecretName := fmt.Sprintf("projects/%s/secrets/%s/versions/latest", s.projectID, secretName)

	ctx, cancel := context.WithTimeout(context.Background(), gsmOperationTimeout)
	defer cancel()

	// Access the secret version
	resp, err := s.client.AccessSecretVersion(ctx, &secretmanagerpb.AccessSecretVersionRequest{
		Name: fullSecretName,
	})
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return nil, fmt.Errorf(errWrapFormatWithID, store.ErrResourceNotFound, secretName, err)
		}
		return nil, fmt.Errorf(errWrapFormat, store.ErrAccessSecret, err)
	}

	if resp.Payload == nil || resp.Payload.Data == nil {
		return "", nil
	}

	// Try to unmarshal as JSON first, fallback to string if it fails.
	var result interface{}
	if jsonErr := json.Unmarshal(resp.Payload.Data, &result); jsonErr != nil {
		// If JSON unmarshaling fails, return as string.
		return string(resp.Payload.Data), nil
	}
	return result, nil
}

func init() {
	store.Register(store.KindGCPSecret, buildGSMStore)
}

// buildGSMStore is the store.StoreFactory for Google Secret Manager stores.
func buildGSMStore(_ string, config store.StoreConfig) (store.Store, error) {
	var opts GSMStoreOptions
	if err := parseOptions(config.Options, &opts); err != nil {
		return nil, fmt.Errorf(errFormat, store.ErrParseGSMOptions, err)
	}

	return NewGSMStore(opts, config.Identity)
}
