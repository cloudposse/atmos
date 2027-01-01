package terraform_backend

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
)

const (
	httpTestState    = `{"version": 4, "outputs": {"vpc_id": {"value": "vpc-123", "type": "string"}}}`
	httpTestUsername = "atmos"
	httpTestPassword = "test-password"
)

// roundTripFunc answers requests without a network.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func httpTestResponse(status int, body string, headers ...string) *http.Response {
	response := &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
	for i := 0; i < len(headers); i += 2 {
		response.Header.Set(headers[i], headers[i+1])
	}
	return response
}

// clearHTTPBackendEnv isolates a test from the TF_HTTP_* variables of the environment it runs in.
func clearHTTPBackendEnv(t *testing.T) {
	t.Helper()
	for _, envKey := range httpBackendEnvKeys {
		t.Setenv(envKey, "")
	}
}

func httpTestSections(backend map[string]any) *map[string]any {
	return &map[string]any{cfg.BackendTypeSectionName: cfg.BackendTypeHTTP, cfg.BackendSectionName: backend}
}

// newHTTPTestServer returns a server that needs basic auth and has a state at `/state`.
func newHTTPTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		username, password, _ := r.BasicAuth()
		switch {
		case r.URL.Path == "/forbidden":
			w.WriteHeader(http.StatusForbidden)
		case r.URL.Path == "/public" && r.Header.Get("Authorization") == "":
			_, _ = io.WriteString(w, httpTestState)
		case username != httpTestUsername || password != httpTestPassword:
			w.WriteHeader(http.StatusUnauthorized)
		case r.URL.Path == "/state":
			_, _ = io.WriteString(w, httpTestState)
		case r.URL.Path == "/empty":
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/no-content":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestGetTerraformBackend_HTTP(t *testing.T) {
	clearHTTPBackendEnv(t)
	server := newHTTPTestServer(t)
	backend := func(path string) map[string]any {
		return map[string]any{"address": server.URL + path, "username": httpTestUsername, "password": httpTestPassword}
	}
	provisioned := map[string]any{"vpc_id": "vpc-123"}

	tests := []struct {
		name     string
		sections *map[string]any
		expected map[string]any
		err      error
	}{
		{name: "flattened backend section", sections: httpTestSections(backend("/state")), expected: provisioned},
		{name: "nested backend section", sections: httpTestSections(map[string]any{"http": backend("/state")}), expected: provisioned},
		{
			name: "remote state backend",
			sections: &map[string]any{
				cfg.BackendTypeSectionName:            cfg.BackendTypeLocal,
				cfg.RemoteStateBackendTypeSectionName: cfg.BackendTypeHTTP,
				cfg.RemoteStateBackendSectionName:     backend("/state"),
			},
			expected: provisioned,
		},
		{name: "password without a username", sections: httpTestSections(map[string]any{"address": server.URL + "/public", "password": httpTestPassword}), expected: provisioned},
		{name: "not found", sections: httpTestSections(backend("/other"))},
		{name: "no content", sections: httpTestSections(backend("/no-content"))},
		{name: "empty body", sections: httpTestSections(backend("/empty"))},
		{name: "unauthorized", sections: httpTestSections(map[string]any{"address": server.URL + "/state"}), err: errUtils.ErrTerraformStateInaccessible},
		{name: "forbidden", sections: httpTestSections(backend("/forbidden")), err: errUtils.ErrTerraformStateInaccessible},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := GetTerraformBackend(nil, tt.sections, nil)

			require.ErrorIs(t, err, tt.err)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestResolveHTTPBackendConfig_Precedence(t *testing.T) {
	resolve := func(t *testing.T, backend, env map[string]any, identityEnv map[string]string) []string {
		t.Helper()
		sections := httpTestSections(backend)
		(*sections)[cfg.EnvSectionName] = env
		config, err := resolveHTTPBackendConfig(sections, &schema.AuthContext{Environment: identityEnv})
		require.NoError(t, err)
		return []string{config.address.String(), config.username, config.password}
	}
	clearHTTPBackendEnv(t)
	t.Setenv("TF_HTTP_ADDRESS", "https://process.example.com")
	t.Setenv("TF_HTTP_USERNAME", "process")
	t.Setenv("TF_HTTP_PASSWORD", "process-password")

	t.Run("process environment", func(t *testing.T) {
		settings := resolve(t, map[string]any{"address": nil}, nil, nil)
		assert.Equal(t, []string{"https://process.example.com", "process", "process-password"}, settings)
	})

	componentEnv := map[string]any{"TF_HTTP_ADDRESS": "https://component.example.com", "TF_HTTP_PASSWORD": 12345, "TF_HTTP_USERNAME": nil}

	t.Run("env section of the component wins over the process environment", func(t *testing.T) {
		settings := resolve(t, nil, componentEnv, nil)
		assert.Equal(t, []string{"https://component.example.com", "process", "12345"}, settings)
	})

	t.Run("empty string in the env section turns off the process environment", func(t *testing.T) {
		settings := resolve(t, nil, map[string]any{"TF_HTTP_USERNAME": "", "TF_HTTP_PASSWORD": ""}, nil)
		assert.Equal(t, []string{"https://process.example.com", "", ""}, settings)
	})

	identityEnv := map[string]string{"TF_HTTP_ADDRESS": "https://identity.example.com", "TF_HTTP_USERNAME": "identity", "TF_HTTP_PASSWORD": ""}

	t.Run("identity wins over the process environment", func(t *testing.T) {
		settings := resolve(t, nil, nil, identityEnv)
		assert.Equal(t, []string{"https://identity.example.com", "identity", ""}, settings)
	})

	t.Run("env section of the component wins over the identity", func(t *testing.T) {
		settings := resolve(t, nil, componentEnv, identityEnv)
		assert.Equal(t, []string{"https://component.example.com", "identity", "12345"}, settings)
	})

	t.Run("backend section wins over all", func(t *testing.T) {
		settings := resolve(t, map[string]any{"address": "https://backend.example.com", "username": "backend", "password": ""}, componentEnv, identityEnv)
		assert.Equal(t, []string{"https://backend.example.com", "backend", ""}, settings)
	})
}

// The values come from YAML, templates, and YAML functions. Terraform converts them when it reads the generated file.
func TestResolveHTTPBackendConfig_ConvertsValues(t *testing.T) {
	clearHTTPBackendEnv(t)

	config, err := resolveHTTPBackendConfig(httpTestSections(map[string]any{
		"address":                "HTTP://state.example.com/vpc",
		"username":               42,
		"password":               1.5,
		"skip_cert_verification": "true",
		"headers":                nil,
	}), nil)

	require.NoError(t, err)
	assert.Equal(t, "42", config.username)
	assert.Equal(t, "1.5", config.password)
	assert.True(t, config.tls.skipVerify)
}

func TestReadTerraformBackendHTTP_InvalidConfig(t *testing.T) {
	clearHTTPBackendEnv(t)
	certificate, privateKey := newHTTPTestCertificate(t)
	const address = "https://state.example.com"

	tests := []struct {
		name    string
		backend map[string]any
		err     error
	}{
		{name: "no backend section", err: errUtils.ErrHTTPAddressRequired},
		{name: "empty address", backend: map[string]any{"address": ""}, err: errUtils.ErrHTTPAddressRequired},
		{name: "address without a scheme", backend: map[string]any{"address": "state.example.com/vpc"}, err: errUtils.ErrInvalidHTTPAddress},
		{name: "address with another scheme", backend: map[string]any{"address": "ftp://state.example.com/vpc"}, err: errUtils.ErrInvalidHTTPAddress},
		{name: "address without a host", backend: map[string]any{"address": "https:///vpc"}, err: errUtils.ErrInvalidHTTPAddress},
		{name: "address that does not parse", backend: map[string]any{"address": "https://user:pass#@state.example.com"}, err: errUtils.ErrInvalidHTTPAddress},
		{name: "password is a list", backend: map[string]any{"address": address, "password": []any{"a"}}, err: errUtils.ErrInvalidBackendConfig},
		{name: "skip_cert_verification is not a boolean", backend: map[string]any{"address": address, "skip_cert_verification": "yes"}, err: errUtils.ErrInvalidBackendConfig},
		{name: "headers of OpenTofu", backend: map[string]any{"address": address, "headers": map[string]any{"X-Tenant": "a"}}, err: errUtils.ErrInvalidBackendConfig},
		{name: "CA certificate", backend: map[string]any{"address": address, "client_ca_certificate_pem": "not a certificate"}, err: errUtils.ErrInvalidBackendConfig},
		{name: "client certificate without a key", backend: map[string]any{"address": address, "client_certificate_pem": certificate}, err: errUtils.ErrInvalidBackendConfig},
		{name: "client key without a certificate", backend: map[string]any{"address": address, "client_private_key_pem": privateKey}, err: errUtils.ErrInvalidBackendConfig},
		{name: "client certificate and key swapped", backend: map[string]any{"address": address, "client_certificate_pem": privateKey, "client_private_key_pem": certificate}, err: errUtils.ErrInvalidBackendConfig},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			content, err := ReadTerraformBackendHTTP(nil, httpTestSections(tt.backend), nil)

			require.ErrorIs(t, err, tt.err)
			assert.Nil(t, content)
			assert.NotContains(t, err.Error(), "user:pass")
		})
	}
}

func newHTTPTestCertificate(t *testing.T) (certificatePEM, privateKeyPEM string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	certificate, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	require.NoError(t, err)
	privateKey, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate})),
		string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateKey}))
}

func TestReadTerraformBackendHTTP_TLS(t *testing.T) {
	clearHTTPBackendEnv(t)
	certificate, privateKey := newHTTPTestCertificate(t)
	clientCAs := x509.NewCertPool()
	require.True(t, clientCAs.AppendCertsFromPEM([]byte(certificate)))

	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mtls" && len(r.TLS.PeerCertificates) == 0 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = io.WriteString(w, httpTestState)
	}))
	server.TLS = &tls.Config{ClientAuth: tls.VerifyClientCertIfGiven, ClientCAs: clientCAs}
	server.StartTLS()
	t.Cleanup(server.Close)
	serverCA := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}))

	// All the reads use one server, so a client that is shared between different settings fails a case.
	tests := []struct {
		name        string
		path        string
		backend     map[string]any
		identityEnv map[string]string
		err         error
	}{
		{name: "verification skipped", backend: map[string]any{"skip_cert_verification": true}},
		{name: "unknown CA", backend: map[string]any{}, err: errUtils.ErrGetStateFromHTTP},
		{name: "configured CA", backend: map[string]any{"client_ca_certificate_pem": serverCA}},
		{name: "another CA", backend: map[string]any{"client_ca_certificate_pem": certificate}, err: errUtils.ErrGetStateFromHTTP},
		{name: "client certificate", path: "/mtls", backend: map[string]any{"client_ca_certificate_pem": serverCA, "client_certificate_pem": certificate, "client_private_key_pem": privateKey}},
		{name: "certificates of the identity", path: "/mtls", backend: map[string]any{}, identityEnv: map[string]string{"TF_HTTP_CLIENT_CA_CERTIFICATE_PEM": serverCA, "TF_HTTP_CLIENT_CERTIFICATE_PEM": certificate, "TF_HTTP_CLIENT_PRIVATE_KEY_PEM": privateKey}},
		{name: "no client certificate", path: "/mtls", backend: map[string]any{"client_ca_certificate_pem": serverCA}, err: errUtils.ErrTerraformStateInaccessible},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.backend["address"] = server.URL + tt.path

			content, err := ReadTerraformBackendHTTP(nil, httpTestSections(tt.backend), &schema.AuthContext{Environment: tt.identityEnv})

			require.ErrorIs(t, err, tt.err)
			if tt.err == nil {
				assert.Equal(t, httpTestState, string(content))
			}
		})
	}
}

func TestHTTPBackendTLSConfig_TrustsOnlyTheConfiguredCA(t *testing.T) {
	certificate, _ := newHTTPTestCertificate(t)
	expected := x509.NewCertPool()
	require.True(t, expected.AppendCertsFromPEM([]byte(certificate)))

	tlsConfig, err := httpBackendTLSConfig(&httpBackendTLS{caPEM: certificate})

	require.NoError(t, err)
	assert.True(t, expected.Equal(tlsConfig.RootCAs))
}

func TestGetCachedHTTPClient(t *testing.T) {
	first, err := getCachedHTTPClient(&httpBackendTLS{skipVerify: true})
	require.NoError(t, err)
	second, err := getCachedHTTPClient(&httpBackendTLS{skipVerify: true})
	require.NoError(t, err)
	assert.Same(t, first, second, "the same settings share the connections of one client")
}

func newHTTPTestConfig(t *testing.T, backend map[string]any) *httpBackendConfig {
	t.Helper()
	clearHTTPBackendEnv(t)
	config, err := resolveHTTPBackendConfig(httpTestSections(backend), nil)
	require.NoError(t, err)
	return config
}

// newHTTPTestClient returns the client of the reader with the network replaced.
func newHTTPTestClient(t *testing.T, transport roundTripFunc) *http.Client {
	t.Helper()
	cached, err := getCachedHTTPClient(&httpBackendTLS{})
	require.NoError(t, err)
	client := *cached
	client.Transport = transport
	return &client
}

func TestReadHTTPState_Retries(t *testing.T) {
	type answer struct {
		status int
		err    error
	}
	untrusted := &tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}

	tests := []struct {
		name     string
		answers  []answer // The last one repeats.
		requests int
		err      error
	}{
		{name: "failures, then success", answers: []answer{{status: 503}, {err: io.EOF}, {status: 200}}, requests: 3},
		{name: "server error", answers: []answer{{status: 500}}, requests: 3, err: errUtils.ErrGetStateFromHTTP},
		{name: "request timeout", answers: []answer{{status: 408}}, requests: 3, err: errUtils.ErrGetStateFromHTTP},
		{name: "too many requests", answers: []answer{{status: 429}}, requests: 3, err: errUtils.ErrGetStateFromHTTP},
		{name: "connection error", answers: []answer{{err: io.EOF}}, requests: 3, err: errUtils.ErrGetStateFromHTTP},
		{name: "not implemented", answers: []answer{{status: 501}}, requests: 1, err: errUtils.ErrGetStateFromHTTP},
		{name: "bad request", answers: []answer{{status: 400}}, requests: 1, err: errUtils.ErrGetStateFromHTTP},
		{name: "unauthorized", answers: []answer{{status: 401}}, requests: 1, err: errUtils.ErrTerraformStateInaccessible},
		{name: "untrusted certificate", answers: []answer{{err: untrusted}}, requests: 1, err: errUtils.ErrGetStateFromHTTP},
		{name: "redirect loop", answers: []answer{{status: 302}}, requests: 10, err: errUtils.ErrGetStateFromHTTP},
	}
	config := newHTTPTestConfig(t, map[string]any{"address": "https://state.example.com"})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The clock of the bubble makes the backoff instant.
			synctest.Test(t, func(t *testing.T) {
				requests := 0
				client := newHTTPTestClient(t, func(*http.Request) (*http.Response, error) {
					current := tt.answers[min(requests, len(tt.answers)-1)]
					requests++
					if current.err != nil {
						return nil, current.err
					}
					return httpTestResponse(current.status, httpTestState, "Location", "/state"), nil
				})

				content, err := readHTTPState(client, config)

				require.ErrorIs(t, err, tt.err)
				if tt.err == nil {
					assert.Equal(t, httpTestState, string(content))
				}
				assert.Equal(t, tt.requests, requests)
			})
		})
	}
}

func TestReadHTTPState_Timeout(t *testing.T) {
	config := newHTTPTestConfig(t, map[string]any{"address": "https://state.example.com"})
	synctest.Test(t, func(t *testing.T) {
		client := newHTTPTestClient(t, func(req *http.Request) (*http.Response, error) {
			<-req.Context().Done()
			return nil, req.Context().Err()
		})
		started := time.Now()

		_, err := readHTTPState(client, config)

		require.ErrorIs(t, err, errUtils.ErrGetStateFromHTTP)
		// Three attempts of 30 seconds, with a backoff of 1 and 2 seconds.
		assert.Equal(t, 93*time.Second, time.Since(started))
	})
}

func TestReadHTTPState_BodyError(t *testing.T) {
	config := newHTTPTestConfig(t, map[string]any{"address": "https://state.example.com"})
	client := newHTTPTestClient(t, func(req *http.Request) (*http.Response, error) {
		// The error for a malformed trailer quotes the trailer, and a server can echo the credentials in it.
		answer := "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n2\r\n{}\r\n0\r\nsecret-trailer\r\n\r\n"
		return http.ReadResponse(bufio.NewReader(strings.NewReader(answer)), req)
	})

	content, err := readHTTPState(client, config)

	require.ErrorIs(t, err, errUtils.ErrReadHTTPStateBody)
	assert.NotContains(t, err.Error(), "secret")
	assert.Nil(t, content)
}

func TestReadHTTPState_RedirectCredentials(t *testing.T) {
	tests := []struct {
		name      string
		address   string
		locations []string
		sent      bool
	}{
		{name: "same host", address: "https://state.example.com/a", locations: []string{"/b"}, sent: true},
		{name: "same host over http", address: "http://state.example.com/a", locations: []string{"/b"}, sent: true},
		{name: "http to https", address: "http://state.example.com/a", locations: []string{"https://state.example.com/a"}, sent: true},
		{name: "http to https and back", address: "http://state.example.com/a", locations: []string{"https://state.example.com/a", "http://state.example.com/b"}},
		{name: "https to http", address: "https://state.example.com/a", locations: []string{"http://state.example.com/a"}},
		{name: "https to http and back", address: "https://state.example.com/a", locations: []string{"http://state.example.com/a", "https://state.example.com/b"}},
		{name: "another host", address: "https://state.example.com/a", locations: []string{"https://storage.example.com/b"}},
		{name: "same name in another case", address: "https://State.example.com/a", locations: []string{"https://state.example.com/b"}},
		{name: "another host that differs only by Unicode case", address: "https://xς.test/a", locations: []string{"https://xσ.test/b"}},
		{name: "subdomain", address: "https://example.com/a", locations: []string{"https://state.example.com/b"}},
		{name: "subdomain and back", address: "https://example.com/a", locations: []string{"https://state.example.com/b", "https://example.com/c"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := newHTTPTestConfig(t, map[string]any{
				"address": tt.address + "?token=query-token", "username": httpTestUsername, "password": httpTestPassword,
			})
			requests := 0
			var last *http.Request
			client := newHTTPTestClient(t, func(req *http.Request) (*http.Response, error) {
				requests++
				last = req
				if requests <= len(tt.locations) {
					return httpTestResponse(302, "", "Location", tt.locations[requests-1]), nil
				}
				return httpTestResponse(200, httpTestState), nil
			})

			_, err := readHTTPState(client, config)

			require.NoError(t, err)
			_, password, _ := last.BasicAuth()
			if tt.sent {
				assert.Equal(t, httpTestPassword, password)
			} else {
				assert.Empty(t, password)
			}
			assert.Empty(t, last.Referer(), "it would hold the query of the address")
		})
	}
}

func TestReadHTTPState_ErrorsDoNotShowCredentials(t *testing.T) {
	const address = "https://user:pass@state.example.com/vpc?token=secret-token"
	tests := []struct {
		name     string
		address  string
		status   int
		location string
		err      error
		cause    string
	}{
		{name: "connection error", address: address, err: io.EOF, cause: "EOF"},
		{name: "invalid redirect", address: address, status: 302, location: "https://storage.example.com/%zz?signature=secret-signature"},
		{name: "error page", address: address, status: 500, cause: "HTTP status 500"},
		// Go reads this as the host `user:12` and a path with the rest of the password.
		{name: "slash in the password", address: "https://user:12/secret-password@state.example.com/vpc", status: 500},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := newHTTPTestConfig(t, map[string]any{"address": tt.address})
			synctest.Test(t, func(t *testing.T) {
				client := newHTTPTestClient(t, func(*http.Request) (*http.Response, error) {
					if tt.err != nil {
						return nil, tt.err
					}
					return httpTestResponse(tt.status, "secret-page", "Location", tt.location), nil
				})

				_, err := readHTTPState(client, config)

				require.ErrorIs(t, err, errUtils.ErrGetStateFromHTTP)
				assert.NotContains(t, err.Error(), "pass")
				assert.NotContains(t, err.Error(), "secret")
				if tt.cause != "" {
					assert.Equal(t, "failed to get state from HTTP backend: https://state.example.com/vpc: "+tt.cause, err.Error())
				}
				var urlErr *url.Error
				assert.False(t, errors.As(err, &urlErr), "the original error holds the address")
			})
		})
	}
}
