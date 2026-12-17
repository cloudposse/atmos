package toolchain

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/filesystem"
	"github.com/cloudposse/atmos/pkg/github"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/toolchain/internal/downloadidle"
	"github.com/cloudposse/atmos/pkg/ui"
	"github.com/cloudposse/atmos/pkg/ui/spinner"
)

const (
	// Owner and repo for Atmos.
	atmosOwner = "cloudposse"
	atmosRepo  = "atmos"

	// Binary names.
	atmosBinaryName    = "atmos"
	atmosBinaryNameExe = "atmos.exe"

	// Directory permissions for created directories.
	dirPermissions = 0o755

	// ShortSHALength is the number of characters to display for short SHA.
	shortSHALength = 7

	// PRCacheTTL is how long before checking API for updates.
	// Within this TTL, we use the cached binary without API calls.
	PRCacheTTL = 1 * time.Minute

	// CacheMetadataFile is the filename for cache metadata.
	cacheMetadataFile = ".cache.json"

	// PRVersionDirFormat is the format for PR version directory names.
	prVersionDirFormat = "pr-%d"

	// CacheFilePermissions is the file permission mode for cache metadata files.
	cacheFilePermissions = 0o600

	// Artifact idle timeout bounds time without download progress, not total transfer time.
	prArtifactIdleTimeout = 5 * time.Minute
)

// PR artifact errors.
var (
	// ErrPRArtifactDownloadFailed indicates the PR artifact download failed.
	ErrPRArtifactDownloadFailed = errors.New("failed to download PR artifact")

	// ErrPRArtifactExtractFailed indicates the PR artifact extraction failed.
	ErrPRArtifactExtractFailed = errors.New("failed to extract PR artifact")
)

// Error message format for Zip Slip attacks.
const errZipSlipFormat = "%w: illegal file path in archive (potential Zip Slip): %s"

// PRCacheMetadata stores info about a cached PR binary.
type PRCacheMetadata struct {
	HeadSHA   string    `json:"head_sha"`   // SHA of the commit when installed.
	CheckedAt time.Time `json:"checked_at"` // Last time we checked GitHub API.
	RunID     int64     `json:"run_id"`     // Workflow run ID.
}

// PRCacheStatus indicates what action to take for a cached PR binary.
type PRCacheStatus int

const (
	// PRCacheNeedsInstall means no binary exists, needs fresh install.
	PRCacheNeedsInstall PRCacheStatus = iota
	// PRCacheValid means binary exists and is within TTL, use as-is.
	PRCacheValid
	// PRCacheNeedsCheck means binary exists but TTL expired, check API for updates.
	PRCacheNeedsCheck
)

// CheckPRCacheStatus determines if a PR binary needs installation or API check.
// Returns the status and the binary path if it exists.
func CheckPRCacheStatus(prNumber int) (PRCacheStatus, string) {
	defer perf.Track(nil, "toolchain.CheckPRCacheStatus")()

	prVersionDir := fmt.Sprintf(prVersionDirFormat, prNumber)
	installDir := filepath.Join(GetInstallPath(), "bin", atmosOwner, atmosRepo, prVersionDir)

	// Check if binary exists.
	binaryName := atmosBinaryName
	if runtime.GOOS == "windows" {
		binaryName = atmosBinaryNameExe
	}
	binaryPath := filepath.Join(installDir, binaryName)

	if _, err := os.Stat(binaryPath); os.IsNotExist(err) {
		return PRCacheNeedsInstall, ""
	}

	// Binary exists - check cache metadata.
	meta, err := loadPRCacheMetadata(prNumber)
	if err != nil {
		// No metadata or invalid - needs check.
		log.Debug("No valid cache metadata, needs API check", "pr", prNumber, "error", err)
		return PRCacheNeedsCheck, binaryPath
	}

	// Check if within TTL.
	if time.Since(meta.CheckedAt) < PRCacheTTL {
		log.Debug("Cache valid within TTL", "pr", prNumber, "age", time.Since(meta.CheckedAt))
		return PRCacheValid, binaryPath
	}

	log.Debug("Cache TTL expired, needs API check", "pr", prNumber, "age", time.Since(meta.CheckedAt))
	return PRCacheNeedsCheck, binaryPath
}

// CheckPRCacheAndUpdate checks if the cached PR binary is up to date with GitHub.
// If the SHA has changed, it returns true to indicate a re-download is needed.
// If the SHA is the same, it updates the timestamp and returns false.
func CheckPRCacheAndUpdate(ctx context.Context, prNumber int, showProgress bool) (needsReinstall bool, err error) {
	defer perf.Track(nil, "toolchain.CheckPRCacheAndUpdate")()

	// Load existing metadata.
	meta, err := loadPRCacheMetadata(prNumber)
	if err != nil {
		// No metadata - need to reinstall to get fresh metadata.
		return true, nil
	}

	// Atmos self-install is a toolchain concern: the atmos binary's own build artifacts live
	// on public github.com by default even for GHES users (see ToolchainEndpoints), so this
	// uses the toolchain-scoped fetcher rather than the RepoEndpoints-scoped free function.
	currentSHA, err := github.NewToolchainArtifactFetcher(ctx).GetPRHeadSHA(ctx, atmosOwner, atmosRepo, prNumber)
	if err != nil {
		return false, handlePRArtifactError(err, prNumber)
	}

	// Update checked timestamp regardless.
	meta.CheckedAt = time.Now()

	shortOld := meta.HeadSHA
	if len(shortOld) > shortSHALength {
		shortOld = shortOld[:shortSHALength]
	}
	shortNew := currentSHA
	if len(shortNew) > shortSHALength {
		shortNew = shortNew[:shortSHALength]
	}

	if currentSHA == meta.HeadSHA {
		// SHA unchanged - just update timestamp, no re-download.
		if showProgress {
			ui.Successf("PR #%d is up to date (sha: `%s`)", prNumber, shortNew)
		}
		if saveErr := savePRCacheMetadata(prNumber, meta); saveErr != nil {
			log.Debug("Failed to save cache metadata", "error", saveErr)
		}
		return false, nil
	}

	// SHA changed - need to re-download.
	if showProgress {
		ui.Infof("New commit on PR #%d (sha: `%s` → `%s`)", prNumber, shortOld, shortNew)
	}
	return true, nil
}

// loadPRCacheMetadata loads cache metadata for a PR.
func loadPRCacheMetadata(prNumber int) (*PRCacheMetadata, error) {
	prVersionDir := fmt.Sprintf(prVersionDirFormat, prNumber)
	metaPath := filepath.Join(GetInstallPath(), "bin", atmosOwner, atmosRepo, prVersionDir, cacheMetadataFile)

	data, err := os.ReadFile(metaPath)
	if err != nil {
		return nil, err
	}

	var meta PRCacheMetadata
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, err
	}

	return &meta, nil
}

// savePRCacheMetadata saves cache metadata for a PR.
func savePRCacheMetadata(prNumber int, meta *PRCacheMetadata) error {
	prVersionDir := fmt.Sprintf(prVersionDirFormat, prNumber)
	metaPath := filepath.Join(GetInstallPath(), "bin", atmosOwner, atmosRepo, prVersionDir, cacheMetadataFile)

	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}

	return os.WriteFile(metaPath, data, cacheFilePermissions)
}

// SavePRCacheMetadataAfterInstall saves cache metadata after a successful installation.
func SavePRCacheMetadataAfterInstall(prNumber int, info *github.PRArtifactInfo) {
	defer perf.Track(nil, "toolchain.SavePRCacheMetadataAfterInstall")()

	meta := &PRCacheMetadata{
		HeadSHA:   info.HeadSHA,
		CheckedAt: time.Now(),
		RunID:     info.RunID,
	}
	if err := savePRCacheMetadata(prNumber, meta); err != nil {
		log.Debug("Failed to save cache metadata after install", "error", err)
	}
}

// InstallFromPR downloads and installs Atmos from a PR's build artifact.
// Returns the installed binary path.
func InstallFromPR(prNumber int, showProgress bool) (string, error) {
	defer perf.Track(nil, "toolchain.InstallFromPR")()

	ctx := context.Background()

	// Get GitHub token if available (not required for public repos).
	token := github.GetGitHubToken()

	// Show progress if requested.
	if showProgress {
		ui.Infof("Installing Atmos from PR #%d...", prNumber)
	}

	// Get artifact info. Toolchain-scoped fetcher: see the comment in CheckPRCacheAndUpdate.
	artifactInfo, err := github.NewToolchainArtifactFetcher(ctx).GetPRArtifactInfo(ctx, atmosOwner, atmosRepo, prNumber)
	if err != nil {
		return "", handlePRArtifactError(err, prNumber)
	}

	if showProgress {
		// Format timestamp and short SHA for enriched message.
		timeStr := artifactInfo.RunStartedAt.Local().Format("Jan 2, 2006 at 3:04 PM")
		shortSHA := artifactInfo.HeadSHA
		if len(shortSHA) > shortSHALength {
			shortSHA = shortSHA[:shortSHALength]
		}
		ui.Successf("Found workflow run #%d (sha: `%s`) from %s", artifactInfo.RunID, shortSHA, timeStr)
	}

	// Download and install the artifact.
	binaryPath, err := downloadAndInstallArtifact(ctx, token, prNumber, artifactInfo, showProgress)
	if err != nil {
		return "", err
	}

	// Save cache metadata for future TTL checks.
	SavePRCacheMetadataAfterInstall(prNumber, artifactInfo)

	return binaryPath, nil
}

// downloadAndInstallArtifact handles the download and installation with optional progress display.
// Delegates to downloadAndInstallArtifactToDir with the PR-specific directory format.
func downloadAndInstallArtifact(
	ctx context.Context,
	token string,
	prNumber int,
	info *github.PRArtifactInfo,
	showProgress bool,
) (string, error) {
	defer perf.Track(nil, "toolchain.downloadAndInstallArtifact")()

	versionDir := fmt.Sprintf(prVersionDirFormat, prNumber)
	return downloadAndInstallArtifactToDir(ctx, token, versionDir, info, showProgress)
}

// allowsPRArtifactToken reports whether it is safe to attach the GitHub token to a request
// whose destination is u: only when its scheme is https and its host is an approved GitHub
// host (github.IsApprovedGitHubDownloadHost -- RepoEndpoints/ToolchainEndpoints server, API, or
// upload host). Applied both to downloadPRArtifact's initial request and, via its
// CheckRedirect, to every hop of a redirect, since GitHub's archive download URL redirects to
// a pre-signed, unauthenticated S3-style blob URL that must never receive the token.
func allowsPRArtifactToken(u *url.URL) bool {
	return strings.EqualFold(u.Scheme, "https") && github.IsApprovedGitHubDownloadHost(u.Host)
}

// downloadPRArtifact downloads the artifact ZIP to a temporary file.
func downloadPRArtifact(ctx context.Context, token string, info *github.PRArtifactInfo) (string, error) {
	defer perf.Track(nil, "toolchain.downloadPRArtifact")()

	return downloadPRArtifactWithOptions(ctx, token, info, artifactDownloadOptions{})
}

func downloadPRArtifactWithOptions(ctx context.Context, token string, info *github.PRArtifactInfo, opts artifactDownloadOptions) (string, error) {
	if opts.idleTimeout <= 0 {
		opts.idleTimeout = prArtifactIdleTimeout
		if config := GetAtmosConfig(); config != nil && config.Toolchain.DownloadIdleTimeout > 0 {
			opts.idleTimeout = config.Toolchain.DownloadIdleTimeout
		}
	}

	// Create temp file for download.
	tempFile, err := os.CreateTemp("", "atmos-pr-artifact-*.zip")
	if err != nil {
		return "", fmt.Errorf("%w: failed to create temp file: %w", ErrPRArtifactDownloadFailed, err)
	}
	tempPath := tempFile.Name()
	complete := false
	defer func() {
		tempFile.Close()
		if !complete {
			// Close before removing so cleanup also works on Windows.
			os.Remove(tempPath)
		}
	}()

	ctx, watchdog := downloadidle.New(ctx, opts.idleTimeout, errArtifactDownloadStalled)
	defer watchdog.Stop()

	resp, err := requestPRArtifact(ctx, token, info.DownloadURL, watchdog)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", buildDownloadHTTPError(resp, token)
	}

	// Prefer the response's exact length over GitHub's artifact size estimate.
	total := resp.ContentLength
	if total <= 0 {
		total = info.SizeInBytes
	}
	reader := &artifactProgressReader{reader: watchdog.Reader(resp.Body), report: opts.progress, total: total}
	if opts.progress != nil {
		opts.progress(0, total, false)
	}
	_, err = io.Copy(tempFile, reader)
	if err != nil {
		return "", artifactDownloadError(ctx, "failed to copy response body", err)
	}
	watchdog.Stop()
	if opts.progress != nil {
		opts.progress(reader.downloaded, total, true)
	}

	if err := tempFile.Close(); err != nil {
		return "", fmt.Errorf("%w: failed to close file: %w", ErrPRArtifactDownloadFailed, err)
	}
	complete = true
	return tempPath, nil
}

// requestPRArtifact follows artifact redirects while retaining scoped authentication.
func requestPRArtifact(ctx context.Context, token, downloadURL string, watchdog *downloadidle.Watchdog) (*http.Response, error) {
	// Download the artifact using the archive download URL.
	// GitHub redirects to a pre-signed URL, so we need to follow redirects.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to create request: %w", ErrPRArtifactDownloadFailed, err)
	}

	// Only attach the token when the request's own URL is https and an approved GitHub host
	// (RepoEndpoints/ToolchainEndpoints server, API, or upload host) -- validated by
	// allowsPRArtifactToken before the initial request is sent, and again, via CheckRedirect
	// below, for every redirect hop. GitHub's archive download URL redirects to a pre-signed,
	// unauthenticated S3-style blob URL that must never receive it.
	if token != "" && allowsPRArtifactToken(req.URL) {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Accept", "application/vnd.github+json")

	client := &http.Client{
		// Follow redirects, but strip Authorization on any hop whose URL is no longer https
		// or no longer an approved GitHub host -- e.g. the pre-signed S3 redirect target, or
		// an unrelated host a compromised/misconfigured endpoint redirected to.
		CheckRedirect: func(req *http.Request, _ []*http.Request) error {
			watchdog.Progress()
			if !allowsPRArtifactToken(req.URL) {
				req.Header.Del("Authorization")
			}
			return nil
		},
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, artifactDownloadError(ctx, "failed to download", err)
	}
	watchdog.Progress()

	return resp, nil
}

// installArtifactBinaryToDir extracts the binary from the artifact and installs it to the specified version directory.
// VersionDir is the directory name under <install path>/bin/cloudposse/atmos/ (e.g., "pr-2040" or "sha-ceb7526"),
// where the install path is GetInstallPath() (toolchain.install_path, else the XDG cache toolchain directory).
//
//nolint:revive // Function length is acceptable for this self-contained installation logic.
func installArtifactBinaryToDir(versionDir, artifactPath string) (string, error) {
	defer perf.Track(nil, "toolchain.installArtifactBinaryToDir")()

	// Create extraction directory.
	extractDir, err := os.MkdirTemp("", "atmos-artifact-extract-")
	if err != nil {
		return "", fmt.Errorf("%w: failed to create extract dir: %w", ErrPRArtifactExtractFailed, err)
	}
	defer os.RemoveAll(extractDir)

	// Extract ZIP.
	if err := extractZipFile(artifactPath, extractDir); err != nil {
		return "", err
	}

	// Find the binary in the extracted files.
	// The artifact structure is: build/atmos or build/atmos.exe.
	binaryName := atmosBinaryName
	if runtime.GOOS == "windows" {
		binaryName = atmosBinaryNameExe
	}

	// Look for binary in expected locations.
	var sourceBinary string
	searchPaths := []string{
		filepath.Join(extractDir, binaryName),
		filepath.Join(extractDir, "build", binaryName),
	}

	for _, path := range searchPaths {
		if _, err := os.Stat(path); err == nil {
			sourceBinary = path
			break
		}
	}

	if sourceBinary == "" {
		// List what we found for debugging.
		files, _ := listFiles(extractDir)
		log.Debug("Artifact contents", "files", files)
		return "", fmt.Errorf("%w: binary '%s' not found in artifact", ErrPRArtifactExtractFailed, binaryName)
	}

	// Determine install path: <GetInstallPath()>/bin/cloudposse/atmos/{versionDir}/atmos.
	installDir := filepath.Join(GetInstallPath(), "bin", atmosOwner, atmosRepo, versionDir)
	if err := os.MkdirAll(installDir, dirPermissions); err != nil {
		return "", fmt.Errorf("%w: failed to create install dir: %w", ErrPRArtifactExtractFailed, err)
	}

	destBinary := filepath.Join(installDir, binaryName)

	// Copy binary to install location.
	if err := copyFile(sourceBinary, destBinary); err != nil {
		return "", fmt.Errorf("%w: failed to copy binary: %w", ErrPRArtifactExtractFailed, err)
	}

	// Make executable on Unix.
	if runtime.GOOS != "windows" {
		if err := os.Chmod(destBinary, dirPermissions); err != nil {
			return "", fmt.Errorf("%w: failed to make executable: %w", ErrPRArtifactExtractFailed, err)
		}
	}

	return destBinary, nil
}

// downloadAndInstallArtifactToDir handles the download and installation to a specific version directory.
// VersionDir is the directory name under <install path>/bin/cloudposse/atmos/ (e.g., "pr-2040" or "sha-ceb7526"),
// where the install path is GetInstallPath() (toolchain.install_path, else the XDG cache toolchain directory).
func downloadAndInstallArtifactToDir(
	ctx context.Context,
	token string,
	versionDir string,
	info *github.PRArtifactInfo,
	showProgress bool,
) (string, error) {
	defer perf.Track(nil, "toolchain.downloadAndInstallArtifactToDir")()

	var opts artifactDownloadOptions
	var display *spinner.Spinner
	if showProgress {
		display = spinner.New(formatArtifactDownloadProgress(info.ArtifactName, 0, info.SizeInBytes))
		display.Start()
		defer display.Stop()
		opts.progress = newArtifactProgressReporter(info.ArtifactName, display.Update)
	}

	artifactPath, err := downloadPRArtifactWithOptions(ctx, token, info, opts)
	if err != nil {
		if display != nil {
			display.Error("Failed to download " + info.ArtifactName)
		}
		return "", err
	}
	defer os.Remove(artifactPath)

	if display != nil {
		display.Update("Extracting " + info.ArtifactName)
	}
	binaryPath, err := installArtifactBinaryToDir(versionDir, artifactPath)
	if err != nil {
		if display != nil {
			display.Error("Failed to install " + info.ArtifactName)
		}
		return "", err
	}
	if display != nil {
		display.Success(fmt.Sprintf("Installed to %s", filesystem.DisplayPath(binaryPath)))
	}
	return binaryPath, nil
}

// extractZipFile extracts a ZIP file to the destination directory.
func extractZipFile(zipPath, destDir string) error {
	defer perf.Track(nil, "toolchain.extractZipFile")()

	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("%w: failed to open ZIP: %w", ErrPRArtifactExtractFailed, err)
	}
	defer r.Close()

	// Clean destDir for consistent comparison (Zip Slip protection).
	cleanDestDir := filepath.Clean(destDir) + string(os.PathSeparator)

	for _, f := range r.File {
		// Reject any archive entry name containing "..", guarding the raw tainted value
		// directly (the shape CodeQL's go/zipslip query itself documents as the fix,
		// see the query's help text) rather than only a derived/split-component check --
		// sanitizeZipPath's per-component comparison isn't recognized as a sanitizer by
		// the query's dataflow model, so this guard is what actually clears the taint.
		if strings.Contains(f.Name, "..") {
			return fmt.Errorf(errZipSlipFormat, ErrPRArtifactExtractFailed, f.Name)
		}

		// Sanitize path to prevent Zip Slip attacks.
		destPath, err := sanitizeZipPath(f.Name, cleanDestDir)
		if err != nil {
			return err
		}

		// Create parent directories.
		if f.FileInfo().IsDir() {
			// Guard placed immediately adjacent to the sink (rather than relying solely on
			// sanitizeZipPath's earlier check) so CodeQL's go/zipslip query, which only
			// credits a containment check that directly guards the sink, recognizes it.
			if err := verifyWithinDestDir(destPath, cleanDestDir, f.Name); err != nil {
				return err
			}
			if err := os.MkdirAll(destPath, dirPermissions); err != nil {
				return fmt.Errorf("%w: failed to create dir: %w", ErrPRArtifactExtractFailed, err)
			}
			continue
		}

		parentDir := filepath.Dir(destPath)
		if err := verifyWithinDestDir(parentDir, cleanDestDir, f.Name); err != nil {
			return err
		}
		if err := os.MkdirAll(parentDir, dirPermissions); err != nil {
			return fmt.Errorf("%w: failed to create parent dir: %w", ErrPRArtifactExtractFailed, err)
		}

		// Extract file.
		if err := extractZipEntry(f, destPath, cleanDestDir); err != nil {
			return err
		}
	}

	return nil
}

// verifyWithinDestDir re-validates that path is contained within cleanDestDir immediately
// before a filesystem-mutating operation. This duplicates the check sanitizeZipPath already
// performed, deliberately placed adjacent to each sink (MkdirAll/Create) rather than relying
// on a guarantee computed earlier in the caller, since that's what the go/zipslip scanner needs
// to recognize the path as sanitized at the point of use.
func verifyWithinDestDir(path, cleanDestDir, entryName string) error {
	rel, err := filepath.Rel(strings.TrimSuffix(cleanDestDir, string(os.PathSeparator)), path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return fmt.Errorf("%w: path escapes destination: %s", ErrPRArtifactExtractFailed, entryName)
	}
	return nil
}

// sanitizeZipPath validates that a zip entry path is safe and returns the full destination path.
// This prevents Zip Slip attacks where malicious zip files contain paths like "../../../etc/passwd".
func sanitizeZipPath(entryName, cleanDestDir string) (string, error) {
	// Reject absolute paths (Unix and Windows style).
	if filepath.IsAbs(entryName) || strings.HasPrefix(entryName, "/") || strings.HasPrefix(entryName, "\\") {
		return "", fmt.Errorf(errZipSlipFormat, ErrPRArtifactExtractFailed, entryName)
	}

	// Reject paths containing backslash (potential Windows-style traversal on Unix).
	if strings.Contains(entryName, "\\") {
		return "", fmt.Errorf(errZipSlipFormat, ErrPRArtifactExtractFailed, entryName)
	}

	// Reject paths that start with or contain ".." traversal components.
	for _, part := range strings.Split(entryName, "/") {
		if part == ".." {
			return "", fmt.Errorf(errZipSlipFormat, ErrPRArtifactExtractFailed, entryName)
		}
	}

	// Join and clean the path.
	destPath := filepath.Join(strings.TrimSuffix(cleanDestDir, string(os.PathSeparator)), entryName)
	cleanedPath := filepath.Clean(destPath)

	// Final verification: ensure the cleaned path is still within the destination directory.
	if !strings.HasPrefix(cleanedPath+string(os.PathSeparator), cleanDestDir) &&
		cleanedPath != strings.TrimSuffix(cleanDestDir, string(os.PathSeparator)) {
		return "", fmt.Errorf(errZipSlipFormat, ErrPRArtifactExtractFailed, entryName)
	}

	return cleanedPath, nil
}

// extractZipEntry extracts a single ZIP entry to the destination path.
func extractZipEntry(f *zip.File, destPath, cleanDestDir string) error {
	// Guard immediately before the sink: extractZipFile already validated destPath, but this
	// function must not trust that a caller-computed guarantee still holds without checking it
	// again itself (and it's what lets CodeQL's go/zipslip query see the sanitizer at the sink).
	if err := verifyWithinDestDir(destPath, cleanDestDir, f.Name); err != nil {
		return err
	}

	rc, err := f.Open()
	if err != nil {
		return fmt.Errorf("%w: failed to open ZIP entry: %w", ErrPRArtifactExtractFailed, err)
	}
	defer rc.Close()

	outFile, err := os.Create(destPath)
	if err != nil {
		return fmt.Errorf("%w: failed to create file: %w", ErrPRArtifactExtractFailed, err)
	}
	defer outFile.Close()

	_, err = io.Copy(outFile, rc) //nolint:gosec // Size is limited by artifact size.
	if err != nil {
		return fmt.Errorf("%w: failed to extract: %w", ErrPRArtifactExtractFailed, err)
	}

	return nil
}

// copyFile copies a file from src to dst.
func copyFile(src, dst string) error {
	defer perf.Track(nil, "toolchain.copyFile")()

	srcFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer srcFile.Close()

	dstFile, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer dstFile.Close()

	_, err = io.Copy(dstFile, srcFile)
	return err
}

// listFiles returns a list of all files in a directory (recursively).
func listFiles(dir string) ([]string, error) {
	var files []string
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		files = append(files, rel)
		return nil
	})
	return files, err
}

// buildDownloadHTTPError creates a descriptive error for artifact download HTTP failures.
// It distinguishes between auth errors, rate limits, and other failures.
func buildDownloadHTTPError(resp *http.Response, token string) error {
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return buildDownloadAuthError(token)

	case http.StatusForbidden:
		// GitHub returns rate-limit errors as 403 as well as 429, so inspect the
		// rate-limit headers before assuming this is an authentication failure.
		if isRateLimitResponse(resp) {
			return buildDownloadRateLimitError(resp, token)
		}
		return buildDownloadAuthError(token)

	case http.StatusTooManyRequests:
		return buildDownloadRateLimitError(resp, token)

	default:
		return fmt.Errorf("%w: HTTP %d", ErrPRArtifactDownloadFailed, resp.StatusCode)
	}
}

// isRateLimitResponse reports whether an HTTP response indicates a GitHub rate
// limit rather than an authentication failure. Primary rate limits set
// `X-RateLimit-Remaining: 0`, while secondary rate limits include `Retry-After`.
func isRateLimitResponse(resp *http.Response) bool {
	if resp.Header.Get("X-RateLimit-Remaining") == "0" {
		return true
	}
	return resp.Header.Get("Retry-After") != ""
}

// buildDownloadAuthError creates a user-friendly authentication error for artifact downloads.
func buildDownloadAuthError(token string) error {
	if token == "" {
		return buildTokenRequiredError()
	}
	// Token was provided but rejected.
	return errUtils.Build(errUtils.ErrAuthenticationFailed).
		WithExplanation("GitHub rejected the provided authentication token").
		WithHint("Your token may be invalid or expired").
		WithHint("Verify your token: `gh auth status`").
		WithHint("Try re-authenticating: `gh auth login`").
		WithExitCode(1).
		Err()
}

// buildDownloadRateLimitError creates a user-friendly rate-limit error for artifact downloads.
func buildDownloadRateLimitError(resp *http.Response, token string) error {
	b := errUtils.Build(errUtils.ErrGitHubRateLimitExceeded).
		WithExplanation("GitHub API rate limit exceeded while downloading artifact")
	if token == "" {
		b = b.WithHint("Unauthenticated requests are limited to 60/hour").
			WithHint("Authenticate to increase limit to 5,000/hour: `gh auth login`").
			WithHint("Or set `GITHUB_TOKEN` or `ATMOS_GITHUB_TOKEN` environment variable")
	} else {
		b = b.WithHint("Authenticated requests are limited to 5,000/hour").
			WithHint("Wait a few minutes and try again")
	}
	// Try to extract reset time from response headers.
	if resetHeader := resp.Header.Get("X-RateLimit-Reset"); resetHeader != "" {
		b = b.WithHintf("Rate limit info: X-RateLimit-Reset=%s", resetHeader)
	}
	return b.WithExitCode(1).Err()
}

// buildTokenRequiredError creates a user-friendly error when GitHub token is missing.
func buildTokenRequiredError() error {
	b := errUtils.Build(errUtils.ErrAuthenticationFailed).
		WithExplanation("GitHub requires authentication to download this artifact").
		WithHint("Authenticate with GitHub CLI: `gh auth login`")

	// Show brew install hint on macOS or when brew is available.
	if runtime.GOOS == "darwin" || isBrewAvailable() {
		b = b.WithHint("Install GitHub CLI: `brew install gh`")
	}

	return b.
		WithHint("Or set the GITHUB_TOKEN environment variable in your shell/session").
		WithHint("Generate a token at: https://github.com/settings/tokens (scope: public_repo)").
		WithExitCode(1).
		Err()
}

// isBrewAvailable reports whether the brew command is on the PATH.
func isBrewAvailable() bool {
	_, err := exec.LookPath("brew")
	return err == nil
}

// handlePRArtifactError converts GitHub errors to user-friendly errors.
func handlePRArtifactError(err error, prNumber int) error {
	prURL := fmt.Sprintf("%s/%s/%s/pull/%d", github.ToolchainEndpoints().ServerURL, atmosOwner, atmosRepo, prNumber)

	// Check for specific error types.
	if errors.Is(err, github.ErrPRNotFound) {
		return errUtils.Build(errUtils.ErrToolNotFound).
			WithExplanationf("Pull request #%d not found", prNumber).
			WithHintf("Check PR status: %s", prURL).
			WithExitCode(1).
			Err()
	}

	if errors.Is(err, github.ErrNoWorkflowRunFound) {
		return errUtils.Build(errUtils.ErrToolNotFound).
			WithExplanationf("No completed CI run found for PR #%d", prNumber).
			WithHint("CI workflow may not have completed yet").
			WithHint("CI build may be failing on this PR").
			WithHint("Artifacts from fork PRs are not accessible").
			WithHintf("Check PR status: %s", prURL).
			WithExitCode(1).
			Err()
	}

	if errors.Is(err, github.ErrNoArtifactFound) {
		return errUtils.Build(errUtils.ErrToolNotFound).
			WithExplanationf("Build artifact not found for PR #%d", prNumber).
			WithHint("Artifacts may have expired (90-day retention)").
			WithHint("Build job may have been skipped").
			WithHintf("Check PR status: %s", prURL).
			WithExitCode(1).
			Err()
	}

	if errors.Is(err, github.ErrNoArtifactForPlatform) {
		platforms := github.SupportedPRPlatforms()
		return errUtils.Build(errUtils.ErrToolPlatformNotSupported).
			WithExplanationf("No PR artifact available for %s/%s", runtime.GOOS, runtime.GOARCH).
			WithHintf("PR builds currently only support: %s", strings.Join(platforms, ", ")).
			WithHint("Use a release version instead: atmos --use-version <version>").
			WithHint("Or build from source: go install github.com/cloudposse/atmos@<branch>").
			WithExitCode(1).
			Err()
	}

	// Generic error.
	return errUtils.Build(errUtils.ErrToolInstall).
		WithExplanationf("Failed to get artifact info for PR #%d", prNumber).
		WithCause(err).
		WithHintf("Check PR status: %s", prURL).
		WithExitCode(1).
		Err()
}
