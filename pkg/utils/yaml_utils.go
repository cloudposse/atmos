package utils

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"hash/maphash"
	"maps"
	"os"
	"strconv"
	"strings"
	"sync"

	yaml "gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	pkgdata "github.com/cloudposse/atmos/pkg/data"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	atmosGit "github.com/cloudposse/atmos/pkg/git"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/yaml/expand"
	"github.com/cloudposse/atmos/pkg/yaml/scalar"
)

const (
	// Atmos YAML functions.
	AtmosYamlFuncCILabels                = "!ci.labels"
	AtmosYamlFuncStarlark                = "!starlark"
	AtmosYamlFuncExec                    = "!exec"
	AtmosYamlFuncSecret                  = "!secret"
	AtmosYamlFuncStore                   = "!store"
	AtmosYamlFuncStoreGet                = "!store.get"
	AtmosYamlFuncTemplate                = "!template"
	AtmosYamlFuncTerraformOutput         = "!terraform.output"
	AtmosYamlFuncTerraformState          = "!terraform.state"
	AtmosYamlFuncEnv                     = "!env"
	AtmosYamlFuncCEL                     = "!cel"
	AtmosYamlFuncInclude                 = "!include"
	AtmosYamlFuncIncludeRaw              = "!include.raw"
	AtmosYamlFuncGitRoot                 = atmosGit.YAMLFuncRepoRoot
	AtmosYamlFuncGitRootAlias            = atmosGit.YAMLFuncRoot
	AtmosYamlFuncGitSha                  = atmosGit.YAMLFuncSHA
	AtmosYamlFuncGitBranch               = atmosGit.YAMLFuncBranch
	AtmosYamlFuncGitRef                  = atmosGit.YAMLFuncRef
	AtmosYamlFuncGitRepository           = atmosGit.YAMLFuncRepository
	AtmosYamlFuncGitOwner                = atmosGit.YAMLFuncOwner
	AtmosYamlFuncGitName                 = atmosGit.YAMLFuncName
	AtmosYamlFuncGitHost                 = atmosGit.YAMLFuncHost
	AtmosYamlFuncGitUrl                  = atmosGit.YAMLFuncURL
	AtmosYamlFuncAppend                  = "!append"
	AtmosYamlFuncCwd                     = "!cwd"
	AtmosYamlFuncUnset                   = "!unset"
	AtmosYamlFuncRandom                  = "!random"
	AtmosYamlFuncLiteral                 = "!literal"
	AtmosYamlFuncAwsAccountID            = "!aws.account_id"
	AtmosYamlFuncAwsCallerIdentityArn    = "!aws.caller_identity_arn"
	AtmosYamlFuncAwsCallerIdentityUserID = "!aws.caller_identity_user_id"
	AtmosYamlFuncAwsRegion               = "!aws.region"
	AtmosYamlFuncAwsOrganizationID       = "!aws.organization_id"
	AtmosYamlFuncAwsCloudFormationOutput = "!aws.cloudformation.output"
	AtmosYamlFuncEmulator                = "!emulator"
	AtmosYamlFuncVersion                 = "!version"
	AtmosYamlFuncTags                    = "!tags"
	AtmosYamlFuncLabels                  = "!labels"
	AtmosYamlFuncLabelsKeys              = "!labels.keys"
	AtmosYamlFuncLabelsValues            = "!labels.values"

	DefaultYAMLIndent    = 2
	cacheFingerprintBase = 16
	cacheKeySeparator    = ":"
)

var (
	AtmosYamlTags = []string{
		AtmosYamlFuncCILabels,
		AtmosYamlFuncStarlark,
		AtmosYamlFuncExec,
		AtmosYamlFuncSecret,
		AtmosYamlFuncStore,
		AtmosYamlFuncStoreGet,
		AtmosYamlFuncTemplate,
		AtmosYamlFuncTerraformOutput,
		AtmosYamlFuncTerraformState,
		AtmosYamlFuncEnv,
		AtmosYamlFuncCEL,
		AtmosYamlFuncGitRoot,
		AtmosYamlFuncGitRootAlias,
		AtmosYamlFuncGitSha,
		AtmosYamlFuncGitBranch,
		AtmosYamlFuncGitRef,
		AtmosYamlFuncGitRepository,
		AtmosYamlFuncGitOwner,
		AtmosYamlFuncGitName,
		AtmosYamlFuncGitHost,
		AtmosYamlFuncGitUrl,
		AtmosYamlFuncAppend,
		AtmosYamlFuncCwd,
		AtmosYamlFuncUnset,
		AtmosYamlFuncRandom,
		AtmosYamlFuncLiteral,
		AtmosYamlFuncAwsAccountID,
		AtmosYamlFuncAwsCallerIdentityArn,
		AtmosYamlFuncAwsCallerIdentityUserID,
		AtmosYamlFuncAwsRegion,
		AtmosYamlFuncAwsOrganizationID,
		AtmosYamlFuncAwsCloudFormationOutput,
		AtmosYamlFuncEmulator,
		AtmosYamlFuncVersion,
		AtmosYamlFuncTags,
		AtmosYamlFuncLabels,
		AtmosYamlFuncLabelsKeys,
		AtmosYamlFuncLabelsValues,
	}

	// AtmosYamlTagsMap provides O(1) lookup for custom tag checking.
	// This optimization replaces the O(n) SliceContainsString calls that were previously
	// called 75M+ times, causing significant performance overhead.
	atmosYamlTagsMap = map[string]bool{
		AtmosYamlFuncCILabels:                true,
		AtmosYamlFuncStarlark:                true,
		AtmosYamlFuncExec:                    true,
		AtmosYamlFuncSecret:                  true,
		AtmosYamlFuncStore:                   true,
		AtmosYamlFuncStoreGet:                true,
		AtmosYamlFuncTemplate:                true,
		AtmosYamlFuncTerraformOutput:         true,
		AtmosYamlFuncTerraformState:          true,
		AtmosYamlFuncEnv:                     true,
		AtmosYamlFuncCEL:                     true,
		AtmosYamlFuncGitRoot:                 true,
		AtmosYamlFuncGitRootAlias:            true,
		AtmosYamlFuncGitSha:                  true,
		AtmosYamlFuncGitBranch:               true,
		AtmosYamlFuncGitRef:                  true,
		AtmosYamlFuncGitRepository:           true,
		AtmosYamlFuncGitOwner:                true,
		AtmosYamlFuncGitName:                 true,
		AtmosYamlFuncGitHost:                 true,
		AtmosYamlFuncGitUrl:                  true,
		AtmosYamlFuncAppend:                  true,
		AtmosYamlFuncCwd:                     true,
		AtmosYamlFuncUnset:                   true,
		AtmosYamlFuncRandom:                  true,
		AtmosYamlFuncLiteral:                 true,
		AtmosYamlFuncAwsAccountID:            true,
		AtmosYamlFuncAwsCallerIdentityArn:    true,
		AtmosYamlFuncAwsCallerIdentityUserID: true,
		AtmosYamlFuncAwsRegion:               true,
		AtmosYamlFuncAwsOrganizationID:       true,
		AtmosYamlFuncAwsCloudFormationOutput: true,
		AtmosYamlFuncEmulator:                true,
		AtmosYamlFuncVersion:                 true,
		AtmosYamlFuncTags:                    true,
		AtmosYamlFuncLabels:                  true,
		AtmosYamlFuncLabelsKeys:              true,
		AtmosYamlFuncLabelsValues:            true,
	}

	// ParsedYAML cache stores parsed yaml.Node objects and their position
	// information to avoid re-parsing the same files multiple times. Cache key
	// is file path + in-process content fingerprint. Values are *parsedYAMLCacheEntry and are
	// treated as immutable post-insert; readers receive deep copies (the
	// underlying yaml.Node tree has pointer-sharing aliases that would
	// otherwise corrupt the cache if mutated).
	//
	// Uses sync.Map (not a RWMutex-protected map) because the write path is
	// highly contended at scale: in a large-stack workload (~22k
	// UnmarshalYAMLFromFileWithPositions calls), the prior RWMutex.Lock()
	// inside cacheParsedYAML serialized every write across goroutines while
	// holding the lock during the expensive deepCopyYAMLNode work. The
	// lock-free sync.Map removes the global lock and optimizes for the
	// disjoint-key write pattern this cache exhibits.
	parsedYAMLCache sync.Map // map[string]*parsedYAMLCacheEntry (immutable post-insert).

	// DecodedYAMLCache stores the post-Decode + post-Intern result of
	// UnmarshalYAMLFromFileWithPositions[map[string]any] so that repeat callers
	// (transitively imported files in describe-affected, ~22k calls in the
	// reference workload) skip the per-call yaml.Node.Decode and
	// InternStringsInMap walks. The parsedYAMLCache above only avoids re-parsing;
	// Decode + Intern still ran on every call and accounted for ~500-700µs per
	// invocation, dominating the function's cost once the parsed-node cache hit.
	//
	// Cache key: file path + in-process content fingerprint (same as
	// parsedYAMLCache). Values are *decodedYAMLCacheEntry with both the decoded
	// map and its positions; readers receive deep copies (DeepCopyMap +
	// clonePositions) to preserve the
	// immutable-post-insert contract. Only the map[string]any generic
	// instantiation populates this cache; other generic T fall through to the
	// existing Decode path.
	decodedYAMLCache sync.Map // map[string]*decodedYAMLCacheEntry (immutable post-insert).

	// Per-key locks to prevent race conditions when multiple goroutines
	// try to parse the same file simultaneously. This prevents 156+ goroutines
	// from all parsing the same file when they could share the result.
	parsedYAMLLocks     = make(map[string]*sync.Mutex)
	parsedYAMLLocksMu   sync.Mutex
	parsedYAMLCacheSeed = maphash.MakeSeed()

	// Cache hit/miss counters. Exposed (unexported) so tests can verify that
	// repeated parses of the same file are served from the cache.
	parsedYAMLCacheStats struct {
		sync.RWMutex
		hits   int64
		misses int64
	}

	ErrIncludeYamlFunctionInvalidArguments    = errors.New("invalid number of arguments in the !include function")
	ErrIncludeYamlFunctionInvalidFile         = errors.New("the !include function references a file that does not exist")
	ErrIncludeYamlFunctionInvalidAbsPath      = errors.New("failed to convert the file path to an absolute path in the !include function")
	ErrIncludeYamlFunctionFailedStackManifest = errors.New("failed to process the stack manifest with the !include function")
	ErrIncludeYamlFunctionOCIMissingPath      = errors.New("the !include function requires a '//' path to the file inside the oci:// artifact")
	ErrNilAtmosConfig                         = errors.New("atmosConfig cannot be nil")

	// Buffer pool that reuses bytes.Buffer objects to reduce allocations in YAML encoding.
	// Buffer pooling significantly reduces memory allocations and GC pressure when
	// converting large data structures to YAML, which happens frequently during
	// stack processing and output generation.
	yamlBufferPool = sync.Pool{
		New: func() interface{} {
			return new(bytes.Buffer)
		},
	}
)

// parsedYAMLCacheEntry stores a parsed YAML node and its position information.
type parsedYAMLCacheEntry struct {
	node      yaml.Node
	positions PositionMap
}

// decodedYAMLCacheEntry stores the post-Decode + post-Intern result for the
// map[string]any specialization of UnmarshalYAMLFromFileWithPositions, plus
// the matching position map. Both are deep-copied on retrieval to keep the
// cached value immutable.
type decodedYAMLCacheEntry struct {
	data      map[string]any
	positions PositionMap
}

func yamlKeyDelimiter(atmosConfig *schema.AtmosConfiguration) string {
	if atmosConfig == nil {
		return ""
	}
	return atmosConfig.Settings.YAML.KeyDelimiter
}

// deepCopyDecodedMap is a local deep-copy for the decoded-YAML cache. It
// covers the value types produced by yaml.Node.Decode + InternStringsInMap:
// nested map[string]any, []any, and immutable primitives (string, numbers,
// bool). Atmos custom tags are pre-processed into strings before this point,
// so no exotic types appear. We can't use pkg/merge.DeepCopyMap here because
// pkg/merge imports pkg/utils.
func deepCopyDecodedMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = deepCopyDecodedValue(v)
	}
	return out
}

func deepCopyDecodedValue(v any) any {
	switch val := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, vv := range val {
			out[k] = deepCopyDecodedValue(vv)
		}
		return out
	case []any:
		out := make([]any, len(val))
		for i, vv := range val {
			out[i] = deepCopyDecodedValue(vv)
		}
		return out
	default:
		// Primitives (string, int*, uint*, float*, bool) and nil are
		// immutable in Go's value model — sharing the reference is safe.
		return val
	}
}

// getCachedDecodedYAML retrieves a cached decoded+interned result for the
// given file and content. Returns deep copies so the cache remains immutable
// across concurrent readers. The sync.Map.Load is non-blocking; the deep copy
// runs outside any critical section.
func getCachedDecodedYAML(file, content string, keyDelimiter string) (map[string]any, PositionMap, bool) {
	cacheKey := generateParsedYAMLCacheKey(file, content, keyDelimiter)
	if cacheKey == "" {
		return nil, nil, false
	}
	raw, found := decodedYAMLCache.Load(cacheKey)
	if !found {
		return nil, nil, false
	}
	entry, ok := raw.(*decodedYAMLCacheEntry)
	if !ok {
		return nil, nil, false
	}
	dataCopy := deepCopyDecodedMap(entry.data)
	return dataCopy, clonePositions(entry.positions), true
}

// cacheDecodedYAML stores a decoded+interned result. The deep copy runs
// BEFORE the sync.Map.Store so the cache's critical section is only the
// atomic store, not the expensive recursive map copy.
func cacheDecodedYAML(file, content string, keyDelimiter string, data map[string]any, positions PositionMap) {
	cacheKey := generateParsedYAMLCacheKey(file, content, keyDelimiter)
	if cacheKey == "" || data == nil {
		return
	}
	dataCopy := deepCopyDecodedMap(data)
	decodedYAMLCache.Store(cacheKey, &decodedYAMLCacheEntry{
		data:      dataCopy,
		positions: clonePositions(positions),
	})
}

// generateParsedYAMLCacheKey generates a cache key from file path, content,
// and key delimiter. The fingerprints ensure that template-processed files with
// different contexts or delimiter settings get different cache entries. This is
// only an in-process cache key, not a security boundary or persisted digest.
func generateParsedYAMLCacheKey(file string, content string, keyDelimiter ...string) string {
	if file == "" || content == "" {
		return ""
	}

	var h maphash.Hash
	h.SetSeed(parsedYAMLCacheSeed)
	_, _ = h.WriteString(content)
	contentFingerprint := strconv.FormatUint(h.Sum64(), cacheFingerprintBase)

	h.Reset()
	h.SetSeed(parsedYAMLCacheSeed)
	delimiter := ""
	if len(keyDelimiter) > 0 {
		delimiter = keyDelimiter[0]
	}
	_, _ = h.WriteString(delimiter)
	delimiterFingerprint := strconv.FormatUint(h.Sum64(), cacheFingerprintBase)

	// Cache key format: "filepath:content-length:content-fingerprint:delimiter-length:delimiter-fingerprint"
	// This ensures that:
	// - Static files (same content): same cache key → cache hit
	// - Template files with same context: same cache key → cache hit
	// - Template files with different context: different cache key → cache miss (correct behavior)
	// - Same file/content parsed with different key_delimiter values gets separate entries
	return strings.Join([]string{
		file,
		strconv.Itoa(len(content)),
		contentFingerprint,
		strconv.Itoa(len(delimiter)),
		delimiterFingerprint,
	}, cacheKeySeparator)
}

// getOrCreateCacheLock returns a mutex for the given cache key.
// This implements per-key locking to prevent race conditions when multiple
// goroutines try to parse the same file simultaneously.
func getOrCreateCacheLock(cacheKey string) *sync.Mutex {
	parsedYAMLLocksMu.Lock()
	defer parsedYAMLLocksMu.Unlock()

	mu, exists := parsedYAMLLocks[cacheKey]
	if !exists {
		mu = &sync.Mutex{}
		parsedYAMLLocks[cacheKey] = mu
	}
	return mu
}

// deepCopyYAMLNode recursively deep-copies a yaml.Node tree.
// This is required because copying a yaml.Node struct only copies the slice header,
// leaving Content and Alias fields aliased to the original.
// Without deep copying, mutations to cached nodes would affect all consumers.
func deepCopyYAMLNode(n *yaml.Node) *yaml.Node {
	return copyYAMLNodeGraph(n, make(map[*yaml.Node]*yaml.Node))
}

// copyYAMLNodeGraph preserves shared alias targets and supports recursive aliases.
func copyYAMLNodeGraph(n *yaml.Node, seen map[*yaml.Node]*yaml.Node) *yaml.Node {
	if n == nil {
		return nil
	}

	if copied, ok := seen[n]; ok {
		return copied
	}

	// Copy the struct fields.
	cp := *n
	seen[n] = &cp

	// Deep copy the Content slice.
	if n.Content != nil {
		cp.Content = make([]*yaml.Node, len(n.Content))
		for i, c := range n.Content {
			cp.Content[i] = copyYAMLNodeGraph(c, seen)
		}
	}

	// Deep copy the Alias pointer.
	if n.Alias != nil {
		cp.Alias = copyYAMLNodeGraph(n.Alias, seen)
	}

	return &cp
}

// clonePositions creates a copy of a PositionMap to prevent aliasing.
// This is required because maps are reference types in Go - returning or storing
// the same map reference would allow mutations to affect the cache and other consumers.
func clonePositions(positions PositionMap) PositionMap {
	if positions == nil {
		return nil
	}

	// Create new map with same capacity.
	clone := make(PositionMap, len(positions))
	for k, v := range positions {
		// Position is a simple struct with int fields, so value copy is sufficient.
		clone[k] = v
	}
	return clone
}

// getCachedParsedYAML retrieves a cached parsed YAML node if it exists.
// Returns a copy of the node and positions to prevent external mutations.
//
// The sync.Map.Load is non-blocking and the deep-copy of the cached entry runs
// outside any critical section: cached values are treated as immutable
// post-insert (see cacheParsedYAML), so concurrent goroutines may safely
// deep-copy them without coordination.
//
// Note: Statistics tracking is done by the caller to avoid double-counting.
// Note: perf.Track() removed from this hot path to reduce overhead.
func getCachedParsedYAML(file string, content string, keyDelimiter string) (*yaml.Node, PositionMap, bool) {
	cacheKey := generateParsedYAMLCacheKey(file, content, keyDelimiter)
	if cacheKey == "" {
		return nil, nil, false
	}

	raw, found := parsedYAMLCache.Load(cacheKey)
	if !found {
		return nil, nil, false
	}
	entry, ok := raw.(*parsedYAMLCacheEntry)
	if !ok {
		return nil, nil, false
	}

	// Return copies to prevent mutations affecting the cache.
	nodeCopy := deepCopyYAMLNode(&entry.node)
	positionsCopy := clonePositions(entry.positions)
	return nodeCopy, positionsCopy, true
}

// cacheParsedYAML stores a parsed YAML node in the cache.
// Stores copies to prevent external mutations from affecting the cache.
//
// The deep copy of node + positions runs BEFORE the sync.Map.Store so the
// cache's critical section is only the atomic store, not the expensive
// recursive yaml.Node copy. Combined with sync.Map's lock-free read path,
// this removes the global write-lock that previously serialized every cache
// write across the ~22k UnmarshalYAMLFromFileWithPositions calls produced by
// a large-stack describe-affected run.
//
// Note: perf.Track() removed from this hot path to reduce overhead.
func cacheParsedYAML(file string, content string, keyDelimiter string, node *yaml.Node, positions PositionMap) {
	cacheKey := generateParsedYAMLCacheKey(file, content, keyDelimiter)
	if cacheKey == "" || node == nil {
		return
	}

	// Store copies to prevent external mutations from affecting the cache.
	nodeCopy := deepCopyYAMLNode(node)
	positionsCopy := clonePositions(positions)
	parsedYAMLCache.Store(cacheKey, &parsedYAMLCacheEntry{
		node:      *nodeCopy,
		positions: positionsCopy,
	})
}

// clearParsedYAMLCache empties the parsed YAML cache. Used by tests that need to
// reset cache state between subtests for isolation.
func clearParsedYAMLCache() {
	parsedYAMLCache.Range(func(key, _ any) bool {
		parsedYAMLCache.Delete(key)
		return true
	})
}

// parseAndCacheYAML parses YAML content and caches the result.
// This is extracted to reduce nesting complexity in UnmarshalYAMLFromFileWithPositions.
func parseAndCacheYAML(atmosConfig *schema.AtmosConfiguration, input string, file string) (*yaml.Node, PositionMap, error) {
	// Parse the YAML.
	var parsedNode yaml.Node
	b := []byte(input)

	// Unmarshal into yaml.Node.
	if err := yaml.Unmarshal(b, &parsedNode); err != nil {
		return nil, nil, err
	}

	// Extract positions if provenance tracking is enabled.
	var positions PositionMap
	if atmosConfig != nil && atmosConfig.TrackProvenance {
		positions = ExtractYAMLPositions(&parsedNode, true)
	}

	// Expand delimited keys (e.g., "a.b: v" -> "a: {b: v}") if configured.
	// This runs before custom tag processing so expanded keys are available for tag resolution.
	keyDelimiter := yamlCachePolicy(atmosConfig)
	if delimiter := yamlKeyDelimiter(atmosConfig); delimiter != "" {
		expand.KeyDelimiters(&parsedNode, delimiter)
	}

	// Keep unquoted digit-only scalars the decoder would turn into lossy floats (e.g. 068007702576) as strings.
	scalar.PreserveDigitStrings(&parsedNode)

	// Process custom tags.
	if err := processCustomTags(atmosConfig, &parsedNode, file); err != nil {
		return nil, nil, err
	}

	// Cache the parsed and processed node with content-aware key.
	cacheParsedYAML(file, input, keyDelimiter, &parsedNode, positions)

	return &parsedNode, positions, nil
}

// handleCacheMiss handles the cache miss case with per-key locking and double-checked locking.
// This prevents multiple goroutines from parsing the same file simultaneously.
func handleCacheMiss(atmosConfig *schema.AtmosConfiguration, file string, input string) (*yaml.Node, PositionMap, error) {
	keyDelimiter := yamlCachePolicy(atmosConfig)
	cacheKey := generateParsedYAMLCacheKey(file, input, keyDelimiter)
	mu := getOrCreateCacheLock(cacheKey)
	mu.Lock()
	defer mu.Unlock()

	// Double-check: another goroutine may have cached it while we waited for the lock.
	node, positions, found := getCachedParsedYAML(file, input, keyDelimiter)
	if found {
		// Check if we need positions but the cached entry lacks them.
		// This can happen if the file was first parsed without provenance tracking.
		needsPositions := atmosConfig != nil && atmosConfig.TrackProvenance && len(positions) == 0
		if !needsPositions {
			// Another goroutine cached it while we waited - valid cache hit!
			parsedYAMLCacheStats.Lock()
			parsedYAMLCacheStats.hits++
			parsedYAMLCacheStats.Unlock()
			return node, positions, nil
		}
		// Fall through to re-parse with position tracking.
	}

	// Still not in cache (or needs re-parsing for positions).
	// Track cache miss.
	parsedYAMLCacheStats.Lock()
	parsedYAMLCacheStats.misses++
	parsedYAMLCacheStats.Unlock()

	// Parse and cache the YAML.
	node, positions, err := parseAndCacheYAML(atmosConfig, input, file)
	if err != nil {
		return nil, nil, err
	}

	return node, positions, nil
}

// PrintAsYAML prints the provided value as YAML document to the console with syntax highlighting.
// Use PrintAsYAMLSimple for non-TTY output (pipes, redirects) to avoid expensive highlighting.
func PrintAsYAML(atmosConfig *schema.AtmosConfiguration, data any) error {
	defer perf.Track(atmosConfig, "utils.PrintAsYAML")()

	y, err := GetHighlightedYAML(atmosConfig, data)
	if err != nil {
		return err
	}
	return pkgdata.Writeln(y)
}

// PrintAsYAMLSimple prints the provided value as YAML document without syntax highlighting.
// This is a fast-path for non-TTY output (files, pipes, redirects) that skips expensive
// syntax highlighting, reducing output time from ~6s to <1s for large configurations.
func PrintAsYAMLSimple(atmosConfig *schema.AtmosConfiguration, data any) error {
	defer perf.Track(atmosConfig, "utils.PrintAsYAMLSimple")()

	if atmosConfig == nil {
		return ErrNilAtmosConfig
	}

	indent := getIndentFromConfig(atmosConfig)
	y, err := convertToYAMLOutput(data, YAMLOptions{Indent: indent})
	if err != nil {
		return err
	}
	return pkgdata.Writeln(y)
}

// rawScalarOutput reports whether data is a top-level string scalar that must be printed verbatim
// (without YAML quoting) and returns its text. This mirrors how yq prints a scalar result, so
// `acct=$(atmos describe component ... --query .vars.acct)` captures the bare value. Maps and lists,
// as well as non-string scalars (integers, floats, booleans, null), keep their regular YAML encoding,
// which already prints them as plain scalars. Strings nested inside maps and lists are still quoted
// when the quoting is required to preserve their type. An unevaluated YAML function is printed as
// its "!tag argument" expression, as yq prints a tagged scalar's text.
func rawScalarOutput(data any) (string, bool) {
	str, ok := data.(string)
	if !ok {
		return "", false
	}
	return yamlsource.Expression(str) + "\n", true
}

// convertToYAMLOutput converts data to display text for a describe-style result.
// It differs from ConvertToYAML only in that a top-level string scalar is emitted verbatim.
func convertToYAMLOutput(data any, opts YAMLOptions) (string, error) {
	if raw, ok := rawScalarOutput(data); ok {
		return raw, nil
	}
	opts.EmbeddedFunctionExpressions = true
	return ConvertToYAML(data, opts)
}

func getIndentFromConfig(atmosConfig *schema.AtmosConfiguration) int {
	if atmosConfig == nil || atmosConfig.Settings.Terminal.TabWidth <= 0 {
		return DefaultYAMLIndent
	}
	return atmosConfig.Settings.Terminal.TabWidth
}

func GetHighlightedYAML(atmosConfig *schema.AtmosConfiguration, data any) (string, error) {
	defer perf.Track(atmosConfig, "utils.GetHighlightedYAML")()

	// A top-level string scalar is printed verbatim; it is a value, not a YAML document to highlight.
	if raw, ok := rawScalarOutput(data); ok {
		return raw, nil
	}

	y, err := ConvertToYAML(data, YAMLOptions{Indent: getIndentFromConfig(atmosConfig), EmbeddedFunctionExpressions: true})
	if err != nil {
		return "", err
	}
	highlighted, err := HighlightCodeWithConfig(atmosConfig, y)
	if err != nil {
		return y, err
	}
	return highlighted, nil
}

// PrintAsYAMLToFileDescriptor prints the provided value as YAML document to a file descriptor.
func PrintAsYAMLToFileDescriptor(atmosConfig *schema.AtmosConfiguration, data any) error {
	defer perf.Track(atmosConfig, "utils.PrintAsYAMLToFileDescriptor")()

	if atmosConfig == nil {
		return ErrNilAtmosConfig
	}

	indent := getIndentFromConfig(atmosConfig)
	y, err := ConvertToYAML(data, YAMLOptions{Indent: indent, EmbeddedFunctionExpressions: true})
	if err != nil {
		return err
	}

	// Log the YAML data.
	// Note: This logs multiline YAML which will be formatted by the logger.
	// For large data structures, this may produce verbose output.
	log.Debug("PrintAsYAMLToFileDescriptor", "data", y)
	return nil
}

// WriteToFileAsYAML converts the provided value to YAML and writes it to the specified file.
func WriteToFileAsYAML(filePath string, data any, fileMode os.FileMode) error {
	defer perf.Track(nil, "utils.WriteToFileAsYAML")()

	y, err := ConvertToYAML(data, YAMLOptions{Indent: DefaultYAMLIndent, EmbeddedFunctionExpressions: true})
	if err != nil {
		return err
	}

	err = os.WriteFile(filePath, []byte(y), fileMode)
	if err != nil {
		return err
	}
	return nil
}

func WriteToFileAsYAMLWithConfig(atmosConfig *schema.AtmosConfiguration, filePath string, data any, fileMode os.FileMode) error {
	defer perf.Track(atmosConfig, "utils.WriteToFileAsYAMLWithConfig")()

	if atmosConfig == nil {
		return ErrNilAtmosConfig
	}

	indent := getIndentFromConfig(atmosConfig)
	log.Debug("WriteToFileAsYAMLWithConfig", "tabWidth", indent, "filePath", filePath)

	y, err := ConvertToYAML(data, YAMLOptions{Indent: indent, EmbeddedFunctionExpressions: true})
	if err != nil {
		return err
	}

	err = os.WriteFile(filePath, []byte(y), fileMode)
	if err != nil {
		return err
	}
	return nil
}

type YAMLOptions struct {
	Indent int
	// PreserveFunctionSources is for internal template/serialization passes only.
	PreserveFunctionSources bool
	// EmbeddedFunctionExpressions writes each unevaluated YAML function that is left inside larger
	// text, which cannot be a tag, as its "!tag argument" expression instead of the internal source
	// transport. Set it for YAML that leaves Atmos (command output and files that Atmos writes);
	// Atmos must not parse such YAML again to evaluate functions, so internal passes leave it unset.
	EmbeddedFunctionExpressions bool
}

// LongString is a string type that encodes as a YAML folded scalar (>).
// This is used to wrap long strings across multiple lines for better readability.
type LongString string

// MarshalYAML implements yaml.Marshaler to encode as a folded scalar.
func (s LongString) MarshalYAML() (interface{}, error) {
	node := &yaml.Node{
		Kind:  yaml.ScalarNode,
		Style: yaml.FoldedStyle, // Use > style for folded scalar
		Value: string(s),
	}
	return node, nil
}

// WrapLongStrings walks a data structure and converts strings longer than maxLength
// to LongString type, which will be encoded as YAML folded scalars (>) for better readability.
func WrapLongStrings(data any, maxLength int) any {
	defer perf.Track(nil, "utils.WrapLongStrings")()

	if maxLength <= 0 {
		return data
	}

	switch v := data.(type) {
	case map[string]any:
		result := make(map[string]any, len(v))
		for key, value := range v {
			result[key] = WrapLongStrings(value, maxLength)
		}
		return result

	case []any:
		result := make([]any, len(v))
		for i, value := range v {
			result[i] = WrapLongStrings(value, maxLength)
		}
		return result

	case string:
		// Convert long single-line strings to LongString
		if len(v) > maxLength && !strings.Contains(v, "\n") {
			return LongString(v)
		}
		return v

	default:
		// For all other types (int, bool, etc.), return as-is
		return data
	}
}

func ConvertToYAML(data any, opts ...YAMLOptions) (string, error) {
	defer perf.Track(nil, "utils.ConvertToYAML")()

	// Clean up duplicate array index keys created by Viper.
	// Viper sometimes creates both array entries and indexed map keys (e.g., both "steps" array
	// and "steps[0]", "steps[1]" keys) when merging configurations. This cleanup removes the
	// indexed keys when an array exists to prevent duplicate output in YAML.
	cleanedData := CleanupArrayIndexKeys(data)

	// Get a buffer from the pool to reduce allocations.
	buf := yamlBufferPool.Get().(*bytes.Buffer)
	buf.Reset() // Ensure buffer is clean.

	// Return buffer to pool when done.
	defer func() {
		buf.Reset()
		yamlBufferPool.Put(buf)
	}()

	encoder := yaml.NewEncoder(buf)

	indent := DefaultYAMLIndent
	if len(opts) > 0 && opts[0].Indent > 0 {
		indent = opts[0].Indent
	}
	encoder.SetIndent(indent)

	// Internal serialization keeps source markers verbatim, so it needs no node
	// rewrite. Avoid an extra encode/parse pass on every template rendering.
	if len(opts) > 0 && opts[0].PreserveFunctionSources {
		if node, ok := cleanedData.(yaml.Node); ok {
			cleanedData = &node
		}
		if err := encoder.Encode(cleanedData); err != nil {
			return "", err
		}
		return buf.String(), nil
	}

	var outputNode *yaml.Node
	switch value := cleanedData.(type) {
	case *yaml.Node:
		outputNode = deepCopyYAMLNode(value)
	case yaml.Node:
		outputNode = deepCopyYAMLNode(&value)
	default:
		outputNode = &yaml.Node{}
		if err := outputNode.Encode(cleanedData); err != nil {
			return "", err
		}
	}
	yamlsource.RestoreTags(outputNode)
	if len(opts) > 0 && opts[0].EmbeddedFunctionExpressions {
		yamlsource.ShowEmbedded(outputNode)
	}
	if err := encoder.Encode(outputNode); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// processCustomTags walks a YAML node tree and processes any custom Atmos
// tags it contains. The entry point performs the fast hasCustomTags scan
// ONCE; if the tree contains no custom tags anywhere, it returns immediately.
// If any custom tag is found, processCustomTagsInner does the actual walk
// without re-checking subtrees — saving O(depth) redundant tree scans that
// the prior implementation incurred by re-running hasCustomTags on every
// recursive call.
//
// Background: in a large describe-affected run (~9k processCustomTags
// invocations) the redundant per-recursion hasCustomTags walks accounted
// for the bulk of the 31s cumulative CPU time. Hoisting the check to the
// top eliminates that overhead without changing behavior for tag-free
// subtrees (which still benefit from the early exit).
func processCustomTags(atmosConfig *schema.AtmosConfiguration, node *yaml.Node, file string) error {
	defer perf.Track(atmosConfig, "utils.processCustomTags")()
	strict, err := ExplicitYAMLTags(atmosConfig)
	if err != nil {
		return err
	}
	if !strict {
		preserveLegacyConditionFields(node, make(map[*yaml.Node]bool))
	}

	if node.Kind == yaml.DocumentNode && len(node.Content) > 0 {
		return processCustomTags(atmosConfig, node.Content[0], file)
	}

	// Early exit: skip processing if this subtree has no custom tags.
	// This avoids expensive recursive processing for YAML subtrees that don't use custom tags.
	// Most YAML content doesn't use custom tags, so this optimization significantly reduces
	// unnecessary recursion and tag checking.
	//
	// The one exception is a literal_fields key: only the loader may write it, so a tree that
	// holds one still gets the step sanitizing pass even without any custom tag.
	tagged, hasLiteralFieldsKey := scanTagsAndLiteralFieldsKey(node)
	if !tagged && !hasLiteralFieldsKey {
		return nil
	}

	// Record which step fields carry !literal before the walk below clears those tags, and strip
	// any literal_fields a user wrote on a workflow or hook step.
	markLiteralStepFields(node)
	if !tagged {
		return nil
	}

	// Walk stack tags through the shared policy, including script-source provenance.
	return processCustomTagsInner(atmosConfig, node, file)
}

// processCustomTagsInner walks an already-scanned subtree under the stack policy.
func processCustomTagsInner(atmosConfig *schema.AtmosConfiguration, node *yaml.Node, file string) error {
	policy := getStackManifestTagPolicy()
	if atmosConfig != nil && atmosConfig.DeferStackIncludes {
		policy.Handlers = maps.Clone(policy.Handlers)
		delete(policy.Handlers, AtmosYamlFuncInclude)
		delete(policy.Handlers, AtmosYamlFuncIncludeRaw)
	}
	return WalkYAMLTags(atmosConfig, node, file, policy)
}

func getValueWithTag(n *yaml.Node) string {
	tag := strings.TrimSpace(n.Tag)
	val := strings.TrimSpace(n.Value)
	return strings.TrimSpace(tag + " " + val)
}

// hasCustomTags performs a fast scan to check if a node or any of its children contain explicit YAML tags.
// This includes unsupported tags so processCustomTags can return validation errors instead of skipping them.
func hasCustomTags(node *yaml.Node) bool {
	if node == nil {
		return false
	}

	// Check if this node has an explicit custom tag. Standard YAML tags start with !!.
	tag := strings.TrimSpace(node.Tag)
	if strings.HasPrefix(tag, "!") && !strings.HasPrefix(tag, "!!") {
		return true
	}

	// Recursively check children.
	for _, child := range node.Content {
		if hasCustomTags(child) {
			return true
		}
	}

	return false
}

// scanTagsAndLiteralFieldsKey makes one pass over a node tree. It reports whether the tree holds an
// explicit custom tag (the same test as hasCustomTags) and, when it holds none, whether any mapping
// has a literal_fields key. The scan stops at the first custom tag, since the caller then runs the
// full literal-fields pass anyway.
func scanTagsAndLiteralFieldsKey(node *yaml.Node) (tagged, hasLiteralFieldsKey bool) {
	if node == nil {
		return false, false
	}
	tag := strings.TrimSpace(node.Tag)
	if strings.HasPrefix(tag, "!") && !strings.HasPrefix(tag, "!!") {
		return true, false
	}
	if node.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(node.Content); i += 2 {
			if node.Content[i].Value == schema.LiteralFieldsKey {
				hasLiteralFieldsKey = true
				break
			}
		}
	}
	for _, child := range node.Content {
		childTagged, childHasKey := scanTagsAndLiteralFieldsKey(child)
		if childTagged {
			return true, false
		}
		hasLiteralFieldsKey = hasLiteralFieldsKey || childHasKey
	}
	return false, hasLiteralFieldsKey
}

// UnmarshalYAML unmarshals YAML into a Go type for callers outside the configuration pipeline.
//
// PUBLIC API - DO NOT REMOVE. Programs that embed Atmos (for example
// terraform-provider-utils, data "utils_deep_merge_yaml") call it. An explicit YAML
// function tag that is not resolved while decoding is returned as a yamlsource.Unevaluated
// value (see yamlsource.Public), never as the pipeline's internal source transport, which
// holds a per-process id and the manifest path. On an edition before explicit YAML tags it
// stays the legacy "!tag argument" string (see yamlsource.Unevaluated). Atmos code that re-parses rendered
// configuration uses yaml.UnmarshalWithSources (pkg/yaml) to keep tag identity.
func UnmarshalYAML[T any](input string) (T, error) {
	defer perf.Track(nil, "utils.UnmarshalYAML")()

	value, err := UnmarshalYAMLFromFile[T](&schema.AtmosConfiguration{}, input, "")
	if err != nil {
		return value, err
	}
	// Convert through a pointer, so the target type decides the form: an unevaluated
	// function held as any becomes yamlsource.Unevaluated, one held as a string stays text.
	// Public returns a pointer of the same type.
	result := yamlsource.Public(&value).(*T)
	// Public cannot convert a field it could only reach by changing the caller's value, such
	// as a promoted field of an unexported embedded pointer that a custom UnmarshalYAML
	// filled. Fail rather than return the internal transport.
	if yamlsource.HoldsTransport(result) {
		var zero T
		return zero, fmt.Errorf("%w: decode the function into an exported field or a value of type any", errUtils.ErrPublicYAMLUnconvertibleFunction)
	}
	return *result, nil
}

// UnmarshalYAMLFromFile unmarshals YAML downloaded from a file into a Go type.
func UnmarshalYAMLFromFile[T any](atmosConfig *schema.AtmosConfiguration, input string, file string) (T, error) {
	defer perf.Track(atmosConfig, "utils.UnmarshalYAMLFromFile")()

	if atmosConfig == nil {
		return *new(T), ErrNilAtmosConfig
	}

	var zeroValue T
	var node yaml.Node
	b := []byte(input)

	// Unmarshal into yaml.Node
	if err := yaml.Unmarshal(b, &node); err != nil {
		return zeroValue, err
	}

	if atmosConfig.Settings.YAML.KeyDelimiter != "" {
		expand.KeyDelimiters(&node, atmosConfig.Settings.YAML.KeyDelimiter)
	}

	return decodeYAMLNode[T](atmosConfig, &node, file)
}

// decodeVariableNumbers lets yaml.v3 handle aliases, merges, duplicate keys and expansion limits.
// During a dynamic decode it carries otherwise lossy explicit numbers through
// the native decoder as private strings and restores them before returning.
func decodeVariableNumbers[T any](node *yaml.Node, dst *T) error {
	switch any(dst).(type) {
	case *map[string]any, *[]any, *any:
	default:
		return node.Decode(dst)
	}
	if !hasExactNumber(node) {
		return node.Decode(dst)
	}
	node, numbers := prepareNumberDecode(node)
	err := node.Decode(dst)
	if err == nil && any(*dst) != nil {
		*dst = restoreNumbers(*dst, numbers).(T)
	}
	return err
}

func prepareNumberDecode(node *yaml.Node) (*yaml.Node, map[string]scalar.Number) {
	copies := make(map[*yaml.Node]*yaml.Node)
	root := copyYAMLNodeGraph(node, copies)
	prefix := rand.Text()
	numbers := make(map[string]scalar.Number)
	for original, copied := range copies {
		// Decode keys against the original graph, even when a key aliases a
		// rewritten value. Value aliases stay on the copy to preserve precision.
		if original.Kind == yaml.MappingNode {
			for i := 0; i < len(original.Content); i += 2 {
				copied.Content[i] = original.Content[i]
			}
		} else if isExactNumber(original) {
			copied.Tag = "!!str"
			copied.Value = prefix + original.Value
			numbers[copied.Value] = scalar.Number(original.Value)
		}
	}
	return root, numbers
}

func hasExactNumber(node *yaml.Node) bool {
	if isExactNumber(node) {
		return true
	}
	for _, child := range node.Content {
		if hasExactNumber(child) {
			return true
		}
	}
	return false
}

func restoreNumbers(v any, numbers map[string]scalar.Number) any {
	switch value := v.(type) {
	case string:
		if n, ok := numbers[value]; ok {
			return n
		}
	case map[string]any:
		for k, c := range value {
			value[k] = restoreNumbers(c, numbers)
		}
	case map[any]any:
		for k, c := range value {
			value[k] = restoreNumbers(c, numbers)
		}
	case []any:
		for i, c := range value {
			value[i] = restoreNumbers(c, numbers)
		}
	}
	return v
}

// isExactNumber reports whether decoding this explicitly typed numeric scalar into
// native YAML types would alter its JSON value.
func isExactNumber(n *yaml.Node) bool {
	if n.Kind != yaml.ScalarNode || n.Style&yaml.TaggedStyle == 0 || (n.Tag != "!!float" && n.Tag != "!!int") {
		return false
	}
	var number json.Number
	if json.Unmarshal([]byte(n.Value), &number) != nil || number == "" || number.String() != n.Value {
		return false
	}
	if n.Tag == "!!int" && strings.ContainsAny(n.Value, ".eE") {
		return false
	}
	_, exact := scalar.NativeNumber(number).(scalar.Number)
	return exact
}

// UnmarshalYAMLFromNode decodes an already parsed YAML node into a Go type, resolving Atmos YAML
// function tags (such as !include) exactly like UnmarshalYAMLFromFile. Callers that must adjust
// the parsed tree first (for example, to give !include its own resolution scope) use it to keep
// the original line and column information in decode errors.
func UnmarshalYAMLFromNode[T any](atmosConfig *schema.AtmosConfiguration, node *yaml.Node, file string) (T, error) {
	defer perf.Track(atmosConfig, "utils.UnmarshalYAMLFromNode")()

	if atmosConfig == nil {
		return *new(T), ErrNilAtmosConfig
	}
	if atmosConfig.Settings.YAML.KeyDelimiter != "" {
		expand.KeyDelimiters(node, atmosConfig.Settings.YAML.KeyDelimiter)
	}
	return decodeYAMLNode[T](atmosConfig, node, file)
}

// decodeYAMLNode processes the custom tags of a parsed node and decodes it into T.
func decodeYAMLNode[T any](atmosConfig *schema.AtmosConfiguration, node *yaml.Node, file string) (T, error) {
	var zeroValue T
	// Keep digit-only scalars that YAML would decode as lossy floats as strings.
	scalar.PreserveDigitStrings(node)

	if err := processCustomTags(atmosConfig, node, file); err != nil {
		return zeroValue, err
	}

	// Decode the yaml.Node into the desired type T.
	var data T
	if err := decodeVariableNumbers(node, &data); err != nil {
		return zeroValue, err
	}

	return data, nil
}

// UnmarshalYAMLFromFileWithPositions unmarshals YAML and returns position information.
// The positions map contains line/column information for each value in the YAML.
// If atmosConfig.TrackProvenance is false, returns an empty position map.
// Uses caching with content-aware keys to correctly handle template-processed files.
// The cache key includes both file path and content fingerprint, ensuring that:
// - Static files are cached by path (same content = cache hit)
// - Template files with same context get cache hits
// - Template files with different contexts get separate cache entries (correct behavior).
func UnmarshalYAMLFromFileWithPositions[T any](atmosConfig *schema.AtmosConfiguration, input string, file string) (T, PositionMap, error) {
	defer perf.Track(atmosConfig, "utils.UnmarshalYAMLFromFileWithPositions")()

	if atmosConfig == nil {
		return *new(T), nil, ErrNilAtmosConfig
	}

	var zeroValue T
	if _, err := ExplicitYAMLTags(atmosConfig); err != nil {
		return zeroValue, nil, err
	}

	// Fast path: when callers want map[string]any (the production hot path
	// — schema.AtmosSectionMapType is `map[string]any`), try the post-Decode
	// + post-Intern cache first. A hit lets us skip yaml.Node.Decode and
	// InternStringsInMap, which together cost ~500-700µs per call and dominate
	// the function once the parsedYAMLCache (yaml.Node) is hot. Provenance
	// requires positions, which the decoded cache stores alongside the data.
	if _, ok := any(zeroValue).(map[string]any); ok {
		keyDelimiter := yamlCachePolicy(atmosConfig)
		if cachedMap, cachedPositions, found := getCachedDecodedYAML(file, input, keyDelimiter); found {
			// If the caller needs positions but the cached entry has none
			// (entry inserted by a non-provenance caller), fall through to
			// re-decode via the slow path which will repopulate positions.
			if !atmosConfig.TrackProvenance || len(cachedPositions) > 0 {
				// Count decoded-cache hits alongside parsed-node cache hits;
				// both represent successful avoidance of work.
				parsedYAMLCacheStats.Lock()
				parsedYAMLCacheStats.hits++
				parsedYAMLCacheStats.Unlock()
				// Safe by construction: zeroValue's type proves T == map[string]any.
				typed, _ := any(cachedMap).(T)
				return typed, cachedPositions, nil
			}
		}
	}

	// Try to get cached parsed YAML first (fast path with read lock).
	keyDelimiter := yamlCachePolicy(atmosConfig)
	node, positions, found := getCachedParsedYAML(file, input, keyDelimiter)
	if found {
		// Cache hit - but check if we need positions and don't have them.
		// This can happen if the file was first parsed without provenance tracking,
		// then later requested with provenance enabled.
		if atmosConfig.TrackProvenance && len(positions) == 0 {
			// Need to re-parse with position tracking.
			// Force a cache miss to re-parse and update the cache with positions.
			found = false
		} else {
			// Valid cache hit.
			parsedYAMLCacheStats.Lock()
			parsedYAMLCacheStats.hits++
			parsedYAMLCacheStats.Unlock()
		}
	}

	if !found {
		// Cache miss - use per-key locking to prevent multiple goroutines
		// from parsing the same file simultaneously.
		var err error
		node, positions, err = handleCacheMiss(atmosConfig, file, input)
		if err != nil {
			return zeroValue, nil, err
		}
	}

	// Decode the yaml.Node into the desired type T.
	var data T
	if err := decodeVariableNumbers(node, &data); err != nil {
		return zeroValue, nil, err
	}

	// Apply string interning for map[string]any types to reduce memory usage.
	// String interning deduplicates common strings across YAML files:
	// - Common keys: "vars", "settings", "metadata", "env", "backend", etc.
	// - Common values: region names, "true", "false", component/stack names, etc.
	// This can save significant memory when loading many similar configs.
	// Only intern non-nil, non-empty maps to preserve original nil/empty semantics.
	if m, ok := any(data).(map[string]any); ok && m != nil && len(m) > 0 {
		interned := InternStringsInMap(atmosConfig, m)
		data = interned.(T)

		// Populate the decoded-result cache so subsequent calls for the same
		// (file, content) skip the Decode + Intern walks. Storing the
		// post-Intern value lets future hits return ready-to-use maps.
		if internedMap, ok := interned.(map[string]any); ok {
			cacheDecodedYAML(file, input, keyDelimiter, internedMap, positions)
		}
	}

	return data, positions, nil
}

// InternStringsInMap recursively interns all string keys and string values in a map[string]any.
// This reduces memory usage by deduplicating common strings across YAML files.
// Common interned values: component names, stack names, "true"/"false", region names, etc.
// Note: perf.Track removed from this critical path function as it's called recursively many times.
func InternStringsInMap(atmosConfig *schema.AtmosConfiguration, data any) any {
	switch v := data.(type) {
	case map[string]any:
		result := make(map[string]any, len(v))
		for k, val := range v {
			// Intern the key (common keys: vars, settings, metadata, env, backend, etc.)
			internedKey := Intern(atmosConfig, k)
			// Recursively process the value
			result[internedKey] = InternStringsInMap(atmosConfig, val)
		}
		return result

	case []any:
		result := make([]any, len(v))
		for i, val := range v {
			result[i] = InternStringsInMap(atmosConfig, val)
		}
		return result

	case string:
		// Intern string values.
		return Intern(atmosConfig, v)

	default:
		// For all other types (int, bool, float, etc.), return as-is.
		return data
	}
}

//nolint:revive // File length justified by cohesive YAML processing functionality and recent critical bug fixes.
