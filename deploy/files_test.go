package deploy

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

const testCert = "-----BEGIN CERTIFICATE-----\r\nMIIBszCCAVmgAwIBAgIU\r\n-----END CERTIFICATE-----\r\n"

func parseEnvironment(t *testing.T, variables string) Environment {
	t.Helper()
	doc, err := Parse("spec: deploy/v1\nenvironments:\n  prod:\n    variables: " + variables + "\n")
	if err != nil {
		t.Fatalf("Parse() error = %v, want nil", err)
	}
	return doc.Environments["prod"]
}

func readFrom(files map[string]string) func(string) ([]byte, error) {
	return func(p string) ([]byte, error) {
		data, ok := files[p]
		if !ok {
			return nil, ErrFileNotFound
		}
		return []byte(data), nil
	}
}

func TestParseCleansAFilePath(t *testing.T) {
	env := parseEnvironment(t, "{ TLS_CERT: { file: ./certs//tls.crt } }")
	if got := env.Variables["TLS_CERT"]; got != (Variable{File: "certs/tls.crt"}) {
		t.Errorf("TLS_CERT = %+v, want File certs/tls.crt, the path a GitHub build reads from the repo", got)
	}
}

func TestResolveFilesSendsTheFileAsWritten(t *testing.T) {
	env := parseEnvironment(t, "{ TLS_CERT: { file: certs/tls.crt }, LOG_LEVEL: info, API_KEY: { ref: API_KEY } }")
	resolved, err := env.ResolveFiles(readFrom(map[string]string{"certs/tls.crt": testCert}))
	if err != nil {
		t.Fatalf("ResolveFiles() error = %v, want nil", err)
	}
	if got := resolved.Variables["TLS_CERT"]; got.Value != testCert || got.File != "certs/tls.crt" {
		t.Errorf("TLS_CERT = %+v, want the file's bytes with CRLF and the trailing newline, and File kept", got)
	}
	got, err := json.Marshal(resolved.TemplateRequest().Variables)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"API_KEY":{"ref":"API_KEY"},"LOG_LEVEL":{"value":"info"},"TLS_CERT":{"value":"-----BEGIN CERTIFICATE-----\r\nMIIBszCCAVmgAwIBAgIU\r\n-----END CERTIFICATE-----\r\n"}}`
	if string(got) != want {
		t.Errorf("TemplateRequest().Variables = %s\nwant %s", got, want)
	}
	if env.Variables["TLS_CERT"].Value != "" {
		t.Error("ResolveFiles changed the parsed document's variables, want them left as parsed")
	}
}

func TestResolveFilesDropsAByteOrderMark(t *testing.T) {
	env := parseEnvironment(t, "{ TLS_CERT: { file: tls.crt } }")
	resolved, err := env.ResolveFiles(readFrom(map[string]string{"tls.crt": "\xEF\xBB\xBF" + testCert}))
	if err != nil {
		t.Fatalf("ResolveFiles() error = %v, want nil", err)
	}
	if got := resolved.Variables["TLS_CERT"].Value; got != testCert {
		t.Errorf("TLS_CERT = %q, want it without the byte-order mark, which PEM parsers can't read past", got)
	}
}

func TestResolveFilesAcceptsAFileAtTheLimit(t *testing.T) {
	env := parseEnvironment(t, "{ BUNDLE: { file: ca.pem } }")
	if _, err := env.ResolveFiles(readFrom(map[string]string{"ca.pem": strings.Repeat("a", MaxVariableFileBytes)})); err != nil {
		t.Errorf("ResolveFiles() error = %v, want nil for a file of exactly %d bytes", err, MaxVariableFileBytes)
	}
}

func TestResolveFilesRefusesUnusableFiles(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  error
	}{
		{"missing", map[string]string{}, ErrFileNotFound},
		{"one byte over the limit", map[string]string{"tls.crt": strings.Repeat("a", MaxVariableFileBytes+1)}, ErrFileTooLarge},
		{"invalid UTF-8", map[string]string{"tls.crt": "0\x82\x01"}, ErrFileNotText},
		{"a NUL byte", map[string]string{"tls.crt": "a\x00b"}, ErrFileNotText},
		{"empty", map[string]string{"tls.crt": ""}, ErrFileEmpty},
		{"only a byte-order mark", map[string]string{"tls.crt": "\xEF\xBB\xBF"}, ErrFileEmpty},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := parseEnvironment(t, "{ TLS_CERT: { file: tls.crt } }")
			_, err := env.ResolveFiles(readFrom(tc.files))
			if !errors.Is(err, tc.want) {
				t.Fatalf("ResolveFiles() error = %v, want %v", err, tc.want)
			}
			var fileErr *FileError
			if !errors.As(err, &fileErr) || fileErr.Variable != "TLS_CERT" || fileErr.Path != "tls.crt" {
				t.Errorf("ResolveFiles() error = %#v, want a *FileError naming TLS_CERT and tls.crt so the caller can word its message", err)
			}
		})
	}
}

func TestTemplateRequestLeavesOutAFileNotYetRead(t *testing.T) {
	env := parseEnvironment(t, "{ TLS_CERT: { file: certs/tls.crt }, LOG_LEVEL: info }")
	vars := env.TemplateRequest().Variables
	if _, ok := vars["TLS_CERT"]; ok {
		t.Errorf("TemplateRequest() sent TLS_CERT before ResolveFiles read it: %+v", vars)
	}
	if vars["LOG_LEVEL"].Value != "info" {
		t.Errorf("TemplateRequest() dropped LOG_LEVEL: %+v", vars)
	}
}

func TestResolveFilesReadsNothingWithoutAFileVariable(t *testing.T) {
	env := parseEnvironment(t, "{ LOG_LEVEL: info }")
	resolved, err := env.ResolveFiles(func(string) ([]byte, error) {
		t.Fatal("ResolveFiles called read for an environment with no { file } variable")
		return nil, nil
	})
	if err != nil || resolved.Variables["LOG_LEVEL"].Value != "info" {
		t.Errorf("ResolveFiles() = %+v, %v, want the environment unchanged", resolved.Variables, err)
	}
}
