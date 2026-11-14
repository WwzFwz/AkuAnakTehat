package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// downgrade rewrites a fresh set into the shape of a set made before M2.
func downgrade(t *testing.T, root string) {
	t.Helper()
	strip := func(path string, prefixes ...string) {
		data, _ := os.ReadFile(filepath.Join(root, path))
		var kept []string
		for _, line := range strings.Split(string(data), "\n") {
			drop := false
			for _, p := range prefixes {
				drop = drop || strings.HasPrefix(line, p)
			}
			if !drop {
				kept = append(kept, line)
			}
		}
		_ = os.WriteFile(filepath.Join(root, path), []byte(strings.Join(kept, "\n")), 0600)
	}
	strip("env/aggregator.env", "SHARD_", "ANALYTICS_KEY", "AUDIT_TOKEN", "KAFKA_BROKERS")
	strip("env/demo.env", "ANALYTICS_KEY", "AUDIT_TOKEN")
	for _, path := range []string{"env/clients.json", "env/demo-clients.json"} {
		data, _ := os.ReadFile(filepath.Join(root, path))
		var entries []map[string]any
		_ = json.Unmarshal(data, &entries)
		for _, e := range entries {
			e["scopes"] = []string{"hazard:read:summary"}
		}
		out, _ := json.MarshalIndent(entries, "", "  ")
		_ = os.WriteFile(filepath.Join(root, path), out, 0600)
	}
}

func TestUpgradeCompletesAnOlderSetWithoutChangingValues(t *testing.T) {
	root := fixture(t)
	if _, err := generate(root); err != nil {
		t.Fatal(err)
	}
	downgrade(t, root)
	before := readEnv(root, "env/aggregator.env")
	if _, err := generate(root); err == nil {
		t.Fatal("an older set passed validation")
	}

	changed, err := upgradeExisting(root)

	if err != nil || len(changed) != 4 {
		t.Fatalf("changed %v err %v", changed, err)
	}
	if err = validateExisting(root); err != nil {
		t.Fatalf("upgraded set still invalid: %v", err)
	}
	after, demo := readEnv(root, "env/aggregator.env"), readEnv(root, "env/demo.env")
	if after["BMKG_API_KEY"] != before["BMKG_API_KEY"] || after["INTERNAL_KEY"] != before["INTERNAL_KEY"] {
		t.Fatal("an existing value changed")
	}
	if after["AUDIT_TOKEN"] == "" || after["AUDIT_TOKEN"] != demo["AUDIT_TOKEN"] || after["ANALYTICS_KEY"] != demo["ANALYTICS_KEY"] {
		t.Fatal("the shared keys differ between aggregator.env and demo.env")
	}
	if again, _ := upgradeExisting(root); len(again) != 0 {
		t.Fatalf("second upgrade changed %v", again)
	}
}

func fixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "docker-compose.yml"), []byte("services: {}"), 0600); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestGenerateIsIdempotentAndValid(t *testing.T) {
	root := fixture(t)
	created, err := generate(root)
	if err != nil || !created {
		t.Fatalf("generate: %v, %v", created, err)
	}
	before := map[string][]byte{}
	for _, name := range managed {
		b, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		before[name] = b
	}
	created, err = generate(root)
	if err != nil || created {
		t.Fatalf("second generate: %v, %v", created, err)
	}
	for _, name := range managed {
		b, _ := os.ReadFile(filepath.Join(root, name))
		if !bytes.Equal(before[name], b) {
			t.Fatalf("rotated %s", name)
		}
	}
}

func TestPartialConfigurationDoesNotRotate(t *testing.T) {
	root := fixture(t)
	if _, err := generate(root); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(root, "env/keys/jwt-private.pem")
	before, _ := os.ReadFile(keyPath)
	if err := os.Remove(filepath.Join(root, "env/redis.env")); err != nil {
		t.Fatal(err)
	}
	if _, err := generate(root); err == nil {
		t.Fatal("accepted incomplete configuration")
	}
	after, _ := os.ReadFile(keyPath)
	if !bytes.Equal(before, after) {
		t.Fatal("rotated key after partial failure")
	}
}

func TestRejectsMismatchedExistingKey(t *testing.T) {
	root := fixture(t)
	if _, err := generate(root); err != nil {
		t.Fatal(err)
	}
	other, err := buildFiles()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "env/keys/jwt-public.pem"), other["env/keys/jwt-public.pem"], 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := generate(root); err == nil {
		t.Fatal("accepted mismatched keys")
	}
}
