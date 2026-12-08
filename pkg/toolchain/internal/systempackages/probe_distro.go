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
	if errors.Is(err, errApkWarning) {
		// apk info -L identifies the owner and installed revision in its header.
		header, _, _ := strings.Cut(files, newline)
		if header == args[len(args)-1]+"-"+e.Installed+" contains:" {
			err = nil
		}
	}
	if err == nil {
		e.Binary = ownedBinary(files, binary)
	}
	return e, err
}

func apkEvidence(ctx context.Context, name, binary string) (Evidence, error) {
	out, policyErr := query(ctx, managerApk, policyCommand, endOptions, name)
	if policyErr != nil && !errors.Is(policyErr, ErrPackageIndexesMissing) && !errors.Is(policyErr, errApkWarning) {
		return Evidence{}, policyErr
	}
	e, err := readApkPolicy(name, out)
	if err != nil {
		return Evidence{}, err
	}
	if errors.Is(policyErr, errApkWarning) && (e.Installed != "" || e.Candidate != "") {
		policyErr = nil
	}
	// File ownership is recorded in the installed database and does not
	// depend on repository indexes.
	e, err = e.withOwnedBinary(ctx, binary, managerApk, "info", "-L", "--repositories-file", os.DevNull, endOptions, name)
	if err != nil {
		return Evidence{}, err
	}
	return e, policyErr
}

func apkDiagnostic(args []string, msg string) error {
	cold := len(args) > 0 && args[0] == policyCommand
	for line := range strings.SplitSeq(msg, newline) {
		if !strings.HasPrefix(line, "WARNING: ") {
			return fmt.Errorf("%w: apk: %s", errManagerQuery, msg)
		}
		if !strings.HasPrefix(line, "WARNING: opening from cache ") || !strings.HasSuffix(line, ": No such file or directory") {
			cold = false
		}
	}
	if cold {
		return fmt.Errorf("%w: run apk update to refresh repository indexes: %s", ErrPackageIndexesMissing, msg)
	}
	return fmt.Errorf("%w: %w: %s", errManagerQuery, errApkWarning, msg)
}

func readApkPolicy(name, out string) (Evidence, error) {
	var e Evidence
	var pkg, version string
	for line := range strings.SplitSeq(out, newline) {
		text := strings.TrimSpace(line)
		switch {
		case text == "":
			continue
		case strings.HasSuffix(text, " policy:"):
			pkg, version = strings.TrimSuffix(text, " policy:"), ""
		case strings.HasSuffix(text, ":"):
			version = strings.TrimSuffix(text, ":")
			if !validApkVersion(pkg, version) {
				return Evidence{}, fmt.Errorf("%w: invalid apk version %q", errManagerMetadata, version)
			}
		case version == "" || line == text:
			return Evidence{}, fmt.Errorf("%w: unrecognized apk policy line %q", errManagerMetadata, text)
		case pkg == name:
			e.readApkOrigin(version, text)
		}
	}
	return e, nil
}

func validApkVersion(pkg, version string) bool {
	return pkg != "" && startsWithDigit(version) && packageVersion.MatchString(version)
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
