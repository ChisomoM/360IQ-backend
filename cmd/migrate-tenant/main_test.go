package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func noEnv(string) string { return "" }

func TestUsageErrorsStopBeforeConnecting(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"no ids", nil, "old id"},
		{"new id not a uuid", []string{"-old", "360iq", "-new", "acme"}, "UUID"},
		{"new id in upper case", []string{"-old", "360iq", "-new", "3F6C2A9E-8B1D-4E57-A0C4-6D2F9B7E1C35"}, "UUID"},
		{"same id", []string{"-old", "3f6c2a9e-8b1d-4e57-a0c4-6d2f9b7e1c35", "-new", "3f6c2a9e-8b1d-4e57-a0c4-6d2f9b7e1c35"}, "same"},
		{"no database url", []string{"-old", "360iq", "-new", "3f6c2a9e-8b1d-4e57-a0c4-6d2f9b7e1c35"}, "TENANTMOVE_DATABASE_URL"},
		{"stray argument", []string{"-old", "360iq", "-new", "3f6c2a9e-8b1d-4e57-a0c4-6d2f9b7e1c35", "apply"}, "unexpected"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := run(context.Background(), c.args, noEnv, &out, &errOut)
			if code != 2 {
				t.Fatalf("exit code %d, want 2; stderr: %s", code, errOut.String())
			}
			if !strings.Contains(errOut.String(), c.want) {
				t.Errorf("stderr %q does not mention %q", errOut.String(), c.want)
			}
		})
	}
}

func TestMinioRequiredUnlessSkipped(t *testing.T) {
	env := func(k string) string {
		if k == "TENANTMOVE_DATABASE_URL" {
			return "postgres://user@127.0.0.1:1/none"
		}
		return ""
	}
	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{"-old", "360iq", "-new", "3f6c2a9e-8b1d-4e57-a0c4-6d2f9b7e1c35"}, env, &out, &errOut)
	if code != 2 || !strings.Contains(errOut.String(), "MINIO_URL") {
		t.Fatalf("code %d, stderr %q: want a MINIO_URL usage error", code, errOut.String())
	}
}

// A failed connection must not print the connection string.
func TestConnectionErrorHidesURL(t *testing.T) {
	const secret = "s3cretpw"
	env := func(k string) string {
		if k == "TENANTMOVE_DATABASE_URL" {
			return "postgres://user:" + secret + "@127.0.0.1:1/none?connect_timeout=2"
		}
		return ""
	}
	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{"-old", "360iq", "-new", "3f6c2a9e-8b1d-4e57-a0c4-6d2f9b7e1c35", "-skip-files"}, env, &out, &errOut)
	if code != 1 {
		t.Fatalf("exit code %d, want 1", code)
	}
	if strings.Contains(out.String()+errOut.String(), secret) {
		t.Error("output contains the database password")
	}
}
