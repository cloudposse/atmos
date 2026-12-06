package hashfile

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

func TestNewHashAndAlgorithmNames(t *testing.T) {
	assert.Equal(t, []string{"md5", "sha1", "sha256", "sha512"}, AlgorithmNames())
	for _, tc := range []struct {
		name string
		size int
	}{{"md5", 16}, {"sha1", 20}, {"sha256", 32}, {"sha512", 64}} {
		h, ok := NewHash(tc.name)
		require.True(t, ok, tc.name)
		assert.Equal(t, tc.size, h.Size(), tc.name)
	}
	_, ok := NewHash("crc32")
	assert.False(t, ok)
}

func TestParseChecksum(t *testing.T) {
	sum := sha256.Sum256([]byte("hello"))
	digest := hex.EncodeToString(sum[:])

	parsed, err := ParseChecksum("SHA256:" + strings.ToUpper(digest))
	require.NoError(t, err)
	assert.Equal(t, Checksum{Algorithm: "sha256", Hex: digest}, parsed)
	assert.Equal(t, "sha256:"+digest, parsed.String())

	for _, tc := range []struct {
		value   string
		wantErr error
	}{
		{digest, errUtils.ErrChecksumInvalid},
		{"sha256:", errUtils.ErrChecksumInvalid},
		{":" + digest, errUtils.ErrChecksumInvalid},
		{"sha256:zz" + digest[2:], errUtils.ErrChecksumInvalid},
		{"sha256:" + digest[:10], errUtils.ErrChecksumInvalid},
		{"sha512:" + digest, errUtils.ErrChecksumInvalid},
		{"crc32:" + digest, errUtils.ErrFileDigestAlgorithm},
	} {
		t.Run(tc.value, func(t *testing.T) {
			_, err := ParseChecksum(tc.value)
			require.ErrorIs(t, err, tc.wantErr)
		})
	}
}
