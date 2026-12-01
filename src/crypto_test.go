package src

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEncryptDecryptRoundTrip_KeyFile(t *testing.T) {
	tmp := t.TempDir()
	origConfig := System.Folder.Config
	System.Folder.Config = tmp
	defer func() {
		System.Folder.Config = origConfig
		ResetSecretKeyCache()
	}()
	t.Setenv(secretKeyEnv, "")
	ResetSecretKeyCache()

	plain := "super-secret-xtream-p@ssw0rd!"
	enc, err := EncryptSecret(plain)
	if err != nil {
		t.Fatalf("EncryptSecret failed: %v", err)
	}
	if !IsEncryptedSecret(enc) {
		t.Fatalf("expected enc:v1: prefix, got %q", enc)
	}
	if strings.Contains(enc, plain) {
		t.Fatalf("encrypted value leaked plaintext")
	}

	// Verify key file created with 0600 perms
	info, err := os.Stat(filepath.Join(tmp, secretKeyFile))
	if err != nil {
		t.Fatalf("key file not created: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Fatalf("expected 0600 permissions, got %o", perm)
	}

	// Reload from disk with cleared cache
	ResetSecretKeyCache()
	dec, err := DecryptSecret(enc)
	if err != nil {
		t.Fatalf("DecryptSecret failed: %v", err)
	}
	if dec != plain {
		t.Fatalf("round-trip mismatch: got %q want %q", dec, plain)
	}

	// Encrypting already-encrypted value is idempotent
	enc2, err := EncryptSecret(enc)
	if err != nil || enc2 != enc {
		t.Fatalf("expected idempotent re-encryption, got %q err=%v", enc2, err)
	}
}

func TestEncryptDecryptRoundTrip_EnvKey(t *testing.T) {
	t.Setenv(secretKeyEnv, "my-custom-passphrase-for-docker")
	ResetSecretKeyCache()
	defer ResetSecretKeyCache()

	enc, err := EncryptSecret("xtream_pass_123")
	if err != nil {
		t.Fatalf("EncryptSecret failed: %v", err)
	}
	dec, err := DecryptSecret(enc)
	if err != nil || dec != "xtream_pass_123" {
		t.Fatalf("DecryptSecret failed: got %q err=%v", dec, err)
	}
}

func TestRedactSecrets(t *testing.T) {
	ClearRedactedSecrets()
	defer ClearRedactedSecrets()
	RegisterRedactedSecret("MyTopSecret99")

	cases := []struct {
		in   string
		leak string
	}{
		{"http://iptv.example.com:8080/player_api.php?username=alice&password=hidden123&action=get_live_streams", "hidden123"},
		{"http://alice:hidden456@iptv.example.com/get.php", "hidden456"},
		{"http://iptv.example.com:8080/live/alice/secretpath789/101.ts", "secretpath789"},
		{"http://iptv.example.com:8080/timeshift/alice/secretpath789/60/2026-01-01:12-00/101.ts", "secretpath789"},
		{"provider error with MyTopSecret99 inside message", "MyTopSecret99"},
	}
	for _, tc := range cases {
		out := RedactSecrets(tc.in)
		if strings.Contains(out, tc.leak) {
			t.Errorf("RedactSecrets(%q) leaked %q -> %q", tc.in, tc.leak, out)
		}
	}
}
