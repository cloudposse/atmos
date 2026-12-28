package registry

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/cloudposse/atmos/pkg/http/proxy"
)

// discoveryDoc returns a fetcher that serves body for every request.
func discoveryDoc(body string) proxy.Fetcher {
	return func(_ context.Context, _ proxy.UpstreamRequest) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
}

func TestDiscovery_RequiresHTTPSServiceURLs(t *testing.T) {
	tests := []struct {
		name          string
		doc           string
		wantProviders string
		wantModules   string
	}{
		{
			name:          "relative paths resolve against the registry host",
			doc:           `{"providers.v1":"/api/providers/v1","modules.v1":"/api/modules/v1/"}`,
			wantProviders: "https://registry.example.com/api/providers/v1/",
			wantModules:   "https://registry.example.com/api/modules/v1/",
		},
		{
			name:          "absolute https URLs are kept",
			doc:           `{"providers.v1":"https://providers.example.com/v1/","modules.v1":"https://modules.example.com/v1"}`,
			wantProviders: "https://providers.example.com/v1/",
			wantModules:   "https://modules.example.com/v1/",
		},
		{
			name:          "http URLs fall back to the https default",
			doc:           `{"providers.v1":"http://providers.example.com/v1/","modules.v1":"http://registry.example.com/v1/modules/"}`,
			wantProviders: "https://registry.example.com/v1/providers/",
			wantModules:   "https://registry.example.com/v1/modules/",
		},
		{
			name:          "other schemes fall back to the https default",
			doc:           `{"providers.v1":"file:///etc/","modules.v1":"ftp://registry.example.com/m/"}`,
			wantProviders: "https://registry.example.com/v1/providers/",
			wantModules:   "https://registry.example.com/v1/modules/",
		},
		{
			name:          "URLs with a query or fragment fall back to the https default",
			doc:           `{"providers.v1":"/api/providers/?v=1","modules.v1":"https://modules.example.com/v1/#top"}`,
			wantProviders: "https://registry.example.com/v1/providers/",
			wantModules:   "https://registry.example.com/v1/modules/",
		},
		{
			name:          "URLs with an empty query fall back to the https default",
			doc:           `{"providers.v1":"/api/providers/?","modules.v1":"/api/modules/?"}`,
			wantProviders: "https://registry.example.com/v1/providers/",
			wantModules:   "https://registry.example.com/v1/modules/",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newDiscovery().resolve(t.Context(), discoveryDoc(tt.doc), "registry.example.com")
			assert.Equal(t, tt.wantProviders, svc.providersV1)
			assert.Equal(t, tt.wantModules, svc.modulesV1)
		})
	}
}
