package b2bintegration

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	ErrSecretUnavailable = errors.New("B2B webhook signing secret is unavailable")
	subscriptionSecretName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,119}package b2bintegration

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	ErrSecretUnavailable = errors.New("B2B webhook signing secret is unavailable")
	)
	secretVersionName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,119}package b2bintegration

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	ErrSecretUnavailable = errors.New("B2B webhook signing secret is unavailable")
	)
)

type MountedFileSecretResolver struct {
	Directory string
}

type mountedWebhookSecret struct {
	Version string `json:"version"`
	Value string `json:"value_base64"`
}

// Current reads the current version from a secret-manager-projected file.
// The file is read on every attempt so atomic secret rotation takes effect
// without storing secret bytes in PostgreSQL or restarting the worker.
func (r MountedFileSecretResolver) Current(ctx context.Context, subscriptionID string) (Secret, error) {
	if err := ctx.Err(); err != nil { return Secret{}, err }
	root := strings.TrimSpace(r.Directory)
	if root == "" || !subscriptionSecretName.MatchString(subscriptionID) {
		return Secret{}, ErrSecretUnavailable
	}
	rootInfo, err := os.Lstat(root)
	if err != nil || !rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0 || rootInfo.Mode().Perm()&0022 != 0 {
		return Secret{}, ErrSecretUnavailable
	}
	path := filepath.Join(root, subscriptionID+".json")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 ||
		info.Size() < 1 || info.Size() > 8192 || info.Mode().Perm()&0022 != 0 {
		return Secret{}, ErrSecretUnavailable
	}
	raw, err := os.ReadFile(path)
	if err != nil { return Secret{}, ErrSecretUnavailable }
	defer zeroSecret(raw)
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var stored mountedWebhookSecret
	if err = decoder.Decode(&stored); err != nil || !secretVersionName.MatchString(stored.Version) ||
		strings.TrimSpace(stored.Value) == "" {
		return Secret{}, ErrSecretUnavailable
	}
	var trailing any
	if err = decoder.Decode(&trailing); err != io.EOF { return Secret{}, ErrSecretUnavailable }
	secret, err := base64.StdEncoding.DecodeString(stored.Value)
	if err != nil || len(secret) < minimumPepperBytes || len(secret) > 4096 {
		zeroSecret(secret)
		return Secret{}, ErrSecretUnavailable
	}
	return Secret{Version: stored.Version, Value: secret}, nil
}
