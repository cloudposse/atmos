package main

import (
	"bytes"
	"crypto/md5" // #nosec G501 -- the public state-version API can supply legacy MD5 transport checksums.
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
)

var errPayload = errors.New("snapshot identity differs from state-version metadata")

// Read only the two public state identity fields. No resource, attribute,
// dependency or provider representation is decoded or regenerated.
func identityFields(raw []byte) (*int64, string, error) {
	if !json.Valid(raw) {
		return nil, "", nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	first, err := dec.Token()
	if err != nil {
		return nil, "", errPayload
	}
	if first != json.Delim('{') {
		return nil, "", nil
	}
	fields := map[string]json.RawMessage{}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil, "", errPayload
		}
		var value json.RawMessage
		if dec.Decode(&value) != nil {
			return nil, "", errPayload
		}
		if key == "serial" || key == "lineage" {
			name := key.(string)
			if fields[name] != nil {
				return nil, "", errPayload
			}
			fields[name] = value
		}
	}
	return decodeIdentity(fields)
}

func decodeIdentity(fields map[string]json.RawMessage) (*int64, string, error) {
	var serial *int64
	var lineage string
	if b := fields["serial"]; b != nil && (json.Unmarshal(b, &serial) != nil || serial == nil || *serial < 0) {
		return nil, "", errPayload
	}
	if b := fields["lineage"]; b != nil && (json.Unmarshal(b, &lineage) != nil || !validPath.MatchString(lineage)) {
		return nil, "", errPayload
	}
	return serial, lineage, nil
}

func (v *versionRecord) verifyPayload(raw []byte) (string, error) {
	serial, lineage, err := identityFields(raw)
	if err != nil {
		return "", err
	}
	a := &v.Attributes
	if serial != nil && *serial != *a.Serial || lineage != "" && a.Lineage != "" && a.Lineage != lineage {
		return "", errPayload
	}
	return v.checkDigests(raw, serial != nil && lineage != "" && a.Lineage != "")
}

func (v *versionRecord) checkDigests(raw []byte, verified bool) (string, error) {
	a := &v.Attributes
	if a.MD5 != "" {
		sum := md5.Sum(raw) // #nosec G401 -- validate only the service's legacy checksum, never use it as the approval digest.
		if !strings.EqualFold(a.MD5, hex.EncodeToString(sum[:])) {
			return "", errPayload
		}
	}
	if a.SHA256 != "" {
		sum := sha256.Sum256(raw)
		if !strings.EqualFold(a.SHA256, hex.EncodeToString(sum[:])) {
			return "", errPayload
		}
		return "source-sha256", nil
	}
	if verified {
		return "serial-and-lineage", nil
	}
	if a.MD5 != "" {
		return "legacy-md5-only", nil
	}
	return "unverifiable", nil
}
