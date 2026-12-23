package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"
)

func TestIdentityEvidence(t *testing.T) {
	serial := int64(17)
	var v versionRecord
	v.Attributes.Serial = &serial
	v.Attributes.Lineage = "expected"
	raw := []byte(`{"serial":17,"lineage":"expected","uninterpreted":{"serial":42}}`)
	got, err := v.verifyPayload(raw)
	if err != nil || got != "serial-and-lineage" {
		t.Fatal("valid identity rejected")
	}
	for _, bad := range []string{`{"serial":16,"lineage":"expected"}`, `{"serial":17,"lineage":"different"}`, `{"serial":17,"serial":16,"lineage":"expected"}`} {
		v.Attributes.SHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(bad)))
		if _, err = v.verifyPayload([]byte(bad)); !errors.Is(err, errPayload) {
			t.Fatal("accepted mismatched identity with matching hash")
		}
	}
	v.Attributes.SHA256 = "bad"
	if _, err = v.verifyPayload(raw); !errors.Is(err, errPayload) {
		t.Fatal("bad SHA-256")
	}
	v.Attributes.SHA256 = fmt.Sprintf("%x", sha256.Sum256(raw))
	v.Attributes.MD5 = "bad"
	if _, err = v.verifyPayload(raw); !errors.Is(err, errPayload) {
		t.Fatal("bad legacy checksum ignored")
	}
	v.Attributes.MD5 = ""
	v.Attributes.SHA256 = ""
	v.Attributes.Lineage = ""
	got, err = v.verifyPayload(raw)
	if err != nil || got != "unverifiable" {
		t.Fatal("serial alone is insufficient")
	}
}

func TestPendingAndUnknownRunBlockLock(t *testing.T) {
	for _, status := range []string{"pending", "queued", "planning", "applying", "unknown", ""} {
		if terminalRun([]byte(fmt.Sprintf(`{"type":"runs","attributes":{"status":%q}}`, status))) == nil {
			t.Fatalf("accepted run %q", status)
		}
	}
}
