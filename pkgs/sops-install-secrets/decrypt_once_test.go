//go:build linux || darwin

package main

import (
	"errors"
	"path"
	"strings"
	"testing"
)

// fakeDecrypt replaces decryptFile for the duration of a test. It serves the
// given plaintexts by sops file path and counts the calls per path.
func fakeDecrypt(t *testing.T, plaintexts map[string]string) map[string]int {
	t.Helper()
	calls := make(map[string]int)
	orig := decryptFile
	decryptFile = func(file, _ string) ([]byte, error) {
		calls[file]++
		plain, found := plaintexts[file]
		if !found {
			return nil, errors.New("fake decryption failure")
		}
		return []byte(plain), nil
	}
	t.Cleanup(func() { decryptFile = orig })
	return calls
}

const (
	testYaml = "a: value-a\nb: value-b\nnested:\n  c: value-c\n"
	testJSON = `{"a": "value-a", "nested": {"c": "value-c"}}`
)

func TestDecryptOnceKeyedSecrets(t *testing.T) {
	calls := fakeDecrypt(t, map[string]string{"s.yaml": testYaml})
	secrets := []secret{
		{Name: "a", Key: "a", SopsFile: "s.yaml", Format: Yaml},
		{Name: "b", Key: "b", SopsFile: "s.yaml", Format: Yaml},
		{Name: "c", Key: "nested/c", SopsFile: "s.yaml", Format: Yaml},
	}
	ok(t, decryptSecrets(secrets))
	equals(t, 1, calls["s.yaml"])
	equals(t, "value-a", string(secrets[0].value))
	equals(t, "value-b", string(secrets[1].value))
	equals(t, "value-c", string(secrets[2].value))
}

func TestDecryptOnceKeyedAndWholeFile(t *testing.T) {
	keyed := secret{Name: "keyed", Key: "a", SopsFile: "s.yaml", Format: Yaml}
	whole := secret{Name: "whole", Key: "", SopsFile: "s.yaml", Format: Yaml}

	for name, secrets := range map[string][]secret{
		"keyed first": {keyed, whole, keyed},
		"whole first": {whole, keyed, whole},
	} {
		t.Run(name, func(t *testing.T) {
			calls := fakeDecrypt(t, map[string]string{"s.yaml": testYaml})
			ok(t, decryptSecrets(secrets))
			equals(t, 1, calls["s.yaml"])
			for _, s := range secrets {
				want := testYaml
				if s.Key != "" {
					want = "value-a"
				}
				equals(t, want, string(s.value))
			}
		})
	}
}

func TestDecryptOnceJSON(t *testing.T) {
	calls := fakeDecrypt(t, map[string]string{"s.json": testJSON})
	secrets := []secret{
		{Name: "whole", Key: "", SopsFile: "s.json", Format: JSON},
		{Name: "a", Key: "a", SopsFile: "s.json", Format: JSON},
		{Name: "c", Key: "nested/c", SopsFile: "s.json", Format: JSON},
	}
	ok(t, decryptSecrets(secrets))
	equals(t, 1, calls["s.json"])
	equals(t, testJSON, string(secrets[0].value))
	equals(t, "value-a", string(secrets[1].value))
	equals(t, "value-c", string(secrets[2].value))
}

func TestDecryptOnceWholeFileFormats(t *testing.T) {
	plaintexts := map[string]string{
		"s.bin": "\x00binary\xff",
		"s.env": "A=1\nB=2\n",
		"s.ini": "[section]\nkey = value\n",
	}
	calls := fakeDecrypt(t, plaintexts)
	secrets := []secret{
		{Name: "bin1", SopsFile: "s.bin", Format: Binary},
		{Name: "env1", SopsFile: "s.env", Format: Dotenv},
		{Name: "ini1", SopsFile: "s.ini", Format: Ini},
		{Name: "bin2", SopsFile: "s.bin", Format: Binary},
		{Name: "env2", SopsFile: "s.env", Format: Dotenv},
		{Name: "ini2", SopsFile: "s.ini", Format: Ini},
	}
	ok(t, decryptSecrets(secrets))
	for file, plain := range plaintexts {
		equals(t, 1, calls[file])
		for _, s := range secrets {
			if s.SopsFile == file {
				equals(t, plain, string(s.value))
			}
		}
	}
}

func TestDecryptOncePerFile(t *testing.T) {
	calls := fakeDecrypt(t, map[string]string{
		"one.yaml": "a: from-one\n",
		"two.yaml": "a: from-two\n",
	})
	secrets := []secret{
		{Name: "one-a", Key: "a", SopsFile: "one.yaml", Format: Yaml},
		{Name: "two-a", Key: "a", SopsFile: "two.yaml", Format: Yaml},
		{Name: "one-b", Key: "a", SopsFile: "one.yaml", Format: Yaml},
		{Name: "two-b", Key: "a", SopsFile: "two.yaml", Format: Yaml},
	}
	ok(t, decryptSecrets(secrets))
	equals(t, map[string]int{"one.yaml": 1, "two.yaml": 1}, calls)
	equals(t, "from-one", string(secrets[0].value))
	equals(t, "from-two", string(secrets[1].value))
	equals(t, "from-one", string(secrets[2].value))
	equals(t, "from-two", string(secrets[3].value))
}

// An empty plaintext must still count as decrypted.
func TestDecryptOnceEmptyPlaintext(t *testing.T) {
	calls := fakeDecrypt(t, map[string]string{"empty.bin": ""})
	secrets := []secret{
		{Name: "one", SopsFile: "empty.bin", Format: Binary},
		{Name: "two", SopsFile: "empty.bin", Format: Binary},
	}
	ok(t, decryptSecrets(secrets))
	equals(t, 1, calls["empty.bin"])
	equals(t, 0, len(secrets[1].value))
}

func TestDecryptFailureStopsProcessing(t *testing.T) {
	calls := fakeDecrypt(t, map[string]string{"good.yaml": testYaml})
	secrets := []secret{
		{Name: "bad", Key: "a", SopsFile: "bad.yaml", Format: Yaml},
		{Name: "good", Key: "a", SopsFile: "good.yaml", Format: Yaml},
	}
	err := decryptSecrets(secrets)
	if err == nil || !strings.Contains(err.Error(), "failed to decrypt 'bad.yaml'") {
		t.Fatalf("expected decryption error for bad.yaml, got: %v", err)
	}
	equals(t, map[string]int{"bad.yaml": 1}, calls)
	equals(t, 0, len(secrets[1].value))
}

func TestDecryptRejectsBadContent(t *testing.T) {
	for name, tc := range map[string]struct {
		plain string
		s     secret
		want  string
	}{
		"missing key": {
			testYaml,
			secret{Name: "s", Key: "nope", SopsFile: "f", Format: Yaml},
			"the key 'nope' cannot be found",
		},
		"non-string value": {
			testYaml,
			secret{Name: "s", Key: "nested", SopsFile: "f", Format: Yaml},
			"is not a string",
		},
		"invalid yaml": {
			"a: [unterminated",
			secret{Name: "s", Key: "a", SopsFile: "f", Format: Yaml},
			"cannot parse yaml",
		},
		"invalid json": {
			"{not json",
			secret{Name: "s", Key: "a", SopsFile: "f", Format: JSON},
			"cannot parse json",
		},
		"unsupported format": {
			testYaml,
			secret{Name: "s", Key: "a", SopsFile: "f", Format: "toml"},
			"is not supported",
		},
	} {
		t.Run(name, func(t *testing.T) {
			fakeDecrypt(t, map[string]string{"f": tc.plain})
			secrets := []secret{tc.s, tc.s}
			err := decryptSecrets(secrets)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got: %v", tc.want, err)
			}
			equals(t, 0, len(secrets[0].value))
		})
	}
}

// The cache is keyed by sops file path only. That is sound because manifest
// validation refuses a file that is declared with two formats, and it runs
// before anything is decrypted.
func TestMixedFormatsRejectedBeforeDecrypt(t *testing.T) {
	assets := testAssetPath()
	testdir := newTestDir(t)
	defer testdir.Remove()

	calls := fakeDecrypt(t, map[string]string{})
	file := path.Join(assets, "secrets.json")
	m := manifest{
		Secrets: []secret{
			{
				Name: "as-json", Key: "test_key", SopsFile: file, Format: JSON, Mode: "0400",
				Path: path.Join(testdir.path, "as-json"), RestartUnits: []string{}, ReloadUnits: []string{},
			},
			{
				Name: "as-binary", SopsFile: file, Format: Binary, Mode: "0400",
				Path: path.Join(testdir.path, "as-binary"), RestartUnits: []string{}, ReloadUnits: []string{},
			},
		},
		SecretsMountPoint: testdir.secretsPath,
		SymlinkPath:       testdir.symlinkPath,
	}
	manifestPath := writeManifest(t, testdir.path, &m)

	err := installSecrets([]string{"sops-install-secrets", "-ignore-passwd", manifestPath})
	if err == nil || !strings.Contains(err.Error(), "defined the format of") {
		t.Fatalf("expected a format mismatch error, got: %v", err)
	}
	equals(t, 0, len(calls))
}

// Same property with real sops decryption and the age key from test-assets.
func TestDecryptOnceWithAgeKey(t *testing.T) {
	assets := testAssetPath()
	t.Setenv("SOPS_AGE_KEY_FILE", path.Join(assets, "age-keys.txt"))

	calls := 0
	orig := decryptFile
	decryptFile = func(file, format string) ([]byte, error) {
		calls++
		return orig(file, format)
	}
	t.Cleanup(func() { decryptFile = orig })

	file := path.Join(assets, "secrets.yaml")
	secrets := []secret{
		{Name: "key", Key: "test_key", SopsFile: file, Format: Yaml},
		{Name: "nested", Key: "nested/test/file", SopsFile: file, Format: Yaml},
		{Name: "whole", Key: "", SopsFile: file, Format: Yaml},
		{Name: "key-again", Key: "test_key", SopsFile: file, Format: Yaml},
	}
	ok(t, decryptSecrets(secrets))
	equals(t, 1, calls)
	equals(t, "test_value", string(secrets[0].value))
	equals(t, "test_value", string(secrets[3].value))
	if len(secrets[1].value) == 0 {
		t.Fatal("nested secret is empty")
	}
	if !strings.Contains(string(secrets[2].value), "test_key: test_value") {
		t.Fatal("whole-file secret does not hold the decrypted yaml")
	}
}
