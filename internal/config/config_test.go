package config

import "testing"

func TestLoadRequiresSecret(t *testing.T) {
	t.Setenv("ARGUS_JWT_SECRET", "")
	if _, err := Load(); err == nil {
		t.Fatal("expected error without JWT secret")
	}
}

func TestLoadDefaults(t *testing.T) {
	t.Setenv("ARGUS_JWT_SECRET", "s")
	t.Setenv("ARGUS_DATA_DIR", "")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTPAddr != ":8080" || c.RetentionDays != 14 || c.WALSyncMS != 200 {
		t.Fatalf("bad defaults: %+v", c)
	}
}

func TestTLSSettingsMustBePaired(t *testing.T) {
	t.Setenv("ARGUS_JWT_SECRET", "s")
	t.Setenv("ARGUS_TLS_CERT", "cert.pem")
	t.Setenv("ARGUS_TLS_KEY", "")
	if _, err := Load(); err == nil {
		t.Fatal("cert without key must be rejected")
	}
	t.Setenv("ARGUS_TLS_KEY", "key.pem")
	c, err := Load()
	if err != nil || c.TLSCert != "cert.pem" || c.TLSKey != "key.pem" {
		t.Fatalf("paired TLS settings should load: %+v %v", c, err)
	}
}

func TestChunkStoreDefaultsToLocal(t *testing.T) {
	t.Setenv("ARGUS_JWT_SECRET", "s")
	c, err := Load()
	if err != nil || c.ChunkStore != "local" {
		t.Fatalf("expected local by default: %+v %v", c, err)
	}
}

func TestChunkStoreS3RequiresBucket(t *testing.T) {
	t.Setenv("ARGUS_JWT_SECRET", "s")
	t.Setenv("ARGUS_CHUNK_STORE", "s3")
	if _, err := Load(); err == nil {
		t.Fatal("expected error without ARGUS_S3_BUCKET")
	}
	t.Setenv("ARGUS_S3_BUCKET", "my-bucket")
	c, err := Load()
	if err != nil || c.S3Bucket != "my-bucket" {
		t.Fatalf("s3 config with bucket should load: %+v %v", c, err)
	}
}

func TestChunkStoreRejectsUnknownValue(t *testing.T) {
	t.Setenv("ARGUS_JWT_SECRET", "s")
	t.Setenv("ARGUS_CHUNK_STORE", "memory")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for unknown ARGUS_CHUNK_STORE")
	}
}

func TestAuthProviderDefaultsToEnv(t *testing.T) {
	t.Setenv("ARGUS_JWT_SECRET", "s")
	c, err := Load()
	if err != nil || c.AuthProvider != "env" {
		t.Fatalf("expected env by default: %+v %v", c, err)
	}
}

func TestAuthProviderUUPAuthRequiresURL(t *testing.T) {
	t.Setenv("ARGUS_JWT_SECRET", "s")
	t.Setenv("ARGUS_AUTH_PROVIDER", "uup-auth")
	if _, err := Load(); err == nil {
		t.Fatal("expected error without AUTHENTICATION_URI")
	}
	t.Setenv("AUTHENTICATION_URI", "https://auth.internal")
	c, err := Load()
	if err != nil || c.AuthSSOBaseURL != "https://auth.internal" {
		t.Fatalf("uup-auth config with URL should load: %+v %v", c, err)
	}
}

func TestAuthProviderRejectsUnknownValue(t *testing.T) {
	t.Setenv("ARGUS_JWT_SECRET", "s")
	t.Setenv("ARGUS_AUTH_PROVIDER", "okta")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for unknown ARGUS_AUTH_PROVIDER")
	}
}
