package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/aws/aws-sdk-go-v2/service/ssm/types"
	"github.com/aws/aws-sdk-go-v2/service/sts"

	"github.com/cloudposse/atmos/pkg/auth/cloud/aws/autherrors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/store"
)

// SSMStore is an implementation of the store.Store interface for AWS SSM Parameter store.Store.
type SSMStore struct {
	client         SSMClient
	prefix         string
	stackDelimiter *string
	awsConfig      *aws.Config
	readRoleArn    *string
	writeRoleArn   *string
	endpoint       string
	newSTSClient   func(cfg aws.Config) STSClient
	newSSMClient   func(cfg aws.Config) SSMClient

	// Identity-based authentication fields.
	identityName string
	authResolver store.AuthContextResolver
	region       string
	initOnce     sync.Once
	initErr      error

	// secret indicates this store is used as a secret backend; when true, writes use the
	// SecureString (KMS-encrypted) parameter type and reads request decryption.
	secret bool
}

type SSMStoreOptions struct {
	Prefix         *string `mapstructure:"prefix"`
	Region         string  `mapstructure:"region"`
	StackDelimiter *string `mapstructure:"stack_delimiter"`
	ReadRoleArn    *string `mapstructure:"read_role_arn"`
	WriteRoleArn   *string `mapstructure:"write_role_arn"`
	Endpoint       *string `mapstructure:"endpoint"`
	EndpointURL    *string `mapstructure:"endpoint_url"`
}

// Ensure SSMStore implements the store.Store and related interfaces.
var (
	_ store.Store              = (*SSMStore)(nil)
	_ store.IdentityAwareStore = (*SSMStore)(nil)
	_ store.DeletableStore     = (*SSMStore)(nil)
	_ store.StatusStore        = (*SSMStore)(nil)
	_ store.SecretAwareStore   = (*SSMStore)(nil)
	_ store.ListableStore      = (*SSMStore)(nil)
)

// SSMClient interface allows us to mock the AWS SSM client.
//
//go:generate go run go.uber.org/mock/mockgen@v0.6.0 -source=$GOFILE -destination=mock_aws_ssm_param_store.go -package=providers
type SSMClient interface {
	PutParameter(ctx context.Context, params *ssm.PutParameterInput, optFns ...func(*ssm.Options)) (*ssm.PutParameterOutput, error)
	GetParameter(ctx context.Context, params *ssm.GetParameterInput, optFns ...func(*ssm.Options)) (*ssm.GetParameterOutput, error)
	DeleteParameter(ctx context.Context, params *ssm.DeleteParameterInput, optFns ...func(*ssm.Options)) (*ssm.DeleteParameterOutput, error)
	GetParametersByPath(ctx context.Context, params *ssm.GetParametersByPathInput, optFns ...func(*ssm.Options)) (*ssm.GetParametersByPathOutput, error)
}

// STSClient interface allows us to mock the AWS STS client.
type STSClient interface {
	AssumeRole(ctx context.Context, params *sts.AssumeRoleInput, optFns ...func(*sts.Options)) (*sts.AssumeRoleOutput, error)
}

// NewSSMStore initializes a new SSMStore.
// Client initialization is deferred until first use so callers can inject an auth resolver
// after config load and before the first backend operation.
func NewSSMStore(options SSMStoreOptions, identityName string) (store.Store, error) {
	if options.Region == "" {
		return nil, store.ErrRegionRequired
	}

	store := &SSMStore{
		region:       options.Region,
		identityName: identityName,
		endpoint:     firstNonEmptyStringPtr(options.Endpoint, options.EndpointURL),
		newSTSClient: func(cfg aws.Config) STSClient {
			return sts.NewFromConfig(cfg)
		},
		newSSMClient: func(cfg aws.Config) SSMClient {
			return ssm.NewFromConfig(cfg)
		},
	}

	if options.Prefix != nil {
		store.prefix = *options.Prefix
	}

	if options.StackDelimiter != nil {
		store.stackDelimiter = options.StackDelimiter
	} else {
		store.stackDelimiter = aws.String("-")
	}

	if options.ReadRoleArn != nil {
		store.readRoleArn = options.ReadRoleArn
	}
	if options.WriteRoleArn != nil {
		store.writeRoleArn = options.WriteRoleArn
	}

	return store, nil
}

// SetAuthContext implements store.IdentityAwareStore.
// If identityName is non-empty, it overrides the store's identity. Otherwise, the existing identity is preserved.
// The client is dropped when the identity or, for an identity-bound store, the resolver changes (store.Rebind).
func (s *SSMStore) SetAuthContext(resolver store.AuthContextResolver, identityName string) {
	identity, reset := store.Rebind(s.identityName, s.authResolver, identityName, resolver)
	s.authResolver = resolver
	s.identityName = identity
	if reset {
		s.client = nil
		s.awsConfig = nil
		s.initOnce = sync.Once{}
		s.initErr = nil
	}
}

// ResetAuthContext clears all runtime authentication and cached client state.
func (s *SSMStore) ResetAuthContext() {
	defer perf.Track(nil, "providers.SSMStore.ResetAuthContext")()

	s.authResolver = nil
	s.identityName = ""
	s.client = nil
	s.awsConfig = nil
	s.initOnce = sync.Once{}
	s.initErr = nil
}

// IdentityName returns the configured identity name, if any.
func (s *SSMStore) IdentityName() string {
	return s.identityName
}

// AuthResolver returns the resolver the store obtains credentials from, if bound.
func (s *SSMStore) AuthResolver() store.AuthContextResolver {
	return s.authResolver
}

// SetSecret implements store.SecretAwareStore. When true, writes use the SecureString type.
func (s *SSMStore) SetSecret(secret bool) {
	s.secret = secret
}

// paramType returns the SSM parameter type to use for writes based on the secret flag.
func (s *SSMStore) paramType() types.ParameterType {
	if s.secret {
		return types.ParameterTypeSecureString
	}
	return types.ParameterTypeString
}

// initDefaultClient initializes the AWS client using the default credential chain.
func (s *SSMStore) initDefaultClient() error {
	ctx := context.TODO()
	cfgOpts := []func(*config.LoadOptions) error{config.WithRegion(s.region)}
	if s.endpoint != "" {
		cfgOpts = append(cfgOpts, config.WithBaseEndpoint(s.endpoint))
	}
	awsConfig, err := config.LoadDefaultConfig(ctx, cfgOpts...)
	if err != nil {
		return fmt.Errorf(errWrapFormat, store.ErrLoadAWSConfig, err)
	}

	s.awsConfig = &awsConfig
	s.client = ssm.NewFromConfig(awsConfig)

	return nil
}

// initIdentityClient initializes the AWS client using identity-based credentials.
func (s *SSMStore) initIdentityClient() error {
	if s.authResolver == nil {
		return fmt.Errorf("%w: store requires identity %q but no auth resolver was injected", store.ErrIdentityNotConfigured, s.identityName)
	}

	ctx := context.TODO()
	authContext, err := s.authResolver.ResolveAWSAuthContext(ctx, s.identityName)
	if err != nil {
		return fmt.Errorf("%w: failed to resolve AWS auth context for identity %q: %w", store.ErrAuthContextNotAvailable, s.identityName, err)
	}

	// Build AWS config options from the auth context credentials.
	cfgOpts := s.buildAuthConfigOpts(authContext)

	awsConfig, err := config.LoadDefaultConfig(ctx, cfgOpts...)
	if err != nil {
		return fmt.Errorf(errWrapFormat, store.ErrLoadAWSConfig, err)
	}

	s.awsConfig = &awsConfig
	s.client = ssm.NewFromConfig(awsConfig)

	return nil
}

// buildAuthConfigOpts constructs AWS SDK config options from the auth context.
func (s *SSMStore) buildAuthConfigOpts(authContext *store.AWSAuthConfig) []func(*config.LoadOptions) error {
	var cfgOpts []func(*config.LoadOptions) error
	if authContext.CredentialsFile != "" {
		cfgOpts = append(cfgOpts, config.WithSharedCredentialsFiles([]string{authContext.CredentialsFile}))
	}
	if authContext.ConfigFile != "" {
		cfgOpts = append(cfgOpts, config.WithSharedConfigFiles([]string{authContext.ConfigFile}))
	}
	if authContext.Profile != "" {
		cfgOpts = append(cfgOpts, config.WithSharedConfigProfile(authContext.Profile))
	}

	// Use region from auth context if the store doesn't specify one.
	region := s.region
	if region == "" && authContext.Region != "" {
		region = authContext.Region
	}
	if region != "" {
		cfgOpts = append(cfgOpts, config.WithRegion(region))
	}
	endpoint := s.endpoint
	if endpoint == "" {
		endpoint = authContext.EndpointURL
	}
	if endpoint != "" {
		cfgOpts = append(cfgOpts, config.WithBaseEndpoint(endpoint))
	}

	return cfgOpts
}

// ensureClient lazily initializes the AWS client if it hasn't been initialized yet.
// For identity-based stores, this resolves credentials via the auth resolver.
// The client-nil check is inside initOnce.Do to avoid a data race between the
// unsynchronized read and the write that happens inside Do on another goroutine.
func (s *SSMStore) ensureClient() error {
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

func (s *SSMStore) getKey(stack string, component string, key string) (string, error) {
	if s.stackDelimiter == nil {
		return "", store.ErrStackDelimiterNotSet
	}

	return getKey(s.prefix, *s.stackDelimiter, stack, component, key, "/")
}

// assumeRole assumes the specified IAM role and returns a new AWS config.
func (s *SSMStore) assumeRole(ctx context.Context, roleArn *string) (*aws.Config, error) {
	if roleArn == nil {
		return s.awsConfig, nil
	}

	var stsClient STSClient
	if s.newSTSClient != nil {
		stsClient = s.newSTSClient(*s.awsConfig)
	} else {
		stsClient = sts.NewFromConfig(*s.awsConfig)
	}

	result, err := stsClient.AssumeRole(ctx, &sts.AssumeRoleInput{
		RoleArn:         roleArn,
		RoleSessionName: aws.String("atmos-ssm-session"),
	})
	if err != nil {
		return nil, fmt.Errorf("%w %s: %w", store.ErrAssumeRole, *roleArn, err)
	}

	cfg := s.awsConfig.Copy()
	cfg.Credentials = credentials.NewStaticCredentialsProvider(
		*result.Credentials.AccessKeyId,
		*result.Credentials.SecretAccessKey,
		*result.Credentials.SessionToken,
	)
	return &cfg, nil
}

// encodeParameterValue serializes a value for PutParameter.
//
// Secret strings are commonly consumed directly by AWS-native integrations,
// so preserve their exact bytes instead of JSON-encoding them with quotes.
// Regular stores and non-string values retain JSON serialization for their
// existing structured-value round-trip contract.
func (s *SSMStore) encodeParameterValue(value any) (string, error) {
	strValue, isString := value.(string)
	// Empty strings must stay JSON-encoded (`""`): SSM PutParameter rejects
	// zero-length values (Value must have length >= 1), and the JSON form
	// decodes back to an empty string on read.
	if s.secret && isString && strValue != "" {
		return strValue, nil
	}
	jsonValue, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf(errWrapFormat, store.ErrSerializeJSON, err)
	}
	return string(jsonValue), nil
}

// decodeParameterValue converts a raw SSM parameter value into the store's return type.
//
// Non-secret stores keep the legacy contract: JSON-decode when possible, raw string
// otherwise (legacy or 3rd-party parameters that are not JSON-encoded).
//
// Secret stores write scalar strings raw (see Set), so a secret whose exact bytes happen
// to parse as a JSON scalar (`1e5`, `12345678901234567890`, `true`, `null`) must not be
// re-typed on read: json.Unmarshal would turn it into float64/bool/nil, and the `%v`
// formatting in `atmos secret get`/`env`/`exec` would then corrupt it (`1e5` -> `100000`,
// precision loss on large integers, `null` -> `<nil>`). For secret stores only two
// decoded shapes are kept:
//   - maps and slices: structured secrets, which Set still JSON-encodes; the YQ query
//     path depends on receiving them decoded.
//   - strings: parameters written JSON-quoted by Atmos before raw scalar writes were
//     introduced; decoding preserves backward compatibility with existing parameters.
//
// A raw secret that is itself a JSON document (or wrapped in literal double quotes) is
// indistinguishable from the JSON-encoded form of a structured (or quoted-string) secret,
// so those still decode; every other JSON scalar is returned byte-exact.
func (s *SSMStore) decodeParameterValue(raw string) any {
	var result any
	// A JSON unmarshal error is intentionally not returned: legacy or 3rd-party
	// parameters may not be JSON-encoded, and raw secret strings usually aren't.
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		// If it's not valid JSON, return the raw string value.
		return raw
	}
	if !s.secret {
		return result
	}
	switch result.(type) {
	case map[string]any, []any, string:
		return result
	default:
		// A non-string JSON scalar (number/bool/null) in a secret store was written
		// raw by Set, so return its exact bytes.
		return raw
	}
}

// Set stores a key-value pair in AWS SSM Parameter Store. An empty stack and/or component is
// permitted: scoped secret coordinates (stack/global scope) omit those path segments.
func (s *SSMStore) Set(stack string, component string, key string, value any) error {
	if key == "" {
		return store.ErrEmptyKey
	}
	if value == nil {
		return fmt.Errorf("%w for key %s in stack %s component %s", store.ErrNilValue, key, stack, component)
	}

	if err := s.ensureClient(); err != nil {
		return err
	}

	ctx := context.TODO()

	strValue, err := s.encodeParameterValue(value)
	if err != nil {
		return err
	}

	// Construct the full parameter name using getKey.
	paramName, err := s.getKey(stack, component, key)
	if err != nil {
		return fmt.Errorf(errWrapFormat, store.ErrGetKey, err)
	}

	// Assume write role if specified
	cfg, err := s.assumeRole(ctx, s.writeRoleArn)
	if err != nil {
		return fmt.Errorf(errWrapFormat, store.ErrAssumeRole, err)
	}

	// Use the same client if no role was assumed
	client := s.client
	if s.writeRoleArn != nil {
		// Create SSM client with assumed role if applicable
		if s.newSSMClient != nil {
			client = s.newSSMClient(*cfg)
		} else {
			client = ssm.NewFromConfig(*cfg)
		}
	}

	// Put the parameter in SSM Parameter store.Store
	_, err = client.PutParameter(ctx, &ssm.PutParameterInput{
		Name:      aws.String(paramName),
		Value:     aws.String(strValue),
		Type:      s.paramType(),
		Overwrite: aws.Bool(true), // Allow overwriting existing keys
	})
	if err != nil {
		return fmt.Errorf(errWrapFormatWithID, store.ErrSetParameter, paramName, err)
	}

	return nil
}

// Get retrieves a value by key for an Atmos component in a stack from AWS SSM Parameter Store.
// An empty stack and/or component is permitted: scoped secret coordinates (stack/global scope)
// omit those path segments.
func (s *SSMStore) Get(stack string, component string, key string) (any, error) {
	raw, err := s.GetRaw(stack, component, key)
	if err != nil {
		return nil, err
	}
	return s.decodeParameterValue(raw), nil
}

// GetRaw retrieves the exact decrypted parameter string without JSON decoding.
func (s *SSMStore) GetRaw(stack string, component string, key string) (string, error) {
	defer perf.Track(nil, "providers.SSMStore.GetRaw")()

	if key == "" {
		return "", store.ErrEmptyKey
	}

	if err := s.ensureClient(); err != nil {
		return "", err
	}

	ctx := context.TODO()

	// Construct the full parameter name using getKey.
	paramName, err := s.getKey(stack, component, key)
	if err != nil {
		return "", fmt.Errorf(errWrapFormat, store.ErrGetKey, err)
	}

	// Assume the read role if specified.
	cfg, err := s.assumeRole(ctx, s.readRoleArn)
	if err != nil {
		return "", fmt.Errorf(errWrapFormat, store.ErrAssumeRole, err)
	}

	// Use the same client if no role was assumed
	client := s.client
	if s.readRoleArn != nil {
		// Create SSM client with the assumed role if applicable
		if s.newSSMClient != nil {
			client = s.newSSMClient(*cfg)
		} else {
			client = ssm.NewFromConfig(*cfg)
		}
	}

	// Get the parameter from SSM Parameter store.Store
	output, err := client.GetParameter(ctx, &ssm.GetParameterInput{
		Name:           aws.String(paramName),
		WithDecryption: aws.Bool(true),
	})
	if err != nil {
		return "", fmt.Errorf(errWrapFormatWithID, store.ErrGetParameter, paramName, autherrors.Normalize(err))
	}
	if output == nil || output.Parameter == nil || output.Parameter.Value == nil {
		return "", fmt.Errorf("%w: incomplete response for %q", store.ErrGetParameter, paramName)
	}

	return *output.Parameter.Value, nil
}

// GetKey retrieves a value by key from AWS SSM Parameter store.Store.
func (s *SSMStore) GetKey(key string) (any, error) {
	if key == "" {
		return nil, store.ErrEmptyKey
	}

	if err := s.ensureClient(); err != nil {
		return nil, err
	}

	ctx := context.TODO()

	// Use the key directly as the parameter name without any prefix transformation.
	// This allows !store.get to access arbitrary keys as-is, per documentation.
	paramName := key

	// Ensure the parameter name starts with "/" for SSM
	if !strings.HasPrefix(paramName, "/") {
		paramName = "/" + paramName
	}

	// Assume the read role if specified
	cfg, err := s.assumeRole(ctx, s.readRoleArn)
	if err != nil {
		return nil, fmt.Errorf(errWrapFormat, store.ErrAssumeRole, err)
	}

	// Use the same client if no role was assumed
	client := s.client
	if s.readRoleArn != nil {
		// Create an SSM client with the assumed role if applicable
		if s.newSSMClient != nil {
			client = s.newSSMClient(*cfg)
		} else {
			client = ssm.NewFromConfig(*cfg)
		}
	}

	// Get the parameter from SSM Parameter store.Store
	output, err := client.GetParameter(ctx, &ssm.GetParameterInput{
		Name:           aws.String(paramName),
		WithDecryption: aws.Bool(true),
	})
	if err != nil {
		return nil, fmt.Errorf(errWrapFormatWithID, store.ErrGetParameter, paramName, autherrors.Normalize(err))
	}

	return s.decodeParameterValue(*output.Parameter.Value), nil
}

func init() {
	store.Register(store.KindAWSSSM, buildSSMStore)
}

// buildSSMStore is the store.StoreFactory for AWS SSM Parameter Store stores.
func buildSSMStore(_ string, config store.StoreConfig) (store.Store, error) {
	var opts SSMStoreOptions
	if err := parseOptions(config.Options, &opts); err != nil {
		return nil, fmt.Errorf(errParseFmt, store.ErrParseSSMOptions, err)
	}

	return NewSSMStore(opts, config.Identity)
}

// Delete removes a parameter for an Atmos component in a stack from AWS SSM Parameter Store.
// An empty stack and/or component is permitted: scoped secret coordinates (stack/global scope)
// omit those path segments.
func (s *SSMStore) Delete(stack string, component string, key string) error {
	if key == "" {
		return store.ErrEmptyKey
	}

	if err := s.ensureClient(); err != nil {
		return err
	}

	ctx := context.TODO()

	paramName, err := s.getKey(stack, component, key)
	if err != nil {
		return fmt.Errorf(errWrapFormat, store.ErrGetKey, err)
	}

	cfg, err := s.assumeRole(ctx, s.writeRoleArn)
	if err != nil {
		return fmt.Errorf(errWrapFormat, store.ErrAssumeRole, err)
	}

	client := s.client
	if s.writeRoleArn != nil {
		if s.newSSMClient != nil {
			client = s.newSSMClient(*cfg)
		} else {
			client = ssm.NewFromConfig(*cfg)
		}
	}

	_, err = client.DeleteParameter(ctx, &ssm.DeleteParameterInput{
		Name: aws.String(paramName),
	})
	if err != nil {
		return fmt.Errorf(errWrapFormatWithID, store.ErrDeleteParameter, paramName, err)
	}

	return nil
}

// Has reports whether a parameter exists for an Atmos component in a stack. It performs an
// existence check WITHOUT decryption: GetParameter is called with WithDecryption=false, so it
// returns whether the parameter exists without requiring kms:Decrypt and without retrieving the
// plaintext value. A not-found error is treated as a non-existent (uninitialized) value.
func (s *SSMStore) Has(stack string, component string, key string) (bool, error) {
	if key == "" {
		return false, store.ErrEmptyKey
	}

	if err := s.ensureClient(); err != nil {
		return false, err
	}

	ctx := context.TODO()

	paramName, err := s.getKey(stack, component, key)
	if err != nil {
		return false, fmt.Errorf(errWrapFormat, store.ErrGetKey, err)
	}

	// Assume the read role if specified (existence still needs a read identity, just not decrypt).
	cfg, err := s.assumeRole(ctx, s.readRoleArn)
	if err != nil {
		return false, fmt.Errorf(errWrapFormat, store.ErrAssumeRole, err)
	}

	client := s.client
	if s.readRoleArn != nil {
		if s.newSSMClient != nil {
			client = s.newSSMClient(*cfg)
		} else {
			client = ssm.NewFromConfig(*cfg)
		}
	}

	_, err = client.GetParameter(ctx, &ssm.GetParameterInput{
		Name:           aws.String(paramName),
		WithDecryption: aws.Bool(false), // existence check only — never decrypt the value.
	})
	if err != nil {
		if isParameterNotFound(err) {
			return false, nil
		}
		return false, fmt.Errorf(errWrapFormatWithID, store.ErrGetParameter, paramName, autherrors.Normalize(err))
	}
	return true, nil
}

// resolveReadClient assumes s.readRoleArn (if set) and returns the SSM client to read with,
// factored out of Keys to keep its cyclomatic complexity within the linter's limit.
func (s *SSMStore) resolveReadClient(ctx context.Context) (SSMClient, error) {
	cfg, err := s.assumeRole(ctx, s.readRoleArn)
	if err != nil {
		return nil, fmt.Errorf(errWrapFormat, store.ErrAssumeRole, err)
	}

	if s.readRoleArn == nil {
		return s.client, nil
	}
	if s.newSSMClient != nil {
		return s.newSSMClient(*cfg), nil
	}
	return ssm.NewFromConfig(*cfg), nil
}

// Keys lists the parameter names under a stack/component scope (or globally when both are
// empty), via SSM's GetParametersByPath (recursive). WithDecryption is false: only names are
// needed, so no kms:Decrypt permission is required.
func (s *SSMStore) Keys(stack string, component string) ([]string, error) {
	defer perf.Track(nil, "providers.SSMStore.Keys")()

	if s.stackDelimiter == nil {
		return nil, store.ErrStackDelimiterNotSet
	}

	if err := s.ensureClient(); err != nil {
		return nil, err
	}

	ctx := context.TODO()

	path := getKeyPrefix(s.prefix, *s.stackDelimiter, stack, component, "/")
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}

	client, err := s.resolveReadClient(ctx)
	if err != nil {
		return nil, err
	}

	var names []string
	var nextToken *string
	for {
		output, err := client.GetParametersByPath(ctx, &ssm.GetParametersByPathInput{
			Path:           aws.String(path),
			Recursive:      aws.Bool(true),
			WithDecryption: aws.Bool(false),
			NextToken:      nextToken,
		})
		if err != nil {
			return nil, fmt.Errorf(errWrapFormatWithID, store.ErrListParameters, path, err)
		}
		for _, p := range output.Parameters {
			name := strings.TrimPrefix(strings.TrimPrefix(aws.ToString(p.Name), path), "/")
			if name != "" {
				names = append(names, name)
			}
		}
		if output.NextToken == nil {
			break
		}
		nextToken = output.NextToken
	}

	return names, nil
}

// isParameterNotFound reports whether the error indicates a missing SSM parameter.
func isParameterNotFound(err error) bool {
	var notFound *types.ParameterNotFound
	return errors.As(err, &notFound)
}
