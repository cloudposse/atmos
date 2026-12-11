package ci

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// readerProvider is a provider that also reads event metadata directly.
type readerProvider struct {
	*MockProvider
	meta *EventMetadata
	err  error
}

func (r *readerProvider) EventMetadata() (*EventMetadata, error) { return r.meta, r.err }

func TestLookupEventMetadata_NilProvider(t *testing.T) {
	meta, err := LookupEventMetadata(nil)
	require.NoError(t, err)
	assert.Nil(t, meta)
}

func TestLookupEventMetadata_PrefersReaderWithoutResolvingBase(t *testing.T) {
	ctrl := gomock.NewController(t)
	mock := NewMockProvider(ctrl) // Any ResolveBase call fails the test: no expectation is set.

	meta, err := LookupEventMetadata(&readerProvider{MockProvider: mock, meta: &EventMetadata{HeadSHA: "head"}})

	require.NoError(t, err)
	require.NotNil(t, meta)
	assert.Equal(t, "head", meta.HeadSHA)
}

func TestLookupEventMetadata_ReaderError(t *testing.T) {
	ctrl := gomock.NewController(t)
	want := errors.New("boom")

	meta, err := LookupEventMetadata(&readerProvider{MockProvider: NewMockProvider(ctrl), err: want})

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
