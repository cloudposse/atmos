package hashfile

import (
	"crypto/md5"  //nolint:gosec // Offered for compatibility with published checksums, not for security.
	"crypto/sha1" //nolint:gosec // Offered for compatibility with published checksums, not for security.
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"hash"
	"sort"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
)

// algorithms are the named hash functions that fs.digest and the http step's checksum accept.
var algorithms = map[string]func() hash.Hash{
	"md5":    md5.New,
	"sha1":   sha1.New,
	"sha256": sha256.New,
	"sha512": sha512.New,
}

// NewHash returns a new hash for a named algorithm (md5, sha1, sha256, or sha512), and false
// when the name is unknown.
func NewHash(name string) (hash.Hash, bool) {
	defer perf.Track(nil, "hashfile.NewHash")()

	constructor, ok := algorithms[name]
	if !ok {
		return nil, false
	}
	return constructor(), true
}

// AlgorithmNames returns the accepted algorithm names in sorted order, for hints and docs.
func AlgorithmNames() []string {
	defer perf.Track(nil, "hashfile.AlgorithmNames")()

	names := make([]string, 0, len(algorithms))
	for name := range algorithms {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Checksum is an expected digest written as `<algorithm>:<hex>`, for example `sha256:9f86d0...`.
type Checksum struct {
	// Algorithm is the lowercase algorithm name.
	Algorithm string
	// Hex is the expected digest as lowercase hexadecimal.
	Hex string
}

// ParseChecksum parses `<algorithm>:<hex>`. The algorithm prefix is required; the hex digest is
// case-insensitive and must have the length of the algorithm's digest.
func ParseChecksum(value string) (Checksum, error) {
	defer perf.Track(nil, "hashfile.ParseChecksum")()

	algorithm, digest, found := strings.Cut(strings.TrimSpace(value), ":")
	if !found || algorithm == "" || digest == "" {
		return Checksum{}, fmt.Errorf("%w: %q must be written as <algorithm>:<hex>", errUtils.ErrChecksumInvalid, value)
	}
	algorithm = strings.ToLower(algorithm)
	h, ok := NewHash(algorithm)
	if !ok {
		return Checksum{}, fmt.Errorf("%w: %q (valid algorithms: %s)", errUtils.ErrFileDigestAlgorithm, algorithm, strings.Join(AlgorithmNames(), ", "))
	}
	digest = strings.ToLower(digest)
	decoded, err := hex.DecodeString(digest)
	if err != nil || len(decoded) != h.Size() {
		return Checksum{}, fmt.Errorf("%w: %s digest must be %d hexadecimal characters", errUtils.ErrChecksumInvalid, algorithm, h.Size()*2)
	}
	return Checksum{Algorithm: algorithm, Hex: digest}, nil
}

// String renders the checksum as `<algorithm>:<hex>`.
func (c Checksum) String() string { //nolint:lintroller // Trivial fmt.Stringer; perf.Track overhead is unwarranted.
	return c.Algorithm + ":" + c.Hex
}
