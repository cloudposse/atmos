package systempackages

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/Masterminds/semver/v3"

	atmosio "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/process"
)

const (
	managerApt     = "apt"
	managerApk     = "apk"
	managerBrew    = "brew"
	managerNix     = "nix"
	aptCache       = "apt-cache"
	policyCommand  = "policy"
	endOptions     = "--"
	newline        = "\n"
	executableBits = 0o111
)

var (
	// ErrPackageIndexesMissing means installed evidence can still be used, but
	// the local repository metadata cannot establish a candidate or a miss.
	ErrPackageIndexesMissing = errors.New("local package indexes are missing")
	// ErrNixCandidateUnavailable accompanies installed profile evidence when the current source cannot be evaluated.
	ErrNixCandidateUnavailable = errors.New("current Nix candidate unavailable")
	errInvalidRequirement      = errors.New("invalid system package requirement")
	errManagerMetadata         = errors.New("invalid package manager metadata")
	errManagerQuery            = errors.New("package manager query failed")
	errApkWarning              = errors.New("apk warning")
)

// Evidence contains native package revisions and the verified executable path,
// which is empty for packages that only provide libraries or headers.
type Evidence struct {
	Installed string
	Candidate string
	Versions  []string
	Binary    string
}

func Host() string {
	defer perf.Track(nil, "systempackages.Host")()
	if runtime.GOOS == "darwin" {
		return managerBrew
	}
	if runtime.GOOS != "linux" {
		return ""
	}
	contents, _ := os.ReadFile("/etc/os-release")
	if identified := distributionManager(string(contents)); identified != "" {
		return identified
	}
	apt, apk := Available(managerApt), Available(managerApk)
	if apt && !apk {
		return managerApt
	}
	if apk && !apt {
		return managerApk
	}
	return ""
}

func distributionManager(contents string) string {
	values := map[string]string{}
	for _, line := range strings.Split(contents, newline) {
		key, value, _ := strings.Cut(line, "=")
		values[key] = strings.Trim(value, "'\"")
	}
	for _, id := range strings.Fields(values["ID"] + " " + values["ID_LIKE"]) {
		switch id {
		case "debian", "ubuntu":
			return managerApt
		case "alpine":
			return managerApk
		case "nixos":
			return managerNix
		}
	}
	return ""
}

func Available(manager string) bool {
	defer perf.Track(nil, "systempackages.Available")()
	command := manager
	if manager == managerApt {
		command = aptCache
	}
	_, err := exec.LookPath(command)
	return err == nil
}

func query(ctx context.Context, command string, args ...string) (string, error) {
	var out, diagnostic bytes.Buffer
	spec := process.TaskSpec{
		Command: command, Args: args, Env: append(os.Environ(), "LC_ALL=C", "HOMEBREW_NO_AUTO_UPDATE=1"),
		Streams: process.Streams{Stdout: &out, Stderr: &diagnostic}, SkipMetrics: true,
	}
	result := process.NewDefaultRunner().Run(ctx, spec)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	msg := atmosio.MaskString(strings.TrimSpace(diagnostic.String()))
	if result.Err != nil {
		return "", fmt.Errorf("%s: %w: %s", command, result.Err, msg)
	}
	return strings.TrimSpace(out.String()), queryDiagnostic(command, args, msg)
}

func queryDiagnostic(command string, args []string, msg string) error {
	if msg == "" {
		return nil
	}
	switch command {
	case managerApk:
		return apkDiagnostic(args, msg)
	case aptCache:
		for line := range strings.SplitSeq(msg, newline) {
			if line != "" && !strings.HasPrefix(line, "N: Unable to locate package ") {
				return fmt.Errorf("%w: %s: %s", errManagerQuery, command, msg)
			}
		}
		return nil
	default:
		return nil
	}
}

func Inspect(ctx context.Context, manager, name, binary, profile string) (Evidence, error) {
	defer perf.Track(nil, "systempackages.Inspect")()
	var e Evidence
	if err := ValidateBinaryName(binary); err != nil {
		return e, err
	}
	switch manager {
	case managerApt, managerApk:
		if !packageName.MatchString(name) {
			return e, fmt.Errorf("%w: invalid package name %q", errInvalidRequirement, name)
		}
		if manager == managerApt {
			return aptEvidence(ctx, name, binary)
		}
		return apkEvidence(ctx, name, binary)
	case managerBrew:
		return brewEvidence(ctx, name, binary)
	case managerNix:
		return nixEvidence(ctx, name, binary, profile, false)
	}
	return e, fmt.Errorf("%w: unknown manager %q", errInvalidRequirement, manager)
}

// InspectInstalledNix reads the project profile and uses only cached Nix sources.
func InspectInstalledNix(ctx context.Context, name, binary, profile string) (Evidence, error) {
	defer perf.Track(nil, "systempackages.InspectInstalledNix")()
	if err := ValidateBinaryName(binary); err != nil {
		return Evidence{}, err
	}
	return nixEvidence(ctx, name, binary, profile, true)
}

// ValidateBinaryName ensures the requested executable is a single local filename.
func ValidateBinaryName(binary string) error {
	defer perf.Track(nil, "systempackages.ValidateBinaryName")()
	if binary != filepath.Base(binary) || !filepath.IsLocal(binary) || binary == "." {
		return fmt.Errorf("%w: invalid executable %q", errInvalidRequirement, binary)
	}
	return nil
}

func ownedBinary(files, name string) string {
	for _, line := range strings.Split(files, newline) {
		candidate := filepath.Join(string(filepath.Separator), line)
		dir := filepath.Base(filepath.Dir(candidate))
		if filepath.Base(candidate) == name && (dir == "bin" || dir == "sbin") && executable(candidate) {
			return candidate
		}
	}
	return ""
}

func executable(name string) bool {
	s, err := os.Stat(name)
	return err == nil && s.Mode().IsRegular() && s.Mode().Perm()&executableBits != 0
}

type brewKeg struct {
	Version string
}

func brewEvidence(ctx context.Context, name, binary string) (Evidence, error) {
	if !validFormula(name) {
		return Evidence{}, fmt.Errorf("%w: invalid brew formula %q", errInvalidRequirement, name)
	}
	out, err := query(ctx, managerBrew, "info", "--json=v2", "--formula", endOptions, name)
	if err != nil {
		if strings.Contains(err.Error(), "No available formula") {
			return Evidence{}, nil
		}
		return Evidence{}, err
	}
	var info struct {
		Formulae []struct {
			Versions  struct{ Stable string }
			Installed []brewKeg
			Revision  int
		}
	}
	if err = json.Unmarshal([]byte(out), &info); err != nil {
		return Evidence{}, err
	}
	var e Evidence
	if info.Formulae == nil {
		return e, fmt.Errorf("%w: brew info returned no formulae field", errManagerMetadata)
	}
	if len(info.Formulae) == 0 {
		return e, nil
	}
	f := info.Formulae[0]
	e.Candidate = f.Versions.Stable
	if f.Revision > 0 {
		e.Candidate += "_" + strconv.Itoa(f.Revision)
	}
	e.Versions = []string{e.Candidate}
	if len(f.Installed) == 0 {
		return e, nil
	}
	return e.withBrewKeg(ctx, name, binary, f.Installed)
}

func (e Evidence) withBrewKeg(ctx context.Context, name, binary string, kegs []brewKeg) (Evidence, error) {
	prefix, err := query(ctx, managerBrew, "--prefix", "--installed", name)
	if err != nil {
		return e, err
	}
	real, err := filepath.EvalSymlinks(prefix)
	if err != nil {
		return e, err
	}
	for _, keg := range kegs {
		if keg.Version == filepath.Base(real) {
			e.Installed = keg.Version
			break
		}
	}
	if e.Installed == "" {
		return e, fmt.Errorf("%w: brew prefix %q does not identify an installed keg of %s", errManagerMetadata, real, name)
	}
	p := filepath.Join(real, "bin", binary)
	if executable(p) {
		e.Binary = p
	}
	return e, nil
}

func validFormula(name string) bool {
	for _, part := range strings.Split(name, "/") {
		base, ver, pinned := strings.Cut(part, "@")
		if !packageName.MatchString(base) || pinned && !packageVersion.MatchString(ver) {
			return false
		}
	}
	return true
}

func nixEvidence(ctx context.Context, name, binary, profile string, offline bool) (Evidence, error) {
	if !validNix(name) {
		return Evidence{}, fmt.Errorf("%w: invalid nix installable %q", errInvalidRequirement, name)
	}
	e, err := nixProfileEvidence(ctx, name, binary, profile, offline)
	if err != nil || (offline && e.Installed == "") {
		return e, err
	}
	version, err := nixVersion(ctx, name, offline)
	if err != nil && !strings.Contains(err.Error(), "does not provide attribute") {
		if ctx.Err() != nil || e.Installed == "" {
			return e, err
		}
		return e, fmt.Errorf("%w: evaluate %s: %w", ErrNixCandidateUnavailable, name, err)
	}
	e.Candidate = version
	e.addVersion(version)
	return e, nil
}

func nixVersion(ctx context.Context, installable string, offline bool) (string, error) {
	args := []string{"eval", "--no-write-lock-file", "--raw"}
	if offline {
		args = append(args, "--offline")
	}
	return query(ctx, managerNix, append(args, installable+".version")...)
}

func nixProfileEvidence(ctx context.Context, name, binary, profile string, offline bool) (Evidence, error) {
	var e Evidence
	if _, err := os.Stat(profile); os.IsNotExist(err) {
		return e, nil
	} else if err != nil {
		return e, err
	}
	out, err := query(ctx, managerNix, "profile", "list", "--profile", profile, "--json")
	if err != nil {
		return e, err
	}
	elements, err := nixElements(out)
	if err != nil {
		return e, err
	}
	source, attr, _ := strings.Cut(name, "#")
	for i := range elements {
		el := &elements[i]
		if el.matches(source, attr) {
			return el.installedEvidence(ctx, binary, offline)
		}
	}
	return e, nil
}

func (el *nixElement) matches(source, attr string) bool {
	if !el.Active || len(el.StorePaths) == 0 || strings.TrimPrefix(el.OriginalURL, "flake:") != strings.TrimPrefix(source, "flake:") {
		return false
	}
	if el.AttrPath == attr {
		return true
	}
	namespace, rest, _ := strings.Cut(el.AttrPath, ".")
	_, short, _ := strings.Cut(rest, ".")
	return (namespace == "legacyPackages" || namespace == "packages") && short == attr
}

func (el *nixElement) installedEvidence(ctx context.Context, binary string, offline bool) (Evidence, error) {
	var e Evidence
	// The locked generation supplies the version even when a store name
	// contains a hyphenated version or an output suffix such as "-dev".
	if el.URL != "" {
		v, err := nixVersion(ctx, el.URL+"#"+el.AttrPath, offline)
		if err != nil {
			if offline && ctx.Err() == nil {
				return e, fmt.Errorf("%w: evaluating locked profile offline: %w", ErrNixCandidateUnavailable, err)
			}
			return e, err
		}
		e.Installed = v
	}
	for _, store := range el.StorePaths {
		if e.Installed == "" {
			e.Installed = nixStoreVersion(store)
		}
		if p := filepath.Join(store, "bin", binary); executable(p) {
			e.Binary = p
		}
	}
	return e, nil
}

func nixStoreVersion(store string) string {
	_, pname, _ := strings.Cut(filepath.Base(store), "-")
	for index := 1; index < len(pname); index++ {
		if pname[index-1] == '-' && startsWithDigit(pname[index:]) {
			return pname[index:]
		}
	}
	return ""
}

type nixElement struct {
	URL         string
	URI         string
	OriginalURL string
	OriginalURI string
	AttrPath    string
	StorePaths  []string
	Active      bool
}

func nixElements(out string) ([]nixElement, error) {
	var doc struct{ Elements json.RawMessage }
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		return nil, err
	}
	if len(doc.Elements) == 0 {
		return nil, fmt.Errorf("%w: nix profile list returned no elements field", errManagerMetadata)
	}
	var list []nixElement
	if doc.Elements[0] == '[' {
		if err := json.Unmarshal(doc.Elements, &list); err != nil {
			return nil, err
		}
	} else {
		var entries map[string]nixElement
		if err := json.Unmarshal(doc.Elements, &entries); err != nil {
			return nil, err
		}
		for _, name := range slices.Sorted(maps.Keys(entries)) {
			list = append(list, entries[name])
		}
	}
	for i := range list {
		if list[i].OriginalURL == "" {
			list[i].OriginalURL = list[i].OriginalURI
		}
		if list[i].URL == "" {
			list[i].URL = list[i].URI
		}
	}
	return list, nil
}

// BrewPrefix identifies the shared installation target independently of the
// formula or the project invoking Homebrew.
func BrewPrefix(ctx context.Context) (string, error) {
	defer perf.Track(nil, "systempackages.BrewPrefix")()
	prefix, err := query(ctx, managerBrew, "--prefix")
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(prefix) {
		return "", fmt.Errorf("%w: brew returned invalid prefix %q", errManagerMetadata, prefix)
	}
	return filepath.EvalSymlinks(prefix)
}

var (
	distroRevision = regexp.MustCompile(`-(r?[0-9][0-9A-Za-z.+~]*)$`)
	kegRevision    = regexp.MustCompile(`_[0-9]+$`)
)

// PinManager recognizes manager-native revision syntax that cannot be
// translated to an exact release of the upstream tool.
func PinManager(request string) string {
	defer perf.Track(nil, "systempackages.PinManager")()
	if strings.ContainsAny(request, "<>=^* ") || strings.HasPrefix(request, "~") {
		return ""
	}
	if strings.ContainsAny(request, ":~") {
		return managerApt
	}
	if m := distroRevision.FindStringSubmatch(request); m != nil {
		if strings.HasPrefix(m[1], "r") {
			return managerApk
		}
		return managerApt
	}
	if kegRevision.MatchString(request) {
		return managerBrew
	}
	return ""
}

func Matches(manager, version, request string) bool {
	defer perf.Track(nil, "systempackages.Matches")()
	if native := PinManager(request); native != "" && manager != native {
		return false
	}
	if version == "" {
		return false
	}
	if request == "present" || version == request {
		return true
	}
	upstream := upstreamVersion(manager, version)
	if upstream == strings.TrimPrefix(request, "v") {
		return true
	}
	if !strings.ContainsAny(request, "<>=^~* ") {
		return false
	}
	c, err := semver.NewConstraint(request)
	if err != nil {
		return false
	}
	v, err := semver.NewVersion(upstream)
	return err == nil && c.Check(v)
}

func upstreamVersion(manager, version string) string {
	upstream := version
	switch manager {
	case managerApt:
		if i := strings.IndexByte(upstream, ':'); i >= 0 {
			upstream = upstream[i+1:]
		}
		if i := strings.LastIndexByte(upstream, '-'); i >= 0 {
			upstream = upstream[:i]
		}
	case managerBrew:
		base, rev, ok := strings.Cut(upstream, "_")
		if _, err := strconv.Atoi(rev); ok && err == nil {
			upstream = base
		}
	case managerApk:
		if i := strings.LastIndex(upstream, "-r"); i >= 0 {
			upstream = upstream[:i]
		}
	}
	return upstream
}
