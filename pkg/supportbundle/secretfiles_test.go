// SPDX-License-Identifier: BUSL-1.1

package supportbundle_test

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/supportbundle"
)

func TestSecretFilesLeaveEveryMember(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	key := []byte("\x00\x01\x02\xffkey of 32 bytes, not text\xfe\n")
	for name, content := range map[string][]byte{
		"code": []byte("ABCDE-FGHJK-23456-MNPQR\n"), "key": key, "large": bytes.Repeat([]byte("x"), 65<<10),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var archive bytes.Buffer
	bundle := supportbundle.NewBundle(&archive, nil)
	if err := bundle.Add("log", "seen ABCDEFGHJK23456MNPQR and "+string(key)+" here"); err != nil {
		t.Fatal(err)
	}
	secrets, err := supportbundle.SecretFiles(filepath.Join(dir, "large"), filepath.Join(dir, "code"),
		filepath.Join(dir, "absent"), dir, filepath.Join(dir, "key"))
	if err == nil || !strings.Contains(err.Error(), "large") || strings.Count(err.Error(), "\n") != 1 {
		t.Errorf("SecretFiles = %v, want the large file and the directory refused", err)
	}
	bundle.Secrets(secrets...)
	if err = bundle.Close(); err != nil {
		t.Fatal(err)
	}
	var log string
	err = supportbundle.Read(&archive, supportbundle.Limits{Entries: 1, EntryBytes: 1 << 10, TotalBytes: 1 << 10},
		func(e supportbundle.Entry) error {
			body, readErr := io.ReadAll(e.Body)
			log = string(body)
			return readErr
		})
	if err != nil || log != "seen [REDACTED] and [REDACTED] here" {
		t.Errorf("log = %q, %v", log, err)
	}
}

func TestBundleKeepsAConfigWhole(t *testing.T) {
	t.Parallel()
	var archive bytes.Buffer
	bundle := supportbundle.NewBundle(&archive, nil)
	if err := bundle.Add("config.json", `{"tokenTTL": 3600, "tokens": [], "password": "hunter2"}`); err != nil {
		t.Fatal(err)
	}
	if err := bundle.Close(); err != nil {
		t.Fatal(err)
	}
	var config []byte
	err := supportbundle.Read(&archive, supportbundle.Limits{Entries: 1, EntryBytes: 1 << 10, TotalBytes: 1 << 10},
		func(e supportbundle.Entry) (err error) {
			config, err = io.ReadAll(e.Body)
			return err
		})
	if want := `{"tokenTTL": 3600, "tokens": [], "password": "[REDACTED]"}`; err != nil || string(config) != want {
		t.Errorf("config = %s, %v", config, err)
	}
}
