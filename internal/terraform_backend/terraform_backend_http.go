package terraform_backend

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"
	ctyjson "github.com/zclconf/go-cty/cty/json"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/artifact"
	cfg "github.com/cloudposse/atmos/pkg/config"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

const (
	// MaxRetryCountHTTP defines the max attempts to read a state file from an HTTP backend.
	maxRetryCountHTTP = 2
	// MaxRedirectsHTTP is the number of redirects a Go HTTP client follows by default.
	maxRedirectsHTTP = 10
)

// httpBackendEnvKeys maps the attributes of the `http` backend to the env vars that Terraform and OpenTofu
// read when the attribute is not set.
// https://developer.hashicorp.com/terraform/language/backend/http#configuration-variables
var httpBackendEnvKeys = map[string]string{
	"address":                   "TF_HTTP_ADDRESS",
	"username":                  "TF_HTTP_USERNAME",
	"password":                  "TF_HTTP_PASSWORD",
	"client_ca_certificate_pem": "TF_HTTP_CLIENT_CA_CERTIFICATE_PEM",
	"client_certificate_pem":    "TF_HTTP_CLIENT_CERTIFICATE_PEM",
	"client_private_key_pem":    "TF_HTTP_CLIENT_PRIVATE_KEY_PEM",
}

// httpBackendConfig holds the settings of the `http` backend that are needed to read the state.
type httpBackendConfig struct {
	address *url.URL
	// The address without the parts that can hold credentials, for logs and errors.
	safeAddress string
	username    string
	password    string
	tls         httpBackendTLS
}

// httpBackendTLS holds the TLS settings of the `http` backend.
type httpBackendTLS struct {
	skipVerify     bool
	caPEM          string
	certificatePEM string
	privateKeyPEM  string
}

// quotedText matches a quoted value in an error message.
var quotedText = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)

// httpClientCache caches the HTTP clients based on a hash of their TLS settings.
// The credentials are part of each request, never of a client.
var httpClientCache sync.Map

// ReadTerraformBackendHTTP reads the Terraform state from the configured HTTP backend.
// If the state does not exist at the address, the function returns `nil`.
func ReadTerraformBackendHTTP(
	_ *schema.AtmosConfiguration,
	componentSections *map[string]any,
	authContext *schema.AuthContext,
) ([]byte, error) {
	defer perf.Track(nil, "terraform_backend.ReadTerraformBackendHTTP")()

	config, err := resolveHTTPBackendConfig(componentSections, authContext)
	if err != nil {
		return nil, err
	}

	client, err := getCachedHTTPClient(&config.tls)
	if err != nil {
		return nil, err
	}

	return readHTTPState(client, config)
}

// resolveHTTPBackendConfig resolves the settings the way Terraform does: an attribute of the backend wins over
// its env var.
func resolveHTTPBackendConfig(componentSections *map[string]any, authContext *schema.AuthContext) (*httpBackendConfig, error) {
	backend := GetComponentBackend(componentSections)
	// If there is no nested http section, the backend config is already flattened (e.g., from stack processor).
	if httpSection, ok := backend[cfg.BackendTypeHTTP].(map[string]any); ok {
		backend = httpSection
	}
	// Without the headers of OpenTofu, the server can answer with another state.
	if backend["headers"] != nil {
		return nil, fmt.Errorf("%w: `headers` of the http backend is not supported by `!terraform.state`", errUtils.ErrInvalidBackendConfig)
	}

	env := resolveHTTPBackendEnv(componentSections, authContext)
	settings := make(map[string]string, len(httpBackendEnvKeys))
	for attribute, envKey := range httpBackendEnvKeys {
		value, err := convertHTTPBackendAttribute(backend, attribute, cty.String)
		if err != nil {
			return nil, err
		}
		if !value.IsNull() {
			settings[attribute] = value.AsString()
		} else {
			settings[attribute] = env[envKey]
		}
	}

	address, err := parseHTTPBackendAddress(settings["address"])
	if err != nil {
		return nil, err
	}
	skipVerify, err := convertHTTPBackendAttribute(backend, "skip_cert_verification", cty.Bool)
	if err != nil {
		return nil, err
	}

	return &httpBackendConfig{
		address:     address,
		safeAddress: redactHTTPAddress(address),
		username:    settings["username"],
		password:    settings["password"],
		tls: httpBackendTLS{
			skipVerify:     skipVerify.True(), // False when the attribute is not set.
			caPEM:          settings["client_ca_certificate_pem"],
			certificatePEM: settings["client_certificate_pem"],
			privateKeyPEM:  settings["client_private_key_pem"],
		},
	}, nil
}

// resolveHTTPBackendEnv returns the env vars of the backend, resolved in the order of `atmos terraform`: the target
// component's `env` section wins over the Atmos identity, and the identity wins over the process environment.
func resolveHTTPBackendEnv(componentSections *map[string]any, authContext *schema.AuthContext) map[string]string {
	envKeys := slices.Collect(maps.Values(httpBackendEnvKeys))
	env := make(map[string]string, len(envKeys))
	for _, envKey := range envKeys {
		env[envKey] = os.Getenv(envKey) //nolint:forbidigo // TF_HTTP_* are Terraform conventions, not Atmos config vars.
	}
	if authContext != nil {
		maps.Copy(env, authContext.Environment)
	}
	maps.Copy(env, ExtractComponentEnvOverlay(componentSections, envKeys))
	return env
}

// convertHTTPBackendAttribute converts an attribute to the type Terraform declares for it. The value goes through
// JSON and Terraform's own conversion rules, as it does in the generated backend file. A number is a valid
// password, and "true" is a valid boolean.
func convertHTTPBackendAttribute(backend map[string]any, attribute string, attributeType cty.Type) (cty.Value, error) {
	var value ctyjson.SimpleJSONValue
	data, err := json.Marshal(backend[attribute])
	if err == nil {
		err = json.Unmarshal(data, &value)
	}
	if err == nil {
		value.Value, err = convert.Convert(value.Value, attributeType)
	}
	if err != nil {
		return cty.NilVal, fmt.Errorf("%w: `%s` of the http backend: %w", errUtils.ErrInvalidBackendConfig, attribute, err)
	}
	return value.Value, nil
}

// parseHTTPBackendAddress parses the address of the state. The errors don't show it because it can hold credentials.
func parseHTTPBackendAddress(address string) (*url.URL, error) {
	if address == "" {
		return nil, errUtils.ErrHTTPAddressRequired
	}
	parsed, err := url.Parse(address)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, errUtils.ErrInvalidHTTPAddress
	}
	return parsed, nil
}

// getCachedHTTPClient returns the client for the TLS settings. Different settings never share a client.
func getCachedHTTPClient(settings *httpBackendTLS) (*http.Client, error) {
	// Hash the settings so that the private key is not kept in the cache key.
	cacheKey := sha256.Sum256(fmt.Appendf(nil, "%q", []string{
		fmt.Sprint(settings.skipVerify), settings.caPEM, settings.certificatePEM, settings.privateKeyPEM,
	}))
	if cached, ok := httpClientCache.Load(cacheKey); ok {
		return cached.(*http.Client), nil
	}

	tlsConfig, err := httpBackendTLSConfig(settings)
	if err != nil {
		return nil, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = tlsConfig

	client := &http.Client{Transport: transport, CheckRedirect: checkHTTPBackendRedirect}
	httpClientCache.Store(cacheKey, client)
	return client, nil
}

// httpBackendTLSConfig builds the TLS config with the same rules as Terraform.
func httpBackendTLSConfig(settings *httpBackendTLS) (*tls.Config, error) {
	tlsConfig := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: settings.skipVerify, //nolint:gosec // Skipping verification is an explicit, user-configured opt-in (skip_cert_verification).
	}

	if settings.caPEM != "" {
		tlsConfig.RootCAs = x509.NewCertPool()
		if !tlsConfig.RootCAs.AppendCertsFromPEM([]byte(settings.caPEM)) {
			return nil, fmt.Errorf("%w: `client_ca_certificate_pem` of the http backend has no valid certificate", errUtils.ErrInvalidBackendConfig)
		}
	}

	if (settings.certificatePEM == "") != (settings.privateKeyPEM == "") {
		return nil, fmt.Errorf("%w: `client_certificate_pem` and `client_private_key_pem` of the http backend must be set together", errUtils.ErrInvalidBackendConfig)
	}
	if settings.certificatePEM != "" {
		certificate, err := tls.X509KeyPair([]byte(settings.certificatePEM), []byte(settings.privateKeyPEM))
		if err != nil {
			return nil, fmt.Errorf("%w: client certificate of the http backend: %w", errUtils.ErrInvalidBackendConfig, err)
		}
		tlsConfig.Certificates = []tls.Certificate{certificate}
	}
	return tlsConfig, nil
}

// checkHTTPBackendRedirect allows as many redirects as the default Go client. The credentials go along only to the same
// host and never from https to http.
func checkHTTPBackendRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirectsHTTP {
		return errUtils.ErrRedirectLimitExceeded
	}
	previous := via[len(via)-1]
	// Go takes the headers from the first request, also on the way back from another host. The Referer it adds can
	// hold the query of the address.
	clear(req.Header)
	if req.URL.Hostname() != previous.URL.Hostname() || (previous.URL.Scheme == "https" && req.URL.Scheme != "https") {
		log.Debug("Not sending the credentials of the HTTP backend to the redirect location", "from", redactHTTPAddress(previous.URL), "to", redactHTTPAddress(req.URL))
		return nil
	}
	// From the previous request, so that they stay off once a redirect has dropped them.
	maps.Copy(req.Header, previous.Header)
	return nil
}

// readHTTPState reads the state, with the same retries as the other backends.
func readHTTPState(client *http.Client, config *httpBackendConfig) ([]byte, error) {
	for attempt := 0; ; attempt++ {
		content, retryable, err := getHTTPState(client, config)
		if err == nil || !retryable {
			return content, err
		}
		if attempt == maxRetryCountHTTP {
			// Retries exhausted - log warning with error details to help diagnose the issue.
			log.Warn("Failed to read Terraform state after all retries exhausted", "address", config.safeAddress, "attempts", attempt+1, "error", err)
			return nil, err
		}

		// Exponential backoff: 1s, 2s for attempts 0, 1.
		backoff := time.Second * time.Duration(1<<attempt)
		log.Debug("Failed to read Terraform state from the HTTP backend", "attempt", attempt+1, "address", config.safeAddress, "error", err, "backoff", backoff)
		time.Sleep(backoff)
	}
}

// getHTTPState sends one request for the state. It returns `nil` if the state does not exist, and it reports whether
// a failure can go away on its own.
func getHTTPState(client *http.Client, config *httpBackendConfig) (content []byte, retryable bool, err error) {
	// 30 sec timeout to read the state from the HTTP backend.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	request := &http.Request{Method: http.MethodGet, URL: config.address, Header: http.Header{}}
	// Terraform sends the password only when there is a username.
	if config.username != "" {
		request.SetBasicAuth(config.username, config.password)
	}
	response, err := client.Do(request.WithContext(ctx))
	if err != nil {
		return nil, !isPermanentHTTPFailure(err), fmt.Errorf("%w: %s: %s", errUtils.ErrGetStateFromHTTP, config.safeAddress, describeHTTPFailure(err))
	}
	defer response.Body.Close()

	switch status := response.StatusCode; status {
	case http.StatusOK:
		content, err = io.ReadAll(response.Body)
		if err != nil {
			return nil, false, fmt.Errorf("%w: %s: %s", errUtils.ErrReadHTTPStateBody, config.safeAddress, describeHTTPFailure(err))
		}
		return content, false, nil
	case http.StatusNoContent, http.StatusNotFound:
		log.Debug("Terraform state doesn't exist in the HTTP backend; returning 'null'", "address", config.safeAddress)
		return nil, false, nil
	case http.StatusUnauthorized, http.StatusForbidden:
		// Both are on the access-failure allow-list (see ErrTerraformStateInaccessible).
		return nil, false, fmt.Errorf("%w: %w: %s: HTTP status %d", errUtils.ErrGetStateFromHTTP, errUtils.ErrTerraformStateInaccessible, config.safeAddress, status)
	default:
		return nil, isTransientHTTPStatus(status), fmt.Errorf("%w: %s: HTTP status %d", errUtils.ErrGetStateFromHTTP, config.safeAddress, status)
	}
}

// isTransientHTTPStatus reports whether another attempt can get a different status. 501 means that the server will
// never support the request.
func isTransientHTTPStatus(status int) bool {
	return status == http.StatusRequestTimeout || status == http.StatusTooManyRequests ||
		(status >= http.StatusInternalServerError && status != http.StatusNotImplemented)
}

// isPermanentHTTPFailure reports whether a request failed for a reason that another attempt cannot change.
func isPermanentHTTPFailure(err error) bool {
	var certificateErr *tls.CertificateVerificationError
	return errors.As(err, &certificateErr) || errors.Is(err, errUtils.ErrRedirectLimitExceeded)
}

// describeHTTPFailure returns the cause of a failed read without the parts that can hold credentials: the URL of the
// request, and the quoted text from the server (e.g., a redirect location with a signature).
func describeHTTPFailure(err error) string {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	return quotedText.ReplaceAllString(err.Error(), artifact.RedactedValue)
}

// redactHTTPAddress returns the address for logs and errors, without the userinfo, the query, and the fragment.
func redactHTTPAddress(address *url.URL) string {
	return artifact.RedactURL((&url.URL{Scheme: address.Scheme, Host: address.Host, Path: address.Path}).String())
}
