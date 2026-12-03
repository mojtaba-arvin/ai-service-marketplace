package b2bintegration

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func writeMountedWebhookSecret(t *testing.T, directory, subscriptionID, version string, value []byte) string {
	t.Helper()
	raw, err := json.Marshal(mountedWebhookSecret{
		Version: version,
		Value:   base64.StdEncoding.EncodeToString(value),
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, subscriptionID+".json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestMountedFileSecretResolverReadsAtomicRotation(t *testing.T) {
	directory := t.TempDir()
	if err := os.Chmod(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	oldValue := []byte("old-signing-secret-material-0123456789")
	newValue := []byte("new-signing-secret-material-0123456789")
	path := writeMountedWebhookSecret(t, directory, "subscription_1", "v1", oldValue)
	resolver := MountedFileSecretResolver{Directory: directory}

	first, err := resolver.Current(context.Background(), "subscription_1")
	if err != nil {
		t.Fatalf("read initial secret: %v", err)
	}
	if first.Version != "v1" || !bytes.Equal(first.Value, oldValue) {
		t.Fatalf("unexpected initial secret: version=%q", first.Version)
	}
	zeroSecret(first.Value)

	// A secret manager stages a complete replacement in the same directory and
	// atomically renames it over the current projection. No worker restart is needed.
	raw, err := json.Marshal(mountedWebhookSecret{
		Version: "v2",
		Value:   base64.StdEncoding.EncodeToString(newValue),
	})
	if err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(directory, ".subscription_1.next")
	if err := os.WriteFile(staged, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(staged, path); err != nil {
		t.Fatal(err)
	}

	second, err := resolver.Current(context.Background(), "subscription_1")
	if err != nil {
		t.Fatalf("read rotated secret: %v", err)
	}
	if second.Version != "v2" || !bytes.Equal(second.Value, newValue) {
		t.Fatalf("resolver did not observe atomic rotation: version=%q", second.Version)
	}
	zeroSecret(second.Value)
}

func TestMountedFileSecretResolverRejectsUnsafeSecretFiles(t *testing.T) {
	validValue := []byte("valid-signing-secret-material-0123456789")
	tests := []struct {
		name string
		prepare func(*testing.T, string)
	}{
		{
			name: "group writable",
			prepare: func(t *testing.T, directory string) {
				path := writeMountedWebhookSecret(t, directory, "subscription_1", "v1", validValue)
				if err := os.Chmod(path, 0o640); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "symlink",
			prepare: func(t *testing.T, directory string) {
				target := writeMountedWebhookSecret(t, directory, "target", "v1", validValue)
				if err := os.Symlink(target, filepath.Join(directory, "subscription_1.json")); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "short secret",
			prepare: func(t *testing.T, directory string) {
				writeMountedWebhookSecret(t, directory, "subscription_1", "v1", []byte("too-short"))
			},
		},
		{
			name: "unknown field",
			prepare: func(t *testing.T, directory string) {
				path := filepath.Join(directory, "subscription_1.json")
				if err := os.WriteFile(path, []byte(`{"version":"v1","value_base64":"MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=","unexpected":"value"}`), 0o600); err != nil {
					t.Fatal(err)
				}
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			directory := t.TempDir()
			if err := os.Chmod(directory, 0o700); err != nil {
				t.Fatal(err)
			}
			test.prepare(t, directory)
			resolver := MountedFileSecretResolver{Directory: directory}
			secret, err := resolver.Current(context.Background(), "subscription_1")
			if err == nil {
				zeroSecret(secret.Value)
				t.Fatal("unsafe or invalid secret file was accepted")
			}
			if !errors.Is(err, ErrSecretUnavailable) {
				t.Fatalf("expected ErrSecretUnavailable, got %v", err)
			}
		})
	}
}
