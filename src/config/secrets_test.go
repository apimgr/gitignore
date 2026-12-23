package config

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestLoadRecordsGeneratedSecretAuditEvents(t *testing.T) {
	dir := t.TempDir()
	logsDir := filepath.Join(dir, "logs")
	SetAuditLogDir(logsDir)
	t.Cleanup(func() { SetAuditLogDir("") })
	if _, err := LoadFile(filepath.Join(dir, "server.yml")); err != nil {
		t.Fatalf("Load: %v", err)
	}
	file, err := os.Open(filepath.Join(logsDir, "audit.log"))
	if err != nil {
		t.Fatalf("open audit.log: %v", err)
	}
	t.Cleanup(func() {
		if err := file.Close(); err != nil {
			t.Errorf("close audit log: %v", err)
		}
	})
	var events []struct {
		ID       string `json:"id"`
		Time     string `json:"time"`
		Event    string `json:"event"`
		Category string `json:"category"`
		Severity string `json:"severity"`
		Actor    struct {
			Type string `json:"type"`
			IP   string `json:"ip"`
		} `json:"actor"`
		Target struct {
			ID string `json:"id"`
		} `json:"target"`
		Result string `json:"result"`
	}
	decoder := json.NewDecoder(file)
	for {
		var event struct {
			ID       string `json:"id"`
			Time     string `json:"time"`
			Event    string `json:"event"`
			Category string `json:"category"`
			Severity string `json:"severity"`
			Actor    struct {
				Type string `json:"type"`
				IP   string `json:"ip"`
			} `json:"actor"`
			Target struct {
				ID string `json:"id"`
			} `json:"target"`
			Result string `json:"result"`
		}
		err := decoder.Decode(&event)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("decode audit event: %v", err)
		}
		events = append(events, event)
	}
	want := map[string]bool{
		"server.token":                          false,
		"server.security.encryption_key":        false,
		"server.metrics.auth.tokens.prometheus": false,
		"server.metrics.auth.tokens.grafana":    false,
		"server.metrics.auth.tokens.loki":       false,
	}
	for _, event := range events {
		if event.Event != "config.secret_generated" || event.Target.ID == "" {
			t.Errorf("unexpected secret audit event: %#v", event)
			continue
		}
		if len(event.ID) != len("audit_")+26 || event.Time == "" || event.Category != "config" || event.Severity != "info" || event.Actor.Type != "system" || event.Actor.IP != "" || event.Result != "success" {
			t.Errorf("secret audit event is missing required AI.md fields: %#v", event)
		}
		if _, ok := want[event.Target.ID]; !ok {
			t.Errorf("unexpected generated secret audit key %q", event.Target.ID)
			continue
		}
		want[event.Target.ID] = true
	}
	for key, recorded := range want {
		if !recorded {
			t.Errorf("audit.log is missing generated secret event for %s", key)
		}
	}
	info, err := os.Stat(filepath.Join(logsDir, "audit.log"))
	if err != nil {
		t.Fatalf("stat audit.log: %v", err)
	}
	if info.Mode().Perm() != 0640 {
		t.Fatalf("audit.log mode = %04o, want 0640", info.Mode().Perm())
	}
}

func TestLoadStoresEncryptionKeyOnlyInSecretsFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.yml")
	cfg, err := LoadFile(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	serverYAML, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read server.yml: %v", err)
	}
	if strings.Contains(string(serverYAML), cfg.Server.Security.EncryptionKey) || strings.Contains(string(serverYAML), "encryption_key:") || strings.Contains(string(serverYAML), cfg.Server.Token) {
		t.Fatal("server.yml contains a secret")
	}
	secretsPath := filepath.Join(dir, "secrets.yml")
	secrets, err := os.ReadFile(secretsPath)
	if err != nil {
		t.Fatalf("read secrets.yml: %v", err)
	}
	if !strings.Contains(string(secrets), cfg.Server.Security.EncryptionKey) {
		t.Fatal("secrets.yml does not contain the configured encryption key")
	}
	if len(cfg.Server.Token) != 36 || !strings.HasPrefix(cfg.Server.Token, "adm_") {
		t.Fatalf("generated operator token has invalid format: %q", cfg.Server.Token)
	}
	if !strings.Contains(string(secrets), cfg.Server.Token) {
		t.Fatal("secrets.yml does not contain the operator token")
	}
	for name, token := range map[string]string{
		"prometheus": cfg.Server.Metrics.Auth.Tokens.Prometheus,
		"grafana":    cfg.Server.Metrics.Auth.Tokens.Grafana,
		"loki":       cfg.Server.Metrics.Auth.Tokens.Loki,
	} {
		if len(token) != 36 || !strings.HasPrefix(token, "mtr_") {
			t.Fatalf("generated %s metrics token has invalid format: %q", name, token)
		}
		if !strings.Contains(string(secrets), token) {
			t.Errorf("secrets.yml does not contain the %s metrics token", name)
		}
	}
	info, err := os.Stat(secretsPath)
	if err != nil {
		t.Fatalf("stat secrets.yml: %v", err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("secrets.yml mode = %04o, want 0600", info.Mode().Perm())
	}
}

func TestLoadMigratesLegacyEncryptionKeyAndPreservesOtherSecrets(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.yml")
	legacy := base64.StdEncoding.EncodeToString(make([]byte, 32))
	if err := os.WriteFile(path, []byte("server:\n  port: \"64180\"\n  security:\n    encryption_key: "+legacy+"\n"), 0600); err != nil {
		t.Fatalf("write legacy server.yml: %v", err)
	}
	secretsPath := filepath.Join(dir, "secrets.yml")
	if err := os.WriteFile(secretsPath, []byte("server:\n  token: adm_test\n"), 0600); err != nil {
		t.Fatalf("write existing secrets.yml: %v", err)
	}
	cfg, err := LoadFile(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.Security.EncryptionKey != legacy {
		t.Fatal("legacy encryption key was not migrated")
	}
	serverYAML, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read migrated server.yml: %v", err)
	}
	if strings.Contains(string(serverYAML), "encryption_key:") {
		t.Fatal("migrated server.yml still contains the encryption key")
	}
	secrets, err := os.ReadFile(secretsPath)
	if err != nil {
		t.Fatalf("read migrated secrets.yml: %v", err)
	}
	if !strings.Contains(string(secrets), "token: adm_test") || !strings.Contains(string(secrets), legacy) {
		t.Fatal("secrets migration lost an existing secret or omitted the encryption key")
	}
}

func TestLoadReplacesInvalidEncryptionKeyWithoutFailing(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "server.yml")
	secretsPath := filepath.Join(dir, "secrets.yml")
	if err := os.WriteFile(configPath, []byte("server:\n  port: \"64180\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secretsPath, []byte("server:\n  token: adm_test\n  security:\n    encryption_key: invalid-key\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadFile(configPath)
	if err != nil {
		t.Fatalf("LoadFile() rejected an invalid encryption key: %v", err)
	}
	decoded, err := base64.StdEncoding.DecodeString(cfg.Server.Security.EncryptionKey)
	if err != nil || len(decoded) != 32 {
		t.Fatalf("replacement key is not a base64 32-byte key: %v", err)
	}
	if cfg.Server.Security.EncryptionKey == "invalid-key" {
		t.Fatal("invalid encryption key was retained")
	}
	if location := configValueLocations["server.security.encryption_key"]; location.file != "secrets.yml" || location.line != 4 {
		t.Fatalf("invalid key location = %#v, want secrets.yml:4", location)
	}
	data, err := os.ReadFile(secretsPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "encryption_key_version: 1") || !strings.Contains(string(data), cfg.Server.Security.EncryptionKey) {
		t.Fatalf("replacement key/version were not persisted in secrets.yml: %s", data)
	}
}

func TestMalformedSecretsFileUsesLastGoodValuesWithoutOverwrite(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "server.yml")
	secretsPath := filepath.Join(dir, "secrets.yml")
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	valid := "server:\n  token: adm_previous\n  security:\n    encryption_key: " + key + "\n"
	if err := os.WriteFile(secretsPath, []byte(valid), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readSecrets(secretsPath); err != nil {
		t.Fatalf("read initial secrets: %v", err)
	}
	malformed := "server: [invalid\n"
	if err := os.WriteFile(secretsPath, []byte(malformed), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig()
	if _, err := loadSensitiveSecrets(cfg, configPath); err != nil {
		t.Fatalf("loadSensitiveSecrets rejected malformed file: %v", err)
	}
	if cfg.Server.Token != "adm_previous" || cfg.Server.Security.EncryptionKey != key {
		t.Fatal("last-good secret values were not retained")
	}
	data, err := os.ReadFile(secretsPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != malformed {
		t.Fatalf("malformed secrets file was overwritten: %q", data)
	}
}

func TestLoadSecretsConfigOverridesEarlierValuesAndSecuresPermissions(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "server.yml")
	secretsPath := filepath.Join(dir, "secrets.yml")
	if err := os.WriteFile(secretsPath, []byte("server:\n  cache:\n    password: protected-cache\n  notifications:\n    email:\n      smtp:\n        password: protected-mail\n"), 0644); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig()
	cfg.Server.Cache.Password = "ordinary-cache"
	cfg.Server.Notifications.Email.SMTP.Password = "ordinary-mail"
	if err := loadSecretsConfig(configPath, cfg); err != nil {
		t.Fatalf("loadSecretsConfig: %v", err)
	}
	if cfg.Server.Cache.Password != "protected-cache" {
		t.Fatalf("cache password = %q, want secrets.yml value", cfg.Server.Cache.Password)
	}
	if cfg.Server.Notifications.Email.SMTP.Password != "protected-mail" {
		t.Fatalf("SMTP password = %q, want secrets.yml value", cfg.Server.Notifications.Email.SMTP.Password)
	}
	info, err := os.Stat(secretsPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("secrets.yml mode = %04o, want 0600", info.Mode().Perm())
	}
}

func TestLoadSecretsConfigDoesNotWarnForSecretStoreMetadata(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "server.yml")
	secretsPath := filepath.Join(dir, "secrets.yml")
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	contents := "server:\n  token: operator-token\n  security:\n    encryption_key: " + key + "\n    encryption_key_version: 1\n"
	if err := os.WriteFile(secretsPath, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	previousStderr := os.Stderr
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = writer
	cfg := DefaultConfig()
	applyErr := loadSecretsConfig(configPath, cfg)
	os.Stderr = previousStderr
	_ = writer.Close()
	if applyErr != nil {
		t.Fatalf("loadSecretsConfig: %v", applyErr)
	}
	message, err := io.ReadAll(reader)
	_ = reader.Close()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(message), "unknown configuration key") {
		t.Fatalf("secret-store metadata produced an unknown-key warning: %q", message)
	}
	if cfg.Server.Security.EncryptionKey != key {
		t.Fatalf("encryption key = %q, want protected value", cfg.Server.Security.EncryptionKey)
	}
}

func TestRotateEncryptionKeyUpdatesSecretsFileAndVersion(t *testing.T) {
	directory := t.TempDir()
	configPath := filepath.Join(directory, "server.yml")
	secretsPath := filepath.Join(directory, "secrets.yml")
	oldKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x16}, 32))
	newKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x27}, 32))
	contents := "server:\n  token: adm_kept_token\nsecurity:\n  encryption_key: " + oldKey + "\n  encryption_key_version: 3\n"
	if err := os.WriteFile(secretsPath, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	version, err := RotateEncryptionKey(configPath, newKey)
	if err != nil {
		t.Fatal(err)
	}
	if version != 4 {
		t.Fatalf("encryption key version = %d, want 4", version)
	}
	var stored map[string]interface{}
	data, err := os.ReadFile(secretsPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(data, &stored); err != nil {
		t.Fatal(err)
	}
	server := stored["server"].(map[string]interface{})
	security := stored["security"].(map[string]interface{})
	if security["encryption_key"] != newKey || security["encryption_key_version"] != 4 {
		t.Fatalf("stored security secrets = %#v", security)
	}
	if server["token"] != "adm_kept_token" {
		t.Fatalf("operator token changed: %#v", server["token"])
	}
}

func TestDNSCredentialsEncryptOnLoadAndRotate(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "server.yml")
	secretsPath := filepath.Join(dir, "secrets.yml")
	oldKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x16}, 32))
	newKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x27}, 32))
	contents := "server:\n  token: adm_test\n  security:\n    encryption_key: " + oldKey + "\n  ssl:\n    letsencrypt:\n      dns_credentials:\n        CF_DNS_API_TOKEN: plaintext-dns-token\n"
	if err := os.WriteFile(secretsPath, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig()
	if _, err := loadSensitiveSecrets(cfg, configPath); err != nil {
		t.Fatalf("loadSensitiveSecrets: %v", err)
	}
	if got := cfg.Server.SSL.LetsEncrypt.DNSCredentials["CF_DNS_API_TOKEN"]; got != "plaintext-dns-token" {
		t.Fatalf("runtime DNS credential = %q", got)
	}
	data, err := os.ReadFile(secretsPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "plaintext-dns-token") || !strings.Contains(string(data), "enc:v1:") {
		t.Fatal("DNS credential was not encrypted at rest")
	}
	if _, err := RotateEncryptionKey(configPath, newKey); err != nil {
		t.Fatalf("RotateEncryptionKey: %v", err)
	}
	stored, err := readSecrets(secretsPath)
	if err != nil {
		t.Fatal(err)
	}
	server := nestedSecretMap(stored, "server")
	ssl := nestedSecretMap(server, "ssl")
	letsencrypt := nestedSecretMap(ssl, "letsencrypt")
	credentials := nestedSecretMap(letsencrypt, "dns_credentials")
	rotated, ok := credentials["CF_DNS_API_TOKEN"].(string)
	if !ok {
		t.Fatal("rotated DNS credential is missing")
	}
	if got, err := decryptDNSCredential(newKey, rotated); err != nil || got != "plaintext-dns-token" {
		t.Fatalf("rotated DNS credential decrypt = %q, %v", got, err)
	}
}

func TestLegacyEncryptedDNSCredentialsMigrateToSecrets(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "server.yml")
	secretsPath := filepath.Join(dir, "secrets.yml")
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x36}, 32))
	legacy, err := encryptDNSCredential(key, `{"CF_DNS_API_TOKEN":"legacy-dns-token"}`)
	if err != nil {
		t.Fatal(err)
	}
	configData := "server:\n  ssl:\n    letsencrypt:\n      provider: cloudflare\n      credentials_encrypted: " + legacy + "\n"
	if err := os.WriteFile(configPath, []byte(configData), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secretsPath, []byte("security:\n  encryption_key: "+key+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadFile(configPath)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if got := cfg.Server.SSL.LetsEncrypt.DNSCredentials["CF_DNS_API_TOKEN"]; got != "legacy-dns-token" {
		t.Fatalf("runtime credential = %q", got)
	}
	stored, err := os.ReadFile(secretsPath)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(stored, []byte("legacy-dns-token")) || !bytes.Contains(stored, []byte("enc:v1:")) {
		t.Fatal("migrated DNS credential was not encrypted at rest")
	}
	current, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(current, []byte("credentials_encrypted")) {
		t.Fatal("legacy encrypted credential remains in server.yml")
	}
	backup, err := os.ReadFile(configPath + ".bak")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(backup, []byte(legacy)) {
		t.Fatalf("server.yml.bak does not preserve the legacy encrypted value: %s", backup)
	}
}

func TestLegacyEncryptedDNSCredentialsFailurePreservesSource(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "server.yml")
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x48}, 32))
	legacy, err := encryptDNSCredential(key, `{"CF_DNS_API_TOKEN":"legacy-dns-token"}`)
	if err != nil {
		t.Fatal(err)
	}
	configData := "server:\n  ssl:\n    letsencrypt:\n      provider: invalid/provider\n      credentials_encrypted: " + legacy + "\n"
	if err := os.WriteFile(configPath, []byte(configData), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "secrets.yml"), []byte("security:\n  encryption_key: "+key+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFile(configPath); err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	current, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(current, []byte(legacy)) {
		t.Fatal("failed migration did not preserve the encrypted source value")
	}
	backup, err := os.ReadFile(configPath + ".bak")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(backup, []byte(legacy)) {
		t.Fatal("backup does not preserve the failed encrypted value")
	}
	if got := HealthDegradedReasons(); !reflect.DeepEqual(got, []string{string(ConfigHealthMigrationFailed)}) {
		t.Fatalf("health reasons = %#v", got)
	}
}

func TestLegacyEncryptedDNSCredentialsInDropinMigratesToSecrets(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "server.yml")
	areaDir := filepath.Join(dir, "server.d")
	if err := os.MkdirAll(areaDir, 0700); err != nil {
		t.Fatal(err)
	}
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x6a}, 32))
	legacy, err := encryptDNSCredential(key, `{"CF_DNS_API_TOKEN":"dropin-dns-token"}`)
	if err != nil {
		t.Fatal(err)
	}
	server := "server:\n  ssl:\n    letsencrypt:\n      dns_provider: cloudflare\n"
	dropin := "server:\n  ssl:\n    letsencrypt:\n      credentials_encrypted: " + legacy + "\n"
	if err := os.WriteFile(configPath, []byte(server), 0600); err != nil {
		t.Fatal(err)
	}
	dropinPath := filepath.Join(areaDir, "20-dns.yml")
	if err := os.WriteFile(dropinPath, []byte(dropin), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "secrets.yml"), []byte("security:\n  encryption_key: "+key+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadFile(configPath)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if got := cfg.Server.SSL.LetsEncrypt.DNSCredentials["CF_DNS_API_TOKEN"]; got != "dropin-dns-token" {
		t.Fatalf("runtime credential = %q", got)
	}
	current, err := os.ReadFile(dropinPath)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(current, []byte("credentials_encrypted")) {
		t.Fatal("legacy encrypted credential remains in the drop-in")
	}
	backup, err := os.ReadFile(dropinPath + ".bak")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(backup, []byte(legacy)) {
		t.Fatal("drop-in backup does not preserve the legacy encrypted value")
	}
}

func TestLegacyEncryptedDNSCredentialsRejectExistingNameCollision(t *testing.T) {
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x59}, 32))
	legacy, err := encryptDNSCredential(key, `{"CF_DNS_API_TOKEN":"legacy-dns-token"}`)
	if err != nil {
		t.Fatal(err)
	}
	var root, secrets yaml.Node
	if err := yaml.Unmarshal([]byte("server:\n  ssl:\n    letsencrypt:\n      dns_provider: cloudflare\n      credentials_encrypted: "+legacy+"\n"), &root); err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal([]byte("security:\n  encryption_key: "+key+"\nssl:\n  letsencrypt:\n    dns_credentials:\n      CF_DNS_API_TOKEN: existing\n"), &secrets); err != nil {
		t.Fatal(err)
	}
	secretValues := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	if _, _, err := migrateLegacyEncryptedDNS(root.Content[0], secrets.Content[0], secretValues, ""); err == nil {
		t.Fatal("expected a credential name collision to fail migration")
	}
	if mappingConfigPath(root.Content[0], []string{"server", "ssl", "letsencrypt", "credentials_encrypted"}) == nil {
		t.Fatal("failed collision migration removed the legacy source")
	}
}

func TestDecodeLegacyDNSCredentialsRejectsInvalidObjects(t *testing.T) {
	for _, input := range []string{`[]`, `{"A":1}`, `{"A":"one","A":"two"}`, `{"A":"one"} trailing`} {
		if err := decodeLegacyDNSCredentials(input, make(map[string]string)); err == nil {
			t.Errorf("decodeLegacyDNSCredentials(%q) unexpectedly succeeded", input)
		}
	}
}

func TestBackupEncryptionPasswordLoadsAndPersistsOnlyInSecrets(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "server.yml")
	secretsPath := filepath.Join(dir, "secrets.yml")
	password := "configured backup password"
	if err := os.WriteFile(configPath, []byte("server: {}\n"), 0600); err != nil {
		t.Fatalf("write server.yml: %v", err)
	}
	if err := os.WriteFile(secretsPath, []byte("server:\n  backup:\n    encryption_password: "+password+"\n"), 0600); err != nil {
		t.Fatalf("write secrets.yml: %v", err)
	}

	cfg, err := LoadFile(configPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.Backup.EncryptionPassword != password || !cfg.Server.Backup.Encryption.Enabled {
		t.Fatal("backup encryption password was not loaded and enabled")
	}

	cfg.Server.Backup.EncryptionPassword = "updated backup password"
	if err := saveConfig(cfg, configPath); err != nil {
		t.Fatalf("saveConfig: %v", err)
	}
	serverYAML, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read server.yml: %v", err)
	}
	if strings.Contains(string(serverYAML), "encryption_password") || strings.Contains(string(serverYAML), "updated backup password") {
		t.Fatal("server.yml contains the backup encryption password")
	}
	secrets, err := os.ReadFile(secretsPath)
	if err != nil {
		t.Fatalf("read secrets.yml: %v", err)
	}
	if strings.Contains(string(secrets), "updated backup password") || !strings.Contains(string(secrets), "enc:v1:") {
		t.Fatal("updated backup encryption password was not encrypted in secrets.yml")
	}
	stored, err := readSecrets(secretsPath)
	if err != nil {
		t.Fatal(err)
	}
	backup := nestedSecretMap(nestedSecretMap(stored, "server"), "backup")
	encoded, _ := backup["encryption_password"].(string)
	if decoded, err := decryptDNSCredential(cfg.Server.Security.EncryptionKey, encoded); err != nil || decoded != "updated backup password" {
		t.Fatalf("stored backup password decrypt = %q, %v", decoded, err)
	}
	info, err := os.Stat(secretsPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("secrets.yml mode = %04o, want 0600", info.Mode().Perm())
	}
}

func TestLegacyBackupEncryptionPasswordMovesToEncryptedSecrets(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "server.yml")
	secretsPath := filepath.Join(dir, "secrets.yml")
	password := "legacy backup password"
	if err := os.WriteFile(configPath, []byte("server:\n  backup:\n    encryption_password: "+password+"\n"), 0600); err != nil {
		t.Fatalf("write server.yml: %v", err)
	}
	cfg, err := LoadFile(configPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.Backup.EncryptionPassword != password {
		t.Fatal("legacy backup password was not available at runtime")
	}
	configData, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(configData), password) || strings.Contains(string(configData), "encryption_password") {
		t.Fatal("server.yml retained the legacy backup password")
	}
	secretsData, err := os.ReadFile(secretsPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(secretsData), password) || !strings.Contains(string(secretsData), "enc:v1:") {
		t.Fatal("legacy backup password was not migrated as encrypted data")
	}
}

func TestLoadSensitiveSecretsGeneratesAndPersistsWebhookSecret(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "server.yml")
	cfg := DefaultConfig()
	cfg.Server.Contact.Admin.Webhooks = map[string]string{"generic": "https://hooks.example.test/events"}
	if _, err := loadSensitiveSecrets(cfg, configPath); err != nil {
		t.Fatalf("loadSensitiveSecrets: %v", err)
	}
	secret := cfg.Server.Contact.Admin.Webhooks["generic_secret"]
	if secret == "" {
		t.Fatal("webhook signing secret was not generated")
	}
	data, err := os.ReadFile(filepath.Join(dir, "secrets.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "generic_secret: "+secret) || !strings.Contains(string(data), "https://hooks.example.test/events") {
		t.Fatal("webhook URL and signing secret were not persisted in secrets.yml")
	}
}

func TestLoadFileReportsInvalidServerTokenWithoutUsingIt(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "server.yml")
	secretsPath := filepath.Join(dir, "secrets.yml")
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	if err := os.WriteFile(configPath, []byte("server:\n  port: 8080\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secretsPath, []byte("server:\n  token: adm_invalid\n  security:\n    encryption_key: "+key+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadFile(configPath)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if cfg.Server.Token != "" {
		t.Fatal("invalid operator token remained available to authentication")
	}
	if got := HealthDegradedReasons(); !reflect.DeepEqual(got, []string{string(ConfigHealthServerTokenInvalid)}) {
		t.Fatalf("health reasons = %#v", got)
	}
}

func TestLoadFileReportsUnreadableSecrets(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "server.yml")
	if err := os.WriteFile(configPath, []byte("server:\n  port: 8080\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "secrets.yml"), []byte("server: [broken\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFile(configPath); err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if got := HealthDegradedReasons(); !reflect.DeepEqual(got, []string{string(ConfigHealthSecretsUnreadable)}) {
		t.Fatalf("health reasons = %#v", got)
	}
}

func TestLoadFileReportsConflictingDatabaseAliases(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "server.yml")
	contents := "server:\n  ssl:\n    dns01:\n      provider: cloudflare\n    letsencrypt:\n      provider: route53\n"
	if err := os.WriteFile(configPath, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFile(configPath); err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if got := HealthDegradedReasons(); !reflect.DeepEqual(got, []string{string(ConfigHealthConflict)}) {
		t.Fatalf("health reasons = %#v", got)
	}
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "provider: cloudflare") || !strings.Contains(string(data), "provider: route53") {
		t.Fatal("conflicting aliases were not preserved")
	}
}

func TestDNSConflictPreservesOnlyProviderAliasesAndMigratesOtherKeys(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "server.yml")
	dropinDir := filepath.Join(dir, "server.d")
	if err := os.Mkdir(dropinDir, 0700); err != nil {
		t.Fatal(err)
	}
	main := "server:\n  title: Migrated title\n  ssl:\n    dns01:\n      provider: cloudflare\n"
	dropin := "server:\n  ssl:\n    letsencrypt:\n      provider: route53\n  description: Migrated description\n"
	if err := os.WriteFile(configPath, []byte(main), 0600); err != nil {
		t.Fatal(err)
	}
	dropinPath := filepath.Join(dropinDir, "20-dns.yml")
	if err := os.WriteFile(dropinPath, []byte(dropin), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFile(configPath); err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	mainData, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	dropinData, err := os.ReadFile(dropinPath)
	if err != nil {
		t.Fatal(err)
	}
	var mainDocument, dropinDocument yaml.Node
	if err := yaml.Unmarshal(mainData, &mainDocument); err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(dropinData, &dropinDocument); err != nil {
		t.Fatal(err)
	}
	if value := mappingConfigPath(mainDocument.Content[0], []string{"server", "ssl", "dns01", "provider"}); value == nil || value.Value != "cloudflare" {
		t.Fatalf("main DNS provider alias moved or changed: %s", mainData)
	}
	if value := mappingConfigPath(dropinDocument.Content[0], []string{"server", "ssl", "letsencrypt", "provider"}); value == nil || value.Value != "route53" {
		t.Fatalf("conflicting aliases did not remain at their source paths:\nmain=%s\ndrop-in=%s", mainData, dropinData)
	}
	if mappingConfigPath(mainDocument.Content[0], []string{"branding", "title"}) == nil || mappingConfigPath(dropinDocument.Content[0], []string{"branding", "description"}) == nil {
		t.Fatalf("unrelated legacy keys did not migrate:\nmain=%s\ndrop-in=%s", mainData, dropinData)
	}
}

func TestCanonicalDNSProviderWinsAcrossFilesAndRemovesAliases(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "server.yml")
	dropinDir := filepath.Join(dir, "server.d")
	if err := os.Mkdir(dropinDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte("server:\n  ssl:\n    dns01:\n      provider: cloudflare\n  title: Migrated title\n"), 0600); err != nil {
		t.Fatal(err)
	}
	dropinPath := filepath.Join(dropinDir, "20-dns.yml")
	if err := os.WriteFile(dropinPath, []byte("ssl:\n  letsencrypt:\n    dns_provider: digitalocean\nserver:\n  ssl:\n    letsencrypt:\n      provider: route53\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFile(configPath); err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	for _, path := range []string{configPath, dropinPath} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "provider: cloudflare") || strings.Contains(string(data), "provider: route53") {
			t.Fatalf("legacy provider alias remains in %s: %s", filepath.Base(path), data)
		}
	}
	dropinData, err := os.ReadFile(dropinPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(dropinData), "dns_provider: digitalocean") {
		t.Fatalf("canonical provider was not retained: %s", dropinData)
	}
}

func TestLoadFileReportsMigrationFailure(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "server.yml")
	if err := os.WriteFile(configPath, []byte("server:\n  title: Legacy title\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(configPath+".bak", 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFile(configPath); err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if got := HealthDegradedReasons(); !reflect.DeepEqual(got, []string{string(ConfigHealthMigrationFailed)}) {
		t.Fatalf("health reasons = %#v", got)
	}
}

func TestValidOperatorTokenRequiresExactFormat(t *testing.T) {
	valid := "adm_" + strings.Repeat("aZ09", 8)
	if !validOperatorToken(valid) {
		t.Fatal("valid operator token was rejected")
	}
	for _, invalid := range []string{"", "adm_short", "adm_" + strings.Repeat("x", 31), "adm_" + strings.Repeat("x", 31) + "-"} {
		if validOperatorToken(invalid) {
			t.Errorf("invalid operator token %q was accepted", invalid)
		}
	}
}

func TestSecretsRoundTripUsesCanonicalContactWebhookPaths(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "secrets.yml")
	values := map[string]interface{}{
		"server": map[string]interface{}{
			"contact": map[string]interface{}{
				"admin": map[string]interface{}{
					"webhooks": map[string]interface{}{"url": "https://hooks.example.test", "url_secret": "hook-secret"},
				},
			},
		},
	}
	if err := writeSecrets(path, values); err != nil {
		t.Fatalf("writeSecrets() failed: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "contact:") || strings.Contains(string(data), "server:") {
		t.Fatalf("secrets.yml did not use canonical contact paths: %s", data)
	}
	loaded, err := readSecrets(path)
	if err != nil {
		t.Fatalf("readSecrets() failed: %v", err)
	}
	admin := nestedSecretMap(nestedSecretMap(nestedSecretMap(loaded, "server"), "contact"), "admin")
	webhooks := nestedSecretMap(admin, "webhooks")
	if webhooks["url"] != "https://hooks.example.test" || webhooks["url_secret"] != "hook-secret" {
		t.Fatalf("webhook secrets round trip = %#v", webhooks)
	}
}
