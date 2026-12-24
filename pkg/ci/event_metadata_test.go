package ci

//go:generate go run go.uber.org/mock/mockgen -typed -destination=mock_event_metadata_test.go -package=ci github.com/cloudposse/atmos/pkg/ci/internal/provider EventMetadataReader

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// readerProvider is a provider that also reads event metadata directly.
// The embedded MockProvider rejects any unexpected ResolveBase call.
type readerProvider struct {
	*MockProvider
	*MockEventMetadataReader
}

func TestLookupEventMetadata_NilProvider(t *testing.T) {
	meta, err := LookupEventMetadata(nil)
	require.NoError(t, err)
	assert.Nil(t, meta)
}

func TestLookupEventMetadata_PrefersReaderWithoutResolvingBase(t *testing.T) {
	ctrl := gomock.NewController(t)
	reader := NewMockEventMetadataReader(ctrl)
	reader.EXPECT().EventMetadata().Return(&EventMetadata{HeadSHA: "head"}, nil)
	// Any ResolveBase call fails the test: no expectation is set on the provider mock.
	provider := &readerProvider{MockProvider: NewMockProvider(ctrl), MockEventMetadataReader: reader}

	meta, err := LookupEventMetadata(provider)

	require.NoError(t, err)
	require.NotNil(t, meta)
	assert.Equal(t, "head", meta.HeadSHA)
}

func TestLookupEventMetadata_ReaderError(t *testing.T) {
	ctrl := gomock.NewController(t)
	want := errors.New("boom")

	reader := NewMockEventMetadataReader(ctrl)
	reader.EXPECT().EventMetadata().Return(nil, want)
	provider := &readerProvider{MockProvider: NewMockProvider(ctrl), MockEventMetadataReader: reader}

	meta, err := LookupEventMetadata(provider)

	require.ErrorIs(t, err, want)
	assert.Nil(t, meta)
}

func TestLookupEventMetadata_FallsBackToResolveBase(t *testing.T) {
	tests := []struct {
		name       string
		resolution *BaseResolution
		err        error
		want       *EventMetadata
	}{
		{name: "head sha from resolution", resolution: &BaseResolution{HeadSHA: "head", Ref: "main"}, want: &EventMetadata{HeadSHA: "head"}},
		{name: "no resolution", resolution: nil, want: nil},
		{name: "resolution error", err: errors.New("fail"), want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			mock := NewMockProvider(ctrl)
			mock.EXPECT().ResolveBase().Return(tt.resolution, tt.err)

			meta, err := LookupEventMetadata(mock)

			if tt.err != nil {
				require.ErrorIs(t, err, tt.err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.want, meta)
		})
	}
}
