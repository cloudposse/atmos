package step

import (
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/cloud/aws/s3read"
	"github.com/cloudposse/atmos/pkg/schema"
)

type s3ReadSigner = s3read.Signer

var s3Prefix = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

func prepareS3Read(step *schema.WorkflowStep, req *httpRequest, vars *Variables) (*s3ReadSigner, error) {
	prefix := step.S3Read
	if prefix == "" {
		return nil, nil
	}
	if !validS3ReadStep(step, prefix) {
		return nil, errUtils.Build(errUtils.ErrHTTPStepRequestFailed).WithHint("Use a dedicated s3_read environment prefix, follow_redirects: false and output: none without a response file").Err()
	}
	get := func(suffix string) string { return vars.Env[prefix+"_"+suffix] }
	origin := get("ENDPOINT")
	if !validS3Read(req, origin) || !secureS3Origin(origin, prefix, get) {
		return nil, errUtils.Build(errUtils.ErrHTTPStepRequestFailed).WithHint("Use a direct GET or HEAD at the configured S3 origin without headers, body or query").Err()
	}
	signer := s3read.New(get("REGION"), get("ACCESS_KEY_ID"), get("SECRET_ACCESS_KEY"), get("SESSION_TOKEN"))
	if signer == nil {
		return nil, errUtils.Build(errUtils.ErrHTTPStepRequestFailed).WithHint("Set the selected S3 region and credentials").Err()
	}
	return signer, nil
}

func validS3ReadStep(step *schema.WorkflowStep, prefix string) bool {
	return s3Prefix.MatchString(prefix) && prefix != "AWS" &&
		step.FollowRedirects != nil && !*step.FollowRedirects &&
		step.Output == "none" && step.ResponseFile == ""
}

func validS3Read(req *httpRequest, origin string) bool {
	if (req.method != http.MethodGet && req.method != http.MethodHead) || len(req.headers) != 0 || len(req.body) != 0 {
		return false
	}
	u, err := url.Parse(req.url)
	return err == nil && validS3Origin(u, origin) && validS3Path(u)
}

func validS3Origin(u *url.URL, origin string) bool {
	if u.User != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.Scheme+"://"+u.Host != origin {
		return false
	}
	return true
}

func validS3Path(u *url.URL) bool {
	return u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" && u.Path != "" && !strings.Contains(u.Path, "\\")
}

// Only loopback test servers and the isolated Floci fixture use plaintext.
func secureS3Origin(origin, prefix string, get func(string) string) bool {
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	addr, err := netip.ParseAddr(u.Hostname())
	if u.Scheme == "http" && err == nil && addr.IsLoopback() {
		return true
	}
	return origin == "http://aws:4566" && prefix == "FLOCI" && get("ACCESS_KEY_ID") == "test" && get("SECRET_ACCESS_KEY") == "test" && get("SESSION_TOKEN") == ""
}
