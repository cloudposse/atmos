package systempackages

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
)

func aptEvidence(ctx context.Context, name, binary string) (Evidence, error) {
	out, err := query(ctx, aptCache, policyCommand, endOptions, name)
	if err != nil {
		return Evidence{}, err
	}
	var e Evidence
	if out != "" && !strings.HasSuffix(strings.SplitN(out, newline, 2)[0], ":") {
		return e, fmt.Errorf("%w: unrecognized apt-cache policy for %s", errManagerMetadata, name)
	}
	for line := range strings.SplitSeq(out, newline) {
		e.readAptPolicyLine(line)
	}
	if e.Installed == "" && len(e.Versions) == 0 {
		return e, checkAptIndexes(ctx)
	}
	return e.withOwnedBinary(ctx, binary, "dpkg-query", "-L", endOptions, name)
}

// apt-cache policy without a package lists the package files APT actually
// loaded, including any configured non-default repositories and lists paths.
func checkAptIndexes(ctx context.Context) error {
	policy, err := query(ctx, aptCache, policyCommand)
	if err != nil {
		return err
	}
	files, _, found := strings.Cut(policy, "Pinned packages:")
	if !found || !strings.HasPrefix(files, "Package files:") {
		return fmt.Errorf("%w: unrecognized apt-cache package files", errManagerMetadata)
	}
	for line := range strings.SplitSeq(files, newline) {
		if strings.HasSuffix(strings.TrimSpace(line), " Packages") {
			return nil
		}
	}
	return fmt.Errorf("%w: run apt-get update to refresh repository indexes before retrying", ErrPackageIndexesMissing)
}

func (e *Evidence) readAptPolicyLine(line string) {
	fields := strings.Fields(line)
	if len(fields) != 2 || fields[1] == "(none)" {
		return
	}
	switch fields[0] {
	case "Installed:":
		e.Installed = fields[1]
	case "Candidate:":
		e.Candidate = fields[1]
		e.Versions = append(e.Versions, fields[1])
	default:
		if _, err := strconv.Atoi(fields[1]); err == nil && startsWithDigit(fields[0]) && packageVersion.MatchString(fields[0]) {
			e.addVersion(fields[0])
		}
	}
}

func startsWithDigit(s string) bool { return len(s) > 0 && s[0] >= '0' && s[0] <= '9' }

func (e *Evidence) addVersion(v string) {
	if v != "" && !slices.Contains(e.Versions, v) {
		e.Versions = append(e.Versions, v)
	}
}

func (e Evidence) withOwnedBinary(ctx context.Context, binary, cmd string, args ...string) (Evidence, error) {
	if e.Installed == "" {
		return e, nil
	}
	files, err := query(ctx, cmd, args...)
	if err == nil {
		e.Binary = ownedBinary(files, binary)
	}
	return e, err
}

func apkEvidence(ctx context.Context, name, binary string) (Evidence, error) {
	out, policyErr := query(ctx, managerApk, policyCommand, endOptions, name)
	if policyErr != nil && !errors.Is(policyErr, ErrPackageIndexesMissing) {
		return Evidence{}, policyErr
	}
	e := readApkPolicy(name, out)
	// File ownership is recorded in the installed database and does not
	// depend on repository indexes.
	e, err := e.withOwnedBinary(ctx, binary, managerApk, "info", "-L", "--repositories-file", os.DevNull, endOptions, name)
	if err != nil {
		return Evidence{}, err
	}
	return e, policyErr
}

func readApkPolicy(name, out string) Evidence {
	var e Evidence
	var version string
	selected := false
	for _, line := range strings.Split(out, newline) {
		text := strings.TrimSpace(line)
		switch {
		case strings.HasSuffix(text, " policy:"):
			selected = text == name+" policy:"
			version = ""
		case !selected:
			continue
		case strings.HasSuffix(text, ":") && startsWithDigit(text):
			version = strings.TrimSuffix(text, ":")
		default:
			e.readApkOrigin(version, text)
		}
	}
	return e
}

func (e *Evidence) readApkOrigin(version, origin string) {
	switch {
	case strings.HasSuffix(origin, "/installed") || origin == "installed":
		e.Installed = version
	case origin == "" || strings.HasPrefix(origin, "@"):
		// Tagged repositories require an explicit @tag operand.
		return
	case e.Candidate == "":
		e.Candidate = version
	}
	e.addVersion(version)
}
