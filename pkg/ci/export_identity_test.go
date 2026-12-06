package ci

// IdentitySentinelsForTest exposes the identity flag values pkg/ci mirrors from
// pkg/config, so the external test package can check that they still match.
var IdentitySentinelsForTest = struct{ Disabled, Select string }{identityDisabledValue, identitySelectValue}
